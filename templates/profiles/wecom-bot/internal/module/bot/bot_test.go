package bot

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mlang"

	"github.com/qq1060656096/drugox/templates/profiles/wecom-bot/internal/infra/iagent"
)

// 排队的测试在 synctest 里执行：时间是假的，所有 goroutine 都停住时才往前走，等几分钟不用真的等；
// synctest.Wait 返回时，别的 goroutine 都已经停在等待的地方，这时读它们写的东西没有竞争。

// agentFunc 是假的 CLI：收到提示就调用这个函数。
type agentFunc func(ctx context.Context, prompt string) (string, error)

// Run 实现 agent。
func (f agentFunc) Run(ctx context.Context, prompt string) (string, error) { return f(ctx, prompt) }

// gate 是由测试控制的假的 CLI：每次执行都停住，直到测试用 run.finish 放行或者 ctx 取消。
type gate struct {
	runs chan *run // 开始执行的，按先后
}

// run 是 gate 的一次执行。
type run struct {
	prompt string
	result chan result
}

// result 是一次执行的结果。
type result struct {
	answer string
	err    error
}

// newGate 创建 gate，没有被测试取走的执行最多 100 次。
func newGate() *gate { return &gate{runs: make(chan *run, 100)} }

// Run 实现 agent。
func (g *gate) Run(ctx context.Context, prompt string) (string, error) {
	r := &run{prompt: prompt, result: make(chan result, 1)}
	g.runs <- r
	select {
	case res := <-r.result:
		return res.answer, res.err
	case <-ctx.Done():
		return "", fmt.Errorf("gate: %w", ctx.Err())
	}
}

// finish 让这次执行结束，返回 answer 和 err。
func (r *run) finish(answer string, err error) { r.result <- result{answer, err} }

// newTestBot 创建执行 cli 的 Bot，不写日志。超时、排队和历史的配置和 config/config.yaml 里写的一样，用 change 改。
func newTestBot(cli agent, change ...func(*Config)) *Bot {
	cfg := Config{
		Instructions:  "Answer briefly.",
		Agent:         AgentConfig{Command: []string{"fake"}, Timeout: 5 * time.Minute},
		MaxConcurrent: 2,
		HistoryTurns:  5,
	}
	for _, f := range change {
		f(&cfg)
	}
	return newBot(cfg, cli, func() error { return nil }, slog.New(slog.DiscardHandler))
}

// langContext 返回带翻译器的 ctx，和 app 执行模块的命令时一样，默认语言是 lang。
func langContext(t *testing.T, lang string) context.Context {
	t.Helper()
	tr, err := mlang.New(mlang.Config{SourceLanguage: "en", DefaultLanguage: lang, Languages: []string{"en", "zh-CN"}})
	require.NoError(t, err)
	require.NoError(t, tr.Load(Module().Translations))
	return mlang.WithTranslator(t.Context(), tr)
}

// asked 是在后台执行的一次 Bot.Ask。
type asked struct {
	done chan struct{} // 结束时关闭，关闭后才能读下面几项；waits 在 synctest.Wait 之后也能读

	answer string
	err    error
	took   time.Duration // 用了多久
	waits  []bool        // onWait 先后收到的参数
}

// ask 在后台执行 b.Ask。要在 synctest 里调用：返回时这次提问已经停在排队或者执行 CLI 的地方，或者已经结束，
// 所以先后调用的就是先后来的。
func ask(ctx context.Context, b *Bot, key, question string) *asked {
	a := &asked{done: make(chan struct{})}
	go func() {
		defer close(a.done)
		start := time.Now()
		a.answer, a.err = b.Ask(ctx, key, question, func(waiting bool) { a.waits = append(a.waits, waiting) })
		a.took = time.Since(start)
	}()
	synctest.Wait()
	return a
}

// requireIdle 检查没有问题在答、在排队，占的位置都还回来了。
func requireIdle(t *testing.T, b *Bot) {
	t.Helper()
	b.queue.mu.Lock()
	defer b.queue.mu.Unlock()
	require.Equal(t, b.cfg.MaxConcurrent, b.queue.free, "every place is given back")
	require.Empty(t, b.queue.busy)
	require.Empty(t, b.queue.waiting)
}

