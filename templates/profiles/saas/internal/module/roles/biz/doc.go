// Package biz 是角色模块的业务层：业务对象 Role 和造自定义角色的工厂 NewRole、各方法的参数（如 CreateRoleParams）、
// 存取接口 RoleRepo 和业务规则 RoleUsecase。不依赖 HTTP 和数据库。
//
// RoleUsecase 的方法收 Params、返回业务对象。校验、整理（如编码转小写）、默认值都在这里：规则写在 Params 的
// validate 标签上，标签写不了的（编码能用的字符、保留字）另外检查，没通过时返回 *mvalid.Error。
// 系统角色的名字不存库，也在这里按请求的语言填上。
//
// 角色管理按 ctx 中的租户读写。注册租户和修改账号角色分配时，调用方传入租户 ID。
// 单元测试把 RoleRepo 换成 biztest 包里的内存实现。
package biz
