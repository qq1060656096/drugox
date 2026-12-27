// Package biz 是登录模块的业务层：业务对象 RefreshToken 和造它的工厂 NewRefreshToken、参数 IssueTokenParams 和 RevokeParams、
// 存取接口 RefreshTokenRepo，以及业务规则 TokenUsecase（用密码登录、用 refresh token 续期、退出）和
// AuthUsecase（鉴权：验 access token，看租户和账号还能不能用，返回 Identity）。
//
// 校验、整理登录名，以及先验密码再看状态、旧的 refresh token 过了宽限期又拿来用就作废整条链这些规则都在这一层。
// 服务调用账号和租户用例查询当前状态，再交给本包的用例判断。SessionUsecase 负责按账号撤销登录。
package biz
