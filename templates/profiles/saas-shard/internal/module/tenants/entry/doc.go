// Package entry 是租户模块的入口层：http.go 是注册租户的 HTTP 接口 POST /public/tenant/register，
// cmd.go 是登记业务库的命令行子命令 tenants database。入口只做格式转换，只调用 service。
package entry
