// Package entry 是应用模块的入口层：http.go 是租户用的接口（商店、开通、启用停用，其中开通、启停只给管理员），
// require_http.go 是要求租户开通了某个应用的中间件，cmd.go 是平台用的命令行子命令 apps。入口只做格式转换，只调用 service。
package entry
