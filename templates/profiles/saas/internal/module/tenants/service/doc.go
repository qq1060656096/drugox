// Package service 是租户模块的应用层：各入口共用的输入和输出类型，调用 biz 的用例。
// 这一层透传入口的上下文，用 idb 控制事务边界，校验和业务规则都在 biz 里。
//
// RegisterService 在同一个公共库事务内消费验证码，创建租户、账号、管理员角色和员工资料。
// DatabaseService 登记业务库，给命令行用。
// 别的模块查租户不经过这里，用 tenants.NewUsecase。
package service
