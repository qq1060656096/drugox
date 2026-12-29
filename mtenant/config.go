package mtenant

import (
	"cmp"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// 可以在配置里使用的识别方式名。
const (
	resolverHeader    = "header"
	resolverSubdomain = "subdomain"
	resolverQuery     = "query"
	resolverPath      = "path"
)

// Key 是租户 ID 在各处统一使用的名字：header、query 识别方式默认的请求头名和查询参数名，
// app 加进日志的字段名，mqueue 随消息发送的 header 名。请求头不区分大小写，X-Tenant-ID 也能识别。
const Key = "x-tenant-id"

// Config 是租户识别配置。登录凭证和自定义域名需要业务提供函数，不能从配置构造。
type Config struct {
	// Resolvers 是按顺序尝试的识别方式：header、subdomain、query、path。
	Resolvers []string `mapstructure:"resolvers"`
	// Required 为 true 时识别不出租户返回错误，传给 Middleware 的 Required 选项使用。
	Required bool `mapstructure:"required"`
	// Header 是 header 方式使用的请求头名，默认 Key（x-tenant-id）。
	Header string `mapstructure:"header"`
	// BaseDomain 是 subdomain 方式的基础域名，如 example.com，用了 subdomain 时必填。
	BaseDomain string `mapstructure:"base_domain"`
	// QueryParam 是 query 方式使用的查询参数名，默认 Key（x-tenant-id）。
	QueryParam string `mapstructure:"query_param"`
	// PathSegment 是 path 方式取第几段路径，从 1 开始，用了 path 时必填。
	PathSegment int `mapstructure:"path_segment"`
}

// domainRe 匹配纯域名。带端口、协议、通配符时，去掉了端口的请求主机名永远对不上，子域名全都识别不出来。
var domainRe = regexp.MustCompile(`^[A-Za-z0-9_-]+(\.[A-Za-z0-9_-]+)*$`)

// Validate 校验配置：识别方式名合法，用了 subdomain 时 base_domain 必须是纯域名（不带协议、端口、路径、通配符），
// 用了 path 时 path_segment 不能小于 1。所有错误用 errors.Join 一次返回，每条以配置路径开头，
// 如 tenant.resolvers[0]: mtenant: unknown resolver "cookie"。
func (c Config) Validate() error {
	var errs []error
	for i, name := range c.Resolvers {
		switch name {
		case resolverHeader, resolverQuery:
		case resolverSubdomain:
			switch {
			case c.BaseDomain == "":
				errs = append(errs, errors.New("tenant.base_domain: mtenant: required by the subdomain resolver"))
			case !domainRe.MatchString(strings.Trim(c.BaseDomain, ".")): // 首尾的点 Subdomain 会去掉
				errs = append(errs, fmt.Errorf("tenant.base_domain: mtenant: must be a plain domain such as example.com, "+
					"without scheme, port, path or wildcard, got %q", c.BaseDomain))
			}
		case resolverPath:
			if c.PathSegment < 1 {
				errs = append(errs, fmt.Errorf("tenant.path_segment: mtenant: must be >= 1 for the path resolver, got %d", c.PathSegment))
			}
		default:
			errs = append(errs, fmt.Errorf("tenant.resolvers[%d]: mtenant: unknown resolver %q", i, name))
		}
	}
	return errors.Join(errs...)
}

// FromConfig 校验配置，按 Resolvers 的顺序构造识别方式。
// Required 不在这里处理，用 Middleware 的 Required 选项传入。
func FromConfig(c Config) ([]Resolver, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	rs := make([]Resolver, 0, len(c.Resolvers))
	for _, name := range c.Resolvers {
		switch name {
		case resolverHeader:
			rs = append(rs, Header(cmp.Or(c.Header, Key)))
		case resolverSubdomain:
			rs = append(rs, Subdomain(c.BaseDomain))
		case resolverQuery:
			rs = append(rs, Query(cmp.Or(c.QueryParam, Key)))
		case resolverPath:
			rs = append(rs, PathSegment(c.PathSegment))
		}
	}
	return rs, nil
}
