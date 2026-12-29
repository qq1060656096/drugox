package idb

import (
	"context"
	"errors"
	"fmt"

	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mtenant"
)

// Tenancy 是模块在 data 包中声明的租户隔离方式。
type Tenancy string

const (
	// TenantRows 表示公共库中的数据按 tenant_id 隔离。
	TenantRows Tenancy = "TenantRows"
	// TenantShards 表示先按租户选业务库，再按 tenant_id 隔离。
	TenantShards Tenancy = "TenantShards"

	// Group 是公共库所在的分组。
	Group = "default"
	// BusinessGroup 中的连接以业务库名命名，和迁移目录同名。
	BusinessGroup = "business"
)

var (
	// ErrUnknownTenant 表示租户身份无效、租户不存在或尚未分库。
	ErrUnknownTenant = errors.New("idb: unknown tenant")
	// ErrDatabaseNotConfigured 表示找不到该业务库的连接配置。
	ErrDatabaseNotConfigured = errors.New("idb: business database not configured")
)

// TenantID 读取鉴权写入的正整数租户 ID。表内的租户过滤由各模块负责。
func TenantID(ctx context.Context) (uint64, error) {
	id, err := mtenant.IDInt64(ctx)
	if err != nil {
		return 0, fmt.Errorf("%w: %w", ErrUnknownTenant, err)
	}
	return uint64(id), nil
}

// WithBusiness 从公共库读取租户的分库结果，绑定对应的业务库。只在鉴权后调用。
// 传入单次任务的可取消上下文，任务结束时取消，释放对连接池的引用。
func WithBusiness(ctx context.Context, dbs *mdb.Manager, cfg BusinessConfig) (context.Context, error) {
	child, release, err := bindBusiness(ctx, dbs, cfg)
	if err != nil {
		return nil, err
	}
	context.AfterFunc(ctx, release)
	return child, nil
}

// bindBusiness 在入口选定一个池，整个请求和其中的事务都使用它。
func bindBusiness(ctx context.Context, dbs *mdb.Manager, cfg BusinessConfig) (context.Context, func(), error) {
	id, err := TenantID(ctx)
	if err != nil {
		return nil, nil, err
	}
	public, err := Public.DB(ctx)
	if err != nil {
		return nil, nil, err
	}
	var name string
	c, release, err := dbs.ResolveConn(ctx, BusinessGroup, func() (string, mdb.ConnConfig, error) {
		var route struct {
			DBName, Name, Host string
			Port               int
		}
		err := public.Raw(`SELECT t.db_name, d.name, d.host, d.port FROM tenant t
 LEFT JOIN business_database d ON d.name = t.db_name WHERE t.tenant_id = ?`, id).Scan(&route).Error
		name = route.DBName
		if err != nil {
			return "", mdb.ConnConfig{}, fmt.Errorf("idb: route tenant %d: %w", id, err)
		}
		if route.DBName == "" {
			return "", mdb.ConnConfig{}, fmt.Errorf("%w: %d", ErrUnknownTenant, id)
		}
		// 缺少登记时只能使用旧项目中显式配置的连接，不能按任意库名新建文件或连接。
		source := cfg
		if route.Name == "" {
			source = BusinessConfig{}
		}
		config, err := source.poolConfig(dbs, route.DBName, route.Host, route.Port)
		return route.DBName, config, err
	})
	if err != nil {
		if name == "" {
			return nil, nil, err
		}
		return nil, nil, fmt.Errorf("idb: open business database %q: %w", name, err)
	}
	return Business.WithDB(ctx, c.DB()), release, nil
}
