// Package data 是可借提醒的数据层（对应 Kratos 的 data）：data.go 里是本模块仓储共用的 Data（业务库），
// notice.go 的 noticeRepo 实现 biz.NoticeRepo，读写表 subscriptions、notifications、notice_outbox。
package data
