// Package entry 是机器人模块的入口层：把调用方的输入转成 service 的输入，调用 service.BotService，
// 再按调用方的方式输出结果和错误。每种调用方一个文件：
//
//	cmd.go       命令行：bot ask 在终端里问；bot run 连上企业微信，把收到的问题发到队列
//	consumer.go  消息队列的消费者：解码问题，交给 service 回答，错误转成重试或丢弃
//
// 入口只做格式转换，只调用 service。
package entry
