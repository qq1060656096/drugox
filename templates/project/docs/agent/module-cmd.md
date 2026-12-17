# 给已有模块加命令行子命令

适用于：模块还没有命令行入口，或者要给某个资源加子命令（如 `go run ./cmd/app order create`）。先读 [module-reference.md](module-reference.md) 的公共步骤，下面只写这项功能特有的部分。

## 生成参照

```bash
go tool drugox module new order_ref --no-register [租户参数]
```

## 移过来的部分

| 参照里 | 放到目标模块 |
| --- | --- |
| `entry/cmd.go`：`Command` 和 `createCommand`、`getCommand`、`listCommand`，`cmdError`、`printJSON` | `entry/cmd.go`；目标已经有 `Command` 时，把新的子命令加到它下面，已有的 `cmdError`、`printJSON` 直接复用 |
| `entry/cmd_test.go` 的用例 | `entry/cmd_test.go` |
| `module.go` 的 `Commands`：`entry.Command(lctx, func() *service.OrderRefService { return svc })` 和 `bizdb.Flags(lctx, cmd, data.Tenancy)` | `module.go` 的 `app.Module`；已经有 `Commands` 时在它返回的命令里加 |

- 交给命令的是取 service 的函数，不是 service 本身：构造命令时模块还没有 `Boot`，执行命令时才有。
- `bizdb.Flags` 在分租户的模块上给命令加 `--tenant-id`，不分租户时什么都不加；不要删。
- 命令名用模块名（`order`），子命令用动词（`create`、`get`、`list`）；flag 名用英文小写、中划线连接。
- 命令的帮助文字用 `Commands` 传进来的 `lctx` 翻译（`mlang.T(lctx, ...)`，和应用自带命令的帮助同一种语言），自己的错误信息用执行时的 `ctx` 翻译；结果打印成 JSON（`printJSON`），方便脚本解析。
- 命令调用的 `service` 方法目标没有时，照参照的 `service`、`biz`、`data` 补上。

## 按业务写的部分

- 要哪些子命令、各自的参数：问清楚用户要用命令做什么（运维脚本、导入、补数据），只加需要的。

## 检查

改了文字后 `make lang` 并填译文；`make check`；再 `go run ./cmd/app order --help` 看帮助，执行一次子命令（分租户时带 `--tenant-id a`）。
