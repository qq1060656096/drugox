// Package entry 是借阅模块的入口层：把调用方的输入转成 service 的输入，调用 service.LendingService，
// 再按调用方的方式输出结果和错误。每种调用方一个文件：
//
//	http.go  HTTP 接口：登记和查询读者、借书、还书、查看和修改借阅规则，错误转成 HTTP 状态码
//	cmd.go   命令行子命令：lending reader add、lending policy show、lending policy set，结果打印成 JSON
//
// 借书、还书只有 HTTP 接口：它们要删除服务进程里的图书缓存（内存缓存只在服务进程里）。
//
// 入口只做格式转换，只调用 service。
package entry
