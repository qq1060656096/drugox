// Package service 是应用模块的应用层：AppService 是平台管应用（命令 apps 用），SubscriptionService 是租户看商店、
// 开通、启用停用（HTTP 接口用）、平台给租户开通（命令用）和检查能不能用（中间件用）。
//
// 透传入口的上下文，用 idb 控制事务边界，把 Input 拼成 biz 的参数、调用 usecase、把结果转成 Output，不依赖任何一种调用方式。
// 返回的错误是 *mvalid.Error、biz 里的 ErrXxx 和 XxxError，或者别的错误。
package service
