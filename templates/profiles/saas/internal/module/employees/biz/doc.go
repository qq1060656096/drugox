// Package biz 是员工模块的业务层：业务对象 Employee 和造它的工厂 NewEmployee、各方法的参数（如 CreateEmployeeParams）、
// 存取接口 EmployeeRepo 和业务规则 EmployeeUsecase。不依赖 HTTP 和数据库。
//
// EmployeeUsecase 的方法收 Params、返回业务对象。校验和整理（手机号、邮箱、登录名）都在这里：规则写在 Params 的
// validate 标签上，标签写不了的在代码里检查，没通过时返回 *mvalid.Error；业务对象不带标签，新员工只用 NewEmployee 造。
// 密码的哈希也在这里算，算得慢，要在保存员工的事务外面算好。
//
// 员工的登录账号、角色归 account、roles 模块管。EmployeeRepo 只存取员工表里的列；账号编号、登录名、账号状态和角色
// 由 EmployeeUsecase 经 Accounts、Roles 两个接口查了填上，复用传入的 ctx。停用、删除、改角色要和账号、角色放在一个
// 事务里，“操作人还得是管理员”“不能对自己做”这两条要对着库里的数据判断，由 EmployeeRepo 在事务里做。
//
// 这一层不管租户：EmployeeRepo、Accounts、Roles 只管 ctx 里那家租户的，别家的员工对它们来说就是不存在。
// 单元测试把它们换成 biztest 包里的内存实现。
package biz
