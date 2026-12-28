package service

import (
	"context"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/tenants/biz"
)

// AddDatabaseInput 是 AddDatabase 的输入，由 biz.NewDatabase 整理和校验。
type AddDatabaseInput struct {
	// Name 是库名，在 business 分组内唯一，最长 64 个字符。
	Name string `json:"name"`
	// Host 是主机名或 IP 地址。
	Host string `json:"host"`
	// Port 是 TCP 端口。
	Port int `json:"port"`
	// AcceptNewTenant 表示登记后收不收新租户。
	AcceptNewTenant bool `json:"accept_new_tenant"`
}

// SetAcceptNewTenantInput 是 SetAcceptNewTenant 的输入，由 biz.DatabaseUsecase.SetAcceptNewTenant 校验。
type SetAcceptNewTenantInput struct {
	// Name 是登记过的库名。
	Name string `json:"name"`
	// AcceptNewTenant 表示以后收不收新租户。
	AcceptNewTenant bool `json:"accept_new_tenant"`
}

// DatabaseOutput 是返回给调用方的一个登记过的业务库。
type DatabaseOutput struct {
	// Name 是库名。
	Name string `json:"name"`
	// Host 是主机名或 IP 地址。
	Host string `json:"host,omitempty"`
	// Port 是 TCP 端口。
	Port int `json:"port,omitempty"`
	// Configured 表示当前进程能否生成该业务库的连接配置。
	Configured bool `json:"configured"`
	// AcceptNewTenant 表示收不收新租户。
	AcceptNewTenant bool `json:"accept_new_tenant"`
	// TenantCount 是已经分到这个库的租户有几家。
	TenantCount int64 `json:"tenant_count"`
}

// ListDatabaseOutput 是 ListDatabase 的输出：登记过的全部业务库，按名字的顺序。
type ListDatabaseOutput struct {
	Items []DatabaseOutput `json:"items"`
}

// toDatabaseOutput 把 biz.Database 转成 DatabaseOutput。
func toDatabaseOutput(d *biz.Database) DatabaseOutput {
	return DatabaseOutput{
		Name:            d.Name,
		Host:            d.Host,
		Port:            d.Port,
		Configured:      d.Configured,
		AcceptNewTenant: d.AcceptNewTenant,
		TenantCount:     d.TenantCount,
	}
}

// DatabaseService 是登记业务库的应用层，在模块的 Boot 里创建，交给 entry 包的命令使用。
type DatabaseService struct {
	uc *biz.DatabaseUsecase
}

// NewDatabaseService 创建 DatabaseService。
func NewDatabaseService(uc *biz.DatabaseUsecase) *DatabaseService {
	return &DatabaseService{uc: uc}
}

// AddDatabase 登记一个业务库，返回登记后的。无法生成连接配置时返回 *biz.DatabaseNotConfiguredError，
// 登记过时返回 biz.ErrDatabaseExists，不改原来的。
func (s *DatabaseService) AddDatabase(ctx context.Context, in *AddDatabaseInput) (*DatabaseOutput, error) {
	d, err := s.uc.AddDatabase(ctx, biz.AddDatabaseParams{Name: in.Name, Host: in.Host, Port: in.Port, AcceptNewTenant: in.AcceptNewTenant})
	if err != nil {
		return nil, err
	}
	out := toDatabaseOutput(d)
	return &out, nil
}

// SetAcceptNewTenant 改一个登记过的业务库收不收新租户，返回修改后的；没登记过时返回 biz.ErrDatabaseNotFound。
func (s *DatabaseService) SetAcceptNewTenant(ctx context.Context, in *SetAcceptNewTenantInput) (*DatabaseOutput, error) {
	var d *biz.Database
	err := idb.Public.Transaction(ctx, func(ctx context.Context) error {
		var err error
		d, err = s.uc.SetAcceptNewTenant(ctx, biz.SetAcceptNewTenantParams{Name: in.Name, AcceptNewTenant: in.AcceptNewTenant})
		return err
	})
	if err != nil {
		return nil, err
	}
	out := toDatabaseOutput(d)
	return &out, nil
}

// ListDatabase 列出登记过的全部业务库。
func (s *DatabaseService) ListDatabase(ctx context.Context) (*ListDatabaseOutput, error) {
	items, err := s.uc.ListDatabase(ctx)
	if err != nil {
		return nil, err
	}
	out := &ListDatabaseOutput{Items: make([]DatabaseOutput, len(items))}
	for i, d := range items {
		out.Items[i] = toDatabaseOutput(d)
	}
	return out, nil
}
