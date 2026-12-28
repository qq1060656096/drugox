//drugox:file crud

// Package data 实现本模块的仓储。读写时用 mdb.Default.DB(ctx) 取当前会话。
// service 开启事务后，仓储用同样的方式取得当前事务。
package data
