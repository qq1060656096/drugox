---
id: ch16
title: 在真实数据库上验证，做全量检查
part: 6
depends_on: [ch15]
status: done
touches:
  - templates/profiles/saas-shard/**
  - cmd/drugox/e2e_saas_shard_test.go
verify:
  - 'test -z "$(gofmt -l . | grep -v "^\.claude/")"'
  - 'go vet ./...'
  - 'go test -race -count=1 ./...'
  - 'test -n "$IDB_TEST_MYSQL_DSN" && go test -count=1 -tags drugox_mysql ./templates/profiles/saas-shard/...'
  - 'test -n "$IDB_TEST_POSTGRES_DSN" && go test -count=1 -tags drugox_postgres ./templates/profiles/saas-shard/...'
  - 'test -n "$IDB_TEST_SQLSERVER_DSN" && go test -count=1 -tags drugox_sqlserver ./templates/profiles/saas-shard/...'
  - 'test -n "$IDB_TEST_ORACLE_DSN" && go test -count=1 -tags drugox_oracle ./templates/profiles/saas-shard/...'
  - 'go test -tags e2e -count=1 -timeout 30m ./cmd/drugox/'
---

## 目标

五种数据库都真的跑过：建表、注册、登录、商品、并发。整个仓库的检查全部通过。

## 背景

- 前面各章只在 SQLite 上跑过测试，另外四种只编译过。没设 `IDB_TEST_<数据库>_DSN` 时连库的测试会跳过，跳过不算通过。
- 每个测试自己建库、删库（PostgreSQL 是 schema，Oracle 是用户）。DSN 的写法和要的权限见 `templates/profiles/saas-shard/internal/infra/idbtest/doc.go`。
- 数据库用 Docker 起。写计划时本机已有镜像 `mysql:8.4`、`postgres:17-alpine`、`mcr.microsoft.com/mssql/server:2022-latest`、`gvenzl/oracle-free:23-slim-faststart`。本机还有别的项目的容器在跑，占着 13306、13307、13308、5432、16379、9092 等端口：另起自己的容器，换别的端口，不要停、不要连别人的。用户已同意：在本机起自己的临时容器、在里面建库删库，跑完删掉。
- Oracle 的驱动运行时要 Oracle Instant Client。写计划时本机没找到。
- 容易出问题的地方：

  | 数据库 | 看什么 |
  |---|---|
  | PostgreSQL | 事务里有一句出错，后面的都会失败 |
  | SQL Server | 可以为空的唯一键；同时读写时的等待和死锁 |
  | Oracle | 空字符串读回来是 NULL；`uk_tenant_type_verified_contact` 的函数索引；库名转成大写 |
  | MySQL | 时区：存进去和读回来是同一时刻；并发注册的死锁 |
  | MySQL、SQL Server | 自己填的编号用全角的 `ＧＳ０００００５` 能不能绕过“不许是 `GS` 加数字”，和系统发的 `GS000005` 相撞。只查清楚、告诉用户，规则要不要改由用户定 |

## 步骤

- [x] 16.1 起四个临时容器，设好四个 DSN，用 verify 里带标签的命令各跑一遍，加 `-v` 确认没有 `SKIP`。
- [x] 16.2 没有 Oracle Instant Client 时，从 Oracle 官网下载，放在临时目录里用，不装进系统，用户已同意。用不了就告诉用户 Oracle 没有验证，这一章不能标成做完。
- [x] 16.3 四种数据库各生成一个项目，用 `.env` 换掉端口，`make up`、`make init`、启动，照项目 README 的“示例”走一遍：注册三个商家、登录、商品隔离。
- [x] 16.4 每种数据库上，同时注册 20 个不同的手机号，重复几轮。都应该成功、编号不重复。再单独跑一组自己填租户编号的：这种注册不在 `tenant_code` 那一行排队，MySQL 上更容易死锁。报死锁时，在 `tenants/data/register.go` 把整个事务重做，最多 3 次，并给这种数据库的错误加测试。
  - 实际做法：MySQL 上自己填编号的一组真的死锁（500 次只成功 25 次）。只重做 3 次仍然只成功 79 次，所以没有加重做，改成消除原因：
    建账号号段前先不加锁地查有没有（`isequence.Defined`），改完 500 次全部成功。
- [x] 16.5 修掉发现的问题，每个都补上能重现它的测试，再从 16.1 重跑。
- [x] 16.6 跑全量检查，删掉自己起的容器和临时项目。
- [x] 16.7 告诉用户：每种数据库跑了什么、结果如何、哪些没验证到。

## 不要做

- 不为了让测试通过而跳过它、放宽断言。
- 不改 `mdb`、`mmigrate`、`app` 等框架包：问题出在那里就停下来告诉用户。
- 不提交、不推送，等用户说。

## 怎么算做完

- 四条带标签的命令都是真的连了库、没有跳过。
- `go vet`、`go test -race ./...`：整个仓库没有被弄坏。
- 端到端测试：全部 profile 都能生成、能跑。
