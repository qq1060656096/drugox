//drugox:file crud

// Package data 实现本模块的仓储。读写时用 mdb.Default.DB(ctx) 取当前会话。
// 多次读写需要一起提交时用 mdb.Default.Transaction，向下传回调收到的上下文。
package data
