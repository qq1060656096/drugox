package biz

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mvalid"
)

// recordingRepo 记录保存的订阅和查询发件箱的参数。
type recordingRepo struct {
	NoticeRepo
	subs          []Subscription
	all           bool
	offset, limit int
}

func (r *recordingRepo) SaveSubscription(_ context.Context, s *Subscription) (*Subscription, bool, error) {
	r.subs = append(r.subs, *s)
	return s, true, nil
}

func (r *recordingRepo) ListOutbox(_ context.Context, all bool, offset, limit int) ([]*OutboxEntry, int64, error) {
	r.all, r.offset, r.limit = all, offset, limit
	return nil, 101, nil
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

// TestListOutbox 检查默认值、翻页和分页参数的上限。
func TestListOutbox(t *testing.T) {
	ctx := t.Context()
	repo := &recordingRepo{}
	uc := NewNoticeUsecase(repo, Drill{}, nil)
	page, err := uc.ListOutbox(ctx, ListOutboxParams{})
	require.NoError(t, err)
	assert.False(t, repo.all)
	assert.Equal(t, [2]int{0, 100}, [2]int{repo.offset, repo.limit})
	assert.True(t, page.HasMore)
	page, err = uc.ListOutbox(ctx, ListOutboxParams{All: true, Page: 3, Size: 50})
	require.NoError(t, err)
	assert.True(t, repo.all)
	assert.Equal(t, [2]int{100, 50}, [2]int{repo.offset, repo.limit})
	assert.False(t, page.HasMore)
	_, err = uc.ListOutbox(ctx, ListOutboxParams{Page: 1000001, Size: 101})
	assert.ElementsMatch(t, []string{"page:max", "size:max"}, fieldRules(t, err))
}
