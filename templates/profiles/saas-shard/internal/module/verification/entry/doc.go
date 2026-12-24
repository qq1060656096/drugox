// Package entry 是验证码模块的入口层：把请求转成 service 的输入，再把结果和错误转成响应。
// 只有 http.go 的 HTTP 接口：给手机号发验证码。验验证码没有接口，由别的模块在代码里调用。
//
// 入口只做格式转换：不写校验规则和业务规则（都在 biz），只调用 service。
package entry
