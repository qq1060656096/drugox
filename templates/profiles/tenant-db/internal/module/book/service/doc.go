// Package service 是馆藏的应用层（对应 Kratos 的 service）：各入口共用的输入和输出类型，调用 biz.BookUsecase。
// 方法是动词加实体名，如 RegisterBook，收 *RegisterBookInput、返回 *BookOutput；只需要一个 ID 的方法直接收 id，
// 删除只返回 error。
//
// 登记、修改和删除由本层开启事务，向下传递回调的上下文。
// 本层把输入拼成 biz 的参数（如 biz.RegisterBookParams），把业务对象 biz.Book 转成 BookOutput。
// 校验、整理和默认值都在 biz 里，导入模块也用它。
// 返回的错误：*mvalid.Error（输入不合法）、*biz.DuplicateError（ISBN 已登记）、biz.ErrNotFound、
// biz.ErrOnLoan、idb.ErrUnknownTenant（分租户时认不出租户），其他错误原样返回。
package service
