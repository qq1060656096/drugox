// Package service 是机器人的应用层：AskQuestion 执行 agent CLI 得到回答；SubmitQuestion 把用户的问题发到队列；
// HandleQuestion 处理队列里的一个问题，把 AskQuestion 的回答发回企业微信。
//
// 本模块没有自己的表，没有 biz、data 层。日志里不写问题、回答和 response_url。
package service
