// Package data 是验证码模块的数据层：data.go 里是本模块仓储共用的 Data（公共库），
// code.go 的 codeRepo 实现 biz.CodeRepo，读写公共库的表 verification_code，以及记着每个号最近一次什么时候发的表 verification_contact。
//
// 仓储收发业务对象 biz.Code；表的一行 record、contactRecord 只在本包里用，toRecord、toBiz 只换形状。时间都由 biz 给。
//
// 数据不分租户，直接用应用的默认库 a.DB.MustDefault()，不经过 idb。
// 每次读写从 Data 的 db.WithContext(ctx) 开始，带上调用方的 ctx：请求取消、超时时查询跟着停下。
//
// 别的模块要在自己的事务里用掉验证码时调用 txn 包，不要直接读写这张表。
package data
