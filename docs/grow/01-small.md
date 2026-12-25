# 1. 小店开张：一个项目，一个模块

简体中文 | [English](01-small.en.md)

**遇到了什么**：小店要开张，先要有个地方管商品。

装好命令行，生成项目，再生成商品模块，然后启动：

```bash
go install github.com/qq1060656096/drugox/cmd/drugox@0.4.x
drugox new shop
cd shop
drugox module new product
make init
go run ./cmd/app serve
```

`drugox new` 生成一个空项目，`module new` 生成一个模块：一张表，加上增删改查、校验、分页、多语言和测试。

另开一个终端，在 `shop/` 里上架一件商品，再查出来：

```bash
curl -s -H 'Content-Type: application/json' -d '{"name":"Keyboard","description":"Mechanical, 87 keys"}' localhost:8080/products
curl -s localhost:8080/products/1
# {"id":1,"name":"Keyboard","description":"Mechanical, 87 keys","status":"active",...}
```

一行代码没写，增删改查就有了。填错时返回翻译好的提示：

```bash
curl -s -H 'Content-Type: application/json' -d '{"description":"no name"}' localhost:8080/products
# {"type":"about:blank","title":"请求数据校验失败","status":422,...,"errors":[{"field":"name","rule":"required","message":"name 不能为空"}],...}
```

现在的项目只有一个模块 `product`、一个进程，数据在 SQLite 文件 `runtime/app.db` 里。生成的模块有名称、描述、状态三个字段：`status` 是 `active` 表示在卖，`inactive` 表示下架了。

后面每次改完代码，在第一个终端按 Ctrl+C，再运行一次 `go run ./cmd/app serve`。想自动重启，用 `make run`。

下一步：[2. 有了老用户：新旧接口并存](02-versions.md)
