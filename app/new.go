package app

import (
	"cmp"
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"

	"github.com/qq1060656096/drugox/mcache"
	"github.com/qq1060656096/drugox/mconfig"
	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mhttpx"
	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mlog"
	"github.com/qq1060656096/drugox/mredis"
	"github.com/qq1060656096/drugox/mvalid"
)

// translations 是 app 自带的翻译：响应里的提示语（如租户错误）和自带命令的文字（见 cliContext）。
// 给应用的翻译器用时在 mhttpx、mvalid 之后、模块之前加载。改了文字后执行 go generate ./app，
// 再把 translations/ 里新增的空值填上译文，漏翻或有多余条目时 TestTranslationsComplete 会失败。
//
//go:generate go run github.com/qq1060656096/drugox/internal/langupdate
//go:embed translations
var translations embed.FS

// appTranslations 是 app 自带的翻译文件，根目录下直接是 <语言>.toml（如 zh-CN.toml）。
var appTranslations, _ = fs.Sub(translations, "translations") // 目录名是合法路径，不会出错

// builtinTranslations 是 drugox 自带的翻译，newTranslator 按顺序在模块之前加载：先 mhttpx、mvalid，再 app。
// 测试把其中一项换成坏掉的文件系统，检查自带翻译加载失败时的错误。
var builtinTranslations = []struct {
	name string // 错误信息里的来源名
	fsys fs.FS
}{
	{"mhttpx", mhttpx.TranslationsFS()},
	{"mvalid", mvalid.TranslationsFS()},
	{"app", appTranslations},
}

// New 读取配置、按需创建组件并装配路由，返回还没有 Boot 的 App：
//
//  1. 校验模块名，读取配置文件和 .env；
//  2. 检查顶层段名：只允许核心段和模块名；
//  3. 解码各段，所有校验错误一次返回；
//  4. 创建日志（不改 slog 的默认 logger，见 a.Log）；
//  5. 创建翻译器，依次加载 mhttpx、mvalid、app、各模块（注册顺序）、项目 translations/ 目录的翻译；
//  6. 按需创建 database、redis、cache；
//  7. 配了 queue 段时创建队列，调用各模块的 Consumers 注册消费者，并对照配置里的消费组；
//  8. 装配路由和中间件，注册 /healthz、/readyz。
//
// ctx 取消时停止打开数据库连接并返回错误。中途失败时关闭已经创建的组件。
func New(ctx context.Context, opts Options) (*App, error) {
	a := new(App)
	if err := a.init(ctx, opts, initOptions{service: true}); err != nil {
		return nil, err
	}
	return a, nil
}

// newWithoutHandlers 同 New，但配置里的消费组可以还没有模块注册处理函数。给只 New 不 Boot、不调用处理函数的管理命令
// （queue 的大部分子命令）用：queue consumer create --save-config 先把消费组加进配置，处理函数写好之前还能用它们。
func newWithoutHandlers(ctx context.Context, opts Options) (*App, error) {
	a := new(App)
	if err := a.init(ctx, opts, initOptions{noHandlers: true}); err != nil {
		return nil, err
	}
	return a, nil
}

// initOptions 是 init 的选项，执行的命令不同，初始化的做法也不同。
type initOptions struct {
	service    bool // 常驻的服务（serve、queue consumer run）：控制台日志照配置写；其他命令写到标准错误，见 logToStderr
	noHandlers bool // 不检查配置里的消费组都有处理函数
}

// init 按 New 的步骤初始化 a，失败时关闭已经创建的组件。
// 模块命令先拿到未初始化的 *App，执行时才调用 init。
func (a *App) init(ctx context.Context, opts Options, o initOptions) (err error) {
	src, s, err := loadConfig(opts)
	if err != nil {
		return err
	}
	a.Name, a.Env, a.Config, a.Modules, a.http = s.app.Name, s.app.Env, src, opts.Modules, s.http

	defer func() {
		if err != nil {
			err = errors.Join(err, a.close())
		}
	}()

	if !o.service {
		logToStderr(s.log.Outputs)
	}
	if a.Log, err = mlog.New(s.log); err != nil {
		return err
	}
	if a.Lang, err = newTranslator(s.lang, opts.Modules); err != nil {
		return err
	}
	if len(s.database) > 0 {
		if a.DB, err = mdb.New(ctx, s.database, mdb.WithLogger(a.Log.Channel("database"))); err != nil {
			return err
		}
	}
	if len(s.redis) > 0 {
		// mredis.New 只在 cfg.Validate 失败时出错，loadSettings 已经校验过同一份配置，这里不会出错
		a.Redis, _ = mredis.New(s.redis)
	}
	if s.cache != nil {
		var env mcache.Env
		if a.Redis != nil {
			env.Redis = a.Redis.Client
		}
		// 用到 redis 驱动但没配 redis 段时，mcache.New 返回 "redis is not configured"
		if a.Cache, err = mcache.New(*s.cache, env); err != nil {
			return err
		}
	}
	if err := a.newQueue(s.queue, !o.noHandlers); err != nil {
		return err
	}
	return a.newRouter(opts.Middlewares, s.tenant)
}

