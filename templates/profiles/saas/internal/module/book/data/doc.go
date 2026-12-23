// Package data 是馆藏的数据层（对应 Kratos 的 data）：data.go 里是本模块仓储共用的 Data（业务库），
// book.go 的 bookRepo 实现 biz.BookRepo，通过 internal/infra/idb 读写表 books。
package data
