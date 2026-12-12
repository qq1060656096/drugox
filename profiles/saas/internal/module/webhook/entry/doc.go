// Package entry 是 webhook 模块的入口层：把各种调用方的输入转成 service 的输入，调用 service.WebhookService，
// 再按调用方的方式输出结果和错误。每种调用方一个文件：
//
//	http.go   HTTP 接口：POST /webhooks/{source} 读出请求体，写进队列，响应 202
//	queue.go  消息队列的消费者：把消息转成 service 的输入，内容不合法时让消息直接进死信
//
// 入口只做格式转换：不写校验规则（在 service），不写业务规则（在 biz），只调用 service，不直接调用 biz。
// 各入口要处理 service 返回的三类错误：*mvalid.Error（输入没通过校验）、biz.ErrInvalidBody（内容不是合法的 JSON）、
// 其他错误。
package entry
