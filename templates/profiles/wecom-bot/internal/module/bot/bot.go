package bot

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/qq1060656096/drugox/templates/profiles/wecom-bot/internal/infra/iagent"
)

const (
	// answerLimit 是从第一次回复用户算起，最多用多久把回答发出去，排队、执行 CLI、重发都算在内。
	// 企业微信要求 10 分钟内答完，留了 30 秒：排队和执行都用满时间时，结束 CLI 还要几秒，Ask 返回时会稍微超过它，
	// 这时也要把“超时了”发出去一次。
	answerLimit = 9*time.Minute + 30*time.Second
	// maxAgentTimeout 是 bot.agent.timeout 最多能设多久，设成这么久时还能排队等 30 秒。
	maxAgentTimeout = 9 * time.Minute
	// maxTurnRunes 是历史里一个问题、一个回答各最多留多少个字符，多出来的丢掉。
	maxTurnRunes = 2000
	// maxChats 是最多记多少个键的历史，超过时丢掉最久没用的。
	maxChats = 1000
)

// errBusy 表示等了太久还没轮到，这个问题没有交给 CLI。
var errBusy = errors.New("bot: gave up waiting, other questions are still being answered")

// agent 执行一次 agent CLI：给一段提示，拿回它的回答。用的是 *iagent.Runner，测试时换成假的。
type agent interface {
	Run(ctx context.Context, prompt string) (string, error)
}

// Bot 回答问题：排队、按配置和历史拼出提示、执行 CLI 得到回答、记下这一轮。bot ask 和 bot run 都用它，
// 可以同时在多个 goroutine 里用。
type Bot struct {
	cfg     Config
	agent   agent
	check   func() error
	log     *slog.Logger
	queue   *queue
	history *history
}

// newBot 创建 Bot。cfg 要先用 Validate 检查过；cli 执行 CLI，check 检查 CLI 装没装，日志写到 log。
func newBot(cfg Config, cli agent, check func() error, log *slog.Logger) *Bot {
	return &Bot{
		cfg:     cfg,
		agent:   cli,
		check:   check,
		log:     log,
		queue:   newQueue(cfg.MaxConcurrent, answerLimit-cfg.Agent.Timeout),
		history: newHistory(cfg.HistoryTurns),
	}
}

// Check 检查 CLI 装没装，不执行它。命令在提问或连企业微信之前调用，没装时马上就能报错；
// 错误里有命令的名字和配置项，直接给开发者看。
func (b *Bot) Check() error { return b.check() }

// Ask 回答一个问题，返回完整的回答，要用几十秒，加上排队可能要好几分钟。
//
// key 说明是谁在哪个会话里问的，由调用方定：单聊用用户 ID，群里用群 ID 加用户 ID。它管两件事：
//
//   - 历史：提示里带上同一个 key 最近 bot.history_turns 轮的问答，只记答成功的，不同的 key 互相看不到。
//   - 顺序：同一个 key 同时只答一个问题，后来的按调用 Ask 的先后等前面的答完。
//
// 所有 key 加起来最多同时执行 bot.max_concurrent 个 CLI。从调用 Ask 算起，最多等 answerLimit 减去
// bot.agent.timeout，还没轮到就返回 errBusy。所以收到消息就要调用 Ask，不要等做完别的事。
//
// onWait 用来告诉用户在排队，可以是 nil。不用等时不会调用它；要等时先调用一次 onWait(true)，
// 轮到了再调用一次 onWait(false)，等太久或取消时没有后面这一次。它在调用 Ask 的 goroutine 里执行，
// 要马上返回，不要在里面发消息：它返回之前 CLI 不会开始执行，已经轮到的位置也空占着。
//
// 出错时回答是空的，错误用 errorText 换成给用户的文字，用 errorAttrs 换成日志属性：
//
//   - errBusy：等太久；
//   - iagent.ErrTimeout、iagent.ErrEmpty、*iagent.ExitError 等：执行 CLI 出的错，原样返回；
//   - ctx 取消或到期：用 errors.Is 和 context.Canceled、context.DeadlineExceeded 比较。
//     排队时取消马上返回；CLI 正在执行时先结束它，最多要 5 秒。
func (b *Bot) Ask(ctx context.Context, key, question string, onWait func(waiting bool)) (string, error) {
	if err := b.queue.enter(ctx, key, onWait); err != nil {
		return "", err
	}
	defer b.queue.leave(key)

	answer, err := b.agent.Run(ctx, b.prompt(b.history.recent(key), question))
	if err != nil {
		return "", err
	}
	// 让出位置之前就记下，排在后面的问题才看得到这一轮
	b.history.add(key, turn{question: question, answer: answer})
	return answer, nil
}

