//go:build drugox_tenant

package bizdb

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mtenant"
)

// MultiTenant 报告项目是不是每个租户一个库：本项目每个租户一个库。
const MultiTenant = true

const (
	// prefix 是租户库名的前缀：租户 a 的库叫 tenant_a。
	prefix = "tenant_"
	// maxNameLen 是库名的最大长度，和 MySQL 的上限、mdb 对库名的限制一致。
	maxNameLen = 64
	// tenantFlag 是命令行选择租户的参数名。
	tenantFlag = "tenant"
)

// Database 返回租户 id 的库名 tenant_<id>。id 不是只由小写字母、数字、下划线组成，或者库名超过 64 个字符时
// 返回 ErrUnknownTenant：这样两个不同的租户 ID 不会映射到同一个库。只检查名字，不检查库是否存在。
func Database(id string) (string, error) {
	name := prefix + id
	if id == "" || len(name) > maxNameLen {
		return "", fmt.Errorf("%w %q", ErrUnknownTenant, id)
	}
	for i := range len(id) {
		switch c := id[i]; {
		case 'a' <= c && c <= 'z', '0' <= c && c <= '9', c == '_':
		default:
			return "", fmt.Errorf("%w %q", ErrUnknownTenant, id)
		}
	}
	return name, nil
}

// DB 是当前租户的业务库，模块在 Boot 里用 New(a.DB) 创建。
type DB struct {
	dbs *mdb.Manager
}

// New 返回在 dbs 的 business 分组里找租户库的 DB，模块里 dbs 是 a.DB。
func New(dbs *mdb.Manager) *DB {
	return &DB{dbs: dbs}
}

// Use 在 ctx 里的租户的库上调用 fn，fn 返回的错误原样返回。租户 <id> 的库叫 tenant_<id>，按顺序找：
//
//  1. business 分组里叫 tenant_<id> 的连接：每个租户一个连接，如每个租户一个 SQLite 文件；
//  2. business 分组里登记了库 tenant_<id> 的连接（db_names），用 mdb.Manager.Use 切过去：一个 MySQL 实例放多个租户库。
//
// ctx 里没有租户、租户 ID 不合规、两处都找不到时返回包装 ErrUnknownTenant 的错误，不调用 fn。
// 回调里只用 tx，不要把 tx 带出回调，不要在回调里再调用 Use，不要做慢操作；往下传 ctx 时用 tx.Statement.Context。
func (d *DB) Use(ctx context.Context, fn func(tx *gorm.DB) error) error {
	id, ok := mtenant.IDFromContext(ctx)
	if !ok {
		return fmt.Errorf("%w: no tenant id in context", ErrUnknownTenant)
	}
	name, err := Database(id)
	if err != nil {
		return err
	}
	if db, err := d.dbs.Conn(Group, name); err == nil {
		return fn(db.WithContext(ctx))
	} else if errors.Is(err, mdb.ErrGroupNotFound) {
		return fmt.Errorf("bizdb: %w", err)
	}
	err = d.dbs.Use(ctx, Group, name, fn)
	if errors.Is(err, mdb.ErrDatabaseNotFound) {
		return fmt.Errorf("%w %q: %w", ErrUnknownTenant, id, err)
	}
	return err
}

// Tenants 返回配置了业务库的租户 ID，按 ID 排序：business 分组里叫 tenant_<id> 的连接和登记的 tenant_<id> 库。
func (d *DB) Tenants() ([]string, error) {
	targets, err := d.dbs.Targets(Group)
	if err != nil {
		return nil, fmt.Errorf("bizdb: %w", err)
	}
	var ids []string
	for _, t := range targets {
		name := t.Database
		if name == "" {
			name = t.Conn
		}
		if id, ok := strings.CutPrefix(name, prefix); ok {
			if _, err := Database(id); err == nil {
				ids = append(ids, id)
			}
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids), nil
}

// Each 对每个租户调用一次 fn，传入的 ctx 带着这个租户的 ID。一个租户失败不影响其他租户，
// 所有错误合并返回，每条带着租户 ID。
func (d *DB) Each(ctx context.Context, fn func(ctx context.Context) error) error {
	ids, err := d.Tenants()
	if err != nil {
		return err
	}
	var errs []error
	for _, id := range ids {
		if err := fn(mtenant.WithID(ctx, id)); err != nil {
			errs = append(errs, fmt.Errorf("tenant %s: %w", id, err))
		}
	}
	return errors.Join(errs...)
}

// Flags 给模块的命令（通常是模块的根命令）加 --tenant 参数，子命令都继承它。
func Flags(cmd *cobra.Command) {
	cmd.PersistentFlags().String(tenantFlag, "", "tenant ID, required")
}

// CommandContext 返回命令执行时用的 ctx：把 --tenant 的租户 ID 放进命令的 ctx。
// 没指定或不合规时返回提示（按 lang.default_language 翻译）。在 RunE 里调用：执行到 RunE 时 app 才把翻译器放进 ctx。
func CommandContext(cmd *cobra.Command) (context.Context, error) {
	ctx := cmd.Context()
	id, _ := cmd.Flags().GetString(tenantFlag)
	if !mtenant.ValidID(id) {
		return nil, errors.New(mlang.T(ctx, "Invalid or missing tenant; pass it with --tenant"))
	}
	return mtenant.WithID(ctx, id), nil
}