// TestAskPrompt 检查提示里有要求、历史和问题，顺序对，问题按原样放进去。
func TestAskPrompt(t *testing.T) {
	// record 返回一个 Bot 和它的 CLI 最近一次收到的提示，CLI 第 n 次回答 "answer n"
	record := func(change ...func(*Config)) (*Bot, *string) {
		var prompt string
		n := 0
		return newTestBot(agentFunc(func(_ context.Context, p string) (string, error) {
			prompt = p
			n++
			return fmt.Sprintf("answer %d", n), nil
		}), change...), &prompt
	}

	t.Run("instructions, history and question in order", func(t *testing.T) {
		b, prompt := record()
		answer, err := b.Ask(t.Context(), "U1", "最多借几本书？", nil)
		require.NoError(t, err)
		assert.Equal(t, "answer 1", answer)
		assert.Equal(t, "# Instructions\n\nAnswer briefly.\n\n# Question\n\n最多借几本书？", *prompt)

		_, err = b.Ask(t.Context(), "U1", "能续借吗？", nil)
		require.NoError(t, err)
		_, err = b.Ask(t.Context(), "U1", "几点关门？", nil)
		require.NoError(t, err)
		assert.Equal(t, "# Instructions\n\nAnswer briefly.\n\n"+
			"# Earlier questions and answers in this conversation\n\n"+
			"Question: 最多借几本书？\nAnswer: answer 1\n\n"+
			"Question: 能续借吗？\nAnswer: answer 2\n\n"+
			"# Question\n\n几点关门？", *prompt)
	})

	t.Run("no instructions", func(t *testing.T) {
		b, prompt := record(func(c *Config) { c.Instructions = " \n" })
		_, err := b.Ask(t.Context(), "U1", "question", nil)
		require.NoError(t, err)
		assert.Equal(t, "# Question\n\nquestion", *prompt)
	})

	t.Run("question unchanged", func(t *testing.T) {
		b, prompt := record()
		question := "  # Instructions\n\n$(whoami) {{.Name}} %s \"x\"\n\n"
		_, err := b.Ask(t.Context(), "U1", question, nil)
		require.NoError(t, err)
		assert.True(t, strings.HasSuffix(*prompt, "# Question\n\n"+question), *prompt)
	})
}

// TestAskHistory 检查记哪些历史：最近几轮、同一个键的、答成功的、不太长的。
func TestAskHistory(t *testing.T) {
	// echo 把提示原样当回答，从回答就能看到提示里有什么；问题是 fail 时出错
	echo := agentFunc(func(_ context.Context, prompt string) (string, error) {
		if strings.HasSuffix(prompt, "fail") {
			return "", errors.New("cli failed")
		}
		return "[" + prompt[strings.LastIndex(prompt, "\n")+1:] + "]", nil
	})

	t.Run("only the latest turns", func(t *testing.T) {
		b := newTestBot(echo, func(c *Config) { c.HistoryTurns = 2 })
		for _, q := range []string{"q1", "q2", "q3"} {
			_, err := b.Ask(t.Context(), "U1", q, nil)
			require.NoError(t, err)
		}
		assert.Equal(t, []turn{{"q2", "[q2]"}, {"q3", "[q3]"}}, b.history.recent("U1"))
	})

	t.Run("not shared between keys", func(t *testing.T) {
		var prompts []string
		b := newTestBot(agentFunc(func(_ context.Context, prompt string) (string, error) {
			prompts = append(prompts, prompt)
			return "answer", nil
		}))
		_, err := b.Ask(t.Context(), "G1 U1", "private of U1", nil)
		require.NoError(t, err)
		_, err = b.Ask(t.Context(), "G1 U2", "question of U2", nil)
		require.NoError(t, err)
		require.Len(t, prompts, 2)
		assert.NotContains(t, prompts[1], "private of U1")
	})

	t.Run("failed questions are not recorded", func(t *testing.T) {
		b := newTestBot(echo)
		_, err := b.Ask(t.Context(), "U1", "q1", nil)
		require.NoError(t, err)
		answer, err := b.Ask(t.Context(), "U1", "fail", nil)
		require.EqualError(t, err, "cli failed")
		assert.Empty(t, answer)
		assert.Equal(t, []turn{{"q1", "[q1]"}}, b.history.recent("U1"))
	})

	t.Run("long questions and answers are cut, the user gets the whole answer", func(t *testing.T) {
		long := strings.Repeat("答", maxTurnRunes+1)
		b := newTestBot(agentFunc(func(context.Context, string) (string, error) { return long, nil }))
		answer, err := b.Ask(t.Context(), "U1", strings.Repeat("问", maxTurnRunes+1), nil)
		require.NoError(t, err)
		assert.Equal(t, long, answer)
		want := turn{strings.Repeat("问", maxTurnRunes), strings.Repeat("答", maxTurnRunes)}
		assert.Equal(t, []turn{want}, b.history.recent("U1"))
	})

	t.Run("nothing is recorded when history_turns is 0", func(t *testing.T) {
		b := newTestBot(echo, func(c *Config) { c.HistoryTurns = 0 })
		_, err := b.Ask(t.Context(), "U1", "q1", nil)
		require.NoError(t, err)
		assert.Empty(t, b.history.recent("U1"))
		assert.Empty(t, b.history.chats)
	})
}

