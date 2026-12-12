package mjob

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"time"

	"github.com/qq1060656096/drugox/mlog"
)

// ErrInvalidJob 表示任务的名字不合法，或者没有 Run。
var ErrInvalidJob = errors.New("mjob: invalid job")

// nameRe 是合法的任务名：小写字母开头，只包含小写字母、数字、下划线。
var nameRe = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// Job 是一个跑完就结束的任务，由系统定时任务（crontab、K8s CronJob）或手工执行，对应 Drupal 的 hook_cron。
// 本包不负责调度、加锁、重试和超时：什么时候执行由系统定时任务决定，同一个任务不能同时执行几份时由 Run 自己加锁，
// 要限制执行时间时由 Run 自己给 ctx 设截止时间。
type Job struct {
	// Name 是任务名：小写字母开头，只包含小写字母、数字、下划线，不用带模块名，如 clean_drafts。
	// 在 app 里只要在本模块里不重复，完整的任务名是 <模块名>:<任务名>，如 article:clean_drafts，
	// 执行时用完整的任务名指定任务。
	Name string
	// Description 是一句话说明，列出任务时显示，可以为空。
	Description string
	// Run 执行任务，返回错误表示失败。ctx 被取消时（如收到 SIGTERM）应尽快返回。
	Run func(ctx context.Context) error
}

// Validate 检查任务名合法、Run 不为 nil，不合法时返回包装了 ErrInvalidJob 的错误。
func (j Job) Validate() error {
	if !nameRe.MatchString(j.Name) {
		return fmt.Errorf("%w: name %q, must match [a-z][a-z0-9_]*", ErrInvalidJob, j.Name)
	}
	if j.Run == nil {
		return fmt.Errorf("%w: job %s has no Run", ErrInvalidJob, j.Name)
	}
	return nil
}

// Run 执行一次 j：开始时记一条 info 日志 job started，成功时记 job finished，失败时记一条 error 日志 job failed，
// 都带 duration。Run 拿到的 ctx 里加上了日志字段 job=<j.Name>，任务里按 ctx 记的日志也带着它。
// Run 不检查 j.Name，app 传入的 j.Name 是完整的任务名 <模块名>:<任务名>，日志和错误里也是完整的任务名。
//
// j.Run 返回错误时返回 "mjob: job <名字>: <原错误>"，可以用 errors.Is、errors.As 取到原错误；
// j.Run panic 时恢复，日志里带 panic 的值和调用栈，返回 "mjob: job <名字> panicked: <值>"。
// logger 为 nil 时用 slog.Default()。
func Run(ctx context.Context, logger *slog.Logger, j Job) (err error) {
	if logger == nil {
		logger = slog.Default()
	}
	ctx = mlog.WithAttrs(ctx, slog.String("job", j.Name))
	start := time.Now()
	logger.InfoContext(ctx, "job started")
	defer func() {
		attrs := []slog.Attr{slog.Duration("duration", time.Since(start))}
		if v := recover(); v != nil {
			err = fmt.Errorf("mjob: job %s panicked: %v", j.Name, v)
			attrs = append(attrs, mlog.Recovered(v)) // 在 recover 所在的 defer 里取调用栈，栈里还有 panic 的位置
		}
		if err != nil {
			logger.LogAttrs(ctx, slog.LevelError, "job failed", append(attrs, mlog.Err(err))...)
			return
		}
		logger.LogAttrs(ctx, slog.LevelInfo, "job finished", attrs...)
	}()
	if err := j.Run(ctx); err != nil {
		return fmt.Errorf("mjob: job %s: %w", j.Name, err)
	}
	return nil
}
