// Package service 是还书加分的应用层：PointService 调用老系统的积分接口，把接口的结果分成成功、拒绝和失败。
// 它不知道消息来自 Kafka。本模块没有自己的表，没有 biz、data 层。
package service
