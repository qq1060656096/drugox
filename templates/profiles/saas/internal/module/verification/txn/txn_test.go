package txn_test

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idbtest"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iscope"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/verification/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/verification/biz/biztest"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/verification/data"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/verification/service"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/verification/txn"
)

// mobile 是测试用的手机号。
const mobile = "13800000000"

// now 是测试的时钟停着的时刻，精确到微秒：各种数据库的时间列都存得下。
var now = time.Date(2026, 12, 24, 5, 6, 7, 123456000, time.UTC)

// setup 建一个临时库，发一条验证码并验过它，返回带数据库管理器的 ctx、库、复查验证码的函数和 ID，和注册租户时用掉它之前一样。
func setup(t *testing.T) (ctx context.Context, db *gorm.DB, check func() (uint64, error), id uint64) {
	t.Helper()
	dbs, db := idbtest.Open(t)
	sender := &biztest.Sender{}
	ctx = iscope.WithManager(t.Context(), dbs)
	uc := biz.NewCodeUsecase(service.WithCodeSaveTransaction(data.NewCodeRepo()), sender, biz.WithClock(func() time.Time { return now }))
	require.NoError(t, service.NewCodeService(uc).SendCode(ctx, &service.SendCodeInput{Mobile: mobile, Purpose: int(biz.PurposeRegister)}))
	code := sender.LastCode()
	check = func() (uint64, error) {
		var id uint64
		err := iscope.Public.Use(ctx, func(ctx context.Context) error {
			var err error
			id, err = uc.CheckCode(ctx, mobile, biz.PurposeRegister, code)
			return err
		})
		if err != nil {
			return 0, err
		}
		return id, nil
	}
	id, err := check()
	require.NoError(t, err)
	return ctx, db, check, id
}

// consume 在自己的事务里用掉验证码 id。
func consume(ctx context.Context, id uint64, at time.Time) error {
	return iscope.Public.Transaction(ctx, func(ctx context.Context) error { return txn.Consume(ctx, id, at) })
}

// usedAt 读出验证码 id 用掉的时间，没用时 Valid 是 false。
func usedAt(t *testing.T, db *gorm.DB, id uint64) sql.NullTime {
	t.Helper()
	var got sql.NullTime
	require.NoError(t, db.Raw("SELECT used_at FROM verification_code WHERE verification_code_id = ?", id).Scan(&got).Error)
	return got
}

// TestConsume 检查用掉后记下时间，再验、再用都是 ErrInvalidCode，记下的时间不变；没有这一条也是 ErrInvalidCode。
func TestConsume(t *testing.T) {
	ctx, db, check, id := setup(t)
	require.NoError(t, consume(ctx, id, now))

	_, err := check()
	require.ErrorIs(t, err, biz.ErrInvalidCode)
	require.ErrorIs(t, consume(ctx, id, now.Add(time.Second)), biz.ErrInvalidCode)
	require.ErrorIs(t, consume(ctx, id+100, now), biz.ErrInvalidCode, "no such code")

	got := usedAt(t, db, id)
	require.True(t, got.Valid)
	assert.True(t, now.Equal(got.Time), "used_at: want %s, got %s", now, got.Time)
}

// TestConsumeRollback 检查调用方的事务回滚后，验证码变回没用过，还能验过、还能用。
func TestConsumeRollback(t *testing.T) {
	ctx, db, check, id := setup(t)
	errAbort := errors.New("abort")
	err := iscope.Public.Transaction(ctx, func(ctx context.Context) error {
		if err := txn.Consume(ctx, id, now); err != nil {
			return err
		}
		return errAbort
	})
	require.ErrorIs(t, err, errAbort)
	assert.False(t, usedAt(t, db, id).Valid)

	again, err := check()
	require.NoError(t, err)
	assert.Equal(t, id, again)
	require.NoError(t, consume(ctx, id, now))
}

// TestConsumeConcurrently 检查两个事务同时用同一条验证码，只有一个成功，另一个是 ErrInvalidCode。
func TestConsumeConcurrently(t *testing.T) {
	ctx, _, _, id := setup(t)
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Go(func() { errs[i] = consume(ctx, id, now) })
	}
	wg.Wait()
	if errs[0] != nil {
		errs[0], errs[1] = errs[1], errs[0]
	}
	require.NoError(t, errs[0], "one of them succeeds")
	require.ErrorIs(t, errs[1], biz.ErrInvalidCode, "the other one does not")
}

// TestConsumeStorageError 检查库出错时（这里是表没了）返回库的错误，不说成验证码不对。
func TestConsumeStorageError(t *testing.T) {
	ctx, db, _, id := setup(t)
	require.NoError(t, db.Exec("DROP TABLE verification_code").Error)
	err := consume(ctx, id, now)
	require.Error(t, err)
	assert.NotErrorIs(t, err, biz.ErrInvalidCode)
}

// TestMissingScope 检查漏传公共库作用域时直接返回错误。
func TestMissingScope(t *testing.T) {
	ctx := t.Context()
	require.ErrorIs(t, txn.Consume(ctx, 1, now), iscope.ErrScopeNotFound)
}
