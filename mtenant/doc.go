// Package mtenant 提供租户 ID 识别中间件：按顺序尝试多种识别方式（登录凭证、自定义域名、
// 子域名、URL、请求头），把第一个识别出的租户 ID 放进请求的 ctx。
//
// 本包只负责提取租户 ID，不做租户到数据库的映射，不查数据库，也不缓存租户信息。
// 租户 ID 对应哪个数据库、当前用户能不能访问这个租户，都由业务自己决定。
// 请求头、查询参数、路径和子域名都是客户端可以随意填写的，不能当作访问授权。
//
// 中间件是标准库形态 func(http.Handler) http.Handler，chi 等路由可以直接使用。
//
// # 和 Drupal 的对应关系
//
// Drupal 多站点在 sites/sites.php 里按域名把请求映射到站点目录，对应这里的 Subdomain 和 Host；
// 识别方式按顺序尝试、第一个命中的生效，参考 Drupal 语言协商插件（LanguageNegotiation）。
//
// # 识别方式
//
//	Header(name)         请求头，如 X-Tenant-ID: acme
//	Subdomain(base)      子域名，base 为 example.com 时 acme.example.com → acme
//	Query(name)          查询参数，如 ?x-tenant-id=acme
//	PathSegment(index)   路径第 index 段（从 1 开始），index 为 1 时 /acme/orders → acme
//	Host(lookup)         自定义域名，由业务查表，如 shop.acme.com → acme
//	Credential(fn)       登录凭证，由业务从鉴权中间件放进 ctx 的身份里取
//
// 租户 ID 在各处用同一个名字 Key（x-tenant-id）：header 和 query 默认的请求头名和查询参数名、
// app 加进日志的字段名、mqueue 随消息发送的 header 名。请求头不区分大小写，X-Tenant-ID 也能识别。
//
// 识别出的 ID 必须通过 ValidID 校验：长度 1~64，只包含字母、数字、_ 和 -。
// 自定义识别方式实现 Resolver 接口，或者用 ResolverFunc 包装一个函数。
//
// # 配置
//
// header、subdomain、query、path 可以从配置构造：
//
//	tenant:
//	  resolvers: [header, subdomain]   # 按顺序尝试；可选 header / subdomain / query / path
//	  required: false                  # true 时识别不出租户返回错误
//	  header: x-tenant-id              # header 用，默认 x-tenant-id
//	  base_domain: example.com         # subdomain 用，必填：acme.example.com → acme
//	  query_param: x-tenant-id         # query 用，默认 x-tenant-id：?x-tenant-id=acme
//	  path_segment: 1                  # path 用，必填：/acme/orders 的第 1 段 → acme
//
//	var cfg mtenant.Config
//	if err := src.Decode("tenant", &cfg); err != nil {
//		return err
//	}
//	resolvers, err := mtenant.FromConfig(cfg)
//	if err != nil {
//		return err
//	}
//	r.Use(mtenant.Middleware(resolvers, mtenant.Required(cfg.Required)))
//
// # 在代码里组合
//
// 登录凭证和自定义域名需要业务提供函数，只能在代码里构造，可以和配置构造的识别方式拼在一起。
// 下面的例子凭证优先，其次子域名，最后请求头；Credential 依赖鉴权结果，
// 所以租户中间件要放在鉴权中间件之后：
//
//	resolvers := []mtenant.Resolver{
//		mtenant.Credential(func(r *http.Request) (string, bool) {
//			u, ok := auth.UserFromContext(r.Context())
//			if !ok {
//				return "", false
//			}
//			return u.TenantID, true
//		}),
//		mtenant.Subdomain("example.com"),
//		mtenant.Header(mtenant.Key),
//	}
//	r.Use(authMiddleware)
//	r.Use(mtenant.Middleware(resolvers,
//		mtenant.Required(true),
//		mtenant.OnResolved(func(ctx context.Context, id string) context.Context {
//			return log.WithAttrs(ctx, slog.String(mtenant.Key, id))
//		}),
//	))
//
// 业务代码里用 IDFromContext 取租户 ID：
//
//	id, ok := mtenant.IDFromContext(r.Context())
//
// # 出错处理
//
// 某个识别方式返回错误、识别出的 ID 不合法（ErrInvalidID）、或 Required 为 true 但没有识别出租户
// （ErrNotFound）时，中间件调用 OnError 设置的函数并停止处理请求。默认写 400 纯文本，
// 内容是错误文本；需要统一的错误格式时用 OnError 自定义。
package mtenant
