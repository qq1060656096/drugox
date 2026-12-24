package biz

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// recordRepo 是只记录调用的 AccountRepo：记下收到的参数，原样返回 account 和 err。真的查库由 data 包的测试检查。
type recordRepo struct {
	account *Account // 每个方法返回的账号
	err     error    // 每个方法返回的错误

	accountType int8   // FindByLoginName 收到的类型
	loginName   string // FindByLoginName 收到的登录名
	id          uint64 // FindByID 收到的 id
}

func (r *recordRepo) FindByLoginName(_ context.Context, accountType int8, loginName string) (*Account, error) {
	r.accountType, r.loginName = accountType, loginName
	return r.account, r.err
}

func (r *recordRepo) FindByID(_ context.Context, id uint64) (*Account, error) {
	r.id = id
	return r.account, r.err
}

// TestNormalizeLoginName 检查登录名转成小写，别的不动。
func TestNormalizeLoginName(t *testing.T) {
	for in, want := range map[string]string{
		"Wang":             "wang",
		"wang":             "wang",
		"Wang@Example.COM": "wang@example.com",
		"13800000000":      "13800000000",
		"+85251234567":     "+85251234567",
	} {
		assert.Equal(t, want, NormalizeLoginName(in), in)
	}
}

// TestFindForLogin 检查登录只在内部账号里找，登录名转成小写再查；账号停用了也原样返回，由调用方判断。
func TestFindForLogin(t *testing.T) {
	disabled := &Account{ID: 1, TenantID: 7, Type: TypeInternal, LoginName: "wang", Status: StatusDisabled}
	repo := &recordRepo{account: disabled}

	got, err := NewAccountUsecase(repo).FindForLogin(t.Context(), "Wang")
	require.NoError(t, err)
	assert.Same(t, disabled, got, "a disabled account is returned as is")
	assert.Equal(t, TypeInternal, repo.accountType, "only internal accounts can log in")
	assert.Equal(t, "wang", repo.loginName, "the login name is looked up in lower case")
}

// TestGetAccount 检查按 id 找账号时 id 原样传下去，找到的账号原样返回。
func TestGetAccount(t *testing.T) {
	account := &Account{ID: 42, TenantID: 7, Type: TypeInternal}
	repo := &recordRepo{account: account}

	got, err := NewAccountUsecase(repo).GetAccount(t.Context(), 42)
	require.NoError(t, err)
	assert.Same(t, account, got)
	assert.Equal(t, uint64(42), repo.id)
}

// TestRepoErrors 检查仓储返回的错误原样往外传，调用方认得出 ErrNotFound。
func TestRepoErrors(t *testing.T) {
	for _, want := range []error{ErrNotFound, errors.New("db down")} {
		uc := NewAccountUsecase(&recordRepo{err: want})
		_, err := uc.FindForLogin(t.Context(), "wang")
		require.ErrorIs(t, err, want, "find for login")
		_, err = uc.GetAccount(t.Context(), 1)
		require.ErrorIs(t, err, want, "get")
	}
}
