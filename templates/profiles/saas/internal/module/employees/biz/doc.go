// Package biz 是员工模块的业务层：业务对象 Employee 和造它的工厂 NewEmployee、各方法的参数（如 CreateEmployeeParams）、
// 存取接口 EmployeeRepo 和业务规则 EmployeeUsecase。不依赖 HTTP 和数据库。
//
// EmployeeUsecase 的方法收 Params、返回业务对象。校验和整理（手机号、邮箱、登录名）都在这里：规则写在 Params 的
// validate 标签上，标签写不了的在代码里检查，没通过时返回 *mvalid.Error；业务对象不带标签，新员工只用 NewEmployee 造。
//
// EmployeeRepo 只存取员工资料。EmployeeService 调用其他模块的用例查询账号和角色，
// 由 CheckOperator 和 Employee.CheckChange 判断操作权限。
package biz
