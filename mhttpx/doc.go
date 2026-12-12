// Package mhttpx 给 HTTP 处理器提供统一的写法：错误按 RFC 9457（problem details）返回，
// 处理器可以直接 return err；请求体 JSON 严格解析，解码后可以用 mvalid 校验；
// 还有请求 ID、访问日志、panic 恢复、超时这几个常用中间件，健康检查处理器，
// 以及鉴权中间件接口和一个 Bearer Token 示例（不做用户模块、登录和 JWT 解析）。
//
// 中间件和处理器都是标准库形态（func(http.Handler) http.Handler、http.HandlerFunc），
// chi 等路由可以直接使用，本包不依赖 chi。
//
// # 和 Drupal 的对应关系
//
//	Drupal                                         mhttpx
//	throw new NotFoundHttpException()              return NotFound(detail)，处理器用 Handle 包装
//	ExceptionJsonSubscriber 把异常转成 JSON 响应   WriteError 写成 RFC 9457 Problem
//	ExceptionLoggingSubscriber 记录异常            WriteError 用 slog 记录 5xx（mlog.Err）
//	JsonResponse                                   WriteJSON
//	REST 反序列化 + 实体约束校验，失败 422         Bind、Decode（校验用 mvalid），失败 422 + 字段错误列表
//	http_middleware 服务，按 priority 排序         func(http.Handler) http.Handler，按注册顺序
//	_drupal_exception_handler 兜底                 Recoverer（mlog.Recovered）
//	hook_requirements('runtime')                   Health
//	AuthenticationProviderInterface                Authenticator
//	AccountInterface、current_user 服务            Account、AccountFromContext
//	路由要求 _user_is_logged_in: 'TRUE'            RequireAuth
//
// Drupal 核心没有请求 ID 和访问日志，这里有 RequestID、AccessLog。权限和角色授权、响应缓存、
// cookie 登录的 CSRF 校验本包不做。
//
// # 处理器写法
//
// 用 Handle 包装返回 error 的处理器，返回的错误由 WriteError 写成 Problem 响应：
//
//	r.Get("/articles/{id}", mhttpx.Handle(func(w http.ResponseWriter, r *http.Request) error {
//		a, err := svc.Get(r.Context(), chi.URLParam(r, "id"))
//		if errors.Is(err, ErrNotFound) {
//			return mhttpx.NotFound(mlang.T(r.Context(), "Article not found"))
//		}
//		if err != nil {
//			return err // 未知错误：返回 500，日志记录详情，响应里不暴露
//		}
//		return mhttpx.WriteJSON(w, http.StatusOK, a)
//	}))
//
//	r.Post("/articles", mhttpx.Handle(func(w http.ResponseWriter, r *http.Request) error {
//		in, err := mhttpx.Decode[CreateArticleInput](r) // 绑定 + 校验
//		if err != nil {
//			return err // 请求体有问题返回 400，校验失败返回 422 和字段错误列表
//		}
//		a, err := svc.Create(r.Context(), in)
//		if errors.Is(err, ErrDuplicateSlug) {
//			e := mhttpx.Conflict(mlang.T(r.Context(), "Slug already exists"))
//			e.Code = "article.slug_exists"
//			return e
//		}
//		if err != nil {
//			return err
//		}
//		return mhttpx.WriteJSON(w, http.StatusCreated, a)
//	}))
//
// WriteError 的规则：*Error 用它的状态码、业务错误码 Code 和说明 Detail；*mvalid.Error
// 返回 422；其他错误返回 500，响应里不带错误信息。*Error 的 Err 是内部原因，只写日志。
// 5xx 用 slog.ErrorContext 记录，要写进 mlog 的输出，启动时用 slog.SetDefault 把默认 logger
// 设成 mlog 的 logger（如 slog.SetDefault(logger.Slog())）。
// Detail 给客户端看，调用方用 mlang.T 翻译；title 是翻译后的 HTTP 状态文本。
//
// # 错误格式
//
// 响应头 Content-Type: application/problem+json。type、title、status、detail、instance
// 是 RFC 9457 的标准字段，code、errors、request_id 是扩展字段：
//
//	{
//	  "type": "about:blank",
//	  "title": "Not Found",
//	  "status": 404,
//	  "detail": "Article not found",
//	  "instance": "/articles/42",
//	  "request_id": "KX4Z3B7Q2YH6NV5TJ2PMWRCD7A"
//	}
//
// 校验失败时：
//
//	{
//	  "type": "about:blank",
//	  "title": "Unprocessable Entity",
//	  "status": 422,
//	  "instance": "/articles",
//	  "errors": [
//	    {"field": "title", "rule": "required", "message": "title is required"},
//	    {"field": "tags", "rule": "max", "message": "tags item count must be at most 5"}
//	  ],
//	  "request_id": "KX4Z3B7Q2YH6NV5TJ2PMWRCD7A"
//	}
//
// # 请求体解析和校验
//
// ReadJSON 解码 JSON 请求体：不允许未知字段，请求体最大 MaxBodyBytes，只能有一个 JSON 值，
// 有问题时返回 400 的 *Error。Bind、Decode 解码后再用 mvalid.Validate 按 validate 标签校验，
// 校验不通过返回 *mvalid.Error，WriteError 写成 422 和字段错误列表：
//
//	type CreateArticleInput struct {
//		Title  string   `json:"title" validate:"required,max=200"`
//		Tags   []string `json:"tags" validate:"max=5,dive,min=1"`
//	}
//
// 输入要给多个入口（HTTP、命令行、队列等）共用时，把校验写在应用层（如模块的 service），
// HTTP 处理器只用 ReadJSON 解码，不用校验两遍。校验规则、自定义规则和提示语见 mvalid 包。
//
// # 翻译
//
// mhttpx 自带中文翻译（请求体错误、鉴权错误和常用 HTTP 状态标题），用 TranslationsFS 取；
// 校验提示语的翻译在 mvalid.TranslationsFS。按"框架 → 模块 → 项目"的顺序加载时最先加载它们，
// 模块和项目的翻译文件可以覆盖同一条原文：
//
//	tr, err := mlang.New(cfg)
//	if err != nil {
//		return err
//	}
//	for _, fsys := range []fs.FS{mhttpx.TranslationsFS(), mvalid.TranslationsFS()} {
//		if err := tr.Load(fsys); err != nil {
//			return err
//		}
//	}
//
// 提示语的语言由 ctx 决定，请求链路里要先经过 Translator.Middleware。
//
// # 中间件
//
//	r.Use(mhttpx.RequestID)            // 请求 ID：响应头 X-Request-ID、ctx、日志字段 request_id
//	r.Use(tr.Middleware)               // 语言协商：之后写的错误响应才有对应语言
//	r.Use(mhttpx.AccessLog(accessLog)) // 访问日志：method、path、status、bytes、duration
//	r.Use(mhttpx.Recoverer(logger))    // panic → 记录堆栈 → 500 Problem
//	r.Use(mhttpx.Timeout(30 * time.Second))
//
// RequestID 用 mlog.WithAttrs 把 request_id 放进 ctx，mlog 包创建的 logger 记录日志时会自动带上，
// 所以 AccessLog 和 Recoverer 要放在 RequestID 之后，并且使用 mlog 包的 logger。
// AccessLog 放在 Recoverer 之前，才能记录到 panic 后返回的 500。
// Timeout 只设置 ctx 的截止时间，不中断处理器，数据库、Redis 等调用要传 ctx 才会超时返回。
//
// # 健康检查
//
//	r.Method(http.MethodGet, "/healthz", mhttpx.Health(map[string]mhttpx.Check{
//		"db":    func(ctx context.Context) error { return db.PingContext(ctx) },
//		"redis": func(ctx context.Context) error { return rdb.Ping(ctx).Err() },
//	}))
//
// 检查并发执行，每项最多 2 秒；全部通过返回 200 {"status":"ok","checks":{"db":"ok","redis":"ok"}}，
// 否则返回 503，失败项的值是错误文本。
//
// # 鉴权
//
// 本包只定义接口：Authenticator 从请求里识别身份（Account），Authenticate 中间件把身份
// 放进 ctx，RequireAuth 要求必须有身份，处理器里用 AccountFromContext 取。
// 没带凭证时 Authenticator 返回 nil, nil，凭证无效时返回 ErrUnauthenticated（响应 401）。
// 401 响应都带 WWW-Authenticate 头（RFC 9110）：凭证无效时是 Bearer error="invalid_token"
// （RFC 6750），其他情况是 Bearer。
//
// BearerAuthenticator 是一个示例：从 Authorization: Bearer <token> 取令牌，交给业务的 verify
// 校验，令牌怎么签发、怎么校验（查表、JWT 等）都由业务决定：
//
//	auth := mhttpx.BearerAuthenticator(func(ctx context.Context, token string) (*mhttpx.Account, error) {
//		s, err := sessions.Get(ctx, token)
//		if errors.Is(err, ErrSessionNotFound) {
//			return nil, mhttpx.ErrUnauthenticated
//		}
//		if err != nil {
//			return nil, err
//		}
//		return &mhttpx.Account{ID: s.UserID, TenantID: s.TenantID}, nil
//	})
//	r.Use(mhttpx.Authenticate(auth))
//	r.With(mhttpx.RequireAuth).Get("/me", meHandler)
//
// 多租户时，身份里的 TenantID 可以交给 mtenant.Credential 识别租户。
// 租户中间件依赖鉴权结果，要放在 Authenticate 之后：
//
//	resolvers := []mtenant.Resolver{
//		mtenant.Credential(func(r *http.Request) (string, bool) {
//			p, ok := mhttpx.AccountFromContext(r.Context())
//			if !ok || p.TenantID == "" {
//				return "", false
//			}
//			return p.TenantID, true
//		}),
//		mtenant.Header(mtenant.Key),
//	}
//	r.Use(mhttpx.Authenticate(auth))
//	r.Use(mtenant.Middleware(resolvers))
package mhttpx
