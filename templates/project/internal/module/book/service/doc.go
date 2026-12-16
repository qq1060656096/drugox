// Package service 是馆藏的应用层（对应 Kratos 的 service）：各入口共用的请求和返回类型，调用 biz.BookUsecase。
// 命名照 Kratos 用 proto 生成的服务：方法是动词加实体名，如 RegisterBook，收 *RegisterBookRequest、
// 返回 *RegisterBookReply；嵌入的 Book 在 JSON 里平铺。
//
// 修改和分页的请求在这里校验；登记的规范化和校验在 biz.BookUsecase 里，导入模块也用它。
// 返回的错误：*mvalid.Error（请求不合法）、*biz.DuplicateError（ISBN 已登记）、biz.ErrNotFound、
// biz.ErrOnLoan、bizdb.ErrUnknownTenant（分租户时认不出租户），其他错误原样返回。
package service
