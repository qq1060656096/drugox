// Package data 实现本模块的仓储。读写时用 Tenancy.DB(ctx) 取当前会话。
// 多次读写需要一起提交时用 Tenancy.Transaction，向下传回调收到的上下文。
package data
