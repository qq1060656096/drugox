package data

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb/idbtest"
	plain "github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idbtest"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/tenants/biz"
)

// at 是测试数据用的时刻，精确到微秒：各种数据库的时间列都存得下。
var at = time.Date(2026, 12, 24, 5, 6, 7, 123456000, time.UTC)

// insertTenant 往表 tenant 里插一行 rec（rec.ID 不用），分到业务库 dbName（nil 是还没分），返回这一行的 ID。
// 用写明列名的 SQL 插，不走 gorm 对 record 的映射：读出来的值对不上，就是 record 的哪一项对错了列。
func insertTenant(t *testing.T, db *gorm.DB, rec record, dbName any) uint64 {
	t.Helper()
	db = db.WithContext(t.Context())
	var expiresAt any // 直接传 nil 指针，有的驱动认不出是 NULL
	if rec.ExpiresAt != nil {
		expiresAt = *rec.ExpiresAt
	}
	require.NoError(t, db.Exec("INSERT INTO tenant (tenant_code, name, status, expires_at, db_name, time_zone, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
		rec.Code, rec.Name, rec.Status, expiresAt, dbName, rec.TimeZone, rec.CreatedAt, rec.UpdatedAt).Error)
	var id uint64
	require.NoError(t, db.Raw("SELECT tenant_id FROM tenant WHERE tenant_code = ?", rec.Code).Scan(&id).Error)
	require.NotZero(t, id)
	return id
}

// tenantRow 返回一行启用、不到期的租户，编号是 code。
func tenantRow(code string) record {
	return record{Code: code, Name: "Shop " + code, Status: biz.StatusEnabled, TimeZone: "Asia/Shanghai", CreatedAt: at, UpdatedAt: at.Add(time.Hour)}
}

// assertTenant 检查查到的 got 每一项都和插进去的那一行 rec 一样，时间比的是时刻，一微秒都不差。
func assertTenant(t *testing.T, rec record, got *biz.Tenant) {
	t.Helper()
	require.NotNil(t, got)
	assert.Equal(t, rec.ID, got.ID, "id")
	assert.Equal(t, rec.Code, got.Code, "code")
	assert.Equal(t, rec.Name, got.Name, "name")
	assert.Equal(t, rec.Status, got.Status, "status")
	if rec.ExpiresAt == nil {
		assert.Nil(t, got.ExpiresAt, "a NULL expires_at is read as nil")
	} else if assert.NotNil(t, got.ExpiresAt, "expires_at") {
		assert.WithinDuration(t, *rec.ExpiresAt, *got.ExpiresAt, 0, "expires_at")
	}
	assert.Equal(t, rec.TimeZone, got.TimeZone, "time_zone")
	assert.WithinDuration(t, rec.CreatedAt, got.CreatedAt, 0, "created_at")
	assert.WithinDuration(t, rec.UpdatedAt, got.UpdatedAt, 0, "updated_at")
}

// TestTenantRepo 在临时库上执行项目的实际迁移，检查按编号、按 ID 查到的每一项都和插进去的一样，没有时返回 biz.ErrNotFound；
// 停用的、到期的、还没分业务库的租户照样查得到。
func TestTenantRepo(t *testing.T) {
	dbs, _ := plain.Open(t)
	idbtest.Public(t, dbs, func(ctx context.Context) {
		db, err := idb.Public.DB(ctx)
		require.NoError(t, err)
		repo := NewTenantRepo()

		first := tenantRow("GS000001")
		first.TimeZone = "America/New_York"
		first.ID = insertTenant(t, db, first, "shop_biz_01")
		stopped, expiresAt := tenantRow("GS000002"), at.Add(-time.Hour)
		stopped.Status, stopped.ExpiresAt = biz.StatusDisabled, &expiresAt
		stopped.ID = insertTenant(t, db, stopped, nil)

		for _, rec := range []record{first, stopped} {
			got, err := repo.FindByCode(ctx, rec.Code)
			require.NoError(t, err, rec.Code)
			assertTenant(t, rec, got)
			got, err = repo.FindByID(ctx, rec.ID)
			require.NoError(t, err, rec.Code)
			assertTenant(t, rec, got)
		}

		_, err = repo.FindByCode(ctx, "GS000003")
		assert.Equal(t, biz.ErrNotFound, err)
		_, err = repo.FindByID(ctx, stopped.ID+1)
		assert.Equal(t, biz.ErrNotFound, err)
	})
}

// TestTenantUsecaseCode 检查经过 usecase 按编号查：大小写不同、首尾有空白都查得到同一家。
// 库里比较字符串分不分大小写各不相同，所以要连着库测。
func TestTenantUsecaseCode(t *testing.T) {
	dbs, _ := plain.Open(t)
	idbtest.Public(t, dbs, func(ctx context.Context) {
		db, err := idb.Public.DB(ctx)
		require.NoError(t, err)
		uc := biz.NewTenantUsecase(NewTenantRepo())
		id := insertTenant(t, db, tenantRow("GS000001"), nil)

		for _, code := range []string{"GS000001", "gs000001", "Gs000001", "  gs000001\t"} {
			got, err := uc.GetTenantByCode(ctx, code)
			require.NoError(t, err, "%q", code)
			assert.Equal(t, id, got.ID, "%q", code)
		}
		for _, code := range []string{"", "GS 000001", "GS00000"} {
			_, err := uc.GetTenantByCode(ctx, code)
			assert.Equal(t, biz.ErrNotFound, err, "%q", code)
		}
	})
}

// TestTenantRepoStorageErrors 检查库出错时（这里是表没了）返回库的错误，不当成没有这家租户。
func TestTenantRepoStorageErrors(t *testing.T) {
	dbs, _ := plain.Open(t)
	idbtest.Public(t, dbs, func(ctx context.Context) {
		db, err := idb.Public.DB(ctx)
		require.NoError(t, err)
		repo := NewTenantRepo()
		require.NoError(t, db.WithContext(ctx).Exec("DROP TABLE tenant").Error)

		_, err = repo.FindByCode(ctx, "GS000001")
		require.ErrorContains(t, err, `tenants: find by code "GS000001"`)
		assert.NotErrorIs(t, err, biz.ErrNotFound)
		_, err = repo.FindByID(ctx, 1)
		require.ErrorContains(t, err, "tenants: find by id 1")
		assert.NotErrorIs(t, err, biz.ErrNotFound)
	})
}
