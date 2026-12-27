// Package service 是租户模块的应用层：各入口共用的输入和输出类型，调用 biz 的用例。
// 这一层用 iscope 指定用库和事务边界，校验和业务规则都在 biz 里。
//
// RegisterService 注册租户，给 HTTP 接口用；DatabaseService 登记业务库，给命令行用。
// 别的模块查租户不经过这里，用 tenants.NewUsecase。
package service
