// Package service 是导入的应用层（对应 Kratos 的 service）：ImportBooks 收 *ImportBooksInput，把一批图书发到队列，
// 返回 *ImportBooksOutput；HandleBookImport 处理一条导入消息里的图书，用 book 模块的 biz.BookUsecase 校验和登记。
//
// 本模块没有自己的表，没有 biz、data 层，所以批次大小（1~100 本）在这里校验；图书本身的校验在 book 模块的 biz 里。
package service
