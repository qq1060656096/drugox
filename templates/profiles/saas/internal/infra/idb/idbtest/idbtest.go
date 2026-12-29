// Package idbtest 给分租户的模块的测试准备数据库：Open 建一个公共库、两个业务库并建好表，Seed 放三个租户，
// Context 给出带租户的 ctx。经过 idb 读写的模块的测试用本包；不经过 idb 的模块（go tool drugox module new 生成的、
// 直接用公共库的）用 internal/infra/idbtest。
//
// 临时库用 internal/infra/idbtest 的 Conn 建，每个库一个连接：SQLite 项目用临时文件，不需要外部服务；
// 其他数据库的项目要设置测试用的 DSN，没设置时跳过用到数据库的测试，环境变量见那个包的文档。
//
//	dbs := idbtest.Open(t)
//	idbtest.Seed(t, dbs)
//	repo := NewGoodsRepo()
//	idbtest.Business(t, dbs, 1, func(ctx context.Context) {
//		_, _, err := repo.List(ctx, 1, 20)
//		require.NoError(t, err)
//	})
package idbtest

import (
	"context"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mmigrate"
	"github.com/qq1060656096/drugox/mtenant"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
	plain "github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idbtest" // 和本包同名，起个别名
	"github.com/qq1060656096/drugox/templates/profiles/saas/migrations"
)

// 两个业务库的名字，和项目配置 database.business 里的一样。
const (
	database1 = "shop_biz_01"
	database2 = "shop_biz_02"
)

// Open 建一个公共库和两个业务库 shop_biz_01、shop_biz_02，执行两个分组的迁移，返回库管理器；测试结束时关闭。
// 除了迁移自己插入的行，库里没有数据，要租户时用 Seed。业务库的名字也是它的连接名。
// SQLite 以外的项目没设置测试用的 DSN（见包文档）时跳过测试。
func Open(tb testing.TB) *mdb.Manager {
	tb.Helper()
	dbs, err := mdb.New(tb.Context(), mdb.Config{
		idb.Group: {"default": plain.Conn(tb, "default")},
		idb.BusinessGroup: {
			database1: plain.Conn(tb, database1),
			database2: plain.Conn(tb, database2),
		},
	})
	require.NoError(tb, err)
	tb.Cleanup(func() { require.NoError(tb, dbs.Close()) })
	m := mmigrate.New(dbs, migrations.FS)
	for _, group := range []string{idb.Group, idb.BusinessGroup} {
		require.NoError(tb, m.Up(tb.Context(), mmigrate.Filter{Group: group}))
	}
	return dbs
}

// Seed 往 dbs 的公共库放三个启用、不到期的租户：1、2 在 shop_biz_01，3 在 shop_biz_02，编号是 SHOP1、SHOP2、SHOP3，
// 没有注册人。表 tenant 要是空的：租户 ID 由数据库自增，这样之后再建的租户从 4 开始，不会撞上这三个。
func Seed(tb testing.TB, dbs *mdb.Manager) {
	tb.Helper()
	db := dbs.MustDefault().DB().WithContext(tb.Context())
	now := time.Now().UTC().Truncate(time.Microsecond)
	for i, database := range []string{database1, database1, database2} {
		id := uint64(i + 1)
		code := fmt.Sprintf("SHOP%d", id)
		require.NoError(tb, db.Exec("INSERT INTO tenant (tenant_code, name, db_name, time_zone, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)",
			code, fmt.Sprintf("Shop %d", id), database, "Asia/Shanghai", now, now).Error)
		var got uint64
		require.NoError(tb, db.Raw("SELECT tenant_id FROM tenant WHERE tenant_code = ?", code).Scan(&got).Error)
		require.Equal(tb, id, got, "Seed needs an empty tenant table")
	}
}

// Context 返回带着租户 tenantID 的 ctx，和鉴权中间件放进去的一样；不检查这个租户存不存在。
func Context(tb testing.TB, tenantID uint64) context.Context {
	return mtenant.WithID(tb.Context(), strconv.FormatUint(tenantID, 10))
}
