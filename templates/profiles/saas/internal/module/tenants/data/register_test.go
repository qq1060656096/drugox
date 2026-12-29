package data

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mdb"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idbtest"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/tenants/biz"
)

// registerTest 是注册的仓储和它的公共库。配置里有 shop_biz_01、shop_biz_02 两个业务库，只有 shop_biz_01 登记了、收新租户。
type registerTest struct {
	db   *gorm.DB
	repo *registerRepo
	dbs  *mdb.Manager
}

// newRegisterTest 在临时库上执行项目的实际迁移，组装 registerTest。
func newRegisterTest(t *testing.T) *registerTest {
	t.Helper()
	dbs, db := idbtest.Open(t)
	ctx := idb.Public.WithDB(t.Context(), dbs.MustDefault().DB())
	_, err := NewDatabaseRepo().Save(ctx, newDatabase(t, "shop_biz_01", true))
	require.NoError(t, err)
	configured := func(name, host string, port int) bool {
		return (name == "shop_biz_01" || name == "shop_biz_02") && host == "" && port == 0
	}
	return &registerTest{db: db, dbs: dbs, repo: NewRegisterRepo(configured).(*registerRepo)}
}

func (rt *registerTest) create(t *testing.T, mobile string) (*biz.Tenant, error) {
	t.Helper()
	var tenant *biz.Tenant
	err := idb.Public.Transaction(idb.Public.WithDB(t.Context(), rt.dbs.MustDefault().DB()), func(ctx context.Context) error {
		var err error
		tenant, err = rt.repo.Create(ctx, &biz.Registration{Mobile: mobile, TenantName: "Shop", TimeZone: "Asia/Shanghai", Now: at})
		return err
	})
	return tenant, err
}

// TestRegisterPickDatabase 检查只从收新租户、而且在配置里的业务库里挑，挑中哪个就写进 db_name。
func TestRegisterPickDatabase(t *testing.T) {
	rt := newRegisterTest(t)
	databases := NewDatabaseRepo()
	// 在配置里、不收的，收、不在配置里的，都不能分
	for name, accept := range map[string]bool{"shop_biz_02": false, "shop_biz_99": true} {
		err := idb.Public.Transaction(idb.Public.WithDB(t.Context(), rt.dbs.MustDefault().DB()), func(ctx context.Context) error {
			_, err := databases.Save(ctx, newDatabase(t, name, accept))
			return err
		})
		require.NoError(t, err)
	}
	next := 0
	register := func() string {
		t.Helper()
		next++
		tenant, err := rt.create(t, fmt.Sprintf("138000000%02d", next))
		require.NoError(t, err)
		var name string
		require.NoError(t, rt.db.Raw("SELECT db_name FROM tenant WHERE tenant_id = ?", tenant.ID).Scan(&name).Error)
		return name
	}
	for range 5 {
		assert.Equal(t, "shop_biz_01", register())
	}

	err := idb.Public.Transaction(idb.Public.WithDB(t.Context(), rt.dbs.MustDefault().DB()), func(ctx context.Context) error {
		_, err := databases.Update(ctx, &biz.Database{Name: "shop_biz_02", AcceptNewTenant: true, UpdatedAt: at})
		return err
	})
	require.NoError(t, err)
	for i, want := range []string{"shop_biz_01", "shop_biz_02"} {
		rt.repo.pick = func(n int) int {
			assert.Equal(t, 2, n, "two databases to choose from")
			return i
		}
		assert.Equal(t, want, register())
	}

	// 收新租户的只剩不在配置里的那个
	require.NoError(t, rt.db.Exec("UPDATE business_database SET accept_new_tenant = 0 WHERE name <> ?", "shop_biz_99").Error)
	_, err = rt.create(t, "13800000099")
	require.Equal(t, biz.ErrNoDatabase, err)
}

// TestRegisterDynamicDatabase 验证在现有进程中登记新地址后，注册会选中新库，但不会在公共库事务中打开业务库。
func TestRegisterDynamicDatabase(t *testing.T) {
	dbs, db := idbtest.Open(t)
	cfg := idb.BusinessConfig{Driver: "mysql", DSN: "shop:secret@tcp(127.0.0.1:3306)/shop_biz_01?parseTime=true"}
	rt := registerTest{db: db, dbs: dbs, repo: NewRegisterRepo(Configured(dbs, cfg)).(*registerRepo)}
	const mobile = "13800000001"
	_, err := rt.create(t, mobile)
	require.ErrorIs(t, err, biz.ErrNoDatabase)
	ctx := idb.Public.WithDB(t.Context(), db)
	d, err := biz.NewDatabase(ctx, biz.AddDatabaseParams{Name: "shop_biz_03", Host: "db.example.org", Port: 3307, AcceptNewTenant: true}, at)
	require.NoError(t, err)
	_, err = NewDatabaseRepo().Save(ctx, d)
	require.NoError(t, err)
	tenant, err := rt.create(t, mobile)
	require.NoError(t, err)
	var name string
	require.NoError(t, db.Raw("SELECT db_name FROM tenant WHERE tenant_id = ?", tenant.ID).Scan(&name).Error)
	assert.Equal(t, d.Name, name)
	_, err = dbs.Conn(idb.BusinessGroup, name)
	assert.ErrorIs(t, err, mdb.ErrConnNotFound)
}