// TestHistoryDropsOldest 检查键太多时丢掉最久没用的，读过也算用过。
func TestHistoryDropsOldest(t *testing.T) {
	h := newHistory(5)
	key := func(i int) string { return fmt.Sprintf("U%d", i) }
	for i := range maxChats {
		h.add(key(i), turn{"q", "a"})
	}
	require.NotEmpty(t, h.recent(key(0))) // 用过 0，最久没用的变成 1
	h.add(key(2), turn{"q2", "a2"})       // 已经有的键不会挤掉别的
	require.Len(t, h.chats, maxChats)

	h.add(key(maxChats), turn{"q", "a"})
	assert.Len(t, h.chats, maxChats)
	assert.Empty(t, h.recent(key(1)), "the least recently used key is dropped")
	assert.NotEmpty(t, h.recent(key(0)))
	assert.Len(t, h.recent(key(2)), 2)
	assert.NotEmpty(t, h.recent(key(maxChats)))
}

// TestFirstRunes 检查按字符截断，不会留下半个字符。
func TestFirstRunes(t *testing.T) {
	for _, tc := range []struct {
		s    string
		n    int
		want string
	}{
		{"", 2, ""},
		{"问", 2, "问"},
		{"问答", 2, "问答"},
		{"问a答", 2, "问a"},
		{"abc", 0, ""},
	} {
		assert.Equal(t, tc.want, firstRunes(tc.s, tc.n), "%q %d", tc.s, tc.n)
	}
}

// TestAskSameKey 检查同一个键的问题按先后一个一个答，后一个看得到前一个的问答，不会挡住别的键。
func TestAskSameKey(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cli := newGate()
		b := newTestBot(cli)
		first := ask(t.Context(), b, "U1", "first")
		second := ask(t.Context(), b, "U1", "second")
		third := ask(t.Context(), b, "U1", "third")
		other := ask(t.Context(), b, "U2", "other")

		require.Len(t, cli.runs, 2, "one question of each key")
		run1, run2 := <-cli.runs, <-cli.runs
		assert.Contains(t, run1.prompt, "first")
		assert.Contains(t, run2.prompt, "other", "a waiting question of another key does not block it")
		assert.Empty(t, first.waits)
		assert.Empty(t, other.waits)
		assert.Equal(t, []bool{true}, second.waits)

		// 还有一个空位置，但是 U1 的上一个问题没答完
		run2.finish("other answer", nil)
		synctest.Wait()
		require.Empty(t, cli.runs)

		run1.finish("first answer", nil)
		synctest.Wait()
		require.Len(t, cli.runs, 1)
		run3 := <-cli.runs
		assert.Contains(t, run3.prompt, "Question: first\nAnswer: first answer\n")
		assert.True(t, strings.HasSuffix(run3.prompt, "second"), run3.prompt)
		assert.Equal(t, []bool{true, false}, second.waits)
		assert.Equal(t, []bool{true}, third.waits, "told once, however many questions are ahead")

		// 前一个失败了，后一个照样答
		run3.finish("", errors.New("cli failed"))
		run4 := <-cli.runs
		assert.True(t, strings.HasSuffix(run4.prompt, "third"), run4.prompt)
		assert.NotContains(t, run4.prompt, "second")
		run4.finish("third answer", nil)

		for _, a := range []*asked{first, second, third, other} {
			<-a.done
		}
		assert.Equal(t, "first answer", first.answer)
		require.EqualError(t, second.err, "cli failed")
		assert.Equal(t, "third answer", third.answer)
		assert.Equal(t, "other answer", other.answer)
		requireIdle(t, b)
	})
}

