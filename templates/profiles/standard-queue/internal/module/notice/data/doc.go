// Package data 是可借提醒的数据层（对应 Kratos 的 data）：data.go 里是本模块仓储共用的 Data（数据库），
// notice.go 的 noticeRepo 实现 biz.NoticeRepo，读写表 subscriptions、notifications、notice_outbox。
//
// 仓储收发业务对象 biz.Subscription、biz.Notification、biz.OutboxEntry；表的一行 subscriptionRecord、
// notificationRecord、outboxRecord 只在本包里用，toBiz 只换形状，时间在这里填。要对着库里的数据才能判断的规则
// （读者和图书是否存在、已经在等就不再订阅、通知按 (event_id, reader_id) 去重）在这里的事务里判断，
// 新订阅的状态（等待中）也在建订阅的事务里填。
//
// 表在应用的默认库里（config/config.yaml 的 database.default.default），和 book、lending 的表同一个库：
// 发件箱在还书的事务里写（AddOutbox 收 lending 模块的事务）。
// 每次读写从 Data 的 db.WithContext(ctx) 开始，带上调用方的 ctx：请求取消、超时时查询跟着停下。
// 几条语句要么都成功、要么都不做时放进一个事务：
//
//	err := r.data.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
//		// 回调里只用 tx 读写；返回错误或 panic 时回滚，否则提交
//		return nil
//	})
package data
