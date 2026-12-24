package bot

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"maps"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/mlang"

	"github.com/qq1060656096/drugox/templates/profiles/wecom-bot/internal/infra/iagent"
	"github.com/qq1060656096/drugox/templates/profiles/wecom-bot/internal/infra/iwecom"
)

const (
	// refreshInterval 是每隔多久刷新一次已用的时间。企业微信限制一个会话每分钟最多 30 条，
	// 每 5 秒一次是 12 条，留了余量给最后的回答和同一个群里别人的问题。
	refreshInterval = 5 * time.Second
	// retryInterval 是最后的回复没有发到时，隔多久再发一次。
	retryInterval = 3 * time.Second
	// overdueLimit 是从第一次回复算起，最多等 Bot.Ask 多久。正常情况下它在 answerLimit 之后几秒内一定返回；
	// 只有 CLI 结束不了时（如用 sudo 换了账号，又没有带 timeout）才会超过，这时不再等，告诉用户超时了。
	overdueLimit = answerLimit + 15*time.Second
	// seenTTL 是一条消息处理过以后，多久之内再收到都不处理。
	seenTTL = 10 * time.Minute
	// maxReplyBytes 是企业微信规定的一次回复最多多少字节。
	maxReplyBytes = 20480
)

// runCommand 返回 bot run 命令：连上企业微信，回答用户的问题，一直运行到收到信号或者被新连接踢掉。
func runCommand(lctx context.Context, bot func() *Bot) *cobra.Command {
	return &cobra.Command{
		Use:   "run",
		Short: mlang.T(lctx, "Connect to WeCom and answer questions until stopped"),
		Long: mlang.T(lctx, "Connect to WeCom over a WebSocket and answer the questions sent to the bot, in single and\n"+
			"group chats, until SIGINT or SIGTERM; a second signal exits at once.\n"+
			"It needs WECOM_BOT_ID and WECOM_BOT_SECRET, set in .env or in the environment, and the agent\n"+
			"CLI in bot.agent.command of config/config.yaml.\n"+
			"A bot has only one connection at a time: when another process connects with the same bot, this\n"+
			"one stops."),
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			// 框架不给模块的命令处理信号，常驻的命令要自己处理
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			context.AfterFunc(ctx, stop) // 停止期间再收到信号时按默认行为直接退出
			return newResponder(bot()).run(ctx)
		},
	}
}

// responder 处理企业微信发来的消息：能答的交给 Bot，把进度和回答发回去。
// 用 newResponder 创建，handle 可以同时在多个 goroutine 里执行。
type responder struct {
	bot  *Bot
	seen recentIDs
	// reply 发一次回复，就是 iwecom.Client 的 ReplyStream，由 run 设好，测试时换成假的
	reply func(ctx context.Context, reqID, streamID, content string, finish bool) error

	// 下面的时间就是同名的常量，只有测试会改小，要在 run 之前改
	refreshInterval time.Duration
	retryInterval   time.Duration
}

// newResponder 创建用 b 回答问题的 responder。
func newResponder(b *Bot) *responder {
	return &responder{
		bot:             b,
		seen:            recentIDs{ids: map[string]time.Time{}},
		refreshInterval: refreshInterval,
		retryInterval:   retryInterval,
	}
}

// run 连上企业微信，一直处理收到的消息。没填 BotID、Secret 或者 CLI 没装时不连接，直接返回错误；
// 第一次连接就失败时返回失败的原因，之后断线会自己重连。
//
// ctx 取消时结束正在执行的 CLI，告诉还没答完的人机器人正在重启，然后返回 nil，
// 一般几秒就够，CLI 结束不了时最多等 20 秒左右。
// 被新连接踢掉时也返回 nil：这是别的进程接手了，不是故障，用 systemd 等工具管理进程时不应该再拉起来，
// 不然两个进程会互相踢。
func (r *responder) run(ctx context.Context) error {
	cfg := r.bot.cfg.WeCom
	if cfg.BotID == "" || cfg.Secret == "" {
		return errors.New(missingCredentialsText(ctx))
	}
	if err := r.bot.Check(); err != nil {
		return err
	}
	client, err := iwecom.New(iwecom.Config{URL: cfg.URL, BotID: cfg.BotID, Secret: cfg.Secret}, r.bot.log)
	if err != nil {
		return err
	}
	r.reply = client.ReplyStream
	err = client.Run(ctx, r.handle)
	if errors.Is(err, iwecom.ErrKicked) {
		r.bot.log.LogAttrs(ctx, slog.LevelWarn, "stopped: another process connected to wecom with the same bot")
		return nil
	}
	return err
}

