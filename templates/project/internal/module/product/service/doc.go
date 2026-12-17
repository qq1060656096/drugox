// Package service 是本模块的应用层（对应 Kratos 的 service）：定义各入口共用的请求和返回类型，
// 校验请求，转成 biz.Product 调用 biz.ProductUsecase，再把结果转成返回类型。不写业务规则，业务规则在 biz。
//
// 命名照 Kratos 用 proto 生成的服务：方法是动词加实体名，如 CreateProduct，收 *CreateProductRequest、
// 返回 *CreateProductReply。这里没有 proto，请求和返回类型是普通的 Go 结构体，json 标签就是 HTTP 的字段名。
//
// 它不知道是谁在调用：HTTP、命令行、队列消费者、任务都经过 entry 包调用这里的方法，
// 所以本包不引用 net/http、mhttpx、cobra。返回的错误：
//
//	*mvalid.Error            请求没通过校验，Fields 是每个字段的错误，提示语已用 ctx 里的语言翻译
//	biz.ErrNotFound          记录不存在
//	bizdb.ErrUnknownTenant   分租户的模块（见 data.Tenancy）在 ctx 里没有租户、租户 ID 不合规，或者这个租户没有库
//	其他错误                 原样返回（如数据库故障）
//
// 怎么把它们转成 HTTP 状态码、命令行的错误输出，由 entry 包决定。
package service
