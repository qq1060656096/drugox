// Package mscope 管理一次调用中的数据库访问作用域：把这次调用能用的数据库按名字放进一个 Scope 交给下层，
// 下层按名字取，不用知道库在哪个连接上、是怎么选出来的。
//
// Scope 只是个容器。本包不打开、不归还连接，不切库，也不决定用哪个库：
// 谁创建 Scope，谁把选好的库用 Add 放进去。本包也不知道租户，按租户、按地区或按别的规则选库都可以用它。
//
// # 用法
//
//	s := mscope.New()
//	err := s.Add("default", mscope.Target{Group: "default", Conn: "default"}, m.MustDefault().WithContext(ctx))
//	if err != nil {
//		return err
//	}
//
//	db, err := s.DB("default") // 没有放进去的名字返回 ErrDatabaseNotFound
//
// # 库只在它有效的时候能用
//
// Scope 不管放进去的 *gorm.DB 什么时候失效。用 mdb.Manager.Use 切库时，回调的 tx 只在回调里有效，
// 所以 Scope 在回调里创建，也只在回调里用：
//
//	target := mscope.Target{Group: "business", Conn: "cluster_1", Database: "shop_1"}
//	err := m.Use(ctx, target.Group, target.Database, func(tx *gorm.DB) error {
//		s := mscope.New()
//		if err := s.Add("business", target, tx); err != nil {
//			return err
//		}
//		return createOrder(s)
//	})
//
// 不要把 Scope 和从它取出的库带出创建它的那次调用，也不要放在全局变量里、给几个请求共用。
// 回调里的其他规矩见 mdb 的包文档。
//
// # 并发
//
// 先把库都 Add 完，再交出去用。Add 不能和其他方法同时调用；不再 Add 之后，Has、DB、Target 可以并发调用。
// 取出的 *gorm.DB 能不能并发使用，由它自己决定。
package mscope
