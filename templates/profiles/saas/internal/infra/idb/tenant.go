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
func WithBusiness(ctx context.Context, dbs *mdb.Manager, cfg BusinessConfig) (context.Context, error) {
	id, err := TenantID(ctx)
	if err != nil {
		return nil, err
	}
	public, err := Public.DB(ctx)
	if err != nil {
		return nil, err
	}
	var route struct {
		DBName, Name, Host string
		Port               int
	}
	err = public.Raw(`SELECT t.db_name, d.name, d.host, d.port FROM tenant t
 LEFT JOIN business_database d ON d.name = t.db_name WHERE t.tenant_id = ?`, id).Scan(&route).Error
	if err != nil {
		return nil, fmt.Errorf("idb: route tenant %d: %w", id, err)
	}
	if route.DBName == "" {
		return nil, fmt.Errorf("%w: %d", ErrUnknownTenant, id)
	}
	// 缺少登记时只能使用旧项目中显式配置的连接，不能按任意库名新建文件或连接。
	if route.Name == "" {
		cfg = BusinessConfig{}
	}
	c, err := cfg.businessConn(dbs, route.DBName, route.Host, route.Port)
	if err != nil {
		return nil, fmt.Errorf("idb: open business database %q: %w", route.DBName, err)
	}
	return Business.WithDB(ctx, c.DB()), nil
}