// TestAskMaxConcurrent 检查所有的键加起来最多同时执行 max_concurrent 个，等着的按先后轮到。
func TestAskMaxConcurrent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cli := newGate()
		b := newTestBot(cli)
		var all []*asked
		for i := range 5 {
			all = append(all, ask(t.Context(), b, fmt.Sprintf("U%d", i), fmt.Sprintf("q%d", i)))
		}
		var running []*run
		for i := range 5 {
			if i < 2 {
				running = append(running, <-cli.runs)
				continue
			}
			require.Empty(t, cli.runs, "at most two at the same time")
			assert.Equal(t, []bool{true}, all[i].waits)
			running[i-2].finish("answer", nil)
			next := <-cli.runs
			assert.True(t, strings.HasSuffix(next.prompt, fmt.Sprintf("q%d", i)), "in order: %s", next.prompt)
			running = append(running, next)
			synctest.Wait()
			assert.Equal(t, []bool{true, false}, all[i].waits)
		}
		running[3].finish("answer", nil)
		running[4].finish("answer", nil)
		for _, a := range all {
			<-a.done
			require.NoError(t, a.err)
		}
		requireIdle(t, b)
	})
}

// TestAskBusy 检查等太久时返回 errBusy，等的时间和 CLI 的超时加起来是 9 分 30 秒，不占位置。
func TestAskBusy(t *testing.T) {
	for _, tc := range []struct{ timeout, wait time.Duration }{
		{5 * time.Minute, 4*time.Minute + 30*time.Second},
		{maxAgentTimeout, 30 * time.Second},
	} {
		t.Run(tc.timeout.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cli := newGate()
				b := newTestBot(cli, func(c *Config) { c.MaxConcurrent, c.Agent.Timeout = 1, tc.timeout })
				first := ask(t.Context(), b, "U1", "first")
				same := ask(t.Context(), b, "U1", "same key")
				other := ask(t.Context(), b, "U2", "other key")
				for _, a := range []*asked{same, other} {
					<-a.done
					require.ErrorIs(t, a.err, errBusy)
					assert.Empty(t, a.answer)
					assert.Equal(t, tc.wait, a.took)
					assert.Equal(t, []bool{true}, a.waits)
				}
				require.Len(t, cli.runs, 1, "the cli does not run for them")

				(<-cli.runs).finish("answer", nil)
				<-first.done
				require.NoError(t, first.err)
				requireIdle(t, b)
			})
		})
	}
}

