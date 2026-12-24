// Package biz 是验证码模块的业务层：业务对象 Code 和造它的工厂 NewCode、参数 SendCodeParams、
// 存取接口 CodeRepo、往外发的接口 Sender 和业务规则 CodeUsecase。
//
// 校验、整理手机号，以及验证码的有效期、发送间隔、最多错几次这些规则都在这一层。
// 它不依赖 HTTP 和数据库：CodeRepo 由 data 包实现，Sender 由 sms 包实现，单元测试把它们换成 biztest 包里的。
package biz
