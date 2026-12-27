# mscope

`mscope` 包管理一次调用中的数据库访问作用域：上层把这次调用能用的数据库按名字放进一个 `Scope`，下层按名字取，不用知道库在哪个连接上、是怎么选出来的。

```go
import "github.com/qq1060656096/drugox/mscope"
```

## 特点

- **只是个容器**：不打开、不归还连接，不切库；放进去的 `*gorm.DB` 是什么，取出来就是什么。
- **不管怎么选库**：按租户、按地区或按别的规则都可以，选库的代码在业务里，本包不知道有租户。
- **不会悄悄换库**：没有放进去的名字直接报错，不会回落到别的库；同一个名字不能放两次。

## 快速开始

```go
// 上层：选好库，放进作用域
s := mscope.New()
err := s.Add("default", mscope.Target{Group: "default", Conn: "default"}, m.MustDefault().WithContext(ctx))
if err != nil {
	return err
}

// 下层：按名字取
db, err := s.DB("default")
if err != nil {
	return err
}
err = db.First(&order, id).Error
```

`m` 是 [mdb](../mdb/README.md) 的 `*mdb.Manager`。名字由业务定，只要上下层一致；建议和 `mdb` 的分组同名。

`Target` 记着这个库的位置（分组、连接、库名），可以用来写日志、排查问题。它就是 `mdb.Target`，`Manager.Targets` 返回的可以直接传给 `Add`。`Add` 只是记下它，不检查 `*gorm.DB` 是不是真的连着这个库。

## 和切库一起用

用 `mdb` 的 `Use` 切库时，回调的 `tx` 只在回调里有效，所以 `Scope` 在回调里创建，也只在回调里用：

```go
target := mscope.Target{Group: "business", Conn: "cluster_1", Database: "shop_1"}
err := m.Use(ctx, target.Group, target.Database, func(tx *gorm.DB) error {
	s := mscope.New()
	if err := s.Add("business", target, tx); err != nil {
		return err
	}
	return createOrder(s)
})
```

- 不要把 `Scope` 和从它取出的库带出创建它的那次调用，也不要给几个请求共用一个 `Scope`。
- 回调期间一直占着一个连接，不要在里面做慢操作，见 [mdb：多租户](../mdb/README.md#多租户)。
- 先把库都 `Add` 完，再交出去用：`Add` 不能和其他方法同时调用；不再 `Add` 之后，`Has`、`DB`、`Target` 可以并发调用。

## 不做的事

| 事情 | 由谁负责 |
| --- | --- |
| 决定用哪个库，如租户在哪个业务库 | 业务，在创建 `Scope` 之前选好 |
| 打开、借出、归还连接，切库 | [mdb](../mdb/README.md) |
| 开事务 | 业务，在取出的 `*gorm.DB` 上开；不同的库不能放在同一个事务里 |

## 错误处理

| 错误 | 场景 |
| --- | --- |
| `ErrDatabaseNotFound` | `DB`、`Target` 取的名字没有放进作用域 |
| `ErrDuplicateDatabase` | `Add` 的名字已经放过，原来的不变 |
| `ErrInvalidDatabase` | `Add` 的名字为空，或者 `*gorm.DB` 为 nil |

都用 `errors.Is` 判断，错误文本里带着名字，如 `mscope: database not found: "business"`。

## API 一览

| 名称 | 说明 |
| --- | --- |
| `New()` | 创建一个空的 `Scope` |
| `(*Scope) Add(name, target, db)` | 放进一个库 |
| `(*Scope) Has(name)` | 有没有这个库 |
| `(*Scope) DB(name)` | 取出库的 `*gorm.DB` |
| `(*Scope) Target(name)` | 取出库的位置 |
| `Target` | 库的位置，`mdb.Target` 的别名 |
| `ErrDatabaseNotFound`、`ErrDuplicateDatabase`、`ErrInvalidDatabase` | 见[错误处理](#错误处理) |

完整文档：

```bash
go doc -all github.com/qq1060656096/drugox/mscope
```

## 测试

```bash
go test ./mscope/...
```

`example_test.go` 里带 `// Output:` 的例子会作为测试运行。测试自己的下层代码时，把测试库放进一个 `Scope` 传进去就行。
