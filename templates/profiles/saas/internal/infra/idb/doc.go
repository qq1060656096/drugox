// Package idb 用上下文分别传递公共库和当前租户的业务库。
//
// app 在 HTTP、命令、任务和消费者入口绑定默认库，Public 与 mdb.Default 是同一角色。
// 访问业务库的路由在鉴权后挂 BusinessMiddleware，其他入口确认身份后用单次任务的可取消上下文调用 WithBusiness，任务结束时取消。
// 业务库的连接名取自 tenant.db_name。多个租户可以共用一个库，仓储仍须按 tenant_id 过滤。
// Boot 中把 database.business.default 解码到 BusinessConfig。按实际库名打开默认业务库，主机和端口优先取同名登记记录。
// 后续按需开池，使用登记的库名、主机和端口以及配置中的凭据。登记新库后执行迁移，再开放注册，服务无需重启。
//
// 普通调用直接传 ctx，仓储按角色调用 Public.DB(ctx) 或 Business.DB(ctx)。
// 服务要让多个仓储操作一起提交时，只向下传递事务回调收到的上下文：
//
//	return idb.Business.Transaction(ctx, func(txCtx context.Context) error {
//		_, err := s.uc.UpdateGoods(txCtx, params)
//		return err
//	})
//
// 直接使用 GORM 事务时，在回调内用 idb.Business.WithDB(ctx, tx) 绑定 tx。
// 父上下文不会自动进入事务，另一个角色也不参与这个事务。事务和固定连接都只在各自的回调内使用。
// 使用共享池切库时，先在 GORM 的 Connection 回调里调用 conn.Use(pinned, name)，
// 再将返回的会话用 Business.WithDB(ctx, db) 绑定到子上下文。切库必须在开启事务之前。
// 主机或端口改变后，下一次选库时打开新池。已经绑定的请求继续使用旧池，最后一个请求结束后关闭旧池。
package idb
