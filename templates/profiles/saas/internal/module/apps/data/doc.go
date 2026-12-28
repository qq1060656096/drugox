// Package data 是应用模块的数据层。仓储用 idb.Public.DB 从 ctx 取公共库。app.go 的 appRepo 实现 biz.AppRepo，
// 读写表 app 和 app_dependency；subscription.go 的 subscriptionRepo 实现 biz.SubscriptionRepo，读写表 tenant_app。
//
// app、app_dependency 是平台的数据，所有租户看到同一份；tenant_app 按 tenant_id 分租户，读写它都从 rows 开始。
// 仓储收发业务对象；表的一行 appRecord、dependencyRecord、subscriptionRecord 只在本包里用。时间由 biz 给，这里不填。
package data
