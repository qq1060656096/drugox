// Package mlog 基于标准库 log/slog 提供日志：按通道（channel）取 logger，
// 一份日志同时输出到多个地方（控制台、文件……），每个输出可以单独设置级别和格式，
// 放进 ctx 的请求字段（request_id、x-tenant-id 等）会自动加到每条日志上。
//
// # 和 Drupal 的对应关系
//
//	Drupal                                   mlog
//	\Drupal::logger('mymodule')              Logger.Channel("mymodule")
//	LoggerChannelFactory::addLogger()        配置里 outputs 列表的一项，$priority 对应 priority
//	dblog、syslog 等 logger 服务             驱动（console、file，可用 Register 扩展）
//	Error::logException()                    Err(err)、Recovered(v)
//	LoggerChannel::MAX_CALL_DEPTH            同样最多嵌套 5 层，超过返回 ErrCallDepth
//	RfcLogLevel（8 个级别）                   只用 slog 的 4 个级别；Severity 换算成 RFC 5424
//	日志自带的 uid、ip、request_uri、referer   HTTP 中间件用 WithAttrs 放进 ctx 的请求字段（见下文）
//
// 和 Drupal 一样，每个输出都会收到所有通道的日志；通道名作为 channel 属性写进日志。
// 输出按 priority 从大到小执行，相同时按配置顺序。
//
// # 配置
//
//	log:
//	  level: info              # 全局默认级别，默认 info，见下面的级别说明
//	  outputs:
//	    - driver: console
//	      format: text         # text / json；console 默认 text
//	      priority: 10         # 执行顺序：数字大的先执行，默认 0，相同时按配置顺序
//	      stream: stdout       # 驱动自己的参数：stdout / stderr，默认 stdout
//	    - driver: file
//	      level: warn          # 这个输出单独的级别；不写就用全局 level
//	      format: json         # file 默认 json
//	      add_source: true     # 记下调用日志方法的源文件和行号（source 字段），默认 false
//	      path: runtime/logs/app.log   # 必填，目录不存在时自动创建
//	      max_size: 100        # 单个文件最大 MB，超过后切分，默认 100
//	      max_backups: 10      # 保留的旧文件个数，默认 10
//	      max_age: 30          # 旧文件保留天数，默认 30
//	      compress: true       # 是否 gzip 压缩旧文件，默认 true
//
// driver、level、format、add_source、priority 之外的 key 都是驱动自己的参数，驱动不认识的参数会报错。
//
// # 级别
//
// 只用 slog 的 4 个级别 debug、info、warn、error，不提供 Drupal（RFC 5424）的 notice、critical、
// alert、emergency。配置里不区分大小写，warn 也可以写成 warning，还可以带偏移，如 info+2、error-1；
// 代码里用 slog.LevelInfo 等，日志里的级别名同 slog，如 INFO、ERROR+4。
//
// # 基本用法
//
//	l, err := mlog.New(cfg)
//	if err != nil {
//		return err
//	}
//	defer l.Close()
//
//	orderLog := l.Channel("order") // 同名通道复用同一个实例
//	orderLog.Info("order created", "id", 42)
//
//	// 请求相关的字段放进 ctx，之后用这个 ctx 记录的日志都会带上
//	ctx = mlog.WithAttrs(ctx, slog.String("request_id", id))
//	orderLog.InfoContext(ctx, "paid") // ... channel=order request_id=...
//
// 只有 *Context 系列方法（InfoContext、ErrorContext 等）会把 ctx 交给 handler，
// 所以要带上 ctx 字段，记录日志时必须传 ctx。WithAttrs 多次调用是追加，不覆盖已有字段。
// 忘了传 ctx 不会报错，只是字段丢失；建议在 golangci-lint 里开启 sloglint 并设置 context: scope，
// 作用域里有 ctx（包括 *http.Request）时用 Info 这类不带 ctx 的方法就会报错。
// 请求结束后还要继续跑的 goroutine 用 context.WithoutCancel(ctx)，保留字段又不会随请求取消，
// 不要换成 context.Background()。
//
// 和 Drupal 每条日志自带 uid、ip、request_uri、referer 对应，在 HTTP 中间件里把请求字段放进 ctx，
// 之后用这个 ctx 记录的日志都会带上；鉴权识别出用户后同样加上 user_id：
//
//	func RequestAttrs(next http.Handler) http.Handler {
//		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
//			ctx := mlog.WithAttrs(r.Context(),
//				slog.String("method", r.Method),
//				slog.String("path", r.URL.Path), // 不含查询参数，避免把令牌等敏感值写进日志
//				slog.String("ip", clientIP(r)),
//			)
//			next.ServeHTTP(w, r.WithContext(ctx))
//		})
//	}
//
// mtenant 包识别出租户后，用 mtenant.OnResolved 加上 x-tenant-id：
//
//	mtenant.Middleware(resolvers, mtenant.OnResolved(func(ctx context.Context, id string) context.Context {
//		return mlog.WithAttrs(ctx, slog.String(mtenant.Key, id))
//	}))
//
// # 记录错误和 panic
//
// Err 和 Recovered 返回记录错误、panic 用的字段，对应 Drupal 的 Error::logException()：
//
//	logger.ErrorContext(ctx, "load order failed", mlog.Err(err))
//	// ... error.msg="load: open a.txt: no such file or directory" error.type=*fs.PathError
//
//	defer func() {
//		if v := recover(); v != nil {
//			logger.ErrorContext(ctx, "worker panic", mlog.Recovered(v))
//			// ... panic.value=boom panic.type=string panic.stack="goroutine 1 [running]:\n..."
//		}
//	}()
//
// error.type 会跳过 fmt.Errorf 的 %w 包装，取被包装错误的类型。
//
// # 输出失败和嵌套
//
// 某个输出写失败（磁盘满、没有权限等）时，其他输出照常写入，这条日志连同失败原因
// （log_error 字段，如 "outputs[1] (file): ... no space left on device"）以 text 格式写到标准输出，
// 不会静默丢失。
//
// 输出处理一条日志时又记录日志（比如写数据库的驱动调用了会记日志的代码），会层层嵌套。
// 超过 5 层时这条日志不再交给输出，只写到标准输出，log_error 是 ErrCallDepth。
// 嵌套层数记在传给输出的 ctx 里；驱动没把 ctx 传下去（用了 context.Background() 或不带 ctx 的方法）时，
// 改为数当前 goroutine 调用栈里还没返回的 Handle，同样能拦住。只有在别的日志正在处理时才需要数调用栈，
// 没有并发日志时没有额外开销。
//
// # 编写第三方驱动
//
// 驱动是一个 Factory：根据一个输出的配置创建 slog.Handler，需要释放资源时返回 io.Closer，
// Logger.Close 会关闭它。传入的 opts 已经设置好这个输出的级别和 AddSource，
// 创建 slog 的 handler 时原样传入。handler 写失败时要从 Handle 返回错误，
// Logger 才会把这条日志写到标准输出。驱动在自己包的 init() 里注册，应用空导入驱动包后，
// 配置里就可以写 driver: <名字>：
//
//	func init() {
//		mlog.Register("mydriver", func(cfg mlog.OutputConfig, opts *slog.HandlerOptions) (slog.Handler, io.Closer, error) {
//			w, err := openMyWriter(cfg.Options) // 用 mapstructure 解码 cfg.Options 里驱动自己的参数
//			if err != nil {
//				return nil, nil, err
//			}
//			if cfg.Format == "json" {
//				return slog.NewJSONHandler(w, opts), w, nil
//			}
//			return slog.NewTextHandler(w, opts), w, nil
//		})
//	}
//
// 目标按级别区分写入方式时（如 syslog），不能只给 slog 一个 io.Writer，要在 handler 里按
// r.Level 选择写入方式，Severity 把级别换成 RFC 5424 的严重程度。完整的 syslog 驱动见
// Example (SyslogDriver)：每条日志按自己的级别写进 syslog，同 Drupal 的 syslog 模块。
//
// 名字重复或 Factory 为 nil 时 Register 会 panic，同 database/sql.Register。
// Factory 返回的错误不需要带包名和输出位置，New 会统一加上。
package mlog
