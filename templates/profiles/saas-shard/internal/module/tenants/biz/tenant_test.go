package biz

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestTenantUsable 检查租户能不能用：先看停用，再看到期；到期时间正好等于现在也算到期。
func TestTenantUsable(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	// at 返回离现在 d 这么久的时刻，给到期时间用
	at := func(d time.Duration) *time.Time {
		v := now.Add(d)
		return &v
	}
	for _, tt := range []struct {
		name      string
		status    int8
		expiresAt *time.Time
		want      error // nil 表示能用
	}{
		{"enabled, never expires", StatusEnabled, nil, nil},
		{"enabled, expires after now", StatusEnabled, at(time.Microsecond), nil},
		{"enabled, expires exactly now", StatusEnabled, at(0), ErrExpired},
		{"enabled, expired before now", StatusEnabled, at(-time.Second), ErrExpired},
		{"disabled, never expires", StatusDisabled, nil, ErrDisabled},
		{"disabled, expired before now", StatusDisabled, at(-time.Second), ErrDisabled},
		// 表里不该有的状态：不是启用就当停用，不放行
		{"unknown status", 0, nil, ErrDisabled},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tenant := &Tenant{Status: tt.status, ExpiresAt: tt.expiresAt}
			assert.Equal(t, tt.want, tenant.Usable(now))
		})
	}
}

// TestNormalizeCode 检查编号去掉首尾空白、转成大写，中间的字符不动。
func TestNormalizeCode(t *testing.T) {
	for code, want := range map[string]string{
		"GS000001":       "GS000001",
		"gs000001":       "GS000001",
		" \tgs000001 \n": "GS000001",
		"Acme-Shop 1":    "ACME-SHOP 1",
		"  ":             "",
	} {
		assert.Equal(t, want, NormalizeCode(code), "%q", code)
	}
}

// fakeTenantRepo 是只记录调用的 TenantRepo：记下收到的编号和 ID，原样返回 tenant 和 err。
// 实际怎么查由 data 包的测试覆盖。
type fakeTenantRepo struct {
	tenant *Tenant
	err    error
	code   string
	id     uint64
}

func (r *fakeTenantRepo) FindByCode(_ context.Context, code string) (*Tenant, error) {
	r.code = code
	return r.tenant, r.err
}

func (r *fakeTenantRepo) FindByID(_ context.Context, id uint64) (*Tenant, error) {
	r.id = id
	return r.tenant, r.err
}

// TestGetTenant 检查编号整理后再查，ID 原样查；不判断能不能用，又停用又到期的租户照样返回。
func TestGetTenant(t *testing.T) {
	past := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	stopped := &Tenant{ID: 7, Code: "GS000001", Status: StatusDisabled, ExpiresAt: &past}
	repo := &fakeTenantRepo{tenant: stopped}
	uc := NewTenantUsecase(repo)

	got, err := uc.GetTenantByCode(t.Context(), " gs000001 ")
	require.NoError(t, err)
	assert.Same(t, stopped, got)
	assert.Equal(t, "GS000001", repo.code, "the code is normalized before the lookup")

	got, err = uc.GetTenant(t.Context(), 7)
	require.NoError(t, err)
	assert.Same(t, stopped, got)
	assert.EqualValues(t, 7, repo.id)
}

// TestGetTenantErrors 检查仓储的错误原样往外传：找不到是 ErrNotFound，别的错误不会变成找不到。
func TestGetTenantErrors(t *testing.T) {
	for _, want := range []error{ErrNotFound, errors.New("db down")} {
		uc := NewTenantUsecase(&fakeTenantRepo{err: want})
		_, err := uc.GetTenantByCode(t.Context(), "GS000001")
		assert.Equal(t, want, err, "by code")
		_, err = uc.GetTenant(t.Context(), 1)
		assert.Equal(t, want, err, "by id")
	}
}
