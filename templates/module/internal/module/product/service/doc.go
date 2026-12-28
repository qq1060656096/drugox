// drugox:if crud
// Package service 是本模块的应用层（对应 Kratos 的 service）：定义各入口共用的输入和输出类型（Input、Output），
// 把 Input 转成 biz 的 Params 调用 biz.ProductUsecase，再把返回的业务对象转成 Output。不校验、不填默认值，
// 也不写业务规则：都在 biz。
// UpdateProduct 用 mdb.Default.Transaction 包住更新和读回。把回调的上下文传给 usecase，提交成功后再返回结果。
//
// 方法是动词加实体名，如 CreateProduct，收 *CreateProductInput、返回 *ProductOutput；只需要一个 ID 的方法直接收 id，
// 如 GetProduct；删除只返回 error。Input、Output 是普通的 Go 结构体，json 标签就是 HTTP 的字段名。
//
// 它不知道是谁在调用：HTTP、命令行和队列消费者通过 entry 调用，任务在 module.go 里直接调用，
// 所以本包不引用 net/http、mhttpx、cobra。返回的错误：
//
//	*mvalid.Error     输入没通过 biz 的校验，Fields 是每个字段的错误，提示语已用 ctx 里的语言翻译
//	biz.ErrNotFound   记录不存在
//	其他错误          原样返回（如数据库故障）
//
// 怎么把它们转成 HTTP 状态码、命令行的错误输出，由 entry 包决定。
// drugox:else
// // Package service 是本模块的应用层（对应 Kratos 的 service）：定义消息的内容 ProductEvent，检查它，再做收到消息后要做的事，
// // 如调用内网接口、写自己的库。要写库、业务规则变多时再分出 biz、data 两层，写法见 go tool drugox module new
// // 不带 --consume 时生成的模块。
// //
// // 返回什么决定消息怎么办，由 entry 包转成队列的错误：
// //
// //	nil             处理成功
// //	*mvalid.Error   消息没通过校验，直接进死信
// //	ErrRejected     再试也不会成功，直接进死信
// //	其他错误        原地重试，次数用完后进死信
// drugox:end
package service
