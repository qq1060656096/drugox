// Package data 是商品模块的数据层：读写业务库的表 goods，实现 biz 定义的存取接口。
// internal/infra/idb 按 ctx 里的租户选好业务库；一个业务库里有好几家租户，每条读写还要自己按 tenant_id 过滤。
//
// 现在只有架子，还没有代码。
package data
