// Package sms 把验证码发给手机号，实现 biz.Sender。
//
// 现在只有 NewLog：不真的发短信，把验证码打在日志里，方便开发和测试。
// 上线前要在这里换成真的短信服务：在本包加一个调用短信服务商的 biz.Sender，在模块的 NewUsecase 里用它代替 NewLog。
// 不换的话用户收不到验证码，能看日志的人却都看得到。
package sms
