// Package bizdb 是业务库：模块的业务数据都通过它读写，模块不直接取 a.DB 的连接。
//
// 业务数据放在数据库配置的 business 分组（Group），迁移放在项目的 migrations/business/。
// 项目是下面哪一种由 drugox new 的 --tenant 决定，模块的代码在两种项目里一样：
//
//   - 单库项目：业务库就是 business 分组的 default 连接。
//   - 多租户项目：每个租户一个库，名字是 tenant_<租户 ID>。按 ctx 里的租户（mtenant.IDFromContext；HTTP 请求由
//     租户中间件放进去，消息处理时由 mqueue 放回，命令行由 CommandContext 放进去）找到这个库；
//     ctx 里没有租户、或者这个租户没有库时返回 ErrUnknownTenant，不会落到别的库。
//
// 命令行不经过租户中间件：模块的命令用 Flags 加上选择业务库的参数（多租户项目是 --tenant），
// 执行时用 CommandContext 取 ctx。要逐个处理所有租户的后台任务（如转发发件箱）用 Each。
package bizdb

import (
	"context"
	"errors"

	"gorm.io/gorm"
)

// Group 是业务库所在的数据库分组，即配置里的 database.business；模块的迁移放在 migrations/business/。
const Group = "business"

// ErrUnknownTenant 表示 ctx 里没有租户 ID，或者这个租户没有业务库。单库项目不会返回它。
// HTTP 入口把它转成 400，命令行提示租户不存在，消息处理函数把它当作重试也不会成功的错误（mqueue.Permanent）。
var ErrUnknownTenant = errors.New("bizdb: unknown tenant")

// Transaction 在 ctx 对应的业务库上开一个事务执行 fn：fn 返回错误或 panic 时回滚，否则提交。
// 回调里的规矩同 Use。
func (d *DB) Transaction(ctx context.Context, fn func(tx *gorm.DB) error) error {
	return d.Use(ctx, func(tx *gorm.DB) error { return tx.Transaction(fn) })
}
