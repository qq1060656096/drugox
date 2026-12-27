// Package iscope 让服务和中间件按需使用公共库和业务库。
//
// HTTP 入口挂 Middleware，命令和任务用 WithManager。入口只传入数据库管理器。
// Public.Use、Business.Use 在回调内提供数据库，同一角色的嵌套调用复用已有句柄。
// Transaction 只在指定库开事务，回调内的 Use 也会复用该事务。需要在公共库事务中
// 使用业务库时，先用 Business.Use 选好库，避免在公共库事务中再借连接查租户。
//
// biz 向下传回调收到的 ctx，data 用 DB 取库。回调返回后，不能继续使用这个 ctx
// 和从中取得的句柄，也不能把它们交给后台任务。
package iscope