// prompt 拼出给 CLI 的提示：配置里的要求、这个会话最近几轮的问答 turns、这次的问题，每段前面有标题。
// 没有要求、没有历史时不写那一段；问题按原样放在最后。
func (b *Bot) prompt(turns []turn, question string) string {
	var s strings.Builder
	if instructions := strings.TrimSpace(b.cfg.Instructions); instructions != "" {
		s.WriteString("# Instructions\n\n" + instructions + "\n\n")
	}
	if len(turns) > 0 {
		s.WriteString("# Earlier questions and answers in this conversation\n\n")
		for _, t := range turns {
			s.WriteString("Question: " + t.question + "\nAnswer: " + t.answer + "\n\n")
		}
	}
	s.WriteString("# Question\n\n" + question)
	return s.String()
}

// errorAttrs 把 Ask 或者发回复时的错误换成日志属性，err 是 nil 时返回空的。写日志时都用它，不要直接记 err：
//
//	b.log.LogAttrs(ctx, slog.LevelError, "question failed", append(attrs, errorAttrs(err)...)...)
//
// CLI 的退出码不是 0 时只记退出码 exit_code 和标准输出的字节数 stdout_bytes：*iagent.ExitError 的文字里有标准错误的
// 最后一段，有的 CLI（如 Codex）会在那里重复问题和回答，而日志里不能有它们。要看完整的原因，在终端里用 bot ask 问一次。
// 其他错误记成 error，它们的文字里没有问题和回答。
func errorAttrs(err error) []slog.Attr {
	if err == nil {
		return nil
	}
	if exit, ok := errors.AsType[*iagent.ExitError](err); ok {
		return []slog.Attr{slog.Int("exit_code", exit.Code), slog.Int("stdout_bytes", exit.StdoutBytes)}
	}
	return []slog.Attr{slog.Any("error", err)}
}

// queue 决定什么时候轮到一个问题：同一个键同时只答一个，所有的键加起来最多同时答几个。
// 轮不到的按来的先后等着。同一个键的上一个问题还没答完时，排在它后面的别的键可以先答。
//
// enter 返回 nil 就占了一个位置，答完要用 leave 还回去；返回错误时没有占位置。
type queue struct {
	maxWait time.Duration // 最多等多久

	mu      sync.Mutex
	free    int             // 还有几个空位置
	busy    map[string]bool // 正在答的键
	waiting []*ticket       // 还没轮到的，按来的先后
}

// ticket 是排队的一个问题。
type ticket struct {
	key    string
	called chan struct{} // 轮到时关闭，这时位置已经占上了
}

// newQueue 创建最多同时答 size 个问题的 queue，每个问题最多等 maxWait。
func newQueue(size int, maxWait time.Duration) *queue {
	return &queue{maxWait: maxWait, free: size, busy: map[string]bool{}}
}

// enter 等到轮到 key 的这个问题，占一个位置。等了 maxWait 还没轮到返回 errBusy；
// ctx 取消时马上返回包着 ctx.Err() 的错误。onWait 见 Bot.Ask。
func (q *queue) enter(ctx context.Context, key string, onWait func(waiting bool)) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("bot: wait for a turn: %w", err)
	}
	t := q.join(key)
	select {
	case <-t.called:
		return nil
	default:
	}

	timeout := time.NewTimer(q.maxWait) // 在 onWait 前面，它用的时间也算
	defer timeout.Stop()
	if onWait == nil {
		onWait = func(bool) {}
	}
	onWait(true)
	var err error
	select {
	case <-t.called:
		onWait(false)
		return nil
	case <-timeout.C:
		err = errBusy
	case <-ctx.Done():
		err = fmt.Errorf("bot: wait for a turn: %w", ctx.Err())
	}
	q.quit(t)
	return err
}

