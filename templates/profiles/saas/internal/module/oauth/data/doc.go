// Package data 是登录模块的数据层。仓储用 idb.Public.DB 从 ctx 取公共库。
// refresh_token.go 的 refreshTokenRepo 实现 biz.RefreshTokenRepo 和 biz.SessionRepo，读写公共库的表 tenant_refresh_token。
//
// 仓储收发业务对象 biz.RefreshToken；表的一行 record 只在本包里用，toRecord、toBiz 只换形状。时间都由 biz 给。
//
// 续期和退出时还没有当前租户，只凭 token 本身找那一行，找到了才知道是哪家的，所以不按租户过滤。
//
// 账号和租户不在这里查：表归 account、tenants 模块管，service 调用相应模块的用例查询。
package data
