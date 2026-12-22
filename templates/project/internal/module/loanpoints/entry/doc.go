// Package entry 是还书加分模块的入口层，只有 consumer.go：解码老系统的还书消息，交给 service.PointService
// 调用积分接口，错误转成重试或进死信。
//
// 入口只做格式转换，只调用 service。
package entry