// leave 还回 key 占的位置，让后面的接着答。
func (q *queue) leave(key string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.release(key)
}

// join 让 key 的一个问题排到最后，有空位置时马上就轮到它。
func (q *queue) join(key string) *ticket {
	q.mu.Lock()
	defer q.mu.Unlock()
	t := &ticket{key: key, called: make(chan struct{})}
	q.waiting = append(q.waiting, t)
	q.callNext()
	return t
}

// quit 不等了。可能就在决定不等的时候正好轮到，这时位置已经占上，要还回去。
func (q *queue) quit(t *ticket) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if i := slices.Index(q.waiting, t); i >= 0 {
		q.waiting = slices.Delete(q.waiting, i, i+1)
		return
	}
	q.release(t.key)
}

// release 还回 key 占的位置，让后面的接着答。调用时要拿着 mu。
func (q *queue) release(key string) {
	q.free++
	delete(q.busy, key)
	q.callNext()
}

// callNext 从最早来的开始看，能轮到的都占上位置、离开队伍。调用时要拿着 mu。
func (q *queue) callNext() {
	q.waiting = slices.DeleteFunc(q.waiting, func(t *ticket) bool {
		if q.free == 0 || q.busy[t.key] {
			return false
		}
		q.free--
		q.busy[t.key] = true
		close(t.called)
		return true
	})
}

// turn 是一轮问答。
type turn struct {
	question, answer string
}

// history 记每个键最近几轮的问答，只在内存里，重启后就没有了。
type history struct {
	maxTurns int // 每个键最多记几轮，0 表示不记

	mu    sync.Mutex
	chats map[string]*chat
	uses  uint64 // 一共用过多少次，用来比较谁更久没用
}

// chat 是一个键的历史。
type chat struct {
	turns    []turn // 从早到晚
	lastUsed uint64 // 最近一次用它时 history.uses 的值
}

// newHistory 创建每个键最多记 maxTurns 轮的 history。
func newHistory(maxTurns int) *history {
	return &history{maxTurns: maxTurns, chats: map[string]*chat{}}
}

// recent 返回 key 最近几轮的问答，从早到晚，没有时返回空的。
func (h *history) recent(key string) []turn {
	h.mu.Lock()
	defer h.mu.Unlock()
	c := h.chats[key]
	if c == nil {
		return nil
	}
	h.touch(c)
	return slices.Clone(c.turns)
}

// add 给 key 记下一轮问答，太长的截断，超过 maxTurns 轮时丢掉最早的。
func (h *history) add(key string, t turn) {
	if h.maxTurns == 0 {
		return
	}
	t = turn{question: firstRunes(t.question, maxTurnRunes), answer: firstRunes(t.answer, maxTurnRunes)}

	h.mu.Lock()
	defer h.mu.Unlock()
	c := h.chats[key]
	if c == nil {
		if len(h.chats) >= maxChats {
			h.dropOldest()
		}
		c = &chat{}
		h.chats[key] = c
	}
	c.turns = append(c.turns, t)
	if extra := len(c.turns) - h.maxTurns; extra > 0 {
		c.turns = slices.Delete(c.turns, 0, extra)
	}
	h.touch(c)
}

// touch 记下刚刚用过 c。调用时要拿着 mu。
func (h *history) touch(c *chat) {
	h.uses++
	c.lastUsed = h.uses
}

// dropOldest 丢掉最久没用的键。调用时要拿着 mu，chats 不能是空的。
func (h *history) dropOldest() {
	var oldest string
	lastUsed := h.uses + 1 // 比每一个都大
	for key, c := range h.chats {
		if c.lastUsed < lastUsed {
			oldest, lastUsed = key, c.lastUsed
		}
	}
	delete(h.chats, oldest)
}

// firstRunes 返回 s 的前 n 个字符。
func firstRunes(s string, n int) string {
	for i := range s {
		if n == 0 {
			return strings.Clone(s[:i]) // 复制一份，不然整个 s 都留在内存里
		}
		n--
	}
	return s
}