// response 是对一条消息的回复。
type response struct {
	msg      *iwecom.Message
	streamID string    // 每次回复都用它，在企业微信里显示成同一条，后一次刷新前一次
	start    time.Time // 收到消息的时间，第一次回复紧接着它，所以企业微信的 10 分钟也从这里算
}

// outcome 是 Bot.Ask 的结果。
type outcome struct {
	answer string
	err    error
}

// handle 处理一条消息，最后的回复发出去（或者放弃）、CLI 也结束以后才返回。
// ctx 取消表示要退出，或者被踢掉了，见 iwecom.Client 的 Run。
func (r *responder) handle(ctx context.Context, m *iwecom.Message) {
	re := &response{msg: m, streamID: rand.Text(), start: time.Now()}
	if r.seen.add(m.MsgID) {
		r.log(ctx, slog.LevelInfo, "duplicate message ignored", re)
		return
	}
	question := questionOf(m)
	switch {
	case m.Type != "text" && m.Type != "voice": // 语音已经由企业微信转成了文字
		r.log(ctx, slog.LevelInfo, "message handled", re, slog.String("result", "unsupported"))
		r.finish(ctx, re, unsupportedText(ctx))
	case question == "":
		r.log(ctx, slog.LevelInfo, "message handled", re, slog.String("result", "empty"))
		r.finish(ctx, re, emptyQuestionText(ctx))
	default:
		r.answer(ctx, re, question)
	}
}

// answer 回答一个问题。
//
// 所有的回复都由 respond 所在的那一个 goroutine 发，这样最后的回复发出去以后不可能再有刷新。
// 它不等 Ask：退出时 CLI 可能要几秒才结束，也可能结束不了，用户要马上知道机器人正在重启。
func (r *responder) answer(ctx context.Context, re *response, question string) {
	waiting := make(chan bool, 2)     // onWait 最多调用两次，都放得下，不会卡住 Ask
	answered := make(chan outcome, 1) // respond 不等 Ask 就返回时，也放得下
	var responding sync.WaitGroup
	responding.Go(func() { r.respond(ctx, re, waiting, answered) })

	// 不等第一次回复发出去就提问：排队的先后和等待的时间都从调用 Ask 时算
	answer, err := r.bot.Ask(ctx, chatKey(re.msg), question, func(w bool) { waiting <- w })
	answered <- outcome{answer: answer, err: err}
	responding.Wait()
}

// respond 显示进度，等到结果后发最后的回复。
func (r *responder) respond(ctx context.Context, re *response, waiting <-chan bool, answered <-chan outcome) {
	out := r.showProgress(ctx, re, waiting, answered)
	if out.err == nil {
		r.log(ctx, slog.LevelInfo, "message handled", re, slog.String("result", "answered"))
		r.finish(ctx, re, out.answer)
		return
	}
	level, result := slog.LevelError, "failed"
	switch {
	case errors.Is(out.err, errBusy):
		level, result = slog.LevelWarn, "busy"
	case isTimeout(out.err):
		result = "timeout"
	case errors.Is(out.err, context.Canceled):
		level, result = slog.LevelWarn, "stopped"
	}
	r.log(ctx, level, "message handled", re, append([]slog.Attr{slog.String("result", result)}, errorAttrs(out.err)...)...)
	r.finish(ctx, re, errorText(ctx, out.err))
}

// showProgress 马上回复“正在思考”，之后每隔 refreshInterval 刷新已用的时间，排队时换成“排队中”，直到有结果：
//
//   - Ask 返回了，从 answered 收到它的结果；
//   - ctx 取消了，不等 Ask，错误是 context.Canceled；
//   - 等了 overdueLimit，不再等 Ask，错误是 iagent.ErrTimeout。
//
// waiting 收到的是 Ask 传给 onWait 的参数。
func (r *responder) showProgress(ctx context.Context, re *response, waiting <-chan bool, answered <-chan outcome) outcome {
	refresh := time.NewTicker(r.refreshInterval)
	defer refresh.Stop()
	overdue := time.NewTimer(overdueLimit)
	defer overdue.Stop()

	queued := false
	shown := "" // 用户现在看到的，和它一样时不用再发，如一直在排队
	for {
		text := thinkingText(ctx, time.Since(re.start))
		if queued {
			text = queuedText(ctx)
		}
		if text != shown {
			err := r.reply(ctx, re.msg.ReqID, re.streamID, text, false)
			switch {
			case err == nil:
				shown = text
			case ctx.Err() == nil: // 只写日志，下一次刷新时再发
				r.log(ctx, slog.LevelWarn, "progress not delivered", re, errorAttrs(err)...)
			}
		}

		select {
		case queued = <-waiting:
		case <-refresh.C:
		case out := <-answered:
			if out.err != nil && ctx.Err() != nil {
				// 在终端里按 Ctrl+C 时 CLI 也收到了信号，可能自己先退出，这时它的退出码不是真正的原因
				out.err = ctx.Err()
			}
			return out
		case <-ctx.Done():
			select {
			case out := <-answered: // 正好答完了，不要浪费
				if out.err == nil {
					return out
				}
			default:
			}
			return outcome{err: ctx.Err()}
		case <-overdue.C:
			return outcome{err: iagent.ErrTimeout}
		}
	}
}

