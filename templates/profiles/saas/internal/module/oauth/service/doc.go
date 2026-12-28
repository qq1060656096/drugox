// Package service 是登录模块的应用层：各入口共用的输入和输出类型，登录、续期、退出调用 biz.TokenUsecase，鉴权调用 biz.AuthUsecase。
// 这一层透传入口的上下文，用 idb 控制事务边界。把 Input 拼成 biz 的 Params，把结果转成 Output。根据授权方式调用账号和租户用例，校验和签发凭证由 biz 负责。
//
// 它不知道是谁在调用，所以不引用 net/http、mhttpx、cobra。返回的错误：
//
//	*mvalid.Error                   少了必填的项
//	biz.ErrUnsupportedGrantType     grant_type 不认识
//	biz.ErrInvalidCredentials 等    登录、续期不成，见 biz 里的错误
//	biz.ErrAccessTokenInvalid 等    鉴权没通过，见 biz.AuthUsecase
//	其他错误                        原样返回（如数据库故障）
package service
