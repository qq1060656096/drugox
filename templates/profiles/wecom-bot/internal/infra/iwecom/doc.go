// Package iwecom 是企业微信智能机器人的客户端：用长连接收用户发给机器人的消息，用 HTTP 把回答发回去。
//
//	Client.Run  连上企业微信，每收到一条消息调用一次处理函数，把它返回的文字马上回给用户
//	Reply       用消息带的 ResponseURL 回答，不需要长连接，所以可以在别的进程里、过一会儿再调用
//
// 长连接是应用主动连企业微信，不需要公网地址和回调 URL。一个机器人同时只能有一条连接，新的会踢掉旧的。
// 日志里不写消息的内容、Secret 和 ResponseURL。协议见官方文档：
//
//   - 长连接：https://developer.work.weixin.qq.com/document/path/101463
//   - 主动回复消息：https://developer.work.weixin.qq.com/document/path/101138
//
// 包名里的 i 表示 infra：项目自己的基础库都放在 internal/infra/，包名以 i 开头。
package iwecom
