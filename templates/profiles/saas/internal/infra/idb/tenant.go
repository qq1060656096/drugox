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
func WithBusiness(ctx context.Context, dbs *mdb.Manager) (context.Context, error) {
	id, err := TenantID(ctx)
	if err != nil {
		return nil, err
	}
	public, err := Public.DB(ctx)
	if err != nil {
		return nil, err
	}
	var route struct{ DBName, ConnectionName string }
	err = public.Raw(`SELECT t.db_name, d.connection_name FROM tenant t
 LEFT JOIN business_database d ON d.name = t.db_name WHERE t.tenant_id = ?`, id).Scan(&route).Error
	if err != nil {
		return nil, fmt.Errorf("idb: route tenant %d: %w", id, err)
	}
	if route.DBName == "" {
		return nil, fmt.Errorf("%w: %d", ErrUnknownTenant, id)
	}
	c, err := businessConn(dbs, route.DBName, route.ConnectionName)
	if err != nil {
		return nil, fmt.Errorf("idb: open business database %q: %w", route.DBName, err)
	}
	return Business.WithDB(ctx, c.DB()), nil
}

// businessConn 先找独立连接。登记了来源的库首次使用时从该来源派生，多个请求只会成功登记一次。
func businessConn(dbs *mdb.Manager, name, source string) (*mdb.Connection, error) {
	c, err := dbs.Conn(BusinessGroup, name)
	if !errors.Is(err, mdb.ErrConnNotFound) {
		return c, err
	}
	if source == "" {
		return nil, ErrDatabaseNotConfigured
	}
	base, err := dbs.Conn("cluster", source)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrDatabaseNotConfigured, err)
	}
	cfg, err := base.WithDatabase(name)
	if err != nil {
		return nil, err
	}
	c, err = dbs.AddConn(BusinessGroup, name, cfg)
	if errors.Is(err, mdb.ErrConnExists) {
		return dbs.Conn(BusinessGroup, name)
	}
	return c, err
}
