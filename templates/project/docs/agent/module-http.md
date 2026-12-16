# 给已有模块加 HTTP 接口

适用于：模块还没有 HTTP 接口，或者要给模块里的某个资源加接口。先读 [module-reference.md](module-reference.md) 的公共步骤，下面只写这项功能特有的部分。

## 生成参照

```bash
go tool drugox module new order_ref --no-register [租户参数]
```

## 移过来的部分

| 参照里 | 放到目标模块 |
| --- | --- |
| `entry/http.go`：`HTTP`、`NewHTTP`、`Routes` 和各个处理函数，`parseID`、`queryInt`、`httpError` | `entry/http.go`；目标已经有给别的资源的 `http.go` 时放进 `entry/<实体>_http.go`，类型和函数加上实体名（`OrderHTTP`、`NewOrderHTTP`），已有的 `parseID`、`queryInt`、`httpError` 直接复用 |
| `entry/http_test.go` 的用例 | `entry/http_test.go`（或 `<实体>_http_test.go`） |
| `module.go` 的 `Routes: func(r chi.Router, _ *app.App) { entry.NewHTTP(svc).Routes(r) }` | `module.go` 的 `app.Module`；已经有 `Routes` 时在里面加一行 |

- 只要用户要的接口：只加查询时只移 `list`、`get` 和它们的路由。
- 接口调用的 `service` 方法目标没有时，照参照的 `service`、`biz`、`data` 补上，命名照 Kratos：`CreateOrder(ctx, *CreateOrderRequest) (*CreateOrderReply, error)`。
- 路由的路径用表名的复数（`/orders`），和模块里其他接口的风格一致；改路由前先确认没有和其他模块的路由重复。
- 请求体只用 `mhttpx.ReadJSON` 解码，校验写在 `service` 的请求类型的 `validate` 标签里，不写在入口里。
- `httpError` 把 `biz.ErrNotFound` 转成 404、`bizdb.ErrUnknownTenant` 转成 400；目标的 `biz` 包要有 `ErrNotFound`，没有时照参照加上。
- 分租户的模块不用在接口里处理租户：应用的中间件已经把请求头 `x-tenant-id` 放进 ctx。

## 按业务写的部分

- 接口的字段：请求和返回类型用目标实体的真实字段。
- 权限：模板没有登录和授权，要限制谁能调用时问用户用什么方式。

## 检查

`make check`；再 `make run`，在另一个终端用 `curl localhost:8080/orders` 试一下（分租户时带上 `-H 'x-tenant-id: a'`）。
