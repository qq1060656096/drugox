---
id: ch03
title: 新写不分租户的 idbtest
part: 2
depends_on: []
status: done
touches:
  - templates/profiles/*/internal/infra/idbtest/**
  - templates/module/internal/infra/idbtest/**
verify:
  - test -z "$(gofmt -l templates)"
  - go build ./...
  - go vet ./templates/...
  - go vet -tags drugox_mysql ./templates/...
  - go vet -tags drugox_postgres ./templates/...
  - go vet -tags drugox_sqlserver ./templates/...
  - go vet -tags drugox_oracle ./templates/...
  - test "$(ls -d templates/profiles/*/internal/infra/idbtest templates/module/internal/infra/idbtest | wc -l | tr -d ' ')" = 7
  - go test -count=1 ./templates/...
---

## 目标

六个 profile 和样板里各多一个包 `internal/infra/idbtest`：给不分租户的模块的测试准备数据库和缓存，不依赖 `internal/infra/idb`。这一章只加这个包，还没有模块用它；原来的 `internal/infra/idb/idbtest` 不动。

## 背景

- 第 1、2 章已做完：profile 是 `empty`、`lite`、`queue`、`standard`、`standard-queue`、`saas`，共享业务库的分组是 `default`，迁移在 `migrations/default/`。
- 现有的 `internal/infra/idb/idbtest`（每个 profile 和样板各一份，内容相同）：
  - `idbtest.go`：`Config(tb, tenancy)`、`Open(tb, tenancy) (*mdb.Manager, *idb.DB)`、`Context`、`WithTenant`、`Cache(tb, tenancy)`，每个函数都收 `idb.Tenancy`。
  - `sqlite.go`、`mysql.go`、`postgres.go`、`sqlserver.go`、`oracle.go`：按构建标签（`drugox_mysql` 等，SQLite 是都不带）各实现一个连库函数 `connConfig`，非 SQLite 的读环境变量 `IDB_TEST_<数据库>_DSN`，没设就跳过测试。
- 后面的章会把非 saas 的模块和样板改成直接收 `*gorm.DB`，它们的测试需要一个不带租户的版本。包名按约定以 `i` 开头（生成项目自己的基础库放 `internal/infra/`，见仓库根目录 `AGENTS.md`）。
- 生成器按项目的数据库对 `//go:build drugox_*` 求值，只复制为真的那个驱动文件并去掉这一行，所以新包的驱动文件照旧的写法分文件。
- 同一个路径的文件在各 profile 和样板里必须一字不差（导入路径里的目录名除外），`templates` 包的 `TestProfilesInSync` 检查。

## 步骤

- [x] 3.1 在 `templates/profiles/lite/internal/infra/idbtest/` 写新包。建议的接口（可以按实现调整，但不要出现租户）：
  - `Open(tb testing.TB) (*mdb.Manager, *gorm.DB)`：建临时库，执行项目 `migrations` 里 `default` 分组的迁移，返回库管理器和 `default.default` 连接；测试结束时关闭。
  - `Cache(tb testing.TB) mcache.Cache`：内存缓存。
  - `Conn(tb testing.TB, name string) mdb.ConnConfig`（或等价的导出函数）：五种数据库各一个文件实现，供 saas 的 `idb/idbtest` 在第 10 章复用。类型名以 `mdb` 包里实际的为准。
  - 环境变量名不变：`IDB_TEST_<数据库>_DSN`。
- [x] 3.2 给包写 `doc.go` 里的包文档和一个自己的测试（SQLite 下能建库、迁移能跑、能读写一行）。
- [x] 3.3 把这个包原样复制到另外五个 profile 和 `templates/module/internal/infra/idbtest/`，只把导入路径里的目录名换掉。
- [x] 3.4 `empty` 没有 `default` 分组的迁移文件，确认 `Open` 在它那里也能用（没有迁移时不报错）。

## 不要做

- 不要改或删 `internal/infra/idb/` 下的任何文件。
- 不要改任何模块的代码或测试去用新包，第 5、6、7 章做。
- 不要改 `templates/profiles_test.go`：新文件七处都有且一样，不需要例外。
- 不要提交、不要推送。

## 怎么算做完

- 七处都有 `internal/infra/idbtest`。
- 四种数据库标签下 `go vet ./templates/...` 通过，说明每个驱动文件都能编译。
- `go test ./templates/...`：新包的测试通过，对照测试认可七份一致。
