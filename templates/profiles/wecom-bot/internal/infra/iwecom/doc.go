// Package iwecom 是企业微信智能机器人的长连接客户端：连上企业微信，收用户发给机器人的消息，把回答发回去。
//
// 用长连接时应用主动连企业微信，不需要公网地址和回调 URL。协议见官方文档：
//
//   - 长连接：https://developer.work.weixin.qq.com/document/path/101463
//   - 接收消息：https://developer.work.weixin.qq.com/document/path/100719
//
// 用法是 New 创建 Client，Run 一直收消息，每条交给处理函数；处理函数用 ReplyStream 回复，
// 同一个 streamID 再发一次就是用新的全文刷新上一次的内容。
//
// 一个机器人同时只能有一条连接，新的连接会踢掉旧的。被踢掉时 Run 返回 ErrKicked，不再重连，
// 不然两个进程会互相踢；普通的断网会自己重连。
//
// 这个包只收发消息：怎么回答、发给用户的文字怎么写，由调用它的模块决定。日志里不写消息的内容和 Secret。
//
// 代码分三个文件，测试用的假企业微信在 iwecomtest 包：
//
//	iwecom.go   对外的类型，Run 的连接、重连和退出
//	session.go  一条连接：订阅、收帧、发请求等回执、心跳
//	frame.go    协议里每一帧的格式
//
// 包名里的 i 表示 infra：项目自己的基础库都放在 internal/infra/，包名以 i 开头。
package iwecom
