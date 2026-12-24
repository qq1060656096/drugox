package idb_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mcache"
	"github.com/qq1060656096/drugox/mtenant"

	"github.com/qq1060656096/drugox/templates/profiles/tenant-db/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/tenant-db/internal/infra/idb/idbtest"
)

// TestTenancy 检查每种方式的分组和缓存 bin。
func TestTenancy(t *testing.T) {
	for _, tc := range []struct {
		tenancy          idb.Tenancy
		name, group, bin string
	}{
		{idb.NoTenant, "NoTenant", "default", "default"},
		{idb.TenantRows, "TenantRows", "default", "tenant"},
		{idb.TenantDBs, "TenantDBs", "tenant", "tenant"},
	} {
		assert.Equal(t, tc.name, tc.tenancy.String())
		assert.Equal(t, tc.group, tc.tenancy.Group(), tc.name)
		assert.Equal(t, tc.bin, tc.tenancy.CacheBin(), tc.name)
	}
	assert.Equal(t, "Tenancy(9)", idb.Tenancy(9).String())
}

// mark 在 tx 的库里建表 marks 并写入一行 v，用来分辨 Use 用的是哪个库。
func mark(t *testing.T, db *idb.DB, ctx context.Context, v string) {
	t.Helper()
	require.NoError(t, db.Use(ctx, func(tx *gorm.DB) error {
		// 不用 IF NOT EXISTS：SQL Server、Oracle 不支持
		if tx.Exec("SELECT v FROM marks WHERE 1 = 0").Error != nil {
			if err := tx.Exec("CREATE TABLE marks (v VARCHAR(64))").Error; err != nil {
				return err
			}
		}
		return tx.Exec("INSERT INTO marks (v) VALUES (?)", v).Error
	}))
}

// marks 返回 ctx 对应的库里表 marks 的所有值。
func marks(t *testing.T, db *idb.DB, ctx context.Context) []string {
	t.Helper()
	var vs []string
	require.NoError(t, db.Use(ctx, func(tx *gorm.DB) error { return tx.Raw("SELECT v FROM marks ORDER BY v").Scan(&vs).Error }))
	return vs
}

// TestShared 检查 NoTenant、TenantRows 都用共享业务库，不看 ctx 里的租户，Each 只调用一次。
func TestShared(t *testing.T) {
	for _, tenancy := range []idb.Tenancy{idb.NoTenant, idb.TenantRows} {
		t.Run(tenancy.String(), func(t *testing.T) {
			_, db := idbtest.Open(t, tenancy)
			assert.Equal(t, tenancy, db.Tenancy())
			mark(t, db, t.Context(), "none")
			mark(t, db, mtenant.WithID(t.Context(), "a"), "a")
			assert.Equal(t, []string{"a", "none"}, marks(t, db, mtenant.WithID(t.Context(), "b")))

			calls := 0
			require.NoError(t, db.Each(t.Context(), func(ctx context.Context) error {
				calls++
				_, err := mtenant.ID(ctx)
				assert.ErrorIs(t, err, mtenant.ErrNotFound, "the ctx is passed as it is")
				return nil
			}))
			assert.Equal(t, 1, calls)
		})
	}
}

// TestTenantDBs 检查每个租户用自己的库，认不出租户时不落到别的库，Each 对每个租户调用一次。
func TestTenantDBs(t *testing.T) {
	dbs, db := idbtest.Open(t, idb.TenantDBs)
	a := mtenant.WithID(t.Context(), "a")
	b := mtenant.WithID(t.Context(), "b")
	mark(t, db, a, "a")
	mark(t, db, b, "b")
	assert.Equal(t, []string{"a"}, marks(t, db, a))
	assert.Equal(t, []string{"b"}, marks(t, db, b))

	for name, ctx := range map[string]context.Context{
		"no tenant":      t.Context(),
		"unknown tenant": mtenant.WithID(t.Context(), "zzz"),
		"invalid tenant": mtenant.WithID(t.Context(), "A-1"),
	} {
		err := db.Use(ctx, func(*gorm.DB) error { return nil })
		assert.ErrorIs(t, err, idb.ErrUnknownTenant, name)
	}

	ids, err := idb.Tenants(dbs)
	require.NoError(t, err)
	assert.Equal(t, idbtest.Tenants, ids)
	var seen []string
	err = db.Each(t.Context(), func(ctx context.Context) error {
		id, _ := mtenant.ID(ctx)
		seen = append(seen, id)
		if id == "a" {
			return assert.AnError
		}
		return nil
	})
	require.ErrorIs(t, err, assert.AnError)
	assert.Contains(t, err.Error(), "tenant a: ")
	assert.Equal(t, []string{"a", "b"}, seen, "a failing tenant does not stop the others")
}

// TestTenantsWithoutGroup 检查没配 tenant 分组时 Tenants 和 TenantDBs 的 Each 返回错误。
func TestTenantsWithoutGroup(t *testing.T) {
	dbs, _ := idbtest.Open(t, idb.NoTenant)
	_, err := idb.Tenants(dbs)
	require.Error(t, err)
	err = idb.New(dbs, idb.TenantDBs).Each(t.Context(), func(context.Context) error { return nil })
	require.Error(t, err)
}

