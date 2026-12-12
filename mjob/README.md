# mjob

简体中文 | [English](README.en.md)

`mjob` 包定义跑完就结束的任务（job），对应 Drupal 的 `hook_cron`：清理过期文件、每天汇总一次数据、把数据库里待处理的记录放进队列，这类工作写成任务，由系统定时任务（crontab、K8s CronJob）或手工执行。本包只负责执行一次任务并记录日志，不做调度。

```go
import "github.com/qq1060656096/drugox/mjob"
```

| 名称 | 用途 | Drupal |
| --- | --- | --- |
| `Job` | 一个任务：名字、说明、`Run` | 模块的 `hook_cron()` |
| `Run(ctx, logger, job)` | 执行一次任务，记开始、结束日志 | `Cron::run()` 调用一个模块的 `hook_cron` |

用 `app` 包启动的项目不直接调用 `Run`：模块在 `Module.Jobs` 里返回任务，应用命令行的 `job list` 列出任务，`job run <模块名>:<任务名>` 执行，见 [app](../app/README.md#job-list-和-job-run)。

## 特点

- **调度交给系统**：执行时间写在 crontab 或 K8s CronJob 里，应用不用常驻一个调度器，也不用多个实例抢着执行。
- **每个任务单独执行**：一个任务一条定时规则，失败只影响它自己；不像 Drupal 每次 cron 把所有模块的 `hook_cron` 跑一遍。
- **日志统一**：开始、结束、失败各一条日志，带耗时；任务里按 ctx 记的日志都带 `job=<任务名>`。
- **失败看得见**：任务返回错误或 panic 时，`Run` 返回错误，`job run` 以非零退出码退出，定时任务那边可以报警。

## 快速开始

在模块里返回任务。构造任务时 `a` 还没有初始化，只能在 `Run` 里使用：

```go
func Module() app.Module {
	return app.Module{
		Name: "article",
		Jobs: func(a *app.App) []mjob.Job {
			return []mjob.Job{{
				Name:        "clean_drafts",
				Description: "Delete drafts not updated for 30 days",
				Run: func(ctx context.Context) error {
					return cleanDrafts(ctx, a.DB.MustDefault())
				},
			}}
		},
	}
}
```

列出和执行：

```bash
./shop job list
./shop job run article:clean_drafts
```

crontab 里每天 3 点执行一次：

```text
0 3 * * * cd /srv/shop && ./shop job run article:clean_drafts
```

K8s 用 CronJob，命令写成 `["./shop", "job", "run", "article:clean_drafts"]`。

不经过 `app` 时直接调用 `Run`：

```go
err := mjob.Run(ctx, logger, job) // logger 为 nil 时用 slog.Default()
```

## 任务名

任务名小写字母开头，只包含小写字母、数字、下划线，不用带模块名，如 `clean_drafts`。在 `app` 里任务名只要在本模块里不重复，完整的任务名是 `<模块名>:<任务名>`，如 `article:clean_drafts`：模块名本来就不重复，所以完整的任务名也不会重复，crontab 里一看就知道是哪个模块的任务。`drugox module new` 复制模块后，完整的任务名自动换成新模块名，不用改代码。

`Job.Validate` 检查名字和 `Run`，`app` 在构造命令行时检查所有模块的任务，名字不合法或在模块里重名时 panic。

## 日志

`Run` 记三种日志，都带 `duration`：

| 消息 | 级别 | 时机 |
| --- | --- | --- |
| `job started` | info | 开始执行 |
| `job finished` | info | `Run` 返回 nil |
| `job failed` | error | `Run` 返回错误或 panic，带 `error`；panic 时还带 `panic`（值、类型、调用栈） |

任务拿到的 ctx 里用 `mlog.WithAttrs` 加了 `job=<任务名>`，任务里用 `logger.InfoContext(ctx, ...)` 记的日志也带着它。`app` 的 `job run` 用 `job` 日志通道，传给 `Run` 的是完整的任务名，所以日志里是 `job=article:clean_drafts`，错误里是 `mjob: job article:clean_drafts: ...`。

## 不做的事

| 事情 | 由谁负责 |
| --- | --- |
| 调度 | 系统定时任务（crontab、K8s CronJob） |
| 加锁 | 不能同时执行几份的任务由 `Run` 自己加锁，如 Redis `SET NX`、数据库的锁；K8s CronJob 可以设 `concurrencyPolicy: Forbid` |
| 重试 | `Run` 自己重试，或者等下一次执行 |
| 超时 | `Run` 自己用 `context.WithTimeout` |
| 参数 | 任务不接收参数，要参数的写成模块的命令（`Module.Commands`） |

一次要处理很多条数据时，可以让任务只负责把数据放进队列，由队列的消费者一条条处理。

## 和 Drupal 的对应关系

| Drupal | mjob |
| --- | --- |
| `hook_cron()` | `Job.Run` |
| 实现 `hook_cron` 的模块 | `app.Module` 的 `Jobs` |
| crontab 调用 `/cron/<key>`、`drush cron` | 系统定时任务调用 `job run <模块名>:<任务名>` |
| `Cron::run()` 的 `cron` 锁 | 不做，由 `Run` 自己加锁 |
| `system.cron_last` | 不做，看 `job finished` 日志 |
| automated_cron（请求结束后顺带执行） | 不做 |

Drupal 每次 cron 调用所有模块的 `hook_cron`，任务要自己判断这次该不该执行（比如对比上次执行的时间）；这里每个任务单独执行，执行时间写在系统定时任务里。

## 错误处理

| 错误 | 场景 |
| --- | --- |
| `ErrInvalidJob` | `Validate`：任务名不合法，或者 `Run` 为 nil |
| `mjob: job <名字>: <原错误>` | `Run`：任务返回错误，用 `errors.Is`、`errors.As` 能取到原错误 |
| `mjob: job <名字> panicked: <值>` | `Run`：任务 panic，已恢复 |

## API 一览

| 名称 | 说明 |
| --- | --- |
| `Job` | 任务：`Name`、`Description`、`Run func(ctx) error` |
| `(Job) Validate() error` | 检查任务名和 `Run`，不合法时返回包装了 `ErrInvalidJob` 的错误 |
| `Run(ctx, logger, job) error` | 执行一次任务，记日志，恢复 panic |
| `ErrInvalidJob` | 任务不合法 |

完整文档：

```bash
go doc -all github.com/qq1060656096/drugox/mjob
```

## 测试

```bash
go test ./mjob/...
```

`example_test.go` 里的 `ExampleRun` 带 `// Output:`，会作为测试运行。

测试任务本身时直接调用 `Job.Run`，不用经过 `mjob.Run`；要检查日志时传一个记录日志的 `slog.Logger` 给 `mjob.Run`。
