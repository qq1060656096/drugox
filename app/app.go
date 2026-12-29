package app

import (
	"context"
	"io/fs"
	"net"
	"net/http"
	"sync"

	"github.com/go-chi/chi/v5"

	"github.com/qq1060656096/drugox/mcache"
	"github.com/qq1060656096/drugox/mconfig"
	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mlog"
	"github.com/qq1060656096/drugox/mmigrate"
	"github.com/qq1060656096/drugox/mqueue"
	"github.com/qq1060656096/drugox/mredis"
)

// 默认路径，都相对于当前目录（项目根目录）。
const (
	defaultConfigFile = "config/config.yaml"
	defaultEnvFile    = ".env"
	// translationsDir 是项目级翻译目录，存在时最后加载，可以覆盖框架和模块的翻译。
	translationsDir = "translations"
)

// App 是应用内核：持有按配置创建的组件和注册的模块，
// 负责启动（Boot）、处理请求（Run）和关闭（Shutdown）。
//
// 组件按配置按需创建：没配 database 段时 DB 为 nil，Redis、Cache、Queue 同理。
// New 之后、Boot 之前就可以使用所有组件。
type App struct {
	// Name 是配置里的 app.name。
	Name string
	// Env 是配置里的 app.env：dev、test 或 prod。
	Env string
	// Config 是配置源，模块用它解码自己的配置段：a.Config.Decode("<模块名>", &cfg)。
	Config *mconfig.Source
	// Log 是日志，按通道取 logger：a.Log.Channel("<模块名>")。New 不改 slog 的默认 logger：一个进程里可以有几个 App，
	// 关掉哪个都不影响别的；要让 slog.Info 这类全局调用也写到这里，自己调用 slog.SetDefault(a.Log.Slog())。
	Log *mlog.Logger
	// Lang 是翻译器，已按"框架 → 模块 → 项目"的顺序加载好翻译。
	Lang *mlang.Translator
	// DB 是数据库连接管理器，没配 database 段时为 nil。
	DB *mdb.Manager
	// Redis 是 Redis 客户端管理器，没配 redis 段时为 nil。
	Redis *mredis.Manager
	// Cache 是缓存管理器，没配 cache 段时为 nil。
	Cache *mcache.Manager
	// Queue 是消息队列，没配 queue 段时为 nil。总是先取连接：q := a.Queue.MustConnection("main")，
	// 再用 q.MustProducer("<生产者>").Send(ctx, "<topic>", mqueue.Message{...}) 发送消息；
	// 消费者由模块在 Consumers 里注册，queue consumer run 命令运行它们。
	Queue *mqueue.Manager
	// Router 是给模块注册路由用的路由，已经挂好公共中间件（配了 tenant 段时还有租户中间件）。
	// Boot 时每个模块的 Routes 会拿到它的一个独立分组。
	Router chi.Router
	// Modules 是注册的模块，顺序就是注册顺序。
	Modules []Module

	http HTTPConfig
	mux  *chi.Mux // 根路由，Handler 返回它

	// onRoutes 只给 route list 用，为 nil 时不调用。Boot 在每段可能注册路由的代码之后调用它，
	// owner 是这段新增的路由的注册者：调用模块的 Boot 之前为空（这时只有内置路由），
	// 之后每个模块的 Boot、Routes 结束时是模块名。
	onRoutes func(owner string)

	started int // Boot 成功的模块数，Shutdown 只关闭这些模块
	booted  bool

	mu       sync.Mutex // 保护 server、listener、stopped：Run 和 Shutdown 可能在不同 goroutine
	server   *http.Server
	listener net.Listener
	stopped  bool

	shutdownOnce sync.Once
	shutdownErr  error
}

// Options 是 New 的参数。
type Options struct {
	// ConfigFile 是配置文件路径，默认 config/config.yaml。
	ConfigFile string
	// EnvFile 是 .env 文件路径，默认 .env，不存在时忽略。
	EnvFile string
	// Modules 是要注册的模块，按注册顺序 Boot、注册路由，按倒序 Shutdown。
	Modules []Module
	// Middlewares 是包在自带中间件（请求 ID、访问日志等）外面的全局中间件，第一个在最外层，对所有请求生效，
	// 包括 404、405 和 OPTIONS 预检，如跨域、链路追踪。它们直接写的响应没有请求 ID，不记访问日志；
	// 只作用于一个模块的中间件在模块的 Routes 里用 r.Use 加。
	Middlewares []func(http.Handler) http.Handler
	// PrepareConnections 在 database 按 mdb.Config 解码并通过校验后调用。
	// 可以从启动列表移除需要在 Boot 中按实际地址打开的连接，原始配置保留在 App.Config。
	// config check 也会调用此回调，不能访问数据库。
	PrepareConnections func(mdb.Config) error
	// Migrations 是项目的迁移目录，每个子目录是 database 配置里的一个分组（如 default），放这个分组的迁移文件
	// <序号>_<日期>_<名字>.<模块>.<驱动>.sql，见 mmigrate 包；通常是项目的 migrations 包用 embed 嵌入的 FS。
	// 迁移由 migrate up 命令执行，应用启动时不执行。为 nil 时没有迁移。
	Migrations fs.FS
	// PrepareMigrations 在 migrate up（包括预览）和 status 打开各个目标库前调用，返回 database 配置以外还要迁移的连接，
	// 如登记在表里的业务库；和配置里的连接同名时用返回的。只返回配置、不要自己打开：打不开的由命令逐个报出来，不影响其他库。
	// 此时 *App 只有 Config、Log、Lang 和 DB，模块还未 Boot，DB 里只有默认连接 default.default；默认连接打不开时不调用。
	// 回调应只读，首次迁移时登记表可能尚未创建。
	PrepareMigrations func(context.Context, *App, mmigrate.Filter) (mdb.Config, error)
	// MigrationOptions 为 migrate 命令配置共享连接上的目标库等选项，默认每个连接迁移一次。
	MigrationOptions []mmigrate.Option
	// BuiltinCommands 是要挂到根命令下的自带命令，见 Command 的命令列表，按顶层命令名写：serve、lang、config、module、
	// route、job、migrate、queue、version、completion。为 nil 时全部挂上；不为 nil 时只挂列出的，空切片表示一个都不挂。
	// 没挂的命令既不在帮助里显示也不能执行，名字也不能给模块的命令用。只有命令的应用用它只留需要的，如 []string{"version"}。
	// 编译时带上 drugox_app_all_commands 标签时不管它，全部挂上：开发、部署要执行 migrate up 等命令时用带标签编译的程序。
	// 名字不认识时 Command panic。
	BuiltinCommands []string
	// LookupEnv 替换读取环境变量的函数，默认 os.LookupEnv，测试用。
	LookupEnv func(string) (string, bool)
}

// Handler 返回装配好的根路由：Boot 之前只有健康检查，Boot 之后有所有模块的路由。
// Run 用它处理请求，测试里可以交给 httptest。
func (a *App) Handler() http.Handler {
	return a.mux
}
