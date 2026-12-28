package data_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/icontact"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb/idbtest"
	plain "github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idbtest"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/verification/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/verification/biz/biztest"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/verification/data"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/verification/service"
)

const (
	// mobile 是测试用的手机号，整理过的。
	mobile = "13800000000"
	// purposeOther 是注册租户以外的一种用途。
	purposeOther int8 = 2
)

// sentAt 是测试里验证码发出的时刻，精确到微秒：各种数据库的时间列都存得下。
var sentAt = time.Date(2026, 12, 24, 5, 6, 7, 123456000, time.UTC)

// newCode 返回一条发给 contact、用途是 purpose、还没保存的验证码。
func newCode(contact string, purpose int8) *biz.Code {
	return &biz.Code{
		ContactType: icontact.Mobile,
		Contact:     contact,
		Purpose:     purpose,
		CodeHash:    strings.Repeat("0a", 32),
		ExpiresAt:   sentAt.Add(biz.CodeTTL),
		CreatedAt:   sentAt,
	}
}

// save 保存 c，返回填上 ID 的那条。先忘掉这个号上次是什么时候发的：同一个号可以连着存，不用隔够时间。
func save(t *testing.T, ctx context.Context, repo biz.CodeRepo, c *biz.Code) *biz.Code {
	t.Helper()
	db, err := idb.Public.DB(ctx)
	require.NoError(t, err)
	require.NoError(t, db.Exec("DELETE FROM verification_contact WHERE contact = ?", c.Contact).Error)
	saved, err := saveCode(ctx, repo, c, biz.SendInterval)
	require.NoError(t, err)
	require.NotZero(t, saved.ID)
	return saved
}

// failCount 读出验证码 id 错的次数。
func failCount(t *testing.T, db *gorm.DB, id uint64) int {
	t.Helper()
	var n int
	require.NoError(t, db.Raw("SELECT fail_count FROM verification_code WHERE verification_code_id = ?", id).Scan(&n).Error)
	return n
}

// countCodes 返回表 verification_code 有几行。
func countCodes(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	require.NoError(t, db.Raw("SELECT COUNT(*) FROM verification_code").Scan(&n).Error)
	return n
}

// TestCodeRepoSave 在临时库上执行项目的实际迁移，检查存一条、读回来每一列都对，时间保留到微秒。
func TestCodeRepoSave(t *testing.T) {
	dbs, _ := plain.Open(t)
	repo := data.NewCodeRepo()
	idbtest.Public(t, dbs, func(ctx context.Context) {
		in := newCode(mobile, biz.PurposeRegister)
		saved := save(t, ctx, repo, in)
		assert.Zero(t, in.ID, "the caller's code is not changed")

		got, err := repo.FindLatestByPurpose(ctx, mobile, biz.PurposeRegister)
		require.NoError(t, err)
		assert.Equal(t, saved.ID, got.ID)
		assert.Equal(t, icontact.Mobile, got.ContactType)
		assert.Equal(t, mobile, got.Contact)
		assert.Equal(t, biz.PurposeRegister, got.Purpose)
		assert.Equal(t, in.CodeHash, got.CodeHash)
		assert.Zero(t, got.FailCount)
		assert.Nil(t, got.UsedAt)
		assert.True(t, in.ExpiresAt.Equal(got.ExpiresAt), "expires_at keeps microsecond precision: %s", got.ExpiresAt)
		assert.True(t, in.CreatedAt.Equal(got.CreatedAt), "created_at keeps microsecond precision: %s", got.CreatedAt)
	})
}

