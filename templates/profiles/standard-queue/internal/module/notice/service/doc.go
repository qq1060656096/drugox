// Package service 是可借提醒的应用层（对应 Kratos 的 service）：各入口共用的输入和输出类型，订阅和查询、
// 发件箱发送（FlushOutbox）、处理可借消息（HandleBookAvailable）和还书钩子（ReturnHook），业务规则在 biz.NoticeUsecase 里。
// 方法是动词加实体名，如 CreateSubscription，收 *CreateSubscriptionInput、返回 *CreateSubscriptionOutput
// （嵌入的 SubscriptionOutput 在 JSON 里平铺）；只需要一个 ID 的方法直接收 id，如 ListSubscription(ctx, bookID)。
//
// 订阅和查询只做转换：把输入拼成 biz 的参数（如 biz.CreateSubscriptionParams），把业务对象 biz.Subscription、
// biz.Notification、biz.OutboxEntry 转成 SubscriptionOutput、NotificationOutput、OutboxEntryOutput，校验在 biz 里。
// 例外是队列里的消息：消息的类型 BookAvailableEvent 和对它的校验在这一层（HandleBookAvailable）。
package service
