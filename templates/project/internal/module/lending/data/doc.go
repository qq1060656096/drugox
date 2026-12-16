// Package data 是借阅的数据层（对应 Kratos 的 data）：data.go 里是本模块仓储共用的 Data（业务库和缓存），
// lending.go 的 lendingRepo 实现 biz.LendingRepo，通过 internal/infra/bizdb 读写表 readers、loans、lending_policies，
// 借出、还回一册用 book 模块的 stock 包，在同一个事务里完成；提交后删除图书的详情缓存。
package data