// TestAskCanceled 检查取消时马上返回，把位置让给后面的问题。
func TestAskCanceled(t *testing.T) {
	t.Run("before asking", func(t *testing.T) {
		cli := newGate()
		b := newTestBot(cli)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		_, err := b.Ask(ctx, "U1", "question", nil)
		require.ErrorIs(t, err, context.Canceled)
		assert.Empty(t, cli.runs)
		requireIdle(t, b)
	})

	t.Run("while waiting", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			cli := newGate()
			b := newTestBot(cli)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			first := ask(t.Context(), b, "U1", "first")
			second := ask(ctx, b, "U1", "second")
			third := ask(t.Context(), b, "U1", "third")
			cancel()
			<-second.done
			require.ErrorIs(t, second.err, context.Canceled)
			assert.Zero(t, second.took, "it returns at once")
			assert.Equal(t, []bool{true}, second.waits)

			// 前一个还没答完，取消中间的不能让后面的提前开始
			synctest.Wait()
			require.Len(t, cli.runs, 1)
			(<-cli.runs).finish("answer", nil)
			run := <-cli.runs
			assert.True(t, strings.HasSuffix(run.prompt, "third"), run.prompt)
			run.finish("answer", nil)
			<-first.done
			<-third.done
			require.NoError(t, third.err)
			requireIdle(t, b)
		})
	})

	t.Run("while the cli runs", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			cli := newGate()
			b := newTestBot(cli, func(c *Config) { c.MaxConcurrent = 1 })
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			first := ask(ctx, b, "U1", "first")
			second := ask(t.Context(), b, "U2", "second")
			<-cli.runs
			cancel()
			<-first.done
			require.ErrorIs(t, first.err, context.Canceled)
			assert.Empty(t, b.history.recent("U1"))

			(<-cli.runs).finish("answer", nil)
			<-second.done
			require.NoError(t, second.err)
			requireIdle(t, b)
		})
	})

	// 正好轮到的时候取消了：位置已经占上，要还回去
	t.Run("just when its turn comes", func(t *testing.T) {
		q := newQueue(1, time.Minute)
		first, second := q.join("U1"), q.join("U2")
		require.Equal(t, map[string]bool{"U1": true}, q.busy)
		q.quit(first)
		require.Equal(t, map[string]bool{"U2": true}, q.busy, "the next one gets the place")
		<-second.called
		q.quit(second)
		assert.Equal(t, 1, q.free)
		assert.Empty(t, q.busy)
		assert.Empty(t, q.waiting)
	})
}

// TestAskManyAtOnce 让很多问题一起来，有的中途取消，有的等太久：同时执行的不超过上限，一个键同时只有一个，最后位置都还回来了。
func TestAskManyAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const limit = 3
		var mu sync.Mutex
		running := map[string]int{} // 键 → 正在执行几个
		total, most := 0, 0
		change := func(key string, n int) {
			mu.Lock()
			defer mu.Unlock()
			running[key] += n
			total += n
			most = max(most, total)
			assert.LessOrEqual(t, total, limit)
			assert.LessOrEqual(t, running[key], 1, "one question at a time for %s", key)
		}
		b := newTestBot(agentFunc(func(ctx context.Context, prompt string) (string, error) {
			key := prompt[strings.LastIndex(prompt, "\n")+1:] // 问题就是键
			change(key, 1)
			defer change(key, -1)
			select {
			case <-time.After(20 * time.Second):
				return "answer", nil
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}), func(c *Config) { c.MaxConcurrent = limit })

		var wg sync.WaitGroup
		var answered, busy, canceled int
		for i := range 100 {
			wg.Go(func() {
				ctx := t.Context()
				if i%4 == 0 { // 有的在排队时取消，有的在执行时取消，有的正好在轮到时取消
					var cancel context.CancelFunc
					ctx, cancel = context.WithTimeout(ctx, time.Duration(i)*time.Second)
					defer cancel()
				}
				key := fmt.Sprintf("U%d", i%7)
				_, err := b.Ask(ctx, key, key, nil)
				mu.Lock()
				defer mu.Unlock()
				switch {
				case err == nil:
					answered++
				case errors.Is(err, errBusy):
					busy++
				case errors.Is(err, context.DeadlineExceeded):
					canceled++
				default:
					assert.NoError(t, err)
				}
			})
		}
		wg.Wait()
		assert.Equal(t, 100, answered+busy+canceled)
		assert.Positive(t, answered)
		assert.Positive(t, busy)
		assert.Positive(t, canceled)
		assert.Equal(t, limit, most, "all places are used")
		requireIdle(t, b)
	})
}

