// Package mtenant 提供租户 ID 识别中间件：按顺序尝试几种识别方式（请求头、子域名、查询参数、路径），
// 把第一个识别出的租户 ID 放进请求的 ctx；业务用 ID、IDInt64 取出。
//
// 本包只负责取出租户 ID、检查格式、放进 ctx，不做租户到数据库的映射，不查数据库，也不缓存租户信息。
// 租户 ID 是什么意思（如只能是数字）、对应哪个数据库、当前用户能不能访问这个租户，都由业务自己决定。
// 请求头、查询参数、路径和子域名都是客户端可以随意填写的，只能用来选租户，不能当作访问授权：
// 业务的鉴权中间件要确认当前用户属于这个租户。
//
// 中间件是标准库形态 func(http.Handler) http.Handler，chi 等路由可以直接使用。
//
// # 识别方式
//
//	Header(name)         请求头，如 X-Tenant-ID: acme
//	Subdomain(base)      子域名，base 为 example.com 时 acme.example.com → acme
//	Query(name)          查询参数，如 ?x-tenant-id=acme
//	PathSegment(index)   路径第 index 段（从 1 开始），index 为 1 时 /acme/orders → acme
//
// 租户 ID 在各处用同一个名字 Key（x-tenant-id）：header 和 query 默认的请求头名和查询参数名、
// app 加进日志的字段名、mqueue 随消息发送的 header 名。请求头不区分大小写，X-Tenant-ID 也能识别。
//
// 识别出的 ID 必须通过 ValidID 校验：长度 1~64，第一个字符是字母或数字，其余是字母、数字或 _ . @ + -。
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
// # 取出租户 ID
//
// 业务代码用 ID 取字符串，用整数做租户 ID 时用 IDInt64 取（只认规范写法的正整数）：
//
//	id, err := mtenant.ID(r.Context())      // 没有租户时 ErrNotFound，不合法时 ErrInvalidID
//	n, err := mtenant.IDInt64(r.Context())  // 另外要求是 1、1024 这样的正整数，007 不算
//
// MustID、MustIDInt64 出错时 panic，只用在一定有租户的地方，如任务里自己用 WithID 放进租户之后。
//
// # 业务自己确定的租户
//
// 需要业务逻辑才能得到的租户，如登录凭证里用户所属的租户、按自定义域名查表得到的租户，
// 由业务自己的中间件用 WithID 放进 ctx，本包不提供这类识别方式。鉴权中间件放在租户中间件之后，
// 请求里也带了租户时先检查两者一致：
//
//	func authMiddleware(next http.Handler) http.Handler {
//		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
//			u, err := auth.Verify(r) // 业务自己的鉴权
//			if err != nil {
//				http.Error(w, "unauthorized", http.StatusUnauthorized)
//				return
//			}
//			ctx := r.Context()
//			if id, err := mtenant.ID(ctx); err == nil && id != u.TenantID {
//				http.Error(w, "forbidden", http.StatusForbidden) // 请求的租户不是用户所属的租户
//				return
//			}
//			next.ServeHTTP(w, r.WithContext(mtenant.WithID(ctx, u.TenantID)))
//		})
//	}
//
// 不经过 HTTP 时（命令行、任务、测试）也用 WithID 放进租户。
//
// # 出错处理
//
// 某个识别方式返回错误、识别出的 ID 不合法（ErrInvalidID）、或 Required 为 true 但没有识别出租户
// （ErrNotFound）时，中间件调用 OnError 设置的函数并停止处理请求。默认写 400 纯文本，
// 内容是错误文本；需要统一的错误格式时用 OnError 自定义。
package mtenant
