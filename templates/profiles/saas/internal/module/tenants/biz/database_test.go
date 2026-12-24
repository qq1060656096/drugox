package biz

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mvalid"
)

// fakeDatabaseRepo 是只记录调用的 DatabaseRepo：Save、Update 记下收到的业务库，原样返回一份；List 返回 items。
// 登记过没有、租户有几家由 data 包的测试覆盖。
type fakeDatabaseRepo struct {
	saved, updated []Database
	items          []*Database
	err            error
}

func (r *fakeDatabaseRepo) Save(_ context.Context, d *Database) (*Database, error) {
	r.saved = append(r.saved, *d)
	out := *d
	return &out, r.err
}

func (r *fakeDatabaseRepo) Update(_ context.Context, d *Database) (*Database, error) {
	r.updated = append(r.updated, *d)
	out := *d
	return &out, r.err
}

func (r *fakeDatabaseRepo) List(context.Context) ([]*Database, error) { return r.items, r.err }

// clockTime 是测试里时钟给的现在：不是 UTC，带着纳秒；storedTime 是它该存成的样子。
var (
	clockTime  = time.Date(2026, 12, 24, 20, 0, 0, 123456789, time.FixedZone("UTC+8", 8*60*60))
	storedTime = time.Date(2026, 12, 24, 12, 0, 0, 123456000, time.UTC)
)

// newDatabaseUsecase 返回配置里有 shop_biz_01、shop_biz_02 的 DatabaseUsecase，时钟停在 clockTime。
func newDatabaseUsecase(repo DatabaseRepo) *DatabaseUsecase {
	uc := NewDatabaseUsecase(repo, func() ([]string, error) { return []string{"shop_biz_01", "shop_biz_02"}, nil })
	uc.clock = func() time.Time { return clockTime }
	return uc
}

// TestAddDatabase 检查登记前整理库名、填时间，默认不收新租户；返回的业务库在配置里。
func TestAddDatabase(t *testing.T) {
	repo := &fakeDatabaseRepo{}
	uc := newDatabaseUsecase(repo)

	d, err := uc.AddDatabase(t.Context(), AddDatabaseParams{Name: " shop_biz_01 "})
	require.NoError(t, err)
	assert.Equal(t, Database{Name: "shop_biz_01", Configured: true, CreatedAt: storedTime, UpdatedAt: storedTime}, *d)

	d, err = uc.AddDatabase(t.Context(), AddDatabaseParams{Name: "shop_biz_02", AcceptNewTenant: true})
	require.NoError(t, err)
	assert.True(t, d.AcceptNewTenant)
	assert.Len(t, repo.saved, 2)
}

// TestAddDatabaseNotConfigured 检查不在配置里的库不登记，错误里列出配置里有哪些。
func TestAddDatabaseNotConfigured(t *testing.T) {
	repo := &fakeDatabaseRepo{}
	_, err := newDatabaseUsecase(repo).AddDatabase(t.Context(), AddDatabaseParams{Name: "shop_biz_99"})
	var nc *DatabaseNotConfiguredError
	require.ErrorAs(t, err, &nc)
	assert.Equal(t, DatabaseNotConfiguredError{Name: "shop_biz_99", Configured: []string{"shop_biz_01", "shop_biz_02"}}, *nc)
	assert.EqualError(t, err, `tenants: business database "shop_biz_99" is not in the configuration, database.business has: shop_biz_01, shop_biz_02`)
	assert.Empty(t, repo.saved)
}

// TestDatabaseNameInvalid 检查库名必填、最长 64 个字符，不合法时不读写库。
func TestDatabaseNameInvalid(t *testing.T) {
	repo := &fakeDatabaseRepo{}
	uc := newDatabaseUsecase(repo)
	for _, tt := range []struct{ name, database, rule string }{
		{"missing", "  ", "required"},
		{"too long", strings.Repeat("x", 65), "max"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, addErr := uc.AddDatabase(t.Context(), AddDatabaseParams{Name: tt.database})
			_, setErr := uc.SetAcceptNewTenant(t.Context(), SetAcceptNewTenantParams{Name: tt.database})
			for _, err := range []error{addErr, setErr} {
				var ve *mvalid.Error
				require.ErrorAs(t, err, &ve)
				require.Len(t, ve.Fields, 1)
				assert.Equal(t, "name", ve.Fields[0].Field)
				assert.Equal(t, tt.rule, ve.Fields[0].Rule)
			}
		})
	}
	assert.Empty(t, repo.saved)
	assert.Empty(t, repo.updated)
}

// TestSetAcceptNewTenant 检查开、关收新租户时只改这一项和修改时间；不在配置里的库也能关，返回时标明不在配置里。
func TestSetAcceptNewTenant(t *testing.T) {
	repo := &fakeDatabaseRepo{}
	uc := newDatabaseUsecase(repo)

	d, err := uc.SetAcceptNewTenant(t.Context(), SetAcceptNewTenantParams{Name: " shop_biz_01 ", AcceptNewTenant: true})
	require.NoError(t, err)
	assert.True(t, d.AcceptNewTenant)
	assert.True(t, d.Configured)

	d, err = uc.SetAcceptNewTenant(t.Context(), SetAcceptNewTenantParams{Name: "shop_biz_99"})
	require.NoError(t, err)
	assert.False(t, d.AcceptNewTenant)
	assert.False(t, d.Configured)

	assert.Equal(t, []Database{
		{Name: "shop_biz_01", AcceptNewTenant: true, UpdatedAt: storedTime},
		{Name: "shop_biz_99", UpdatedAt: storedTime},
	}, repo.updated)
}

// TestListDatabase 检查列表里标明每个库在不在配置里，其他项和仓储给的一样。
func TestListDatabase(t *testing.T) {
	repo := &fakeDatabaseRepo{items: []*Database{
		{Name: "shop_biz_01", AcceptNewTenant: true, TenantCount: 2},
		{Name: "shop_biz_99", TenantCount: 1},
	}}
	items, err := newDatabaseUsecase(repo).ListDatabase(t.Context())
	require.NoError(t, err)
	require.Len(t, items, 2)
	assert.Equal(t, Database{Name: "shop_biz_01", AcceptNewTenant: true, Configured: true, TenantCount: 2}, *items[0])
	assert.Equal(t, Database{Name: "shop_biz_99", TenantCount: 1}, *items[1])
}

// TestDatabaseUsecaseErrors 检查仓储的错误、读配置的错误都原样返回；配置读不出来时不读写库。
func TestDatabaseUsecaseErrors(t *testing.T) {
	// run 依次调用三个方法，返回它们的错误
	run := func(uc *DatabaseUsecase) []error {
		_, addErr := uc.AddDatabase(t.Context(), AddDatabaseParams{Name: "shop_biz_01"})
		_, setErr := uc.SetAcceptNewTenant(t.Context(), SetAcceptNewTenantParams{Name: "shop_biz_01"})
		_, listErr := uc.ListDatabase(t.Context())
		return []error{addErr, setErr, listErr}
	}
	for _, want := range []error{ErrDatabaseExists, ErrDatabaseNotFound, assert.AnError} {
		assert.Equal(t, []error{want, want, want}, run(newDatabaseUsecase(&fakeDatabaseRepo{err: want})))
	}

	repo := &fakeDatabaseRepo{}
	uc := NewDatabaseUsecase(repo, func() ([]string, error) { return nil, assert.AnError })
	assert.Equal(t, []error{assert.AnError, assert.AnError, assert.AnError}, run(uc))
	assert.Empty(t, repo.saved)
	assert.Empty(t, repo.updated)
}
