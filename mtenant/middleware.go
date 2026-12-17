package mtenant

import (
	"context"
	"errors"
	"net/http"
	"slices"
)

var (
	// ErrNotFound 表示没有租户：Required 为 true 时所有识别方式都没有识别出租户，或者 ID 取的 ctx 里没有租户。
	ErrNotFound = errors.New("mtenant: not found")
	// ErrInvalidID 表示租户 ID 不合法：没有通过 ValidID，或者 IDInt64 取的 ID 不是规范写法的正整数。
	ErrInvalidID = errors.New("mtenant: invalid id")
)

// options 是 Middleware 的选项。
type options struct {
	required   bool
	onError    func(w http.ResponseWriter, r *http.Request, err error)
	onResolved func(ctx context.Context, id string) context.Context
}

// Option 设置 Middleware 的选项。
type Option func(*options)

// Required 设置识别不出租户时是否报错：为 true 时调用 OnError 并传入 ErrNotFound，
// 为 false（默认）时直接放行，ctx 里没有租户 ID。
func Required(b bool) Option {
	return func(o *options) { o.required = b }
}

// OnError 设置出错时的处理函数，err 是 ErrNotFound、ErrInvalidID 或 Resolver 返回的错误。
// 默认用 http.Error 写 400 和 err 的文本，Resolver 返回的错误文本也会直接写给客户端，
// 不想暴露时用这个选项自定义。fn 为 nil 时使用默认处理。
func OnError(fn func(w http.ResponseWriter, r *http.Request, err error)) Option {
	return func(o *options) { o.onError = fn }
}

// OnResolved 设置识别出租户后的回调：租户 ID 放进 ctx 后调用，返回的 ctx 交给后续 handler，
// 常用来把租户 ID 加进日志字段，字段名用 Key。
func OnResolved(fn func(ctx context.Context, id string) context.Context) Option {
	return func(o *options) { o.onResolved = fn }
}

// Middleware 返回识别租户 ID 的 HTTP 中间件。
//
// 按顺序调用 resolvers：某个返回错误时调用 OnError；第一个识别出的 ID 用 ValidID 校验，
// 不合法时调用 OnError 并传入 ErrInvalidID，合法时放进 ctx（用 ID 取）、
// 调用 OnResolved 后继续处理请求，后面的 resolvers 不再尝试。
// 都没有识别出来时，Required 为 true 就调用 OnError 并传入 ErrNotFound，否则直接放行。
// resolvers 里有 nil 时 panic。
func Middleware(resolvers []Resolver, opts ...Option) func(http.Handler) http.Handler {
	if slices.Contains(resolvers, nil) {
		panic("mtenant: nil resolver")
	}
	resolvers = slices.Clone(resolvers)
	var o options
	for _, opt := range opts {
		opt(&o)
	}
	if o.onError == nil {
		o.onError = defaultOnError
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id, ok, err := resolve(resolvers, r)
			switch {
			case err != nil:
				o.onError(w, r, err)
			case !ok && o.required:
				o.onError(w, r, ErrNotFound)
			case !ok:
				next.ServeHTTP(w, r)
			case !ValidID(id):
				o.onError(w, r, ErrInvalidID)
			default:
				ctx := WithID(r.Context(), id)
				if o.onResolved != nil {
					ctx = o.onResolved(ctx, id)
				}
				next.ServeHTTP(w, r.WithContext(ctx))
			}
		})
	}
}

// resolve 按顺序调用 resolvers，返回第一个识别出的结果或第一个错误。
func resolve(resolvers []Resolver, r *http.Request) (string, bool, error) {
	for _, res := range resolvers {
		if id, ok, err := res.Resolve(r); err != nil || ok {
			return id, ok, err
		}
	}
	return "", false, nil
}

// defaultOnError 是默认的错误处理：写 400 纯文本。
func defaultOnError(w http.ResponseWriter, _ *http.Request, err error) {
	http.Error(w, err.Error(), http.StatusBadRequest)
}
