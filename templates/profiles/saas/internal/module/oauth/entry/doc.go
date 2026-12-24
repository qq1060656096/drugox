// Package entry 是登录模块的入口层：
//
//   - http.go 是登录、续期、退出的 HTTP 接口，把表单转成 service 的输入，成功和出错都按 OAuth 2.0 的形状输出；
//   - auth_http.go 是给别的模块的接口用的鉴权中间件 RequireLogin，出错时和一般的接口一样，是 problem+json。
//
// 入口只做格式转换：校验和业务规则都在 biz，只调用 service，不直接调用 biz。
package entry
