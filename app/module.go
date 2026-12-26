package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"slices"

	"github.com/go-chi/chi/v5"
	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/mjob"
	"github.com/qq1060656096/drugox/mqueue"
)

var (
	// ErrInvalidModule 表示模块名不合法、重复，或者和核心配置段重名。
	ErrInvalidModule = errors.New("app: invalid module")
	// ErrUnmetRequirement 表示模块 Requires 里的模块没有注册、注册在它后面，或者模块依赖了自己。
	ErrUnmetRequirement = errors.New("app: unmet module requirement")
)

// maxModuleName 是模块名的最大长度，和迁移文件名里模块名的最大长度、迁移记录表 mmigrate_applied 的 module 列宽度一致。
const maxModuleName = 64

// moduleNameRe 是合法的模块名：小写字母开头，只包含小写字母、数字、下划线。
var moduleNameRe = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// Module 是一个模块：一块独立的业务功能，自带路由、翻译和启动、关闭逻辑。
// 模块不带迁移：项目的迁移都在 Options.Migrations 里，每个分组一条序号线，迁移文件名里写上属于哪个模块。
// 除 Name 外都可选。模块显式传给 Main（或 Options.Modules），注册顺序就是 Boot、Routes 的调用顺序，
// 依赖的模块要注册在前面，见 Requires。
type Module struct {
	// Name 是模块名：小写字母开头，只包含小写字母、数字、下划线，最长 64 个字符，不能和核心配置段重名。
	// 它同时是建议的日志通道名和模块配置段名。
	Name string
	// Requires 是本模块依赖的模块名。New 时检查：
	// 这些模块都要注册，并且排在本模块前面（先于本模块 Boot、晚于本模块 Shutdown），否则返回 ErrUnmetRequirement。
	// 只检查，不会自动加入模块或调整顺序。依赖的依赖由那个模块自己声明，这里只写直接依赖的模块。
	Requires []string
	// Translations 是模块的 translations 目录，根目录下直接是 <语言>.toml。
	// 用 embed 时先 fs.Sub 到 translations 目录。
	Translations fs.FS
	// Boot 在应用启动时调用，用来组装服务（取 a.DB、a.Cache 等），返回错误时启动失败。
	Boot func(ctx context.Context, a *App) error
	// CheckConfig 检查本模块的配置段，有问题时返回错误。config check 不启动应用，用它代替 Boot 检查模块的段：
	// 这时 a 只有 Name、Env、Config、Modules，日志、数据库等组件都是 nil。
	// Boot 里读配置用同一个函数，两边查的才一样。为 nil 时 config check 不检查本模块的段。
	CheckConfig func(a *App) error
	// Routes 在所有模块 Boot 之后调用，用来注册路由。r 是这个模块单独的路由分组，
	// 在 r 上 Use 的中间件只作用于本模块的路由。
	Routes func(r chi.Router, a *App)
	// Shutdown 在应用关闭时按注册顺序的倒序调用，只有 Boot 成功的模块才会被调用。
	Shutdown func(ctx context.Context) error
	// Commands 返回模块自己的子命令，挂到根命令下。帮助文字（Short、Long、参数说明）用 mlang.T(lctx, ...) 翻译：
	// lctx 的语言和自带命令的帮助一样是命令行的语言，模块和项目 translations/ 里的译文都能用。
	// 构造命令时 a 还没有初始化，只能在命令的 Run/RunE 里使用 a；执行时 a 已经 New 并 Boot，命令结束后 Shutdown，
	// cmd.Context() 里带着 a.Lang，执行时的提示语按 lang.default_language 翻译。
	Commands func(lctx context.Context, a *App) []*cobra.Command
	// Jobs 返回模块的任务：跑完就结束的工作，由系统定时任务（crontab、K8s CronJob）调用 job run <模块名>:<任务名>
	// 执行。任务名不用带模块名，在本模块里不重复即可。和 Commands 一样，构造时 a 还没有
	// 初始化，只能在任务的 Run 里使用 a；执行时 a 已经 New 并 Boot（不启动 HTTP），任务结束后 Shutdown。
	Jobs func(a *App) []mjob.Job
	// Consumers 返回模块的消费者：给配置里的消费组挂上处理函数，见 Consumer。
	// 配置里的每个消费组都要有模块返回，返回的消费组也都要在配置里、不能重复，多一个、少一个、重复一个 New 都返回错误，
	// 所有错误一次报全。消费者由 queue consumer run 命令在常驻进程里运行，serve 不运行。
	// 和 Commands 一样，New 创建队列后调用它，这时日志、数据库等组件已经创建，还没有 Boot；处理函数执行时 a 已经 Boot。
	// 有模块设置了 Consumers 时必须配 queue 段。
	Consumers func(a *App) []Consumer
}

