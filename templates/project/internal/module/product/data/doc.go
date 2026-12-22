//drugox:file crud

// Package data 是本模块的数据层（对应 Kratos 的 data）：data.go 里是本模块各个仓储共用的 Data（业务库和缓存），
// 其他文件各放一个仓储，实现 biz 里的存取接口，如 product.go 的 productRepo 实现 biz.ProductRepo。
//
// 每次读写都通过 DB.Use 在业务库上执行，用哪个库由 Tenancy 决定，见 internal/infra/bizdb。
// 缓存的 bin 也随 Tenancy：分租户时按租户隔离，key 里自动带上租户 ID。
// 读写缓存放在 Use 的回调外面：回调期间占着一个数据库连接，不要在里面做慢操作。
package data
