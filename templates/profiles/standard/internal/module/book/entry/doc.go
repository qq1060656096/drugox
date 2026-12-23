// Package entry 是馆藏模块的入口层：把调用方的输入转成 service 的输入，调用 service.BookService，
// 再按调用方的方式输出结果和错误。每种调用方一个文件：
//
//	http.go  HTTP 接口：/books 的查询、登记、修改和删除，错误转成 HTTP 状态码
//	cmd.go   命令行子命令：book add、book get、book list，结果打印成 JSON
//
// 入口只做格式转换，只调用 service。PathID、QueryInt、CommandError、PrintJSON 是导出的，
// 借阅、可借提醒模块的入口也用它们。
package entry
