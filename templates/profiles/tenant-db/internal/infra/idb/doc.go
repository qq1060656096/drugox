// Package idb 负责按项目的租户规则选择连接。HTTP 从租户中间件获得身份，
// 命令从 --tenant-id 获得身份，消费者从消息上下文获得身份，任务用 Tenancy.Each 遍历租户。
// 入口调用 Tenancy.Bind，service 用 Tenancy.Transaction 开启事务，data 用 Tenancy.DB 取库。
// TenantDBs 只使用 tenant.tenant_<id>，缺少连接或租户变化都不会回退到默认库。
// 不分租户的普通模块直接使用 app 绑定的 mdb.Default。
//
// # 把模块改成分租户
//
// 将刚生成的 invoice 模块改成 TenantDBs 时，可以逐步对照 book 模块。
//
//  1. 在 data/data.go 导入本包，声明 const Tenancy = idb.TenantDBs。
//  2. 仓储把 mdb.Default.DB(ctx) 改为 Tenancy.DB(ctx)。更新并读回时，module.go 把 data.Tenancy
//     作为第二个参数传给服务构造函数，保存到 tenancy idb.Tenancy 字段。把 service 里的
//     mdb.Default.Transaction 改为 s.tenancy.Transaction，biz 向下传递回调的上下文。
//     多个模块一起写入时必须使用同一个租户和角色。
//  3. module.go 的 Boot 保留数据库配置检查，按租户读写的模块无需检查默认连接。
//     HTTP 用 r.With(data.Tenancy.Middleware(a.DB)) 注册路由，消费者用
//     data.Tenancy.Consumer(a.DB, handler)，任务在 data.Tenancy.Each(ctx, a.DB, fn) 中执行。
//  4. 命令用 Flags 增加 --tenant-id，把 data.Tenancy.Command(a) 传给 entry.Command，
//     并传给各子命令。在每个 RunE 里调用它获取 ctx 和错误。命令单测使用内存仓储时可传 CommandContext。
//     HTTP 和命令将 ErrUnknownTenant 转成 TenantMessage 的提示。
//  5. 将未执行的迁移移到 migrations/tenant，序号接在已有迁移之后。已上线的库另做数据迁移。
//  6. 数据层测试改用 internal/infra/idb/idbtest，分别用 dbs := idbtest.Open(t, Tenancy)
//     和 ctx := idbtest.Context(t, dbs, Tenancy) 建库和选库。用 idbtest.WithTenant(t, dbs, "b")
//     切换到另一家租户，验证两家租户的数据互不影响。
//     使用内存仓储的 entry 和 service 单测传 idb.NoTenant，保留默认库的测试辅助函数。
//     服务的回滚测试使用真实仓储，构造服务时传 data.Tenancy，用本包的 idbtest.Open 和
//     idbtest.Context 绑定对应库，导入时可起别名 tenanttest。
//
// 改成 TenantRows 时，迁移留在 migrations/default，声明 Tenancy = idb.TenantRows。
// 给每张表加非空 tenant_id 列，唯一约束和索引都包含租户列。record 增加 TenantID 字段。
// 插入时从 TenantID(ctx) 取得租户，查询、更新、删除都通过 rows 限定租户，联表查询也要逐表限定。
// 例如在 data/invoice.go 中实现以下函数：
//
//	func rows(db *gorm.DB) *gorm.DB {
//	    q := db.Model(&record{})
//	    id, err := idb.TenantID(db.Statement.Context)
//	    if err != nil {
//	        _ = q.AddError(err)
//	        return q
//	    }
//	    return q.Where("tenant_id = ?", id)
//	}
//
// 共享库的 Each 只执行一次。需要按租户处理时，先列出授权租户，再逐个设置身份。
// 测试用 mtenant.WithID(ctx, "b") 改变共享库上下文的租户，验证不能读写另一家的记录。
package idb

import "errors"

// 数据库配置里的分组也是项目 migrations/ 下的目录名。
const (
	// Group 是共享业务库所在的分组，即配置里的 database.default，库是它的 default 连接。
	Group = "default"
	// TenantGroup 是租户库所在的分组，即配置里的 database.tenant，每个租户一个库 tenant_<租户 ID>。
	TenantGroup = "tenant"
)

// ErrUnknownTenant 表示分租户的模块用不了 ctx 里的租户：没有租户（同时包装 mtenant.ErrNotFound）、
// 租户 ID 不合 TenantID 的规则（同时包装 mtenant.ErrInvalidID），或者（TenantDBs）这个租户没有库。
// 不分租户的模块不会返回它。HTTP 入口把它转成 400、命令行把它转成错误，提示语用 TenantMessage 取；
// 消息处理函数把它当作重试也不会成功的错误（mqueue.Permanent）。
var ErrUnknownTenant = errors.New("idb: unknown tenant")