// TestTenantID 检查 TenantID 只接受合项目规则的租户 ID：小写字母、数字、下划线，库名不超过 63 个字符。
func TestTenantID(t *testing.T) {
	for _, id := range []string{"a", "shop_1", "1024", strings.Repeat("a", 56)} {
		got, err := idb.TenantID(mtenant.WithID(t.Context(), id))
		require.NoError(t, err, id)
		assert.Equal(t, id, got)
	}

	_, err := idb.TenantID(t.Context())
	require.ErrorIs(t, err, idb.ErrUnknownTenant)
	require.ErrorIs(t, err, mtenant.ErrNotFound)

	// "a b" 是 mtenant 认为不合法的，其余是 mtenant 接受、项目的规则不接受的
	for _, id := range []string{"a b", "Shop", "a-b", "a.b", "ops@acme.com", strings.Repeat("a", 57)} {
		_, err := idb.TenantID(mtenant.WithID(t.Context(), id))
		require.ErrorIs(t, err, idb.ErrUnknownTenant, id)
		require.ErrorIs(t, err, mtenant.ErrInvalidID, id)
	}
}

// TestTenantMessage 检查三种租户错误的提示语。
func TestTenantMessage(t *testing.T) {
	_, missing := idb.TenantID(t.Context())
	_, invalid := idb.TenantID(mtenant.WithID(t.Context(), "Shop"))
	_, dbs := idbtest.Open(t, idb.TenantDBs)
	unknown := dbs.Use(mtenant.WithID(t.Context(), "zzz"), func(*gorm.DB) error { return nil })
	tests := []struct {
		name string
		err  error
		want string
	}{
		{name: "missing", err: missing, want: "Missing tenant"},
		{name: "missing in cache", err: idb.CacheError(mcache.ErrNoTenant), want: "Missing tenant"},
		{name: "invalid", err: invalid, want: "Invalid tenant ID"},
		{name: "no database", err: unknown, want: "Unknown tenant"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.ErrorIs(t, tt.err, idb.ErrUnknownTenant)
			assert.Equal(t, tt.want, idb.TenantMessage(t.Context(), tt.err))
		})
	}
}

// TestCacheError 检查缓存因为租户返回的错误换成 ErrUnknownTenant，其他错误原样返回。
func TestCacheError(t *testing.T) {
	err := idb.CacheError(fmt.Errorf("get: %w", mcache.ErrNoTenant))
	require.ErrorIs(t, err, idb.ErrUnknownTenant)
	require.ErrorIs(t, err, mcache.ErrNoTenant)
	err = idb.CacheError(fmt.Errorf("mcache: %w", mtenant.ErrInvalidID))
	require.ErrorIs(t, err, idb.ErrUnknownTenant)
	require.ErrorIs(t, err, mtenant.ErrInvalidID)
	other := errors.New("redis down")
	assert.Equal(t, other, idb.CacheError(other))
	assert.NoError(t, idb.CacheError(nil))
}

// TestDatabase 检查租户 ID 到库名的映射只接受小写字母、数字和下划线。
func TestDatabase(t *testing.T) {
	name, err := idb.Database("shop_1")
	require.NoError(t, err)
	assert.Equal(t, "tenant_shop_1", name)
	for _, id := range []string{"", "A", "a-b", strings.Repeat("a", 57)} {
		_, err := idb.Database(id)
		assert.ErrorIs(t, err, idb.ErrUnknownTenant, id)
		assert.ErrorIs(t, err, mtenant.ErrInvalidID, id)
	}
}

// TestCommandContext 检查分租户的命令要用 --tenant-id 指定租户，NoTenant 的命令没有这个参数。
func TestCommandContext(t *testing.T) {
	run := func(tenancy idb.Tenancy, args ...string) (string, error) {
		var got string
		root := &cobra.Command{Use: "m"}
		idb.Flags(t.Context(), root, tenancy)
		root.AddCommand(&cobra.Command{Use: "x", RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, err := idb.CommandContext(cmd)
			if err != nil {
				return err
			}
			got, _ = mtenant.ID(ctx)
			return nil
		}})
		root.SilenceErrors, root.SilenceUsage = true, true
		root.SetArgs(append([]string{"x"}, args...))
		return got, root.ExecuteContext(t.Context())
	}
	for _, tenancy := range []idb.Tenancy{idb.TenantRows, idb.TenantDBs} {
		got, err := run(tenancy, "--tenant-id", "a")
		require.NoError(t, err, tenancy)
		assert.Equal(t, "a", got, tenancy)
		_, err = run(tenancy)
		require.EqualError(t, err, "Missing tenant; pass it with --tenant-id", tenancy)
		_, err = run(tenancy, "--tenant-id", "Shop")
		require.EqualError(t, err, "Invalid tenant ID; use lowercase letters, digits and _", tenancy)
	}
	got, err := run(idb.NoTenant)
	require.NoError(t, err)
	assert.Empty(t, got)
	_, err = run(idb.NoTenant, "--tenant-id", "a")
	require.Error(t, err, "no --tenant-id flag without tenants")
}
