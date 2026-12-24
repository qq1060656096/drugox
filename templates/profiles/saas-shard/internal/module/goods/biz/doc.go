// Package biz 是商品模块的业务层：业务对象 Goods 和造它的工厂 NewGoods、各方法的参数（如 CreateGoodsParams）、
// 存取接口 GoodsRepo 和业务规则 GoodsUsecase。不依赖 HTTP 和数据库。
//
// GoodsUsecase 的方法收 Params、返回业务对象。校验、整理（如去空白）、默认值都在这里：规则写在 Params 的
// validate 标签上，没通过时返回 *mvalid.Error；业务对象不带标签，新的商品只用 NewGoods 造。
// 创建时间、修改时间也由这里的时钟给，测试用 WithClock 换掉它。
//
// 这一层不管租户：GoodsRepo 只存取 ctx 里那家租户的商品，别家的商品对它来说就是不存在。
// 单元测试把 GoodsRepo 换成 biztest 包里的内存实现。
package biz
