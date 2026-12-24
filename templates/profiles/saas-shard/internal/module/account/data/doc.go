// Package data 是账号模块的数据层：读写公共库的表 tenant_account，实现 biz 定义的存取接口。
// 各个租户的账号在同一张表里，每条读写都按 ctx 里的租户过滤 tenant_id。
//
// 现在只有架子，还没有代码。
package data