// logToStderr 把 outputs 里写到标准输出的控制台输出改成写标准错误。执行一次就结束的命令用它：
// 标准输出只有命令自己的输出，重定向给脚本解析时不会混进慢 SQL 等日志。
func logToStderr(outputs []mlog.OutputConfig) {
	for i, o := range outputs {
		if stream, ok := o.Options["stream"]; o.Driver != "console" || ok && stream != "stdout" {
			continue
		}
		options := maps.Clone(o.Options)
		if options == nil {
			options = make(map[string]any)
		}
		options["stream"] = "stderr"
		outputs[i].Options = options
	}
}

// loadConfig 校验模块名，读取配置并解码、校验各核心段，不创建任何组件。
func loadConfig(opts Options) (*mconfig.Source, *settings, error) {
	if err := validateModules(opts.Modules); err != nil {
		return nil, nil, err
	}
	src, err := mconfig.Load(cmp.Or(opts.ConfigFile, defaultConfigFile),
		mconfig.WithEnvFile(cmp.Or(opts.EnvFile, defaultEnvFile)),
		mconfig.WithLookupEnv(opts.LookupEnv), // nil 时用 os.LookupEnv
	)
	if err != nil {
		return nil, nil, err
	}
	s, err := loadSettings(src, opts.Modules)
	if err != nil {
		return nil, nil, err
	}
	if opts.PrepareConnections != nil {
		if err := opts.PrepareConnections(s.database); err != nil {
			return nil, nil, err
		}
	}
	return src, s, nil
}

// newTranslator 创建翻译器，按"mhttpx → mvalid → app → 模块（注册顺序）→ 项目 translations/"的顺序加载翻译，
// 后加载的覆盖先加载的。
func newTranslator(cfg mlang.Config, modules []Module) (*mlang.Translator, error) {
	tr, err := mlang.New(cfg)
	if err != nil {
		return nil, err
	}
	for _, b := range builtinTranslations {
		if err := tr.Load(b.fsys); err != nil {
			return nil, fmt.Errorf("app: load %s translations: %w", b.name, err)
		}
	}
	for _, m := range modules {
		if m.Translations == nil {
			continue
		}
		if err := tr.Load(m.Translations); err != nil {
			return nil, fmt.Errorf("app: load translations of module %s: %w", m.Name, err)
		}
	}
	switch fi, err := os.Stat(translationsDir); {
	case err == nil && fi.IsDir():
		if err := tr.Load(os.DirFS(translationsDir)); err != nil {
			return nil, fmt.Errorf("app: load project translations: %w", err)
		}
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return nil, fmt.Errorf("app: %w", err)
	}
	return tr, nil
}

// close 按创建的倒序关闭组件：queue → cache → redis → database → log，没创建的跳过。
func (a *App) close() error {
	var errs []error
	if a.Queue != nil {
		if err := a.Queue.Close(); err != nil {
			errs = append(errs, fmt.Errorf("app: close queue: %w", err))
		}
	}
	if a.Cache != nil {
		if err := a.Cache.Close(); err != nil {
			errs = append(errs, fmt.Errorf("app: close cache: %w", err))
		}
	}
	if a.Redis != nil {
		if err := a.Redis.Close(); err != nil {
			errs = append(errs, fmt.Errorf("app: close redis: %w", err))
		}
	}
	if a.DB != nil {
		if err := a.DB.Close(); err != nil {
			errs = append(errs, fmt.Errorf("app: close database: %w", err))
		}
	}
	if a.Log != nil {
		if err := a.Log.Close(); err != nil {
			errs = append(errs, fmt.Errorf("app: close log: %w", err))
		}
	}
	return errors.Join(errs...)
}
