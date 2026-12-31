// Package iauth 是登录用的计算：算和验密码的哈希，签和验 access token，生成 refresh token。
// 注册（tenants 模块）、登录和鉴权（oauth 模块）都用它。它只做计算：不连库，不读配置，不翻译。
//
//	密码            HashPassword、CheckPassword 用 Argon2id 算和验哈希，也能验证旧的 bcrypt 哈希；PasswordProblem 检查密码合不合格，
//	                只返回是哪一种不合格，给人看的句子由调用它的模块用 mlang.T 说。
//	access token    TokenSigner 签发和验 JWT（HS256 签名），验的时候不查表。
//	refresh token   NewRefreshToken 生成随机字符串，库里只存 HashRefreshToken 算出来的哈希。
//
// 凭证的业务时间由调用方传进来（参数 now）。登录调度单独测量耗时，不参与凭证时间判断。
// 每次登录开一条链，之后的续期都在这条链上；链的编号（ULID）由 oauth 模块生成，本包只把它原样写进 access token。
//
// 包名里的 i 表示 infra：项目自己的基础库都放在 internal/infra/，包名以 i 开头。
package iauth