// Consumer 是模块的一个消费者：把 queue 段里连接 Connection 上的消费组 GroupID 收到的消息交给 Handler 处理，
// 如 Consumer{Connection: "main", GroupID: "order.inventory", Handler: reserveStock}。
// 订阅哪些 topic、失败了怎么办都写在配置里，代码只给连接名、消费组 ID 和处理函数。
type Consumer struct {
	// Connection 是 queue 段里的连接名，如 main。
	Connection string
	// GroupID 是这个连接上的消费组 ID，即配置里 consumers 的 group_id。
	GroupID string
	// Handler 处理消费组收到的消息，执行时应用已经 Boot，见 mqueue.Handler。
	// 要给某个消费者加限流、去重等，用 func(mqueue.Handler) mqueue.Handler 形式的函数包一层。
	Handler mqueue.Handler
}

// validateModules 检查模块名合法、不重复、不和核心配置段重名，Requires 里的模块都已注册在前面，所有错误一次返回。
func validateModules(modules []Module) error {
	var errs []error
	first := make(map[string]int, len(modules)) // 模块名 → 第一次出现的位置
	for i, m := range modules {
		switch {
		case !validModuleName(m.Name):
			errs = append(errs, fmt.Errorf("%w: modules[%d] name %q, must match [a-z][a-z0-9_]* and be at most %d characters",
				ErrInvalidModule, i, m.Name, maxModuleName))
		case slices.Contains(coreSections, m.Name):
			errs = append(errs, fmt.Errorf("%w: modules[%d] name %q is a core config section", ErrInvalidModule, i, m.Name))
		default:
			if j, dup := first[m.Name]; dup {
				errs = append(errs, fmt.Errorf("%w: modules[%d] duplicate module name %q, first registered at modules[%d]",
					ErrInvalidModule, i, m.Name, j))
			}
		}
		if _, ok := first[m.Name]; !ok {
			first[m.Name] = i
		}
	}
	return errors.Join(append(errs, checkRequires(modules)...)...)
}

// checkRequires 检查每个模块 Requires 里的模块都已注册，并且排在它前面。
func checkRequires(modules []Module) []error {
	index := make(map[string]int, len(modules)) // 模块名 → 第一次出现的位置
	for i, m := range modules {
		if _, ok := index[m.Name]; !ok {
			index[m.Name] = i
		}
	}
	var errs []error
	for i, m := range modules {
		for _, req := range m.Requires {
			j, ok := index[req]
			switch {
			case req == m.Name:
				errs = append(errs, fmt.Errorf("%w: module %s requires itself", ErrUnmetRequirement, m.Name))
			case !ok:
				errs = append(errs, fmt.Errorf("%w: module %s requires %s, which is not registered; register %s before %s",
					ErrUnmetRequirement, m.Name, req, req, m.Name))
			case j > i:
				errs = append(errs, fmt.Errorf("%w: module %s requires %s, which is registered after it; register %s before %s",
					ErrUnmetRequirement, m.Name, req, req, m.Name))
			}
		}
	}
	return errs
}

// validModuleName 报告 name 是否是合法的模块名：小写字母开头，只包含小写字母、数字、下划线，最长 64 个字符。
func validModuleName(name string) bool {
	return moduleNameRe.MatchString(name) && len(name) <= maxModuleName
}
