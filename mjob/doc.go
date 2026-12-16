// Package mjob 定义跑完就结束的任务（job）：任务由系统定时任务（crontab、K8s CronJob）
// 或手工执行，本包只负责执行一次任务并记录日志，不负责调度。
//
// 模块在 app.Module 的 Jobs 里返回自己的任务，应用的命令行用 job list 列出，用 job run <模块名>:<任务名> 执行。
// 任务名不用带模块名，在本模块里不重复即可：
//
//	Jobs: func(a *app.App) []mjob.Job {
//		return []mjob.Job{{
//			Name:        "clean_drafts",
//			Description: "Delete drafts not updated for 30 days",
//			Run: func(ctx context.Context) error {
//				return cleanDrafts(ctx, a.DB.MustDefault()) // 执行时 a 已经 New 并 Boot
//			},
//		}}
//	},
//
// crontab 里每天 3 点执行一次：
//
//	0 3 * * * cd /srv/shop && ./shop job run article:clean_drafts
//
// 不经过 app 时直接调用 Run：
//
//	err := mjob.Run(ctx, logger, job)
//
// Run 开始时记 job started，成功时记 job finished，失败时记 job failed（error 级别），后两条带 duration；
// 任务拿到的 ctx 里加上了日志字段 job=<任务名>。任务返回的错误包装成 "mjob: job <名字>: ..." 返回，
// panic 时恢复并返回 "mjob: job <名字> panicked: ..."，日志里带调用栈。
//
// # 不做
//
// 调度、加锁、重试、超时都不做：执行时间由系统定时任务决定；不能同时执行几份的任务由 Run 自己加锁
// （如 Redis SET NX、数据库的锁）；要重试时由 Run 自己重试，或者等下一次执行；要限制执行时间时由 Run
// 自己用 context.WithTimeout。任务也不接收参数，要参数的写成模块的命令（app.Module 的 Commands）。
package mjob
