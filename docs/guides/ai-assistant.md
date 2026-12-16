# 让 AI 编程助手给已有的模块加功能

简体中文 | [English](ai-assistant.en.md)

`module new` 只生成新模块，不改已有的模块。给已有的模块加 HTTP 接口、命令行子命令、后台任务、消息，或者在模块里再加一个资源（新表的增删改查），交给 AI 编程助手（Claude Code、Codex 等）做。生成的项目里有给它看的说明：

| 文件 | 内容 |
| --- | --- |
| `docs/agent/module-reference.md` | 公共步骤：看清目标模块的租户方式，用 `go tool drugox module new <实体>_ref --no-register` 生成临时的参照模块，照着改名、移代码，删掉参照，`make check` |
| `docs/agent/module-http.md`、`module-cmd.md`、`module-job.md`、`module-queue.md`、`module-crud.md` | 每项功能：生成参照的参数、要移哪些部分、哪些要按业务写。项目不能加的功能不生成说明：没有队列、发布的程序没挂 `serve`、`job`、`queue` 时，没有 `module-queue.md`、`module-http.md`、`module-job.md`，`AGENTS.md` 里写明不能加 |

`AGENTS.md` 里有这些说明的索引（`CLAUDE.md` 引用了它），所以直接说要做什么就行，例如：

```text
给 order 模块加一个后台任务：关闭下单超过 30 分钟还没付款的订单
给 order 模块加订单行 order_item，字段有 product_id、quantity、price
```

参照由项目依赖的那个 drugox 版本生成，所以写出的代码和 `module new` 生成的一样分层、一样命名，数据库和租户方式也和项目一致。