// TestCodeRepoSaveInterval 检查同一个号隔够 interval 才存得下，不分用途，正好隔够也行；没存成的什么都不留，
// 也不会让下一次等得更久；别的号不受影响。
func TestCodeRepoSaveInterval(t *testing.T) {
	dbs, _ := plain.Open(t)
	repo := data.NewCodeRepo()
	idbtest.Public(t, dbs, func(ctx context.Context) {
		db, err := idb.Public.DB(ctx)
		require.NoError(t, err)
		saveAt := func(contact string, purpose int8, after time.Duration) error {
			t.Helper()
			c := newCode(contact, purpose)
			c.CreatedAt = sentAt.Add(after)
			saved, err := saveCode(ctx, repo, c, biz.SendInterval)
			assert.Equal(t, err == nil, saved != nil)
			return err
		}
		require.NoError(t, saveAt(mobile, biz.PurposeRegister, 0))
		require.Equal(t, biz.ErrTooFrequent, saveAt(mobile, biz.PurposeRegister, 0))
		require.Equal(t, biz.ErrTooFrequent, saveAt(mobile, purposeOther, biz.SendInterval-time.Microsecond), "whatever the purpose")
		require.NoError(t, saveAt("13900000000", biz.PurposeRegister, 0), "another number is not limited")
		assert.EqualValues(t, 2, countCodes(t, db))

		require.NoError(t, saveAt(mobile, biz.PurposeRegister, biz.SendInterval), "refused requests do not extend the wait")
		require.Equal(t, biz.ErrTooFrequent, saveAt(mobile, biz.PurposeRegister, 2*biz.SendInterval-time.Microsecond))
		require.NoError(t, saveAt(mobile, purposeOther, 2*biz.SendInterval))
		assert.EqualValues(t, 4, countCodes(t, db))
	})
}

// TestCodeRepoSaveRollsBack 检查验证码插入失败时占的号也退回去了，不用再等 interval。
func TestCodeRepoSaveRollsBack(t *testing.T) {
	dbs, _ := plain.Open(t)
	repo := data.NewCodeRepo()
	idbtest.Public(t, dbs, func(ctx context.Context) {
		c := newCode(mobile, biz.PurposeRegister)
		duplicate := *c
		duplicate.ID = save(t, ctx, repo, newCode("13900000000", biz.PurposeRegister)).ID // 和已有的 ID 重复，插不进去
		_, err := saveCode(ctx, repo, &duplicate, biz.SendInterval)
		require.ErrorContains(t, err, "verification: create code: ")

		_, err = saveCode(ctx, repo, c, biz.SendInterval)
		require.NoError(t, err)
	})
}

// TestSendCodeGatewayFailure 检查发送失败不会回滚验证码和发送间隔。
func TestSendCodeGatewayFailure(t *testing.T) {
	dbs, db := plain.Open(t)
	ctx := idb.WithManager(t.Context(), dbs)
	gatewayErr := errors.New("sms gateway unavailable")
	sender := &biztest.Sender{Err: gatewayErr}
	uc := biz.NewCodeUsecase(data.NewCodeRepo(), sender, biz.WithClock(func() time.Time { return sentAt }))
	svc := service.NewCodeService(uc)
	in := &service.SendCodeInput{Mobile: mobile, Purpose: int(biz.PurposeRegister)}

	require.ErrorIs(t, svc.SendCode(ctx, in), gatewayErr)
	assert.Equal(t, int64(1), countCodes(t, db))
	require.ErrorIs(t, svc.SendCode(ctx, in), biz.ErrTooFrequent)
	assert.Len(t, sender.Sent(), 1)
}

