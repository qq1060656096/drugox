// Package service 是可借提醒的应用层（对应 Kratos 的 service）：订阅和查询、发件箱发送（FlushOutbox）、
// 处理可借消息（HandleBookAvailable）和还书钩子（ReturnHook），业务规则在 biz.NoticeUsecase 里。
// 命名照 Kratos 用 proto 生成的服务：方法是动词加实体名，如 CreateSubscription，收 *CreateSubscriptionRequest、
// 返回 *CreateSubscriptionReply；嵌入的 Subscription 在 JSON 里平铺。
package service
