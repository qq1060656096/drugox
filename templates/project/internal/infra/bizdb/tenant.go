package bizdb

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/mcache"
	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mtenant"
)

const (
	// prefix 是租户库名的前缀：租户 a 的库叫 tenant_a。
	prefix = "tenant_"
	// maxNameLen 是库名的最大长度，取各种数据库里最小的上限：PostgreSQL 的 schema 名最长 63 个字节。
	maxNameLen = 63
	// tenantFlag 是命令行选择租户的参数名。
	tenantFlag = "tenant"
)

// CacheError 把按租户隔离的缓存在 ctx 里没有租户时返回的 mcache.ErrNoTenant 换成包装 ErrUnknownTenant 的错误，
// 其他错误原样返回。先读缓存再查库的查询用它：分租户的模块的缓存 bin 按租户隔离，没带租户的请求在读缓存这一步就失败，
// 要和查库时一样返回 ErrUnknownTenant（HTTP 400），而不是内部错误。不分租户的模块的缓存不按租户隔离，不会有这个错误。
func CacheError(err error) error {
	if errors.Is(err, mcache.ErrNoTenant) {
		return fmt.Errorf("%w: %w", ErrUnknownTenant, err)
	}
	return err
}

// TenantID 返回 ctx 里的租户 ID，TenantRows 的模块读写前调用，按 tenant_id 过滤。
// ctx 里没有租户、或者租户 ID 不合规（mtenant.ValidID）时返回包装 ErrUnknownTenant 的错误。
func TenantID(ctx context.Context) (string, error) {
	id, ok := mtenant.IDFromContext(ctx)
	if !ok {
		return "", fmt.Errorf("%w: no tenant id in context", ErrUnknownTenant)
	}
	if !mtenant.ValidID(id) {
		return "", fmt.Errorf("%w %q", ErrUnknownTenant, id)
	}
	return id, nil
}

// Database 返回租户 id 的库名 tenant_<id>。id 不是只由小写字母、数字、下划线组成，或者库名超过 63 个字符时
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

// Tenants 返回 dbs 里配置了租户库的租户 ID，按 ID 排序：tenant 分组里叫 tenant_<id> 的连接和登记的 tenant_<id> 库。
// 没配 tenant 分组时返回包装 mdb.ErrGroupNotFound 的错误。
func Tenants(dbs *mdb.Manager) ([]string, error) {
	targets, err := dbs.Targets(TenantGroup)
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

// Flags 给 t 的模块的命令（通常是模块的根命令）加选择租户的参数，子命令都继承它：
// 分租户时加 --tenant，NoTenant 不加。执行时用 CommandContext 取 ctx。
func Flags(cmd *cobra.Command, t Tenancy) {
	if t != NoTenant {
		cmd.PersistentFlags().String(tenantFlag, "", "tenant ID, required")
	}
}

// CommandContext 返回命令执行时用的 ctx：命令有 Flags 加的 --tenant 时，把它的租户 ID 放进命令的 ctx，
// 没指定或不合规时返回提示（按 lang.default_language 翻译）；没有 --tenant 时直接用命令的 ctx。
// 在 RunE 里调用：执行到 RunE 时 app 才把翻译器放进 ctx。
func CommandContext(cmd *cobra.Command) (context.Context, error) {
	ctx := cmd.Context()
	if cmd.Flags().Lookup(tenantFlag) == nil {
		return ctx, nil
	}
	id, _ := cmd.Flags().GetString(tenantFlag)
	if !mtenant.ValidID(id) {
		return nil, errors.New(mlang.T(ctx, "Invalid or missing tenant; pass it with --tenant"))
	}
	return mtenant.WithID(ctx, id), nil
}
