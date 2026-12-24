// Package iauth 是登录用的计算：算和验密码的哈希，签和验 access token，生成 refresh token。
// 注册（tenants 模块）、登录和鉴权（oauth 模块）都用它。它只做计算：不连库，不读配置，不翻译。
//
// 包名里的 i 表示 infra：项目自己的基础库都放在 internal/infra/，包名以 i 开头。
//
// 现在只有架子，还没有代码。
package iauth
