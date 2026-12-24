---
id: ch10
title: 写 goods 模块：商品
part: 3
depends_on: []
status: done
touches:
  - templates/profiles/saas-shard/internal/module/goods/**
verify:
  - 'test -z "$(gofmt -l templates/profiles/saas-shard)"'
  - 'go vet ./templates/profiles/saas-shard/internal/module/goods/...'
  - 'go vet -tags drugox_mysql ./templates/profiles/saas-shard/internal/module/goods/... && go vet -tags drugox_oracle ./templates/profiles/saas-shard/internal/module/goods/...'
  - 'go test -race -count=1 ./templates/ ./templates/profiles/saas-shard/internal/module/goods/... ./templates/profiles/saas-shard/cmd/app/'
  - 'test -z "$(grep -n "Routes:" templates/profiles/saas-shard/internal/module/goods/module.go)"'
---

## 目标

商品能新建、查、改、删、分页列出，数据落在当前租户所在的业务库里，同一个库里别家的商品看不到。接口写好但先不挂出去。

## 背景

- 模块目录 `templates/profiles/saas-shard/internal/module/goods/` 已经有第 1 章写的架子，也已注册。叫 `goods` 不叫 `product`：项目的说明教人用 `module new product` 生成模块，会撞名。
- 表 `goods` 在每个业务库里各有一张，列见 `templates/profiles/saas-shard/migrations/business/000001_…`。
- `data` 包声明 `const Tenancy = idb.TenantShards`：`idb` 按 ctx 里的租户选好库，但**同一个库里有好几家租户**，所以每条读写还要自己按 `tenant_id` 过滤。
- 测试用 `internal/infra/idb/idbtest`：`Open` 建一个公共库和两个业务库，`Seed` 放三个租户（1、2 在 `shop_biz_01`，3 在 `shop_biz_02`），`Context(tb, id)` 给出带租户的 ctx。

### 分层的写法（仓库约定，照它写）

- 依赖方向 `entry → service → biz ← data`。每层的包文档只写在 `doc.go`；`biz/<名>.go` 放 `<名>Usecase`，`data/<名>.go` 放 `New<名>Repo`，`service/<名>.go` 放 `<名>Service`，`entry` 按调用方分 `http.go`、`cmd.go`。`TestModuleLayout` 检查这些。
- `service` 收 `<方法名>Input`，返回 `<资源>Output`，只转换类型，一个方法只调一个 usecase 方法。校验、整理、默认值都在 `biz`：收 `<方法名>Params`，返回业务对象，新的业务对象用工厂 `New<资源>` 造。`data` 收发业务对象，表的一行是私有的 `record`。
- 注释用中文，导出的标识符都有以名字开头的注释。错误信息、日志、测试名用英文。给用户看的话用 `mlang.T`，译文写在模块的 `translations/zh-CN.toml`。
- 时间一律 UTC、截到微秒，由 `biz` 的时钟给，测试能换掉它。
- 参考已有的写法：`templates/module/internal/module/product/`（分层）、`templates/profiles/saas/internal/module/book/`（经过 `idb` 读写）。

## 步骤

- [x] 10.1 `biz/goods.go`：业务对象 `Goods`（名字、单价、状态）、工厂 `NewGoods`、`GoodsUsecase` 的增、查、改、删、列。名字去首尾空格后 1 到 128 个字符；单价是整数，单位是分，不小于 0；状态 1 上架、2 下架，不填是上架。分页照 `product` 样板的默认值和上限。
- [x] 10.2 `data/goods.go`：读、改、删、数总数都从 `rows(tx)` 开始，它加上 `tenant_id = 当前租户`；新建时填上 `tenant_id`。`Offset`、`Limit` 的写法照样板。
- [x] 10.3 `service/goods.go`、`entry/http.go`：`POST /goods`、`GET /goods`、`GET /goods/{id}`、`PUT /goods/{id}`、`DELETE /goods/{id}`，状态码和 JSON 的形状照样板。JSON 里用 `goods_id`，不返回 `tenant_id`。
- [x] 10.4 `module.go`：写 `Boot` 组装，**不写 `Routes`**，注释写明等第 13 章加上鉴权再挂。现在挂出去就是没登录也能进。
- [x] 10.5 测试：1 号租户建的商品，2 号（同一个库）和 3 号（别的库）查、改、删都是找不到，列表和总数里也没有；校验规则各一个用例；接口的测试自己把租户放进 ctx。

## 不要做

- 不做库存、规格、图片、分类、搜索。
- 不做命令行。
- 不用缓存。

## 怎么算做完

- `./templates/`：文件组织合规。
- 模块的测试：同库、不同库的租户都互相看不到。
- 最后一条命令：路由确实还没挂。
