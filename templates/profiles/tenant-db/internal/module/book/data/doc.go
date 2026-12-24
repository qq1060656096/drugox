// Package data 是馆藏的数据层（对应 Kratos 的 data）：data.go 里是本模块仓储共用的 Data（业务库），
// book.go 的 bookRepo 实现 biz.BookRepo，通过 internal/infra/idb 读写表 books。
//
// 仓储收发业务对象 biz.Book；表的一行 record 只在本包里用，toRecord、toBiz 只换形状，
// 册数、可借册数这些值由 biz 算好（见 biz.NewBook），这里只填时间。要对着库里的数据才能判断的规则
// （ISBN 查重、有册数借出时不能删、册数不能少于借出的）在这里的事务里判断。
package data
