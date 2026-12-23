// Package data 是可借提醒的数据层（对应 Kratos 的 data）：data.go 里是本模块仓储共用的 Data（业务库），
// notice.go 的 noticeRepo 实现 biz.NoticeRepo，读写表 subscriptions、notifications、notice_outbox。
//
// 仓储收发业务对象 biz.Subscription、biz.Notification、biz.OutboxEntry；表的一行 subscriptionRecord、
// notificationRecord、outboxRecord 只在本包里用，toBiz 只换形状，时间在这里填。要对着库里的数据才能判断的规则
// （读者和图书是否存在、已经在等就不再订阅、通知按 (event_id, reader_id) 去重）在这里的事务里判断，
// 新订阅的状态（等待中）也在建订阅的事务里填。
package data
