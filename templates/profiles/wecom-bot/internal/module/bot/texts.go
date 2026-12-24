package bot

import (
	"context"
	"errors"
	"time"

	"github.com/qq1060656096/drugox/mlang"

	"github.com/qq1060656096/drugox/templates/profiles/wecom-bot/internal/infra/iagent"
)

// 这个文件放发给用户的文字，每段文字一个函数，用 mlang.T 翻译。ctx 用命令的 cmd.Context() 或由它派生的，
// 里面有应用的翻译器，按配置的 lang.default_language 翻译。
//
// 文字里不带出错的原因：用户看不懂，还可能带出 CLI 的输出。原因写进日志，见 errorAttrs。

// timeoutExitCode 是 timeout 命令到时间、结束了它执行的命令以后，自己的退出码。
const timeoutExitCode = 124

// thinkingText 是还没答完时显示的“正在思考”，elapsed 是已经用了多久，不到 1 秒时不带时间。
// 刷新时传新的 elapsed 再取一次。
func thinkingText(ctx context.Context, elapsed time.Duration) string {
	seconds := int(elapsed.Seconds())
	if seconds < 1 {
		return mlang.T(ctx, "Thinking...")
	}
	return mlang.T(ctx, "Thinking... {{.Seconds}}s", map[string]any{"Seconds": seconds})
}

// queuedText 是排队时显示的，从 Ask 调用 onWait(true) 起代替 thinkingText，到 onWait(false) 为止。
func queuedText(ctx context.Context) string {
	return mlang.T(ctx, "In the queue, waiting for other questions to be answered")
}

// timeoutText 是 CLI 执行超时的回复，见 errorText。
func timeoutText(ctx context.Context) string {
	return mlang.T(ctx, "Timed out, please try again")
}

// failedText 是没有答出来、又不需要用户知道原因时的回复，见 errorText。
func failedText(ctx context.Context) string {
	return mlang.T(ctx, "Unable to answer right now, please try again later")
}

// busyText 是等太久还没轮到的回复，见 errorText。
func busyText(ctx context.Context) string {
	return mlang.T(ctx, "Too busy right now, please try again later")
}

// restartingText 是机器人停止时给还没答完的人的回复，见 errorText。
func restartingText(ctx context.Context) string {
	return mlang.T(ctx, "The bot is restarting, please ask again")
}

// unsupportedText 是收到图片、文件等消息时的回复。
func unsupportedText(ctx context.Context) string {
	return mlang.T(ctx, "Only text is supported for now")
}

// emptyQuestionText 是问题去掉空白后什么都没有时的回复，bot ask 也用它报错。
func emptyQuestionText(ctx context.Context) string {
	return mlang.T(ctx, "The question is empty, please write what you want to ask")
}

// truncatedText 接在截断的回答后面，前面不带换行，由调用方加。企业微信限制的是字节数，截断时要算上它和换行的长度。
func truncatedText(ctx context.Context) string {
	return mlang.T(ctx, "(The answer is too long, the rest is left out)")
}

// missingCredentialsText 是没填 BotID 或 Secret 时 bot run 在命令行里报的错，不发给用户。
func missingCredentialsText(ctx context.Context) string {
	return mlang.T(ctx, "bot.wecom.bot_id or bot.wecom.secret is empty, set WECOM_BOT_ID and WECOM_BOT_SECRET in .env")
}

// errorText 把 Bot.Ask 返回的错误换成给用户的文字，不带原因；err 不能是 nil。
//
//   - 等太久还没轮到：busyText；
//   - CLI 超时，或者 ctx 到期：timeoutText；
//   - ctx 取消：restartingText，bot run 只在停止时取消；
//   - 其他的，包括认不出的：failedText。
func errorText(ctx context.Context, err error) string {
	switch {
	case errors.Is(err, errBusy):
		return busyText(ctx)
	case isTimeout(err):
		return timeoutText(ctx)
	case errors.Is(err, context.Canceled):
		return restartingText(ctx)
	default:
		return failedText(ctx)
	}
}

// isTimeout 判断 CLI 是不是因为超时没有答完。
//
// 正式使用时 CLI 换一个账号执行，机器人没有权限结束它，所以命令写成 sudo -u <账号> timeout -k 5 290 codex …，
// 时间比 bot.agent.timeout 短。先到时间的是 timeout，它结束 CLI 后以 124 退出，iagent 看到的是退出码不是 0，
// 不是 iagent.ErrTimeout，对用户来说这两种是一回事。
func isTimeout(err error) bool {
	if exit, ok := errors.AsType[*iagent.ExitError](err); ok {
		return exit.Code == timeoutExitCode
	}
	return errors.Is(err, iagent.ErrTimeout) || errors.Is(err, context.DeadlineExceeded)
}
