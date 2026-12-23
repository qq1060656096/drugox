// Package data 是借阅的数据层（对应 Kratos 的 data）：data.go 里是本模块仓储共用的 Data（业务库），
// lending.go 的 lendingRepo 实现 biz.LendingRepo，通过 internal/infra/idb 读写表 readers、loans、lending_policies，
// 借出、还回一册用 book 模块的 stock 包，在同一个事务里完成。
//
// 仓储收发业务对象 biz.Reader、biz.Loan、biz.Policy；表的一行 readerRecord、loanRecord、policyRecord 只在本包里用，
// toBiz 只换形状，时间在这里填。读者的姓名由 biz 整理、校验好（见 biz.NewReader）。要对着库里的数据才能判断的规则
// （借阅上限、最后一册、应还时间、重复还书）在这里的事务里判断。
package data
