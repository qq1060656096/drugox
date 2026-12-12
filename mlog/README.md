# mlog

简体中文 | [English](README.en.md)

`mlog` 包基于标准库 `log/slog` 记录日志，照 Drupal 的 logger channel 设计：按通道（channel）取 logger，一条日志同时写到多个输出（控制台、文件……），每个输出单独设置级别和格式；放进 ctx 的请求字段（`request_id`、`x-tenant-id` 等）自动加到每条日志上。

```go
import "github.com/qq1060656096/drugox/mlog"
```

取到的 logger 就是标准库的 `*slog.Logger`，业务代码不依赖本包的类型。输出驱动照 `database/sql` 的方式注册，内置两个：

| 驱动 | 默认格式 | 用途 |
| --- | --- | --- |
| `console` | text | 写到标准输出或标准错误；开发环境，或容器里交给日志采集器 |
| `file` | json | 写到文件，按大小切分，自动压缩和清理旧文件 |

## 特点

- **就是 slog**：`Channel` 返回 `*slog.Logger`，用法和标准库一样；接受 `*slog.Logger` 或 `slog.Handler` 的第三方库都能直接用。
- **按通道区分**：`l.Channel("order")` 给日志加上 `channel=order`，同名通道复用同一个实例。
- **多个输出**：一条日志交给所有输出，每个输出单独设置级别、格式、是否记录源文件行号，按 `priority` 决定先后。
- **请求字段自动带上**：`WithAttrs` 把 `request_id`、`x-tenant-id` 等放进 ctx，之后用这个 ctx 记录的日志都会带上，不用每次手动传。
- **错误和 panic 结构化**：`Err`、`Recovered` 把错误类型、panic 的调用栈记成单独的字段，便于检索和告警。
- **日志不静默丢失**：某个输出写失败时，其他输出照常写入，这条日志连同失败原因写到标准输出。
- **防止无限递归**：输出处理日志时又记录日志，嵌套超过 5 层就停止。
- **配置错误一次报全**：所有配置错误用 `errors.Join` 一次返回，每条都带配置路径。

## 快速开始

`config.yaml`：

```yaml
log:
  level: info                    # 全局默认级别
  outputs:
    - driver: console
      format: text
    - driver: file
      level: warn                # 文件只记 warn 及以上
      path: runtime/logs/app.log # file 驱动的参数：日志文件路径
```

代码：

```go
import (
	"github.com/qq1060656096/drugox/mconfig"
	"github.com/qq1060656096/drugox/mlog"
)

func newLogger(src *mconfig.Source) (*mlog.Logger, error) {
	var cfg mlog.Config
	if err := src.Decode("log", &cfg); err != nil {
		return nil, err
	}
	return mlog.New(cfg) // New 会先校验配置
}
```

使用：

```go
l, err := newLogger(src)
if err != nil {
	return err
}
defer l.Close() // 关闭文件等输出

orderLog := l.Channel("order") // 启动装配阶段取一次，之后复用
orderLog.Info("order created", "id", 42)
// time=... level=INFO msg="order created" channel=order id=42

// 请求相关的字段放进 ctx，记录时用 *Context 方法传 ctx
ctx = mlog.WithAttrs(ctx, slog.String("request_id", "req-1"))
orderLog.InfoContext(ctx, "order paid", "id", 42)
// time=... level=INFO msg="order paid" channel=order id=42 request_id=req-1
```

`Logger` 和它返回的 logger 都可以并发使用。

## 配置

```go
type Config struct {
	Level   string         `mapstructure:"level"`
	Outputs []OutputConfig `mapstructure:"outputs"`
}

type OutputConfig struct {
	Driver    string         `mapstructure:"driver"`
	Level     string         `mapstructure:"level"`
	Format    string         `mapstructure:"format"`
	AddSource bool           `mapstructure:"add_source"`
	Priority  int            `mapstructure:"priority"`
	Options   map[string]any `mapstructure:",remain"` // 其余的 key，交给驱动
}
```

