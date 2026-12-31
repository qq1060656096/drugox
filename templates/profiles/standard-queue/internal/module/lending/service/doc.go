// Package service 是借阅的应用层（对应 Kratos 的 service）：各入口共用的输入和输出类型，调用 biz.LendingUsecase。
// 方法是动词加实体名，如 BorrowBook，收 *BorrowBookInput、返回 *LoanOutput；只需要一个 ID 的方法直接收 id，
// 不需要参数的只收 ctx。
//
// 借书和还书由本层开启事务。还书时在事务内用 event.Prepare 执行钩子，提交成功后执行各钩子返回的回调。
// 本层把输入拼成 biz 的参数（如 biz.BorrowBookParams），把业务对象 biz.Reader、biz.Loan、biz.Policy
// 转成 ReaderOutput、LoanOutput、PolicyOutput。校验、整理和默认值都在 biz 里。
// 返回的错误：*mvalid.Error（输入不合法）、biz.ErrReaderNotFound、biz.ErrBookNotFound、biz.ErrLoanNotFound、
// biz.ErrNoCopies、biz.ErrLimitReached、biz.ErrAlreadyReturned、biz.ErrDrill，其他错误原样返回。
package service
