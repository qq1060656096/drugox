// Package service 是借阅的应用层（对应 Kratos 的 service）：各入口共用的请求和返回类型，校验请求，调用 biz.LendingUsecase。
// 命名照 Kratos 用 proto 生成的服务：方法是动词加实体名，如 BorrowBook，收 *BorrowBookRequest、
// 返回 *BorrowBookReply；嵌入的 Reader、Loan、Policy 在 JSON 里平铺。
package service
