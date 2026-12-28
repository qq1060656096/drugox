// Package biz 是借阅的业务层（对应 Kratos 的 biz）：业务对象 Reader、Loan、Policy 和造读者的工厂 NewReader、
// 各方法的参数（CreateReaderParams 等）、错误、存取接口 LendingRepo 和业务规则 LendingUsecase。
// 校验、整理和默认值都在这一层。不依赖 HTTP 和数据库。
// 借书和还书的规则要和库存一起原子地检查和修改，由 service 开启事务，data 用同一事务读写。可借册数用带条件的 UPDATE 减 1，
// 读者借阅数也用带条件的 UPDATE 加 1，两个请求同时借最后一册时只有一个成功；中途失败时库存、读者和借阅记录一起回滚。
package biz
