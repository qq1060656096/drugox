// Package data 实现 biz.AccountRepo，从 ctx 取得公共库，读写表 tenant_account。
// 登录和列表查询按 ctx 中的租户过滤。注册和管理员工时按调用方给出的租户 ID 操作，
// 领号和创建账号共用调用方的事务。
package data
