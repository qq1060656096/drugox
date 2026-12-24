package data

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/infra/icontact"
	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/infra/idbtest"
	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/module/verification/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/module/verification/biz/biztest"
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

// save 保存 c，返回填上 ID 的那条。
func save(t *testing.T, repo biz.CodeRepo, c *biz.Code) *biz.Code {
	t.Helper()
	saved, err := repo.Save(t.Context(), c)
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

// TestCodeRepoSave 在临时库上执行项目的实际迁移，检查存一条、读回来每一列都对，时间保留到微秒。
func TestCodeRepoSave(t *testing.T) {
	_, db := idbtest.Open(t)
	repo := NewCodeRepo(NewData(db))
	in := newCode(mobile, biz.PurposeRegister)
	saved := save(t, repo, in)
	assert.Zero(t, in.ID, "the caller's code is not changed")

	got, err := repo.FindLatestByContact(t.Context(), mobile)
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
}

// TestCodeRepoFindLatest 检查取的是 ID 最大的一条：一个不分用途，一个分；别的号的不算；一条都没有返回 ErrNotFound。
func TestCodeRepoFindLatest(t *testing.T) {
	_, db := idbtest.Open(t)
	repo := NewCodeRepo(NewData(db))
	ctx := t.Context()
	save(t, repo, newCode(mobile, biz.PurposeRegister))
	register := save(t, repo, newCode(mobile, biz.PurposeRegister))
	other := save(t, repo, newCode(mobile, purposeOther))
	save(t, repo, newCode("13900000000", biz.PurposeRegister))

	got, err := repo.FindLatestByContact(ctx, mobile)
	require.NoError(t, err)
	assert.Equal(t, other.ID, got.ID, "whatever the purpose")
	got, err = repo.FindLatestByPurpose(ctx, mobile, biz.PurposeRegister)
	require.NoError(t, err)
	assert.Equal(t, register.ID, got.ID)

	_, err = repo.FindLatestByContact(ctx, "13700000000")
	require.ErrorIs(t, err, biz.ErrNotFound)
	_, err = repo.FindLatestByPurpose(ctx, "13900000000", purposeOther)
	require.ErrorIs(t, err, biz.ErrNotFound)
}

// TestCodeRepoAttempts 检查占和还：占到上限就占不到了，还不会减到 0 以下，别的行不动；用掉的、没有的都占不到。
func TestCodeRepoAttempts(t *testing.T) {
	_, db := idbtest.Open(t)
	repo := NewCodeRepo(NewData(db))
	ctx := t.Context()
	c, other := save(t, repo, newCode(mobile, biz.PurposeRegister)), save(t, repo, newCode(mobile, biz.PurposeRegister))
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
}

// TestCheckCodeConcurrently 用真的仓储检查：同时 20 次填错，fail_count 停在 5，之后填对也不行。
func TestCheckCodeConcurrently(t *testing.T) {
	_, db := idbtest.Open(t)
	repo, sender := NewCodeRepo(NewData(db)), &biztest.Sender{}
	uc := biz.NewCodeUsecase(repo, sender, biz.WithClock(func() time.Time { return sentAt }))
	ctx := t.Context()
	require.NoError(t, uc.SendCode(ctx, biz.SendCodeParams{Mobile: mobile, Purpose: int(biz.PurposeRegister)}))
	code, wrong := sender.LastCode(), "000000"
	if code == wrong {
		wrong = "000001"
	}

	errs := make([]error, 20)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Go(func() { _, errs[i] = uc.CheckCode(ctx, mobile, biz.PurposeRegister, wrong) })
	}
	wg.Wait()
	for _, err := range errs {
		require.ErrorIs(t, err, biz.ErrInvalidCode)
	}
	c, err := repo.FindLatestByContact(ctx, mobile)
	require.NoError(t, err)
	assert.Equal(t, biz.MaxFails, c.FailCount)
	_, err = uc.CheckCode(ctx, mobile, biz.PurposeRegister, code)
	require.ErrorIs(t, err, biz.ErrInvalidCode)
}

// TestCodeRepoStorageErrors 检查库出错时（这里是表没了）每个方法都返回库的错误，不当成没有验证码，错误里不带手机号。
func TestCodeRepoStorageErrors(t *testing.T) {
	_, db := idbtest.Open(t)
	repo := NewCodeRepo(NewData(db))
	ctx := t.Context()
	require.NoError(t, db.Exec("DROP TABLE verification_code").Error)

	_, saveErr := repo.Save(ctx, newCode(mobile, biz.PurposeRegister))
	_, contactErr := repo.FindLatestByContact(ctx, mobile)
	_, purposeErr := repo.FindLatestByPurpose(ctx, mobile, biz.PurposeRegister)
	_, takeErr := repo.TakeAttempt(ctx, 1, biz.MaxFails)
	returnErr := repo.ReturnAttempt(ctx, 1)
	for name, err := range map[string]error{
		"Save": saveErr, "FindLatestByContact": contactErr, "FindLatestByPurpose": purposeErr,
		"TakeAttempt": takeErr, "ReturnAttempt": returnErr,
	} {
		require.Error(t, err, name)
		assert.NotErrorIs(t, err, biz.ErrNotFound, name)
		assert.NotContains(t, err.Error(), mobile, name)
	}
}
