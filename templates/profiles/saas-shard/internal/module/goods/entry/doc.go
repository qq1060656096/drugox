// Package entry 是商品模块的入口层：http.go 是商品增删改查的 HTTP 接口，把请求转成 service 的输入，再把结果和错误转成响应。
//
// 入口只做格式转换：校验和业务规则都在 biz，只调用 service，不直接调用 biz。当前租户在 ctx 里，由鉴权中间件放进去，
// 接口不从路径、请求头和请求体里认租户。
package entry
