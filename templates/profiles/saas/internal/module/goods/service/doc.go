// Package service 是商品模块的应用层：定义各入口共用的输入和输出类型（Input、Output），把 Input 转成 biz 的 Params
// 调用 biz.GoodsUsecase，再把返回的业务对象转成 Output。这一层透传入口的上下文，用 idb 控制事务边界，校验、默认值和业务规则都在 biz。
//
// 它不知道是谁在调用，所以不引用 net/http、mhttpx、cobra。返回的错误：
//
//	*mvalid.Error     输入没通过 biz 的校验，Fields 是每个字段的错误，提示语已用 ctx 里的语言翻译
//	biz.ErrNotFound   当前租户没有这个商品
//	其他错误          原样返回（如数据库故障、ctx 里没有租户）
package service
