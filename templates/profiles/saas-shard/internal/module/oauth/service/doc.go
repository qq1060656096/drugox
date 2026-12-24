// Package service 是登录模块的应用层：各入口共用的输入和输出类型，调用 biz.TokenUsecase。
// 这一层只转换类型：把 Input 拼成 biz 的 Params，把结果转成 Output。校验、分登录还是续期和业务规则都在 biz 里。
//
// 它不知道是谁在调用，所以不引用 net/http、mhttpx、cobra。返回的错误：
//
//	*mvalid.Error                   少了必填的项
//	biz.ErrUnsupportedGrantType     grant_type 不认识
//	biz.ErrInvalidCredentials 等    登录、续期不成，见 biz 里的错误
//	其他错误                        原样返回（如数据库故障）
package service
