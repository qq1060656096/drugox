//go:build !drugox_tenant

package bizdb

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mdb"
)

// MultiTenant 报告项目是不是每个租户一个库：本项目是单库项目。
const MultiTenant = false

// conn 是业务库在 business 分组里的连接名。
const conn = "default"

// DB 是业务库，模块在 Boot 里用 New(a.DB) 创建。
type DB struct {
	dbs *mdb.Manager
}

// New 返回从 dbs 取业务库的 DB，模块里 dbs 是 a.DB。
func New(dbs *mdb.Manager) *DB {
	return &DB{dbs: dbs}
}

// Use 在业务库上调用 fn，fn 返回的错误原样返回。没配 database.business.default 时返回错误，不调用 fn。
// 回调里只用 tx，不要把 tx 带出回调，不要在回调里再调用 Use；往下传 ctx 时用 tx.Statement.Context。
func (d *DB) Use(ctx context.Context, fn func(tx *gorm.DB) error) error {
	db, err := d.dbs.Conn(Group, conn)
	if err != nil {
		return fmt.Errorf("bizdb: %w", err)
	}
	return fn(db.WithContext(ctx))
}

// Each 对每个业务库调用一次 fn：单库项目只调用一次，ctx 原样传入。
func (d *DB) Each(ctx context.Context, fn func(ctx context.Context) error) error {
	return fn(ctx)
}

// Flags 给模块的命令加选择业务库的参数：单库项目只有一个业务库，不加参数。
func Flags(*cobra.Command) {}

// CommandContext 返回命令执行时用的 ctx：单库项目直接用命令的 ctx。
func CommandContext(cmd *cobra.Command) (context.Context, error) {
	return cmd.Context(), nil
}