// TestSendCodeConcurrently 用真的仓储检查：同一个号同时来 8 个请求，只发出一条，别的都是 biz.ErrTooFrequent，
// 没发过的号和隔够了的号都一样；同时给几个不同的号发，都发得出去。
func TestSendCodeConcurrently(t *testing.T) {
	dbs, db := plain.Open(t)
	repo, sender := data.NewCodeRepo(), &biztest.Sender{}
	ctx := idb.WithManager(t.Context(), dbs) // 每个请求各自借库
	// send 在发出第一条之后的 after 时刻，同时给 mobiles 里的号各发一条，返回每个的错误
	send := func(after time.Duration, mobiles ...string) []error {
		uc := biz.NewCodeUsecase(repo, sender, biz.WithClock(func() time.Time { return sentAt.Add(after) }))
		svc := service.NewCodeService(uc)
		errs := make([]error, len(mobiles))
		var wg sync.WaitGroup
		for i, m := range mobiles {
			wg.Go(func() {
				errs[i] = svc.SendCode(ctx, &service.SendCodeInput{Mobile: m, Purpose: int(biz.PurposeRegister)})
			})
		}
		wg.Wait()
		return errs
	}

	for round, name := range []string{"never sent", "sent long enough ago"} {
		errs := send(time.Duration(round)*biz.SendInterval, slices.Repeat([]string{mobile}, 8)...)
		sent := 0
		for _, err := range errs {
			if err == nil {
				sent++
				continue
			}
			require.Equal(t, biz.ErrTooFrequent, err, name)
		}
		assert.Equal(t, 1, sent, name)
		assert.Len(t, sender.Sent(), round+1, name)
		assert.EqualValues(t, round+1, countCodes(t, db), name)
	}

	var mobiles []string
	for i := range 8 {
		mobiles = append(mobiles, fmt.Sprintf("1390000000%d", i))
	}
	for _, after := range []time.Duration{0, biz.SendInterval} {
		for _, err := range send(after, mobiles...) {
			require.NoError(t, err, "different numbers")
		}
	}
	assert.EqualValues(t, 2+16, countCodes(t, db))
}

// TestCodeRepoFindLatest 检查取的是这个用途里 ID 最大的一条；别的用途、别的号的不算；一条都没有返回 ErrNotFound。
func TestCodeRepoFindLatest(t *testing.T) {
	dbs, _ := plain.Open(t)
	repo := data.NewCodeRepo()
	idbtest.Public(t, dbs, func(ctx context.Context) {
		save(t, ctx, repo, newCode(mobile, biz.PurposeRegister))
		register := save(t, ctx, repo, newCode(mobile, biz.PurposeRegister))
		other := save(t, ctx, repo, newCode(mobile, purposeOther))
		save(t, ctx, repo, newCode("13900000000", biz.PurposeRegister))

		for purpose, want := range map[int8]uint64{biz.PurposeRegister: register.ID, purposeOther: other.ID} {
			got, err := repo.FindLatestByPurpose(ctx, mobile, purpose)
			require.NoError(t, err)
			assert.Equal(t, want, got.ID)
		}
		_, err := repo.FindLatestByPurpose(ctx, "13900000000", purposeOther)
		require.ErrorIs(t, err, biz.ErrNotFound)
	})
}

// TestCodeRepoAttempts 检查占和还：占到上限就占不到了，还不会减到 0 以下，别的行不动；用掉的、没有的都占不到。
func TestCodeRepoAttempts(t *testing.T) {
	dbs, _ := plain.Open(t)
	repo := data.NewCodeRepo()
	idbtest.Public(t, dbs, func(ctx context.Context) {
		db, err := idb.Public.DB(ctx)
		require.NoError(t, err)
		c, other := save(t, ctx, repo, newCode(mobile, biz.PurposeRegister)), save(t, ctx, repo, newCode(mobile, biz.PurposeRegister))
		take := func(id uint64) bool {
			t.Helper()
			ok, err := repo.TakeAttempt(ctx, id, 2)
			require.NoError(t, err)
			return ok
		}

		require.NoError(t, repo.ReturnAttempt(ctx, c.ID))
		assert.Zero(t, failCount(t, db, c.ID), "never below zero")
		assert.True(t, take(c.ID))
		assert.True(t, take(c.ID))
		assert.False(t, take(c.ID), "no attempts left")
		assert.Equal(t, 2, failCount(t, db, c.ID))
		require.NoError(t, repo.ReturnAttempt(ctx, c.ID))
		assert.Equal(t, 1, failCount(t, db, c.ID))
		assert.Zero(t, failCount(t, db, other.ID), "other rows are not touched")

		require.NoError(t, db.Exec("UPDATE verification_code SET used_at = ? WHERE verification_code_id = ?", sentAt, c.ID).Error)
		assert.False(t, take(c.ID), "used")
		assert.False(t, take(other.ID+100), "no such code")
	})
}

