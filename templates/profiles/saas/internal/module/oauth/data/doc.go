// Package data 是登录模块的数据层：data.go 里是本模块仓储共用的 Data（公共库），
// refresh_token.go 的 refreshTokenRepo 实现 biz.RefreshTokenRepo，读写公共库的表 tenant_refresh_token。
//
// 仓储收发业务对象 biz.RefreshToken；表的一行 record 只在本包里用，toRecord、toBiz 只换形状。时间都由 biz 给。
//
// 续期和退出时还没有当前租户，只凭 token 本身找那一行，找到了才知道是哪家的，所以不按租户过滤，
// 直接用应用的默认库 a.DB.MustDefault()，不经过 idb。
// 每次读写从 Data 的 db.WithContext(ctx) 开始，带上调用方的 ctx：请求取消、超时时查询跟着停下。
//
// 账号和租户不在这里查：表归 account、tenants 模块管，biz 用它们的业务规则找。
package data
