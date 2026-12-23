package biz

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mvalid"
)

// recordingRepo 是只记录调用的 NoticeRepo：SaveSubscription 记下收到的订阅，ListPendingOutbox、ListRecentOutbox
// 记下要的条数。其他行为由 service 包的测试连着数据库覆盖。
type recordingRepo struct {
	NoticeRepo
	subs    []Subscription
	pending []int
	recent  []int
}

func (r *recordingRepo) SaveSubscription(_ context.Context, s *Subscription) (*Subscription, bool, error) {
	r.subs = append(r.subs, *s)
	return s, true, nil
}

func (r *recordingRepo) ListPendingOutbox(_ context.Context, limit int) ([]*OutboxEntry, error) {
	r.pending = append(r.pending, limit)
	return []*OutboxEntry{{ID: 1, EventID: "return:1"}}, nil
}

func (r *recordingRepo) ListRecentOutbox(_ context.Context, limit int) ([]*OutboxEntry, error) {
	r.recent = append(r.recent, limit)
	return []*OutboxEntry{{ID: 1, EventID: "return:1"}, {ID: 2, EventID: "return:2"}}, nil
}

// fieldRules 返回校验错误 err 里的各个“字段:规则”，err 不是 *mvalid.Error 时测试失败。
func fieldRules(t *testing.T, err error) []string {
	t.Helper()
	ve, ok := err.(*mvalid.Error)
	require.True(t, ok, "want *mvalid.Error, got %v", err)
	var got []string
	for _, f := range ve.Fields {
		got = append(got, f.Field+":"+f.Rule)
	}
	return got
}

// TestCreateSubscription 检查订阅前的校验：读者和图书的 ID 都必填，不合法时不交给仓储；
// 合法时只带读者和图书的 ID 交给仓储，状态和时间由仓储在事务里填。
func TestCreateSubscription(t *testing.T) {
	ctx := t.Context()
	repo := &recordingRepo{}
	uc := NewNoticeUsecase(repo, Drill{}, nil)
	sub, created, err := uc.CreateSubscription(ctx, CreateSubscriptionParams{ReaderID: 3, BookID: 7})
	require.NoError(t, err)
	assert.True(t, created)
	assert.Equal(t, [2]uint64{3, 7}, [2]uint64{sub.ReaderID, sub.BookID})
	assert.Equal(t, []Subscription{{ReaderID: 3, BookID: 7}}, repo.subs)

	for _, tt := range []struct {
		name   string
		params CreateSubscriptionParams
		want   []string
	}{
		{"reader missing", CreateSubscriptionParams{BookID: 7}, []string{"reader_id:required"}},
		{"book missing", CreateSubscriptionParams{ReaderID: 3}, []string{"book_id:required"}},
		{"both missing", CreateSubscriptionParams{}, []string{"reader_id:required", "book_id:required"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			sub, created, err := uc.CreateSubscription(ctx, tt.params)
			assert.Equal(t, tt.want, fieldRules(t, err))
			assert.Nil(t, sub)
			assert.False(t, created)
		})
	}
	assert.Len(t, repo.subs, 1, "invalid subscriptions are not saved")
}

// TestListOutbox 检查查发件箱：默认只要还没发出的，All 时要最近的、已经发出的也算，都最多 100 条。
func TestListOutbox(t *testing.T) {
	ctx := t.Context()
	repo := &recordingRepo{}
	uc := NewNoticeUsecase(repo, Drill{}, nil)

	es, err := uc.ListOutbox(ctx, ListOutboxParams{})
	require.NoError(t, err)
	assert.Len(t, es, 1)
	assert.Equal(t, []int{100}, repo.pending)
	assert.Empty(t, repo.recent)

	es, err = uc.ListOutbox(ctx, ListOutboxParams{All: true})
	require.NoError(t, err)
	assert.Len(t, es, 2)
	assert.Equal(t, []int{100}, repo.recent)
	assert.Equal(t, []int{100}, repo.pending, "the pending events are not listed again")
}