// finish 发最后的回复，太长的截断，发不出去时写错误日志。
//
// 断线了，或者等不到回执时（网络断了但是连接没有关，要一分多钟才发现，这期间就是这样），每隔 retryInterval 再发一次，
// 直到从第一次回复算起满 answerLimit。用的是同一个 streamID，前一次其实发到了也不会变成两条。别的错误不再发。
// 不管已经用了多久，至少发一次；ctx 取消时不再等，马上再发最后一次。
func (r *responder) finish(ctx context.Context, re *response, text string) {
	text = truncate(ctx, text)
	for {
		stopping := ctx.Err() != nil
		// ctx 取消后连接还会留一会儿，就是用来发这一次的，所以去掉取消
		err := r.reply(context.WithoutCancel(ctx), re.msg.ReqID, re.streamID, text, true)
		if err == nil {
			return
		}
		retryable := errors.Is(err, iwecom.ErrDisconnected) || errors.Is(err, iwecom.ErrNoAck)
		if !retryable || stopping || time.Since(re.start)+r.retryInterval > answerLimit {
			r.log(ctx, slog.LevelError, "final reply not delivered", re, errorAttrs(err)...)
			return
		}
		select {
		case <-ctx.Done():
		case <-time.After(r.retryInterval):
		}
	}
}

// log 写一行关于 re 的日志：哪条消息、谁发的、到现在用了多久，再加上 attrs。
// 问题和回答的内容不能写进日志，错误要用 errorAttrs 换成属性。
func (r *responder) log(ctx context.Context, level slog.Level, msg string, re *response, attrs ...slog.Attr) {
	r.bot.log.LogAttrs(ctx, level, msg, append([]slog.Attr{
		slog.String("msg_id", re.msg.MsgID),
		slog.String("user_id", re.msg.UserID),
		slog.String("chat_type", re.msg.ChatType),
		slog.Duration("duration", time.Since(re.start)),
	}, attrs...)...)
}

// questionOf 返回消息里的问题，去掉首尾的空白；没有文字时是空的。
//
// 群里要先 @ 机器人才收得到消息，所以文字以“@机器人名”开头，也去掉。消息里没有说机器人叫什么，
// 只能把 @ 到第一个空白当作名字：名字里有空格时会留下后半截，名字后面没有空白时整句都会被去掉。
func questionOf(m *iwecom.Message) string {
	text := strings.TrimSpace(m.Text)
	if m.ChatType != "group" || !strings.HasPrefix(text, "@") {
		return text
	}
	end := strings.IndexFunc(text, unicode.IsSpace)
	if end < 0 {
		return ""
	}
	return strings.TrimSpace(text[end:])
}

// chatKey 返回传给 Bot.Ask 的键：单聊是用户 ID，群里是群 ID 加用户 ID，所以同一个群里每个人的历史是分开的。
// 两个 ID 里都没有空格，不同的会话不会得到同一个键。
func chatKey(m *iwecom.Message) string {
	if m.ChatType == "group" {
		return m.ChatID + " " + m.UserID
	}
	return m.UserID
}

// truncate 返回不超过 maxReplyBytes 字节的 text：太长时在完整的字符处截断，后面接上 truncatedText。
func truncate(ctx context.Context, text string) string {
	// 不是 UTF-8 的字节在编码成 JSON 时会换成更长的替换字符，先换好再算长度
	text = strings.ToValidUTF8(text, string(utf8.RuneError))
	if len(text) <= maxReplyBytes {
		return text
	}
	note := "\n\n" + truncatedText(ctx)
	end := maxReplyBytes - len(note)
	for !utf8.RuneStart(text[end]) {
		end--
	}
	return text[:end] + note
}

// recentIDs 记最近 seenTTL 内收到过的消息 ID，用来认出重复收到的消息。
type recentIDs struct {
	mu  sync.Mutex
	ids map[string]time.Time // 消息 ID → 最近一次收到的时间
}

// add 记下 id，返回它最近是不是已经收到过。过期的在这里删掉，所以不会一直增长。
func (r *recentIDs) add(id string) (seen bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	maps.DeleteFunc(r.ids, func(_ string, at time.Time) bool { return now.Sub(at) >= seenTTL })
	_, seen = r.ids[id]
	r.ids[id] = now
	return seen
}
