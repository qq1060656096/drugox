// Package data 是登录模块的数据层：读写公共库的表 tenant_refresh_token，实现 biz 定义的存取接口。
// 续期和退出时还没有当前租户，只凭 token 本身找那一行，所以不按租户过滤，直接用应用的默认库 a.DB.MustDefault()。
//
// 现在只有架子，还没有代码。
package data
