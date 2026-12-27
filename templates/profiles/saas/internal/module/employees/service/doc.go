// Package service 是员工模块的应用层：定义各入口共用的输入和输出类型（Input、Output），把 Input 转成 biz 的 Params
// 调用 biz.EmployeeUsecase，再把返回的业务对象转成 Output。这一层用 iscope 指定用库和事务边界，校验和业务规则都在 biz。
//
// 它不知道是谁在调用，所以不引用 net/http、mhttpx、cobra。返回的错误：
//
//	*mvalid.Error             输入没通过 biz 的校验，Fields 是每个字段的错误，提示语已用 ctx 里的语言翻译
//	biz.ErrNotFound           当前租户没有这个员工
//	biz.ErrLoginNameTaken     登录名已经被用了
//	biz.ErrCannotChangeSelf   停用、删除、改角色的对象是操作人自己
//	biz.ErrAdminRequired      操作人不是管理员，或者账号停用了
//	biz.ErrRoleNotFound       要分的角色里有当前租户没有的
//	其他错误                  原样返回（如数据库故障、ctx 里没有租户）
package service
