// Package entry 是 mail 模块的入口层：把各种调用方的输入转成 service 的输入，调用 service.MailService，
// 再按调用方的方式输出结果和错误。每种调用方一个文件：
//
//	http.go   HTTP 接口：POST /mails 把邮件写进队列，响应 202
//	queue.go  消息队列的消费者：解码消息，发送邮件；解不出来、通不过校验的消息直接进死信
//
// 入口只做格式转换：不写校验规则（在 service），不写业务规则（在 biz），只调用 service，不直接调用 biz。
// 各入口要处理 service 返回的两类错误：*mvalid.Error（输入没通过校验）和其他错误。
package entry
