---
id: ch06
title: 写 isequence：发号
part: 2
depends_on: [ch02]
status: done
touches:
  - templates/profiles/saas-shard/internal/infra/isequence/**
verify:
  - 'test -z "$(gofmt -l templates/profiles/saas-shard)"'
  - 'go vet ./templates/profiles/saas-shard/internal/infra/isequence/'
  - 'go test -race -count=1 ./templates/profiles/saas-shard/internal/infra/isequence/'
---

## 目标

在业务的事务里领下一个编号，如 `GS000001`、`00000001`。同时来领不会重号，事务回滚时号退回去，五种数据库都能用。

## 背景

- 表 `sequence` 由第 2 章的迁移建好（`templates/profiles/saas-shard/migrations/default/000001_…create_sequence…`）：主键 `(tenant_id, name)`，列有 `prefix`、`separator_char`、`current_value`、`pad_width`、`created_at`、`updated_at`。号段 `(0, 'tenant_code')` 已经在里面。
- Oracle 把空字符串存成 NULL，所以 `prefix`、`separator_char` 读出来可能是 NULL，当成空串。
- 另一个仓库的同名包（`drugate` 的 `internal/infra/sequence`）调 MySQL 的函数，不能照搬，这里重写。
- 用到的两个号段：`tenant_code`（租户 0，全平台共用）、`account_code`（每家租户各数各的，没有前缀，8 位）。
- 测试用 `internal/infra/idbtest` 的 `Open` 建临时库，它会执行 `default` 分组的迁移。

## 步骤

- [x] 6.1 `isequence.go`：
  - 常量 `TenantCode = "tenant_code"`、`AccountCode = "account_code"`；
  - `Define(tx *gorm.DB, r Rule, now time.Time) error`：插入一个号段，从 0 开始；`Rule` 有租户 id、名字、前缀、分隔符、位数；
  - `Next(tx *gorm.DB, tenantID uint64, name string, now time.Time) (string, error)`：领下一个；
  - `ErrNotDefined`：没有这个号段。
- [x] 6.2 `Next` 的做法：先执行 `UPDATE sequence SET current_value = current_value + 1, updated_at = ? WHERE tenant_id = ? AND name = ?`，没改到行就返回 `ErrNotDefined`；再在同一个事务里读出这一行，拼成“前缀 + 分隔符 + 补了 0 的序号”。这条 `UPDATE` 会占住这一行直到事务结束，所以不用 `FOR UPDATE`，五种数据库写法一样。
- [x] 6.3 文档注释写明：必须在事务里调；从领号到事务结束别人都领不了同一个号段，所以事务里不做慢的事。
- [x] 6.4 测试：依次领号；两家租户的号段互不影响；事务回滚后再领，拿到同一个号；没有号段时返回 `ErrNotDefined`；超过位数照实写；20 个协程同时各领一个，没有重复、没有空缺。

## 不要做

- 不做日期、周期、批量领号。
- 不自动建号段：建号段是调用方的事。
- 不用 `clause.Locking`、`clause.OnConflict`。

## 怎么算做完

测试通过，包括并发和回滚。真实数据库上的并发在第 16 章再跑一遍。
