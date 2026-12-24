---
id: ch07
title: 写 verification 模块：发验证码、验验证码
part: 3
depends_on: []
status: done
touches:
  - templates/profiles/saas-shard/internal/module/verification/**
verify:
  - 'test -z "$(gofmt -l templates/profiles/saas-shard)"'
  - 'go vet ./templates/profiles/saas-shard/internal/module/verification/...'
  - 'go vet -tags drugox_mysql ./templates/profiles/saas-shard/internal/module/verification/... && go vet -tags drugox_oracle ./templates/profiles/saas-shard/internal/module/verification/...'
  - 'go test -race -count=1 ./templates/ ./templates/profiles/saas-shard/internal/module/verification/... ./templates/profiles/saas-shard/cmd/app/'
---

## 目标

`POST /public/sms/send-code` 能给手机号发验证码（这一版打在日志里）。注册时能验它，并在注册的事务里把它用掉。

## 背景

- 模块目录 `templates/profiles/saas-shard/internal/module/verification/` 已经有第 1 章写的架子，也已注册在 `cmd/app/main.go`。
- 表 `verification_code` 在公共库，不分租户：数据层直接用应用的默认库 `a.DB.MustDefault()`，不经过 `idb`。列见 `templates/profiles/saas-shard/migrations/default/000002_…`。
- 手机号用 `internal/infra/icontact` 整理。
- 配置段 `verification.overseas_codes` 已经在 `config/config.yaml.tmpl`：允许发的境外区号，不带加号，空表示只给大陆手机号发。

### 从哪里搬

另一个仓库 `/Users/qc/workspace/dhb/drugate` 的 `0.1.x` 分支有做好的 MySQL 版，用 `git -C /Users/qc/workspace/dhb/drugate show 0.1.x:<路径>` 读，列文件用 `git -C /Users/qc/workspace/dhb/drugate ls-tree -r --name-only 0.1.x <目录>`。只读，不要切那个仓库的分支。

目录 `internal/module/verification/`，含 `biz/biztest`、`txn`。

那边是旧写法（`XxxRequest`、`XxxReply`，校验在 `service`），搬过来要改成下面的约定。

### 分层的写法（仓库约定，照它写）

- 依赖方向 `entry → service → biz ← data`。每层的包文档只写在 `doc.go`；`biz/<名>.go` 放 `<名>Usecase`，`data/<名>.go` 放 `New<名>Repo`，`service/<名>.go` 放 `<名>Service`，`entry` 按调用方分 `http.go`、`cmd.go`。`TestModuleLayout` 检查这些。
- `service` 收 `<方法名>Input`，返回 `<资源>Output`，只转换类型，一个方法只调一个 usecase 方法。校验、整理、默认值都在 `biz`：收 `<方法名>Params`，返回业务对象，新的业务对象用工厂 `New<资源>` 造。`data` 收发业务对象，表的一行是私有的 `record`。
- 注释用中文，导出的标识符都有以名字开头的注释。错误信息、日志、测试名用英文。给用户看的话用 `mlang.T`，译文写在模块的 `translations/zh-CN.toml`。
- 时间一律 UTC、截到微秒，由 `biz` 的时钟给，测试能换掉它。
- 参考已有的写法：`templates/module/internal/module/product/`（分层）、`templates/profiles/saas/internal/module/book/`（经过 `idb` 读写）。

## 规则

- 验证码是 6 位数字，10 分钟过期，库里只存 SHA-256 哈希。
- 同一个号 60 秒只能发一次，不分用途。
- 一条验证码最多错 5 次，第 5 次后就算填对也不认。
- 用途只开放 1（注册租户）。
- 只认这个号、这个用途最新的一条。不对、过期、用掉了、错太多次，都返回同一个错误，不说是哪一种。

## 步骤

- [x] 7.1 `biz/code.go`：`CodeUsecase` 的 `SendCode(ctx, SendCodeParams)` 和 `CheckCode(ctx, mobile, purpose, code) (id, error)`；接口 `CodeRepo`、`Sender` 也写在这个文件（`biz/sender.go` 过不了 `TestModuleLayout`）。手机号、用途、地区不对时返回带字段名的 `*mvalid.Error`。
- [x] 7.2 `CheckCode` 改成五种数据库都行的写法，不用 `FOR UPDATE`：
  1. 取最新一条，已用掉、过期、`fail_count` 到 5 就返回不对；
  2. 先占一次：`fail_count` 加一，条件是没用掉、`fail_count` 小于 5；没改到行就返回不对；
  3. 比哈希，不对就返回；对了再把刚才占的那一次减回去，返回这一条的 id。

  先占再比，同时发来很多次猜测也只有 5 次机会。
- [x] 7.3 `data/code.go`：`NewCodeRepo`，加一和减一都是单独一条带条件的 `UPDATE`。
- [x] 7.4 `sms/log.go`：`NewLog(logger, overseasCodes)` 实现 `biz.Sender`，把验证码打成一条 Info 日志，文字是 `verification code`，属性是 `contact_type`、`contact`、`purpose`、`code`。第 14 章的端到端测试从日志里读它，名字不要改。包文档写明：上线前在这里换成真的短信服务。
- [x] 7.5 `txn/txn.go`：`Consume(tx *gorm.DB, codeID uint64, now time.Time) error`，在调用方的事务里用一条带条件的 `UPDATE` 标成用掉；没改到行返回“验证码不对”。
- [x] 7.6 `service`、`entry/http.go`：请求 `{"mobile": "138 0000 0000", "purpose": 1}`，成功响应 200 和 `{}`；太频繁响应 429，业务错误码 `TOO_MANY_ATTEMPTS`；内容不对响应 422。
- [x] 7.7 `module.go`：组装，导出 `NewUsecase(a *app.App) (*biz.CodeUsecase, error)` 给 `tenants` 用。写译文。
- [x] 7.8 测试：上面每条规则一个；5 次之后填对也不行；同时 20 次填错，`fail_count` 不超过 5；同一条验证码两个事务同时 `Consume`，只有一个成功；日志里有验证码，响应里没有。

## 不要做

- 不接真的短信服务。
- 不做图形验证码，不按 IP 限次。
- 不清理过期的行。

## 怎么算做完

- `./templates/`：文件组织合规。
- 模块的测试：规则都有用例。
- `./cmd/app/`：模块能注册，配置能通过检查。
