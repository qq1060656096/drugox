package biz

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/qq1060656096/drugox/mvalid"
)

var (
	// ErrDatabaseExists 表示业务库已经登记过。DatabaseRepo.Save 遇到同名的返回它，不改原来的。
	ErrDatabaseExists = errors.New("tenants: business database already registered")
	// ErrDatabaseNotFound 表示业务库没有登记过。DatabaseRepo.Update 找不到时返回它。
	ErrDatabaseNotFound = errors.New("tenants: business database not registered")
)

// DatabaseNotConfiguredError 表示要登记的业务库不在本进程的配置 database.business 里：登记了也连不上，
// 要先建库、写配置、跑迁移。
type DatabaseNotConfiguredError struct {
	// Name 是要登记的库名。
	Name string
	// Configured 是配置里有的库名。
	Configured []string
}

// Error 返回错误说明，列出配置里有哪些库。
func (e *DatabaseNotConfiguredError) Error() string {
	return fmt.Sprintf("tenants: business database %q is not in the configuration, database.business has: %s",
		e.Name, strings.Join(e.Configured, ", "))
}

// Database 是登记过的一个业务库。新登记的用 NewDatabase 造。
type Database struct {
	// Name 是库名，和配置 database.business 里的一样，不能重复。
	Name string
	// AcceptNewTenant 表示收不收新租户：注册时只从收的库里挑。它不影响已经在这个库里的租户。
	AcceptNewTenant bool
	// Configured 表示在不在本进程的配置里，不在的连不上，也不会分给新租户。由 DatabaseUsecase 填，不存。
	Configured bool
	// TenantCount 是已经分到这个库的租户有几家，停用的、到期的也算。由 DatabaseRepo 数出来，不存。
	TenantCount int64
	// CreatedAt 是登记时间。
	CreatedAt time.Time
	// UpdatedAt 是最后修改时间。
	UpdatedAt time.Time
}

// DatabaseRepo 是业务库登记的存取接口（接口定义在使用方），data 包实现它。返回的 Database 都填好 TenantCount。
type DatabaseRepo interface {
	// Save 登记新的业务库 d（NewDatabase 造的），返回保存后的；名字登记过时返回 ErrDatabaseExists，不改原来的。
	Save(ctx context.Context, d *Database) (*Database, error)
	// Update 按 d.Name 找到登记过的业务库，改它的 AcceptNewTenant 和 UpdatedAt，返回修改后的；
	// 没登记过时返回 ErrDatabaseNotFound。
	Update(ctx context.Context, d *Database) (*Database, error)
	// List 按名字的顺序返回登记过的全部业务库。
	List(ctx context.Context) ([]*Database, error)
}

// AddDatabaseParams 是 AddDatabase 的参数，由 NewDatabase 整理和校验。json 标签名是校验错误里的字段名。
type AddDatabaseParams struct {
	// Name 是库名，去掉首尾空白后必填，最长 64 个字符。
	Name string `json:"name" validate:"required,max=64"`
	// AcceptNewTenant 表示登记后收不收新租户。
	AcceptNewTenant bool `json:"accept_new_tenant"`
}

// SetAcceptNewTenantParams 是 SetAcceptNewTenant 的参数。
type SetAcceptNewTenantParams struct {
	// Name 是登记过的库名，去掉首尾空白后必填，最长 64 个字符。
	Name string `json:"name" validate:"required,max=64"`
	// AcceptNewTenant 表示以后收不收新租户。
	AcceptNewTenant bool `json:"accept_new_tenant"`
}

// NewDatabase 按 p 造一个要登记的业务库：库名去掉首尾空白，登记时间是 now。库名必填、最长 64 个字符，
// 不合法时返回 *mvalid.Error，提示语用 ctx 里的语言翻译。不检查它在不在配置里。
func NewDatabase(ctx context.Context, p AddDatabaseParams, now time.Time) (*Database, error) {
	p.Name = strings.TrimSpace(p.Name)
	if err := mvalid.Validate(ctx, p); err != nil {
		return nil, err
	}
	return &Database{Name: p.Name, AcceptNewTenant: p.AcceptNewTenant, CreatedAt: now, UpdatedAt: now}, nil
}

// DatabaseUsecase 是登记业务库的业务规则：配置里有的库才能登记，登记过的库可以开、关收新租户。
// 它不建数据库：建库、写配置、跑迁移是部署的步骤，做完了再登记。
type DatabaseUsecase struct {
	repo       DatabaseRepo
	configured func() ([]string, error)
	clock      func() time.Time // 取现在时刻，测试会换掉它
}

// NewDatabaseUsecase 创建 DatabaseUsecase。configured 返回本进程的配置里有哪些业务库，模块里用 idb.Databases。
func NewDatabaseUsecase(repo DatabaseRepo, configured func() ([]string, error)) *DatabaseUsecase {
	return &DatabaseUsecase{repo: repo, configured: configured, clock: time.Now}
}

// now 返回时钟给的现在，换成 UTC、截到微秒：和表里时间列的精度一致，存进去的和之后读出来的相同。
func (uc *DatabaseUsecase) now() time.Time {
	return uc.clock().UTC().Truncate(time.Microsecond)
}

// AddDatabase 登记一个业务库，返回登记后的。参数不合法时返回 *mvalid.Error；不在配置里时返回
// *DatabaseNotConfiguredError；登记过时返回 ErrDatabaseExists，不改原来的，要改收不收新租户用 SetAcceptNewTenant。
func (uc *DatabaseUsecase) AddDatabase(ctx context.Context, p AddDatabaseParams) (*Database, error) {
	d, err := NewDatabase(ctx, p, uc.now())
	if err != nil {
		return nil, err
	}
	names, err := uc.configured()
	if err != nil {
		return nil, err
	}
	if !slices.Contains(names, d.Name) {
		return nil, &DatabaseNotConfiguredError{Name: d.Name, Configured: names}
	}
	if d, err = uc.repo.Save(ctx, d); err != nil {
		return nil, err
	}
	d.Configured = true
	return d, nil
}

// SetAcceptNewTenant 改一个登记过的业务库收不收新租户，返回修改后的；没登记过时返回 ErrDatabaseNotFound，
// 参数不合法时返回 *mvalid.Error。已经在这个库里的租户不受影响。
//
// 不在配置里的库也能改，好让从配置里拿掉的库关得上；返回的 Configured 是 false。
func (uc *DatabaseUsecase) SetAcceptNewTenant(ctx context.Context, p SetAcceptNewTenantParams) (*Database, error) {
	p.Name = strings.TrimSpace(p.Name)
	if err := mvalid.Validate(ctx, p); err != nil {
		return nil, err
	}
	names, err := uc.configured()
	if err != nil {
		return nil, err
	}
	d, err := uc.repo.Update(ctx, &Database{Name: p.Name, AcceptNewTenant: p.AcceptNewTenant, UpdatedAt: uc.now()})
	if err != nil {
		return nil, err
	}
	d.Configured = slices.Contains(names, d.Name)
	return d, nil
}

// ListDatabase 按名字的顺序返回登记过的全部业务库。配置里有、还没登记的不在里面。
func (uc *DatabaseUsecase) ListDatabase(ctx context.Context) ([]*Database, error) {
	names, err := uc.configured()
	if err != nil {
		return nil, err
	}
	items, err := uc.repo.List(ctx)
	if err != nil {
		return nil, err
	}
	for _, d := range items {
		d.Configured = slices.Contains(names, d.Name)
	}
	return items, nil
}
