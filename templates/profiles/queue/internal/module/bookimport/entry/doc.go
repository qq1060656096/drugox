// Package entry 是图书导入模块的入口层：把调用方的输入转成 service 的输入，调用 service.BookImportService，
// 再按调用方的方式输出结果和错误。每种调用方一个文件：
//
//	http.go      HTTP 接口：POST /books/import 把要导入的图书发到队列
//	consumer.go  消息队列的消费者：解码导入消息，交给 service 按 ISBN 登记图书，错误转成重试或进死信
//
// 入口只做格式转换，只调用 service。
package entry
