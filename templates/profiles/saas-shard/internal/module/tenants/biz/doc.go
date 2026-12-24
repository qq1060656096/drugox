// Package biz 是租户模块的业务层：查租户、租户能不能用（停用、到期）、业务库怎么登记、哪些库收新租户，
// 以及存取它们的接口 TenantRepo、DatabaseRepo。不依赖 HTTP 和数据库，存取接口由 data 包实现。
//
// 注册租户、给新租户分业务库还没写。
package biz
