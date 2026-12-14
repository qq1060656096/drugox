package book_test

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mqueue"

	"github.com/qq1060656096/drugox/profiles/queue/internal/module/book/biz"
	"github.com/qq1060656096/drugox/profiles/queue/internal/module/book/data"
	"github.com/qq1060656096/drugox/profiles/queue/internal/module/book/entry"
	"github.com/qq1060656096/drugox/profiles/queue/internal/module/book/service"
)

// importTopic 是测试里发送导入请求的 topic。
const importTopic = "book.import"

// fakeProducer 按调用记录每批消息和发往的 topic，便于检查一次请求只发送一次。
type fakeProducer struct {
	topics  []string
	batches [][]mqueue.Message
	err     error
}

// Send 保存消息或模拟发送失败。
func (p *fakeProducer) Send(_ context.Context, topic string, msgs ...mqueue.Message) ([]mqueue.SendResult, error) {
	p.topics = append(p.topics, topic)
	p.batches = append(p.batches, msgs)
	if p.err != nil {
		return nil, p.err
	}
	return make([]mqueue.SendResult, len(msgs)), nil
}

// received 把发送的消息包装成消费者收到的样子。
func received(msg mqueue.Message) mqueue.TopicMessage {
	return mqueue.TopicMessage{Message: msg, Topic: importTopic, Attempt: 1}
}

// importRepo 只接收消费者写入，其他数据库操作不应该被调用。
type importRepo struct {
	biz.BookRepo
	items []biz.ImportItem
	err   error
}

// InsertIfAbsent 记录消费者交给仓储的图书。
func (r *importRepo) InsertIfAbsent(_ context.Context, item biz.ImportItem) error {
	r.items = append(r.items, item)
	return r.err
}

// TestImportContract 用命令行提交一批书，再把实际产生的消息逐条交给消费者。
func TestImportContract(t *testing.T) {
	producer, repo := &fakeProducer{}, &importRepo{}
	svc := service.NewBookService(biz.NewBookUsecase(repo, data.NewPublisher(producer, importTopic)))
	get := func() *service.BookService { return svc }
	cmd := entry.Command(get)
	cmd.SetArgs([]string{"import"})
	cmd.SetIn(strings.NewReader(`[{"isbn":"978-0-13-110362-7","title":" C "},{"isbn":"9780132350885","title":"Wrong checksum"}]`))
	var out bytes.Buffer
	cmd.SetOut(&out)
	require.NoError(t, cmd.ExecuteContext(t.Context()))
	assert.JSONEq(t, `{"accepted":2}`, out.String())
	require.Empty(t, repo.items)
	require.Equal(t, []string{importTopic}, producer.topics)
	msgs := producer.batches[0]
	require.Len(t, msgs, 2)
	assert.Equal(t, "9780131103627", msgs[0].Key)
	assert.Equal(t, "9780132350885", msgs[1].Key)
	consume := entry.Consumer(get)
	require.NoError(t, consume(t.Context(), received(msgs[0])))
	assert.Equal(t, []biz.ImportItem{{ISBN: "9780131103627", Title: "C"}}, repo.items)
	for _, msg := range []mqueue.Message{msgs[1], {Value: []byte(`{`)}, {Value: []byte(`{"isbn":"9780132350884","title":" "}`)}} {
		err := consume(t.Context(), received(msg))
		require.Error(t, err)
		assert.True(t, mqueue.IsPermanent(err))
	}
	assert.Len(t, repo.items, 1)
	repo.err = errors.New("database unavailable")
	err := consume(t.Context(), received(msgs[0]))
	assert.ErrorIs(t, err, repo.err)
	assert.False(t, mqueue.IsPermanent(err), "storage errors must be retried")
}

// TestImportFailures 检查格式、批次大小与队列错误，不把发送失败报告为已接受。
func TestImportFailures(t *testing.T) {
	producer := &fakeProducer{}
	svc := service.NewBookService(biz.NewBookUsecase(nil, data.NewPublisher(producer, importTopic)))
	r := chi.NewRouter()
	entry.NewHTTP(svc).Routes(r)
	for _, tt := range []struct {
		name, body string
		err        error
		status     int
	}{
		{"malformed", `[`, nil, http.StatusBadRequest},
		{"unknown field", `[{"name":"title"}]`, nil, http.StatusBadRequest},
		{"null batch", `null`, nil, http.StatusUnprocessableEntity},
		{"empty batch", `[]`, nil, http.StatusUnprocessableEntity},
		{"too many", `[` + strings.Repeat(`{},`, 100) + `{}]`, nil, http.StatusUnprocessableEntity},
		{"message too large", `[{}]`, mqueue.ErrMessageTooLarge, http.StatusBadRequest},
		{"send failed", `[{}]`, errors.New("queue unavailable"), http.StatusInternalServerError},
	} {
		t.Run(tt.name, func(t *testing.T) {
			producer.err, producer.batches = tt.err, nil
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/books/import", strings.NewReader(tt.body)))
			assert.Equal(t, tt.status, rec.Code, rec.Body.String())
			assert.NotContains(t, rec.Body.String(), "queue unavailable")
			if tt.err == nil {
				assert.Empty(t, producer.batches)
			} else {
				assert.Len(t, producer.batches, 1)
			}
		})
	}
}
