// Package data 是验证码模块的数据层：读写公共库的表 verification_code，实现 biz 定义的存取接口。
// 数据不分租户，直接用应用的默认库 a.DB.MustDefault()。
//
// 现在只有架子，还没有代码。
package data
