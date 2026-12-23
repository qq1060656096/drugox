// Package biz 是借阅的业务层（对应 Kratos 的 biz）：业务对象、错误、存取接口 LendingRepo 和业务规则 LendingUsecase。
// 借书和还书的规则要和库存一起原子地检查和修改，写在 data 包的事务里：可借册数用带条件的 UPDATE 减 1，
// 读者借阅数也用带条件的 UPDATE 加 1，两个请求同时借最后一册时只有一个成功；中途失败时库存、读者和借阅记录一起回滚。
package biz
