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

// fakeTopic 按调用记录每批消息，便于检查一次请求只发送一次。
type fakeTopic struct {
	batches [][]mqueue.Message
	err     error
}

// Publish 保存消息或模拟发送失败。
func (t *fakeTopic) Publish(_ context.Context, msgs ...mqueue.Message) ([]mqueue.PublishResult, error) {
	t.batches = append(t.batches, msgs)
	if t.err != nil {
		return nil, t.err
	}
	return make([]mqueue.PublishResult, len(msgs)), nil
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
	topic, repo := &fakeTopic{}, &importRepo{}
	svc := service.NewBookService(biz.NewBookUsecase(repo, data.NewPublisher(topic)))
	get := func() *service.BookService { return svc }
	cmd := entry.Command(get)
	cmd.SetArgs([]string{"import"})
	cmd.SetIn(strings.NewReader(`[{"isbn":"978-0-13-110362-7","title":" C "},{"isbn":"9780132350885","title":"Wrong checksum"}]`))
	var out bytes.Buffer
	cmd.SetOut(&out)
	require.NoError(t, cmd.ExecuteContext(t.Context()))
	assert.JSONEq(t, `{"accepted":2}`, out.String())
	require.Empty(t, repo.items)
	require.Len(t, topic.batches, 1)
	msgs := topic.batches[0]
	require.Len(t, msgs, 2)
	assert.Equal(t, "9780131103627", msgs[0].Key)
	assert.Equal(t, "9780132350885", msgs[1].Key)
	consume := entry.Consumer(get)
	require.NoError(t, consume(t.Context(), msgs[0]))
	assert.Equal(t, []biz.ImportItem{{ISBN: "9780131103627", Title: "C"}}, repo.items)
	for _, msg := range []mqueue.Message{msgs[1], {Value: []byte(`{`)}, {Value: []byte(`{"isbn":"9780132350884","title":" "}`)}} {
		err := consume(t.Context(), msg)
		require.Error(t, err)
		assert.True(t, mqueue.IsPermanent(err))
	}
	assert.Len(t, repo.items, 1)
	repo.err = errors.New("database unavailable")
	err := consume(t.Context(), msgs[0])
	assert.ErrorIs(t, err, repo.err)
	assert.False(t, mqueue.IsPermanent(err), "storage errors must be retried")
}

// TestImportFailures 检查格式、批次大小与队列错误，不把发送失败报告为已接受。
func TestImportFailures(t *testing.T) {
	topic := &fakeTopic{}
	svc := service.NewBookService(biz.NewBookUsecase(nil, data.NewPublisher(topic)))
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
		{"publish failed", `[{}]`, errors.New("queue unavailable"), http.StatusInternalServerError},
	} {
		t.Run(tt.name, func(t *testing.T) {
			topic.err, topic.batches = tt.err, nil
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/books/import", strings.NewReader(tt.body)))
			assert.Equal(t, tt.status, rec.Code, rec.Body.String())
			assert.NotContains(t, rec.Body.String(), "queue unavailable")
			if tt.err == nil {
				assert.Empty(t, topic.batches)
			} else {
				assert.Len(t, topic.batches, 1)
			}
		})
	}
}
