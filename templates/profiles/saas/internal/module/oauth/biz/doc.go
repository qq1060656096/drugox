// Package biz 是登录模块的业务层：业务对象 RefreshToken 和造它的工厂 NewRefreshToken、参数 IssueTokenParams 和 RevokeParams、
// 存取接口 RefreshTokenRepo，以及业务规则 TokenUsecase（用密码登录、用 refresh token 续期、退出）和
// AuthUsecase（鉴权：验 access token，看租户和账号还能不能用，返回 Identity）。
//
// 校验、整理登录名，以及先验密码再看状态、旧的 refresh token 过了宽限期又拿来用就作废整条链这些规则都在这一层。
// 它不依赖 HTTP 和数据库：RefreshTokenRepo 由 data 包实现；账号、租户从接口 Accounts、Tenants 找，
// 由 account、tenants 模块的业务规则直接满足。
package biz
