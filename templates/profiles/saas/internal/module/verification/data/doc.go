// Package data 是验证码模块的数据层。仓储用 idb.Public.DB 从 ctx 取公共库。
// code.go 的 codeRepo 实现 biz.CodeRepo，读写公共库的表 verification_code，以及记着每个号最近一次什么时候发的表 verification_contact。
//
// 仓储收发业务对象 biz.Code；表的一行 record、contactRecord 只在本包里用，toRecord、toBiz 只换形状。时间都由 biz 给。
//
// 数据不分租户。
//
// 注册服务通过 biz.CodeUsecase.ConsumeCode 在注册事务中用掉验证码。
package data
