# 给已有模块加功能：公共步骤

给已有的模块加 HTTP 接口、命令行、后台任务、消息，或者在模块里加一个资源（一张表的增删改查）时，不要凭记忆写，也不要去模块缓存里读 drugox 的样板：先用 `module new` 生成一个临时的参照模块，照着它把需要的部分移进目标模块，最后删掉参照。参照由项目 `go.mod` 里固定的那个 drugox 版本生成，写法、命名、数据库和租户方式都和项目一致。

每项功能另有一份说明，写了生成参照的参数、要移哪些部分、哪些要按业务写：

| 要加的 | 说明 |
| --- | --- |
| HTTP 接口 | [module-http.md](module-http.md) |
| 命令行子命令 | [module-cmd.md](module-cmd.md) |
| 后台任务 | [module-job.md](module-job.md) |
| 发消息、处理消息 | [module-queue.md](module-queue.md) |
| 模块里再加一个资源（新表的增删改查） | [module-crud.md](module-crud.md) |

全新的模块不走这里，直接用 `go tool drugox module new <名字>` 加参数生成，见 `AGENTS.md`。

## 1. 看清目标模块和项目

- 目标模块是 `internal/module/<模块>`。一个模块可能有几个资源（实体），先确定给哪个资源加功能：`biz` 包里的 `Xxx`、`XxxUsecase`，`service` 包里的 `XxxService`。下面用实体 `order` 举例，类型名是 `Order`。
- 目标模块的租户方式看 `data` 包里的常量 `Tenancy`，生成参照时加对应的参数，参照的代码（查询是否按 `tenant_id` 过滤、选哪个库、测试里的租户）才和目标一致：

  | `data.Tenancy` | 生成参照时加 |
  | --- | --- |
  | `bizdb.NoTenant` | 不加 |
  | `bizdb.TenantRows` | `--with-tenant-rows` |
  | `bizdb.TenantDBs` | `--with-tenant-dbs` |

- 项目的运行能力在 `.drugox.yaml`：`db`（数据库）、`tenant_dbs`（有没有租户库）、`queue`（队列）。
- 先看 `git status`，记下已有的改动，最后核对只改了该改的文件。

## 2. 生成参照

```bash
go tool drugox module new order_ref --no-register [功能说明里的参数] [租户参数]
```

- 名字用 `<实体>_ref`，改名时可以机械替换：

  | 参照里 | 改成 | 例子 |
  | --- | --- | --- |
  | `OrderRef` | 实体的类型名 | `OrderRefService` → `OrderService` |
  | `orderRef` | 首字母小写的类型名 | `orderRefRepo` → `orderRepo` |
  | `order_refs` | 目标的表名、路由 | `/order_refs` → `/orders` |
  | `order_ref` | 目标模块已有的写法，一般是模块名 | 错误信息前缀 `order_ref: `、日志通道、命令名、任务名、队列里的名字 |

  名字变短后，行尾注释的对齐会乱：Go 代码有 `gofmt` 整理，`config/config.yaml` 这类 YAML 要自己对齐。

- 一定要加 `--no-register`：参照不注册到 `cmd/app/main.go`。
- 记下命令打印的迁移文件和配置改动，清理时要用。命令最后打印的“下一步”（`make init`、试运行参照的命令）是给新模块用的，这里不要执行。
- 参照生成之后、清理之前，**不要执行 `make init` 或 `migrate up`**：参照的迁移会建表并记进迁移历史。万一执行了，停下来告诉用户，不要自己删迁移文件或改迁移历史。

## 3. 移代码

- 只移这项功能需要的部分（各功能说明里列了），在目标模块已有的文件里加，不要用参照的文件整份覆盖：目标模块的代码可能已经改过。
- 参照里的字段（`name`、`description`、`status`）和业务规则（如"停用 30 天后清理"）只是样板，换成目标实体的真实字段和用户要的规则；不清楚的地方问用户，不要自己编。
- 对应的测试一起移，改成测目标实体。
- 保持 `AGENTS.md` 里的分层（`entry → service → biz ← data`）和 Kratos 命名；`service` 只调用 usecase。
- 给 `biz` 的存取接口 `XxxRepo` 加了方法时，`data` 的仓储和 `biz/biztest` 的内存实现都要实现它，否则编译不过。

## 4. 清理参照

```bash
rm -rf internal/module/order_ref
rm migrations/*/*.order_ref.*.sql
grep -rnE "order_ref|OrderRef|orderRef" --exclude-dir=.git --exclude-dir=.drugox --exclude-dir=docs .   # 应该没有输出
git status
```

- 加了 `--with-queue` 的参照会在 `config/config.yaml` 里加队列的配置，这些配置改名后留给目标模块用，见 [module-queue.md](module-queue.md)；其他功能的参照不改配置。
- `git status` 里应该只剩目标模块、它新增的迁移和需要的配置改动。

## 5. 检查

- 表结构有变化（加列、加表）时用 `go tool drugox migrate new <模块> <迁移名>` 新增迁移，只写项目所用数据库（`.drugox.yaml` 的 `db`）的 SQL；已经执行过的迁移不要改。
- 改了面向用户的文字（错误信息、命令的帮助）后执行 `make lang`，在模块的 `translations/zh-CN.toml` 里填上空的译文（`other = ""`）。`make lang` 只报告这次新增的条目，再执行一次不会再提示，所以填完后搜一下还有没有 `other = ""`。
- 最后执行 `make check`，通过才算完成。
