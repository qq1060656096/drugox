// Package data 是租户模块的数据层：读写公共库的表 tenant、business_database，实现 biz 定义的存取接口。
// 这两张表记的就是租户和业务库本身，不分租户，直接用应用的默认库 a.DB.MustDefault()。
//
// 现在只有架子，还没有代码。
package data