// TestCheckCodeConcurrently 用真的仓储检查：同时 20 次填错，fail_count 停在 5，之后填对也不行。
func TestCheckCodeConcurrently(t *testing.T) {
	dbs, _ := plain.Open(t)
	repo, sender := data.NewCodeRepo(), &biztest.Sender{}
	ctx := idb.WithManager(t.Context(), dbs)
	uc := biz.NewCodeUsecase(repo, sender, biz.WithClock(func() time.Time { return sentAt }))
	require.NoError(t, service.NewCodeService(uc).SendCode(ctx, &service.SendCodeInput{Mobile: mobile, Purpose: int(biz.PurposeRegister)}))
	code, wrong := sender.LastCode(), "000000"
	if code == wrong {
		wrong = "000001"
	}

	errs := make([]error, 20)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Go(func() {
			ctx, release, err := idb.Public.WithDB(ctx)
			if err != nil {
				errs[i] = err
				return
			}
			defer release()
			_, errs[i] = uc.CheckCode(ctx, mobile, biz.PurposeRegister, wrong)
		})
	}
	wg.Wait()
	for _, err := range errs {
		require.ErrorIs(t, err, biz.ErrInvalidCode)
	}
	idbtest.Public(t, dbs, func(ctx context.Context) {
		c, err := repo.FindLatestByPurpose(ctx, mobile, biz.PurposeRegister)
		require.NoError(t, err)
		assert.Equal(t, biz.MaxFails, c.FailCount)
		_, err = uc.CheckCode(ctx, mobile, biz.PurposeRegister, code)
		require.ErrorIs(t, err, biz.ErrInvalidCode)
	})
}

// TestCodeRepoStorageErrors 检查库出错时（这里是表没了）每个方法都返回库的错误，不当成没有验证码，错误里不带手机号。
func TestCodeRepoStorageErrors(t *testing.T) {
	dbs, _ := plain.Open(t)
	repo := data.NewCodeRepo()
	idbtest.Public(t, dbs, func(ctx context.Context) {
		db, err := idb.Public.DB(ctx)
		require.NoError(t, err)
		require.NoError(t, db.Exec("DROP TABLE verification_code").Error)

		_, saveErr := saveCode(ctx, repo, newCode(mobile, biz.PurposeRegister), biz.SendInterval)
		_, purposeErr := repo.FindLatestByPurpose(ctx, mobile, biz.PurposeRegister)
		_, takeErr := repo.TakeAttempt(ctx, 1, biz.MaxFails)
		returnErr := repo.ReturnAttempt(ctx, 1)
		for name, err := range map[string]error{
			"Save": saveErr, "FindLatestByPurpose": purposeErr,
			"TakeAttempt": takeErr, "ReturnAttempt": returnErr,
		} {
			require.Error(t, err, name)
			assert.NotErrorIs(t, err, biz.ErrNotFound, name)
			assert.NotContains(t, err.Error(), mobile, name)
		}
	})
}

// saveCode 单独开一个事务，发送间隔和验证码必须一起保存。
func saveCode(ctx context.Context, repo biz.CodeRepo, c *biz.Code, interval time.Duration) (*biz.Code, error) {
	var saved *biz.Code
	err := idb.Public.Transaction(ctx, func(ctx context.Context) error {
		var err error
		saved, err = repo.Save(ctx, c, interval)
		return err
	})
	if err != nil {
		return nil, err
	}
	return saved, nil
}
