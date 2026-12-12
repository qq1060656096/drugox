package mtenant

import (
	"net"
	"net/http"
	"strings"
)

// Resolver 从请求里识别租户 ID。
//
// 识别出来时返回 ok=true；这种方式不适用于当前请求时返回 ok=false，
// 中间件会继续尝试下一个 Resolver；返回 err 时中间件停止识别并交给 OnError 处理。
// 返回的 ID 由中间件用 ValidID 校验，Resolver 自己不需要校验。
type Resolver interface {
	Resolve(r *http.Request) (id string, ok bool, err error)
}

// ResolverFunc 把普通函数适配成 Resolver。
type ResolverFunc func(r *http.Request) (string, bool, error)

// Resolve 调用 f(r)。
func (f ResolverFunc) Resolve(r *http.Request) (string, bool, error) {
	return f(r)
}

// Header 从请求头 name 识别租户 ID，请求头不存在或为空时识别不出。
func Header(name string) Resolver {
	return ResolverFunc(func(r *http.Request) (string, bool, error) {
		id := r.Header.Get(name)
		return id, id != "", nil
	})
}

// Subdomain 从子域名识别租户 ID：只取紧挨着 baseDomain 的那一级，
// 如 baseDomain 为 example.com 时，acme.example.com 和 www.acme.example.com 都识别为 acme。
// 忽略端口，不区分大小写，识别出的 ID 是小写。
// 主机名就是 baseDomain 本身或不在 baseDomain 下时识别不出；baseDomain 为空时永远识别不出。
func Subdomain(baseDomain string) Resolver {
	base := strings.ToLower(strings.Trim(baseDomain, "."))
	suffix := "." + base
	return ResolverFunc(func(r *http.Request) (string, bool, error) {
		if base == "" {
			return "", false, nil
		}
		sub, found := strings.CutSuffix(hostname(r), suffix)
		if !found {
			return "", false, nil
		}
		if i := strings.LastIndexByte(sub, '.'); i >= 0 {
			sub = sub[i+1:]
		}
		return sub, sub != "", nil
	})
}

// Query 从 URL 查询参数 name 识别租户 ID，参数不存在或为空时识别不出。
func Query(name string) Resolver {
	return ResolverFunc(func(r *http.Request) (string, bool, error) {
		id := r.URL.Query().Get(name)
		return id, id != "", nil
	})
}

// PathSegment 从 URL 路径的第 index 段识别租户 ID，index 从 1 开始，
// 如 index 为 1 时 /acme/orders 识别为 acme。
// 路径段数不够或该段为空时识别不出；index 小于 1 时永远识别不出。
func PathSegment(index int) Resolver {
	return ResolverFunc(func(r *http.Request) (string, bool, error) {
		if index < 1 {
			return "", false, nil
		}
		segs := strings.Split(strings.TrimPrefix(r.URL.Path, "/"), "/")
		if index > len(segs) {
			return "", false, nil
		}
		id := segs[index-1]
		return id, id != "", nil
	})
}

// Host 用 lookup 按主机名识别租户 ID，用于自定义域名（如 shop.acme.com → acme）。
// 传给 lookup 的主机名已去掉端口和末尾的点，并转成小写。lookup 为 nil 时 panic。
func Host(lookup func(host string) (string, bool)) Resolver {
	if lookup == nil {
		panic("mtenant: nil host lookup")
	}
	return ResolverFunc(func(r *http.Request) (string, bool, error) {
		id, ok := lookup(hostname(r))
		return id, ok, nil
	})
}

// Credential 用 fn 从登录凭证识别租户 ID，通常从鉴权中间件放进 ctx 的身份里取，
// 所以租户中间件要放在鉴权中间件之后。fn 为 nil 时 panic。
func Credential(fn func(r *http.Request) (string, bool)) Resolver {
	if fn == nil {
		panic("mtenant: nil credential func")
	}
	return ResolverFunc(func(r *http.Request) (string, bool, error) {
		id, ok := fn(r)
		return id, ok, nil
	})
}

// hostname 返回 r.Host 去掉端口和末尾的点、转成小写后的主机名。
func hostname(r *http.Request) string {
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return strings.ToLower(strings.TrimSuffix(host, "."))
}
