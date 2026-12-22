// drugox:if crud
// Package entry 是本模块的入口层：把各种调用方的输入转成 service 的输入，调用 service.ProductService，
// 再按调用方的方式输出结果和错误。每种调用方一个文件：
//
//	http.go      HTTP 接口：路由、路径和查询参数、JSON 请求体和响应，错误转成 HTTP 状态码（应用有 serve 命令时才有）
//	cmd.go       命令行子命令：参数和 flag，结果打印成 JSON，错误由 app.Main 打印
//	consumer.go  消息队列的消费者：每个消费组一个方法，把消息解码成 service 的事件，错误转成重试或进死信（用到消息队列时才有）
//
// 要加消费者时在 consumer.go 的 Consumer 上加一个方法，在 module.go 的 Consumers 里把它交给消费组，
// 同时在 config/config.yaml 的 queue 段声明它用的 topic 和消费组。
// 后台任务（app.Module 的 Jobs）在模块的 module.go 里注册，直接调用 service。
//
// 入口只做格式转换：不写校验规则（在 service），不写业务规则（在 biz），只调用 service，不直接调用 biz。
// 各入口要处理 service 返回的几类错误：*mvalid.Error（输入没通过校验）、biz.ErrNotFound（记录不存在）、
// bizdb.ErrUnknownTenant（没有租户、租户 ID 不合规或者租户不存在，只在分租户的模块里出现）、其他错误。
// drugox:else
// // Package entry 是本模块的入口层：consumer.go 是消息队列的消费者，每个消费组一个方法，把消息解码成 service 的事件，
// // 调用 service.ProductService，再把错误转成重试或进死信。
// //
// // 要加消费者时在 consumer.go 的 Consumer 上加一个方法，在 module.go 的 Consumers 里把它交给消费组，
// // 同时在 config/config.yaml 的 queue 段声明它用的 topic 和消费组。
// //
// // 入口只做格式转换：不写校验规则，也不写收到消息后要做的事，都在 service。
// drugox:end
package entry
