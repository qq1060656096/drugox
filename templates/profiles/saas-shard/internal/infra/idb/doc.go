// Package idb 是分租户的模块访问数据库的入口：按 ctx 里的租户选库。
//
// 数据库有两种：公共库只有一个，是配置里的 database.default.default，租户、账号这些表在里面；
// 业务库有好几个、结构都一样，在 database.business 分组里，一个业务库里放好几家租户。
// 租户在哪个业务库记在公共库的 tenant.db_name，本包查到它再切到那个库。
//
// 本包只选库，不替查询加条件：表里有 tenant_id 的，模块自己按它过滤。
// 租户由鉴权中间件从 token 里取出来放进 ctx，不从请求头来。
//
// 包名里的 i 表示 infra：项目自己的基础库都放在 internal/infra/，包名以 i 开头。
//
// 现在只有架子，还没有代码。
package idb
