// Package service 是验证码模块的应用层：各入口共用的输入类型，调用 biz.CodeUsecase。
// 这一层透传入口的上下文，用 idb 控制事务边界。把 SendCodeInput 拼成 biz.SendCodeParams，校验和业务规则都在 biz 里。
// 验验证码不在这里：没有入口用它，别的模块直接用 verification.NewUsecase 返回的 CodeUsecase。
//
// 返回的错误：*mvalid.Error（输入不合法）、biz.ErrTooFrequent（发得太频繁），其他错误原样返回。
package service
