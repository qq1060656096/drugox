// Package biz 是可借提醒的业务层（对应 Kratos 的 biz）：业务对象、错误、存取接口 NoticeRepo 和业务规则 NoticeUsecase。
//
// 提醒按“至少处理一次、按 (event_id, reader_id) 去重”设计：还书事件可能因为重复投递、重试、
// 重放死信被处理多次，每位读者对同一个事件只会有一条通知；发送失败的读者在下一次处理时补发，已经发过的跳过。
package biz
