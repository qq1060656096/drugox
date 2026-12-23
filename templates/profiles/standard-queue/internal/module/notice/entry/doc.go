// Package entry 是可借提醒模块的入口层：把调用方的输入转成 service 的输入，调用 service.NoticeService，
// 再按调用方的方式输出结果和错误。每种调用方一个文件：
//
//	http.go      HTTP 接口：订阅、查看订阅和已发出的通知，错误转成 HTTP 状态码
//	cmd.go       命令行子命令：notice outbox、notice subscriptions、notice list，结果打印成 JSON
//	consumer.go  消息队列的消费者：解码图书可借的消息，交给 service 发提醒，错误转成重试或进死信
//
// 入口只做格式转换，只调用 service。
package entry
