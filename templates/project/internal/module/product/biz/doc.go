//drugox:file crud

// Package biz 是本模块的业务层（对应 Kratos 的 biz）：领域对象 Product、存取接口 ProductRepo 和业务规则 ProductUsecase。
//
// 它不依赖 HTTP、数据库和缓存：ProductRepo 由 data 包实现，service 包把请求转成 Product 后调用 ProductUsecase。
// 单元测试把 ProductRepo 换成 biztest 包里的内存实现。
package biz
