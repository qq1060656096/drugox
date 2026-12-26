// Package biz 是应用模块的业务层：应用怎么建、怎么上架停售、依赖怎么加（AppUsecase，平台的操作），
// 租户看到哪些应用、怎么开通、启用停用、能不能用（SubscriptionUsecase），以及存取它们的接口 AppRepo、SubscriptionRepo。
// 不依赖 HTTP 和数据库，存取接口由 data 包实现。
//
// 开通要按编号找租户：用 tenants 模块的业务规则，这里只定义用到的接口 Tenants。
package biz