| 字段 | 说明 |
| --- | --- |
| `level` | 全局默认级别，默认 `info`，写法见[级别](#级别) |
| `outputs` | 必填，至少一个输出；每个输出都会收到所有通道的日志 |
| `outputs[].driver` | 必填，驱动名，必须已经注册 |
| `outputs[].level` | 这个输出单独的级别；不写就用全局 `level` |
| `outputs[].format` | `text` 或 `json`；不写由驱动决定，console 默认 text，file 默认 json |
| `outputs[].add_source` | 为 true 时记下调用日志方法的源文件和行号（`source` 字段），默认 false |
| `outputs[].priority` | 执行顺序：数字大的先执行，默认 0，相同时按配置顺序 |
| `outputs[].<其他>` | 以上之外的 key 都是驱动自己的参数，见[驱动](#驱动)；驱动不认识的参数会让 `New` 报错 |

完整的配置：

```yaml
log:
  level: info
  outputs:
    - driver: console
      format: text
      priority: 10
      stream: stdout
    - driver: file
      level: warn
      format: json
      add_source: true
      path: runtime/logs/app.log
      max_size: 100
      max_backups: 10
      max_age: 30
      compress: true
```

`Config.Validate` 校验级别、`driver` 和 `format`，所有错误一次返回，每条错误都带配置路径：

```text
mlog: invalid level: level "verbose"
mlog: unknown driver: outputs[0].driver "syslog"
mlog: invalid level: outputs[1].level "notice"
mlog: invalid format: outputs[1].format "xml"
```

`New` 会先调用 `Validate`；`Config` 实现了 `mconfig.Validator`，也可以和其他组件的配置一起用 `mconfig.Validate` 校验，一次报出所有组件的错误。驱动参数在 `New` 创建输出时由驱动校验，错误里带输出的位置，如 `mlog: outputs[1] (file): path is required`。某个输出创建失败时，`New` 会关闭已经创建的输出再返回。

## 级别

只用 slog 的 4 个级别：

| 配置 | 代码 | 日志里 |
| --- | --- | --- |
| `debug` | `slog.LevelDebug` | `DEBUG` |
| `info` | `slog.LevelInfo` | `INFO` |
| `warn`（也可以写 `warning`） | `slog.LevelWarn` | `WARN` |
| `error` | `slog.LevelError` | `ERROR` |

- 配置里不区分大小写，可以带偏移，如 `info+2`、`error-1`；日志里同 slog 的写法，如 `INFO+2`、`ERROR+4`。
- 不提供 Drupal（RFC 5424）的 `notice`、`critical`、`alert`、`emergency`，配置里写了会报 `ErrInvalidLevel`。
- 全局 `level` 只是没写 `level` 的输出的默认值，输出的级别可以比它低：全局 `info`、某个输出写 `debug` 时，debug 日志会写到这个输出。

## 通道

```go
orderLog := l.Channel("order")
orderLog.Info("order created", "id", 42) // ... channel=order id=42
```

- `Channel` 返回 `*slog.Logger`，同名通道每次返回同一个实例。
- 和 Drupal 一样，通道不单独配置输出：每个输出都会收到所有通道的日志，用 `channel` 字段区分。
- `l.Slog()` 返回不带 `channel` 字段的根 logger；`l.Handler()` 返回根 handler，可以交给接受 `slog.Handler` 的第三方库。

## 请求字段

`WithAttrs` 把字段放进 ctx，之后用这个 ctx 记录的日志都会带上：

```go
ctx = mlog.WithAttrs(ctx, slog.String("request_id", "req-1"))
ctx = mlog.WithAttrs(ctx, slog.String("x-tenant-id", "acme")) // 追加，不覆盖

orderLog.InfoContext(ctx, "order paid", "id", 42)
// ... msg="order paid" channel=order id=42 request_id=req-1 x-tenant-id=acme

orderLog.Info("order paid", "id", 42) // 没传 ctx：字段丢失，不会报错
// ... msg="order paid" channel=order id=42
```

- 只有 `*Context` 系列方法（`InfoContext`、`ErrorContext`、`Log` 等）会把 ctx 交给 handler，要带上 ctx 里的字段，记录日志时必须传 ctx。建议在 golangci-lint 里开启 `sloglint` 并设置 `context: scope`，作用域里有 ctx（包括 `*http.Request`）时用 `Info` 这类不带 ctx 的方法就会报错。
- `WithAttrs` 多次调用是追加；同名字段会重复出现，不会覆盖。
- ctx 里的字段写在调用时传入的字段后面；用 `WithGroup` 打开组之后，它们和调用时传入的字段一样放进组里。
- 请求结束后还要继续跑的 goroutine 用 `context.WithoutCancel(ctx)`，保留字段又不随请求取消，不要换成 `context.Background()`。
- `AttrsFromContext(ctx)` 返回 ctx 里的字段（副本）。

和 Drupal 每条日志自带 uid、ip、request_uri、referer 对应，在 HTTP 中间件里把请求字段放进 ctx；鉴权识别出用户后同样加上 `user_id`：

```go
func RequestAttrs(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := mlog.WithAttrs(r.Context(),
			slog.String("method", r.Method),
			slog.String("path", r.URL.Path), // 不含查询参数，避免把令牌等敏感值写进日志
			slog.String("ip", clientIP(r)),  // clientIP 由应用实现
		)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
```

`mtenant` 包识别出租户后，用 `mtenant.OnResolved` 加上 `x-tenant-id`：

```go
mtenant.Middleware(resolvers, mtenant.OnResolved(func(ctx context.Context, id string) context.Context {
	return mlog.WithAttrs(ctx, slog.String(mtenant.Key, id))
}))
```

## 记录错误和 panic

`Err` 和 `Recovered` 返回记录错误、panic 用的字段，对应 Drupal 的 `Error::logException()`。

```go
orderLog.ErrorContext(ctx, "load order failed", mlog.Err(err))
// text：... error.msg="load: open a.txt: no such file or directory" error.type=*fs.PathError
// json：{..., "error":{"msg":"load: open a.txt: no such file or directory","type":"*fs.PathError"}}
```

- `error.type` 是错误的类型，便于按类型检索和告警。外层用 `fmt.Errorf` 加一个 `%w` 包装的，只是加了上下文，`type` 会跳过这几层，取被包装错误的类型。
- `err` 为 nil 时返回空字段，日志里不出现 `error`。

```go
defer func() {
	if v := recover(); v != nil {
		logger.ErrorContext(ctx, "worker panic", mlog.Recovered(v))
		// ... panic.value=boom panic.type=string panic.stack="goroutine 1 [running]:\n..."
	}
}()
```

`Recovered` 要在 recover 所在的 defer 函数里调用，这时调用栈里还有 panic 发生的位置。

## 驱动

| 驱动 | 参数 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `console` | `stream` | `stdout` | `stdout` 或 `stderr` |
| `file` | `path` | 必填 | 日志文件路径，目录不存在时自动创建 |
| `file` | `max_size` | `100` | 单个文件最大 MB，超过后切分 |
| `file` | `max_backups` | `10` | 保留的旧文件个数 |
| `file` | `max_age` | `30` | 旧文件保留天数 |
| `file` | `compress` | `true` | 是否用 gzip 压缩旧文件 |

- 参数值写成字符串也可以（配置里 `${VAR}` 展开后都是字符串），会自动转换成数字、布尔值。
- 不认识的参数报错，比如把 `stream` 写成 `steam`：`mlog: outputs[0] (console): decode options: ... has invalid keys: steam`。

### file

- 用 [lumberjack](https://github.com/natefinch/lumberjack) 写文件，只按大小切分，不按日期；旧文件名里带切分时的时间。
- 文件在第一次写日志时才打开：没有写权限等问题不会让 `New` 失败，而是写日志时失败，按[输出失败](#输出失败)处理。
- 同一个文件只能由一个进程写；多个进程（包括同一台机器上的多个实例）要配置不同的 `path`。

## 输出失败和嵌套

### 输出失败

某个输出写失败（磁盘满、没有权限等）时，其他输出照常写入，这条日志连同失败原因（`log_error` 字段）以 text 格式写到标准输出，不会静默丢失：

```text
time=... level=ERROR msg="load order failed" channel=order id=42 log_error="outputs[1] (file): write runtime/logs/app.log: no space left on device"
```

写标准输出也失败时放弃。

### 嵌套

输出处理一条日志时又记录日志（比如写数据库的驱动调用了会记日志的代码），会层层嵌套。超过 5 层时这条日志不再交给输出，只写到标准输出，`log_error` 是 `mlog: max call depth exceeded`（`ErrCallDepth`）。

嵌套层数记在传给输出的 ctx 里；驱动没把 ctx 传下去（用了 `context.Background()` 或不带 ctx 的方法）时，改为数当前 goroutine 调用栈里还没返回的 `Handle`，同样能拦住。只有别的日志正在处理时才需要数调用栈，没有并发日志时没有额外开销。

## 编写驱动

驱动是一个 `Factory`：根据一个输出的配置创建 `slog.Handler`，需要释放资源时返回 `io.Closer`。在驱动包的 `init()` 里用 `Register` 注册，应用空导入驱动包后，配置里就可以写 `driver: <名字>`：

```go
type Factory func(cfg OutputConfig, opts *slog.HandlerOptions) (h slog.Handler, closer io.Closer, err error)
```

```go
package mydriver

import (
	"io"
	"log/slog"

	"github.com/go-viper/mapstructure/v2"

	"github.com/qq1060656096/drugox/mlog"
)

type options struct {
	Addr string `mapstructure:"addr"`
}

func init() {
	mlog.Register("mydriver", func(cfg mlog.OutputConfig, opts *slog.HandlerOptions) (slog.Handler, io.Closer, error) {
		var o options
		if err := mapstructure.Decode(cfg.Options, &o); err != nil { // 驱动自己的参数
			return nil, nil, err
		}
		w, err := dial(o.Addr)
		if err != nil {
			return nil, nil, err
		}
		if cfg.Format == "json" {
			return slog.NewJSONHandler(w, opts), w, nil
		}
		return slog.NewTextHandler(w, opts), w, nil
	})
}
```

- `opts` 里已经设置好这个输出的级别和 `AddSource`，创建 slog 的 handler 时原样传入。
- `cfg.Options` 是驱动自己的参数。内置驱动解码时设置了 `ErrorUnused`（不认识的参数报错）和 `WeaklyTypedInput`（字符串自动转换），自己写的驱动建议也这样做。
- handler 写失败时要从 `Handle` 返回错误，`Logger` 才会把这条日志写到标准输出。
- 自己包装 handler 时，`WithAttrs`、`WithGroup` 也要返回包装后的 handler。只嵌入 `slog.Handler` 时这两个方法返回的是被嵌入的 handler，`Channel` 返回的 logger 会绕过包装。
- `Logger.Close` 按创建的相反顺序关闭驱动返回的 `io.Closer`；不需要关闭时返回 nil。
- `Factory` 返回的错误不需要带包名和输出位置，`New` 会统一加上，如 `mlog: outputs[1] (mydriver): ...`。
- 名字重复或 `Factory` 为 nil 时 `Register` 会 panic，同 `database/sql.Register`。`Drivers()` 返回已注册的驱动名。

### 按级别写入

目标按级别区分写入方式时（如 syslog），不能只给 slog 一个 `io.Writer`，要在 handler 里按 `r.Level` 选择写入方式。`Severity` 把级别换成 RFC 5424 的严重程度：

| 级别 | `Severity` | syslog |
| --- | --- | --- |
| `error` 及以上 | 3 | `LOG_ERR` |
| `warn` | 4 | `LOG_WARNING` |
| `info` | 6 | `LOG_INFO` |
| `debug` | 7 | `LOG_DEBUG` |

介于两个级别之间的值按较低的那个算，如 `info+2` 是 6。完整的 syslog 驱动见 [example_syslog_test.go](example_syslog_test.go) 里的 `Example_syslogDriver`：每条日志按自己的级别写进 syslog，同 Drupal 的 syslog 模块。

## 和 Drupal 的对应关系

| Drupal | mlog |
| --- | --- |
| `\Drupal::logger('mymodule')` | `Logger.Channel("mymodule")` |
| `LoggerChannelFactory::addLogger()` 的 `$priority` | 输出的 `priority` |
| dblog、syslog 等 logger 服务 | 驱动（内置 console、file，用 `Register` 扩展） |
| `Error::logException()` | `Err(err)`、`Recovered(v)` |
| `LoggerChannel::MAX_CALL_DEPTH` | 同样最多嵌套 5 层，超过返回 `ErrCallDepth` |
| 日志自带的 uid、ip、request_uri、referer | HTTP 中间件用 `WithAttrs` 放进 ctx 的请求字段，见[请求字段](#请求字段) |
| 消息里的占位符（`@name`、`%name`） | 结构化字段：`logger.Info("order created", "id", 42)` |

和 Drupal 一样，每个输出都会收到所有通道的日志；输出按 `priority` 从大到小执行，相同时按配置顺序。

下面这些不做：

| 不做 | 原因和替代办法 |
| --- | --- |
| `RfcLogLevel` 的 notice、critical、alert、emergency | 只用 slog 的 4 个级别，见[级别](#级别)；写 syslog 时用 `Severity` 换算 |
| dblog（日志写进数据库） | 没有内置；需要时用 `Register` 写驱动，见[编写驱动](#编写驱动) |

## 错误处理

| 错误 | 场景 |
| --- | --- |
| `ErrNoOutputs` | 配置里没有任何输出 |
| `ErrUnknownDriver` | 输出的驱动没有注册，或者 `driver` 没写 |
| `ErrInvalidLevel` | 级别写错，如 `verbose`、`notice` |
| `ErrInvalidFormat` | `format` 不是 `text`、`json` |
| `ErrCallDepth` | 记录日志嵌套超过 5 层 |

前四个由 `Validate`、`New` 返回，可能被包装，用 `errors.Is` 判断：

```go
l, err := mlog.New(cfg)
if errors.Is(err, mlog.ErrUnknownDriver) {
	// 忘了空导入驱动包，或者 driver 写错了
}
```

`ErrCallDepth` 由根 handler 的 `Handle` 返回；通过 `*slog.Logger` 记录时 slog 会忽略这个错误，只能在标准输出那条日志的 `log_error` 字段里看到。本包返回的其他错误都以 `mlog:` 开头。

## API 一览

| 名称 | 说明 |
| --- | --- |
| `New(cfg) (*Logger, error)` | 校验配置，按顺序创建每个输出 |
| `(Config).Validate() error` | 校验配置，所有错误一次返回 |
| `(*Logger).Channel(name) *slog.Logger` | 返回带 `channel=name` 的 logger，同名通道复用同一个实例 |
| `(*Logger).Slog() *slog.Logger` | 不带 `channel` 的根 logger |
| `(*Logger).Handler() slog.Handler` | 根 handler：加上 ctx 里的字段，按 `priority` 分发给所有输出 |
| `(*Logger).Close() error` | 按创建的相反顺序关闭输出，多次调用安全 |
| `WithAttrs(ctx, attrs...) context.Context` | 返回带上字段的新 ctx，多次调用是追加 |
| `AttrsFromContext(ctx) []slog.Attr` | 返回 ctx 里的字段（副本） |
| `Err(err) slog.Attr` | 记录错误用的 `error` 字段 |
| `Recovered(v) slog.Attr` | 记录 panic 用的 `panic` 字段 |
| `Severity(level) int` | 级别对应的 RFC 5424 严重程度 |
| `Register(name, f)` | 注册驱动，在驱动包的 `init()` 里调用 |
| `Drivers() []string` | 排好序的已注册驱动名 |
| `Factory` | 编写驱动用，见[编写驱动](#编写驱动) |

完整文档：

```bash
go doc -all github.com/qq1060656096/drugox/mlog
```

## 测试

```bash
go test ./mlog/...
```

`example_test.go` 里的 `Example` 带 `// Output:`，会作为测试运行，输出和文档保持一致；`ExampleNew`、`Example_syslogDriver` 会创建日志文件、连接 syslog，只编译不运行。

业务代码只依赖 `*slog.Logger`，单元测试里不需要 `mlog`：

```go
var buf bytes.Buffer
logger := slog.New(slog.NewTextHandler(&buf, nil)) // 要检查日志内容时写到 buf
svc := NewOrderService(logger)

svc = NewOrderService(slog.New(slog.DiscardHandler)) // 不关心日志时丢弃
```
