// Package entry 是 article 模块的入口层：把各种调用方的输入转成 service 的输入，调用 service.ArticleService，
// 再按调用方的方式输出结果和错误。每种调用方一个文件：
//
//	http.go  HTTP 接口：路由、路径和查询参数、JSON 请求体和响应，错误转成 HTTP 状态码
//	cmd.go   命令行子命令：参数和 flag，结果打印成 JSON，错误由 app.Main 打印
//
// 要加任务（app.Module 的 Jobs）时写在 job.go，要处理队列的消息时写在 queue.go（见 webhook、mail 模块），
// 以后加 gRPC 时照样加 grpc.go。
//
// 入口只做格式转换：不写校验规则（在 service），不写业务规则（在 biz），只调用 service，不直接调用 biz。
// 各入口要处理 service 返回的四类错误：*mvalid.Error（输入没通过校验）、biz.ErrNotFound（文章不存在）、
// tenantdb.ErrUnknownTenant（ctx 里的租户没有租户库）、其他错误。
package entry
