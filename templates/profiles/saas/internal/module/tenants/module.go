// Package tenants 是租户模块：管公共库的表 tenant（一行一个租户）和 business_database（业务库的登记）。
// 模块不叫 tenant：tenant 是 drugox 的核心配置段，模块不能和它重名。
//
//   - 注册租户：HTTP POST /public/tenant/register，用手机号和验证码注册，分到一个业务库，建好第一个账号。
//     这个账号是管理员（系统角色 admin），有一行员工资料。
//     验证码由 verification 模块验，账号由 account 模块建，所以要先注册那两个模块。
//     注册服务直接调用角色和员工用例，组装时只引用这两个模块的 biz、data 包，避免模块循环依赖。
//   - 查租户：别的模块用 NewUsecase 按编号、按 ID 查租户，再用 biz.Tenant 的 Usable 判断能不能用。
//   - 登记业务库：命令 tenants database add/list/open/close，登记业务库地址，决定哪些库收新租户。
//     一个收新租户的库都没有时，注册接口响应 503。
//
// 配置段 tenants（config/config.yaml）：default_time_zone 是注册时没填时区用的时区，
// max_concurrent_registration_db 限制核验验证码和注册写入的并发数，见 Config。
//
// 按 entry → service → biz ← data 分层，各层放什么见各个子包的 doc.go。在 Boot 里按 data → biz → service 组装。
package tenants

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"

	"github.com/go-chi/chi/v5"
	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/app"
	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mmigrate"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
	accountbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account/biz"
	accountdata "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account/data"
	employeesbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/employees/biz"
	employeesdata "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/employees/data"
	rolesbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/roles/biz"
	rolesdata "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/roles/data"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/tenants/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/tenants/data"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/tenants/entry"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/tenants/service"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/verification"
)

// moduleName 是模块名，也是配置段的名字。
const moduleName = "tenants"

// defaultTimeZone 是配置里没写 default_time_zone 时用的时区。
const defaultTimeZone = "Asia/Shanghai"

// translations 是本模块的翻译文件，用 make lang 更新（子包里的文字也写在这里）。
//
//go:embed translations
var translations embed.FS

// errNoDatabase 表示应用没有配置数据库。
var errNoDatabase = errors.New("tenants: database must be configured (see config/config.yaml)")

// Config 是配置段 tenants。
type Config struct {
	// MaxConcurrentRegistrationDB 限制核验验证码和注册写入的并发数，0 不限制。
	MaxConcurrentRegistrationDB int `mapstructure:"max_concurrent_registration_db"`
	// DefaultTimeZone 是注册时没填时区用的时区，写地区名，不写时是 Asia/Shanghai；读不出来时启动失败。
	DefaultTimeZone string `mapstructure:"default_time_zone"`
}

// Module 返回 tenants 模块，在 cmd/app/main.go 的 app.Options 的 Modules 里注册。
func Module() app.Module {
	// app 要求 Translations 的根目录下直接是 <语言>.toml；目录名是合法路径，fs.Sub 不会出错
	tr, _ := fs.Sub(translations, "translations")
	var (
		databases *service.DatabaseService
		register  *service.RegisterService
	)
	return app.Module{
		Name:         moduleName,
		Requires:     []string{"verification", "account"}, // 这些模块在 main.go 里要注册在前面
		Translations: tr,
		CheckConfig: func(a *app.App) error {
			_, err := readConfig(a)
			return err
		},
		Boot: func(ctx context.Context, a *app.App) error {
			if a.DB == nil {
				return errNoDatabase
			}
			cfg, err := readConfig(a)
			if err != nil {
				return err
			}
			if _, err := a.DB.Default(); err != nil {
				return err
			}
			codes, err := verification.NewUsecase(a)
			if err != nil {
				return err
			}

			var business idb.BusinessConfig
			if err := a.Config.Decode("database.business.default", &business); err != nil {
				return err
			}
			// 默认业务库不可用时，其他租户仍能按登记表访问自己的库，运维命令也能继续使用。
			if err := business.OpenDefaultConnection(ctx, a.DB); err != nil {
				a.Log.Channel(moduleName).WarnContext(ctx, "could not open default business database", "error", err)
			}
			configured := data.Configured(a.DB, business)
			databases = service.NewDatabaseService(biz.NewDatabaseUsecase(data.NewDatabaseRepo(), configured))
			repo := data.NewRegisterRepo(configured)
			register = service.NewRegisterService(
				biz.NewRegisterUsecase(repo, cfg.DefaultTimeZone), codes,
				accountbiz.NewAccountUsecase(accountdata.NewAccountRepo()),
				rolesbiz.NewRoleUsecase(rolesdata.NewRoleRepo()),
				employeesbiz.NewEmployeeUsecase(employeesdata.NewEmployeeRepo()),
				service.WithRegistrationDBLimit(cfg.MaxConcurrentRegistrationDB),
			)
			return nil
		},
		Routes: func(r chi.Router, a *app.App) {
			entry.NewHTTP(register).Routes(r)
		},
		Commands: func(lctx context.Context, a *app.App) []*cobra.Command {
			return []*cobra.Command{entry.Command(lctx, func() *service.DatabaseService {
				return databases
			})}
		},
	}
}

// NewUsecase 用应用的公共库创建查租户的业务规则 TenantUsecase。
// 其他模块用它查租户，如登录按编号查、鉴权按 token 里的 ID 查；能不能用由它们调 biz.Tenant 的 Usable 判断。
// 调用时传入已绑定公共库或公共库事务的 ctx。
func NewUsecase(a *app.App) (*biz.TenantUsecase, error) {
	if a.DB == nil {
		return nil, errNoDatabase
	}

	return biz.NewTenantUsecase(data.NewTenantRepo()), nil
}

// readConfig 读配置段 tenants 并检查，没配的项用默认值。
func readConfig(a *app.App) (Config, error) {
	cfg := Config{DefaultTimeZone: defaultTimeZone}
	if err := a.Config.Decode(moduleName, &cfg); err != nil {
		return Config{}, err
	}
	if cfg.MaxConcurrentRegistrationDB < 0 {
		return Config{}, errors.New("tenants.max_concurrent_registration_db: must not be negative")
	}
	if err := biz.CheckTimeZone(cfg.DefaultTimeZone); err != nil {
		return Config{}, fmt.Errorf("tenants.default_time_zone: %w", err)
	}
	return cfg, nil
}

// PrepareMigrations 让独立的迁移进程也能找到已登记的业务库，包括暂时不接收新租户的库。
func PrepareMigrations(ctx context.Context, a *app.App, filter mmigrate.Filter) (mdb.Config, error) {
	if filter.Group != "" && filter.Group != idb.BusinessGroup || filter.Database != "" {
		return nil, nil
	}
	var business map[string]mdb.ConnConfig
	if err := a.Config.Decode("database.business", &business); err != nil {
		return nil, err
	}
	conns, err := idb.MigrationConnections(ctx, a.DB, business, filter.Conn)
	if err != nil {
		return nil, err
	}
	return mdb.Config{idb.BusinessGroup: conns}, nil
}
