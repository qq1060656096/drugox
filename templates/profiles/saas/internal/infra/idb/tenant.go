package idb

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
	tenantFlag = "tenant-id"
)

// CacheError 把按租户隔离的缓存因为租户返回的错误换成包装 ErrUnknownTenant 的错误，其他错误原样返回：
// ctx 里没有租户时的 mcache.ErrNoTenant，租户 ID 不合法时包装 mtenant.ErrInvalidID 的错误。
// 先读缓存再查库的查询用它：分租户的模块的缓存 bin 按租户隔离，租户有问题的请求在读缓存这一步就失败，
// 要和查库时一样返回 ErrUnknownTenant（HTTP 400），而不是内部错误。不分租户的模块的缓存（cache.bins.default）不按租户隔离，不会有这个错误。
func CacheError(err error) error {
	if errors.Is(err, mcache.ErrNoTenant) || errors.Is(err, mtenant.ErrInvalidID) {
		return fmt.Errorf("%w: %w", ErrUnknownTenant, err)
	}
	return err
}

// TenantID 返回 ctx 里的租户 ID：TenantRows 的模块读写前调用，按 tenant_id 过滤；TenantDBs 用它找租户的库。
//
// 这里是项目自己对租户 ID 的规则，两种分租户的方式共用。mtenant 只检查 ID 的格式（可以有大写字母、.、@ 等），
// 这里再要求 ID 是 1~56 个小写字母、数字或下划线：租户库名 tenant_<id> 在各种数据库里都合法，
// 两个不同的 ID 也不会对应同一个库。项目的租户 ID 是整数时，改成用 mtenant.IDInt64 取，再用 strconv.FormatInt 返回。
//
// ctx 里没有租户时返回同时包装 ErrUnknownTenant 和 mtenant.ErrNotFound 的错误；
// ID 不合规时返回同时包装 ErrUnknownTenant 和 mtenant.ErrInvalidID 的错误。
func TenantID(ctx context.Context) (string, error) {
	id, err := mtenant.ID(ctx)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrUnknownTenant, err)
	}
	if !validTenantID(id) {
		return "", fmt.Errorf("%w: %w %q: only lowercase letters, digits and _ are allowed", ErrUnknownTenant, mtenant.ErrInvalidID, id)
	}
	return id, nil
}

// TenantMessage 返回租户错误给用户看的提示，按 ctx 的语言翻译：ctx 里没有租户时是 "Missing tenant"，
// 租户 ID 不合规时是 "Invalid tenant ID"，其他（这个租户没有库）是 "Unknown tenant"。
// 模块的 entry 把 ErrUnknownTenant 转成 HTTP 400 和命令行的错误时用它。
func TenantMessage(ctx context.Context, err error) string {
	switch {
	case errors.Is(err, mtenant.ErrNotFound), errors.Is(err, mcache.ErrNoTenant):
		return mlang.T(ctx, "Missing tenant")
	case errors.Is(err, mtenant.ErrInvalidID):
		return mlang.T(ctx, "Invalid tenant ID")
	}
	return mlang.T(ctx, "Unknown tenant")
}

// Database 返回租户 id 的库名 tenant_<id>。id 不合 TenantID 的规则时返回同时包装 ErrUnknownTenant 和
// mtenant.ErrInvalidID 的错误。只检查名字，不检查库是否存在。
func Database(id string) (string, error) {
	if !validTenantID(id) {
		return "", fmt.Errorf("%w: %w %q", ErrUnknownTenant, mtenant.ErrInvalidID, id)
	}
	return prefix + id, nil
}

// validTenantID 判断 id 是否合项目的租户 ID 规则：只由小写字母、数字、下划线组成，库名 tenant_<id> 不超过 maxNameLen。
func validTenantID(id string) bool {
	if id == "" || len(prefix)+len(id) > maxNameLen {
		return false
	}
	for i := range len(id) {
		switch c := id[i]; {
		case 'a' <= c && c <= 'z', '0' <= c && c <= '9', c == '_':
		default:
			return false
		}
	}
	return true
}

// Tenants 返回 dbs 里配置了租户库的租户 ID，按 ID 排序：tenant 分组里叫 tenant_<id> 的连接和登记的 tenant_<id> 库。
// 没配 tenant 分组时返回包装 mdb.ErrGroupNotFound 的错误。
func Tenants(dbs *mdb.Manager) ([]string, error) {
	targets, err := dbs.Targets(TenantGroup)
	if err != nil {
		return nil, fmt.Errorf("idb: %w", err)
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
// 分租户时加 --tenant-id，NoTenant 不加；参数说明用 lctx 翻译（模块的 Commands 拿到的 ctx）。执行时用 CommandContext 取 ctx。
func Flags(lctx context.Context, cmd *cobra.Command, t Tenancy) {
	if t != NoTenant {
		cmd.PersistentFlags().String(tenantFlag, "", mlang.T(lctx, "tenant ID, required"))
	}
}

// CommandContext 返回命令执行时用的 ctx：命令有 Flags 加的 --tenant-id 时，把它的租户 ID 放进命令的 ctx，
// 没指定或不合 TenantID 的规则时返回提示（按 lang.default_language 翻译）；没有 --tenant-id 时直接用命令的 ctx。
// 在 RunE 里调用：执行到 RunE 时 app 才把翻译器放进 ctx。
func CommandContext(cmd *cobra.Command) (context.Context, error) {
	ctx := cmd.Context()
	if cmd.Flags().Lookup(tenantFlag) == nil {
		return ctx, nil
	}
	id, _ := cmd.Flags().GetString(tenantFlag)
	if id == "" {
		return nil, errors.New(mlang.T(ctx, "Missing tenant; pass it with --tenant-id"))
	}
	tctx := mtenant.WithID(ctx, id)
	if _, err := TenantID(tctx); err != nil {
		return nil, errors.New(mlang.T(ctx, "Invalid tenant ID; use lowercase letters, digits and _"))
	}
	return tctx, nil
}