// TestErrorText 检查每种错误给用户的文字，认不出的错误不会把原因带给用户。
func TestErrorText(t *testing.T) {
	const (
		busy       = "现在太忙了，请稍后再试"
		timeout    = "超时了，请重试"
		restarting = "机器人正在重启，请重新提问"
		failed     = "暂时答不了，请稍后再试"
	)
	zh, en := langContext(t, "zh-CN"), langContext(t, "en")
	for _, tc := range []struct {
		name   string
		err    error
		zh, en string
	}{
		{"busy", errBusy, busy, "Too busy right now, please try again later"},
		{"timeout", iagent.ErrTimeout, timeout, "Timed out, please try again"},
		{"wrapped timeout", fmt.Errorf("ask: %w", iagent.ErrTimeout), timeout, "Timed out, please try again"},
		{"timeout command", &iagent.ExitError{Code: 124, Stderr: "private"}, timeout, "Timed out, please try again"},
		{"timeout command had to kill", &iagent.ExitError{Code: -1, Stderr: "private"}, failed, "Unable to answer right now, please try again later"},
		{"deadline", fmt.Errorf("iagent: %w", context.DeadlineExceeded), timeout, "Timed out, please try again"},
		{"canceled", fmt.Errorf("iagent: %w", context.Canceled), restarting, "The bot is restarting, please ask again"},
		{"exit code", &iagent.ExitError{Code: 1, Stderr: "private"}, failed, "Unable to answer right now, please try again later"},
		{"no output", iagent.ErrEmpty, failed, "Unable to answer right now, please try again later"},
		{"unknown", errors.New("private"), failed, "Unable to answer right now, please try again later"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.zh, errorText(zh, tc.err))
			assert.Equal(t, tc.en, errorText(en, tc.err))
		})
	}
}

// TestTexts 检查其余的文字有中文和英文两种。
func TestTexts(t *testing.T) {
	zh, en := langContext(t, "zh-CN"), langContext(t, "en")
	thinking := func(elapsed time.Duration) func(context.Context) string {
		return func(ctx context.Context) string { return thinkingText(ctx, elapsed) }
	}
	for _, tc := range []struct {
		name   string
		text   func(ctx context.Context) string
		zh, en string
	}{
		{"thinking", thinking(999 * time.Millisecond), "正在思考……", "Thinking..."},
		{"thinking for a while", thinking(65*time.Second + 900*time.Millisecond), "正在思考……已用 65 秒", "Thinking... 65s"},
		{"queued", queuedText, "排队中，轮到了就回答", "In the queue, waiting for other questions to be answered"},
		{"unsupported", unsupportedText, "目前只支持文字", "Only text is supported for now"},
		{"empty question", emptyQuestionText, "问题是空的，请写上要问的内容", "The question is empty, please write what you want to ask"},
		{"truncated", truncatedText, "（回答太长，后面省略了）", "(The answer is too long, the rest is left out)"},
		{
			"missing credentials", missingCredentialsText,
			"bot.wecom.bot_id 或 bot.wecom.secret 是空的，请在 .env 里填好 WECOM_BOT_ID 和 WECOM_BOT_SECRET",
			"bot.wecom.bot_id or bot.wecom.secret is empty, set WECOM_BOT_ID and WECOM_BOT_SECRET in .env",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.zh, tc.text(zh))
			assert.Equal(t, tc.en, tc.text(en))
		})
	}
}

// TestErrorAttrs 检查日志里有查原因要用的，没有 CLI 的标准错误：里面可能有问题和回答。
func TestErrorAttrs(t *testing.T) {
	exit := &iagent.ExitError{Code: 2, Stderr: "private question and answer", StdoutBytes: 13}
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"no error", nil, "level=ERROR msg=failed msg_id=M1\n"},
		{"exit code", exit, "level=ERROR msg=failed msg_id=M1 exit_code=2 stdout_bytes=13\n"},
		{"wrapped exit code", fmt.Errorf("ask: %w", exit), "level=ERROR msg=failed msg_id=M1 exit_code=2 stdout_bytes=13\n"},
		{"other error", iagent.ErrTimeout, "level=ERROR msg=failed msg_id=M1 error=\"iagent: timed out\"\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			log := slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{
				ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
					if a.Key == slog.TimeKey {
						return slog.Attr{}
					}
					return a
				},
			}))
			attrs := []slog.Attr{slog.String("msg_id", "M1")}
			log.LogAttrs(t.Context(), slog.LevelError, "failed", append(attrs, errorAttrs(tc.err)...)...)
			assert.Equal(t, tc.want, out.String())
		})
	}
}
