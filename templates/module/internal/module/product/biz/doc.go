//drugox:file crud

// Package biz 是本模块的业务层（对应 Kratos 的 biz）：业务对象 Product 和造它的工厂 NewProduct、各方法的参数
// （如 CreateProductParams）、存取接口 ProductRepo 和业务规则 ProductUsecase。
//
// ProductUsecase 的方法收 Params、返回业务对象。校验、整理（如去空白）、默认值都在这里：规则写在 Params 的
// validate 标签上，没通过时返回 *mvalid.Error；业务对象不带标签，新的记录只用 NewProduct 造。
//
// 它不依赖 HTTP 和数据库：ProductRepo 由 data 包实现，service 包把 Input 转成 Params 后调用 ProductUsecase。
// 单元测试把 ProductRepo 换成 biztest 包里的内存实现。
package biz
