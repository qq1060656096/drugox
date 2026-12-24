package bot

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/templates/profiles/wecom-bot/internal/infra/iagent"
	"github.com/qq1060656096/drugox/templates/profiles/wecom-bot/internal/infra/iwecom"
	"github.com/qq1060656096/drugox/templates/profiles/wecom-bot/internal/infra/iwecom/iwecomtest"
)

// 这里的测试分两种：名字以 TestRun 开头的真的连假企业微信 iwecomtest，CLI 用 bot_test.go 的 gate 控制；
// 其余和时间有关的在 synctest 里直接调用 responder.handle，回复用 fakeReply 记下来，等几分钟不用真的等。

const (
	testSecret = "top-secret"
	// testTimeout 是等一件事发生最多多久，只有测试要失败时才会等满。
	testTimeout = 20 * time.Second
)

// wecomBot 创建连 srv、执行 cli 的 Bot。日志写到返回的 buffer，要等 bot run 返回以后才能读。
func wecomBot(srv *iwecomtest.Server, cli agent) (*Bot, *bytes.Buffer) {
	b := newTestBot(cli, func(c *Config) {
		c.WeCom = WeComConfig{URL: srv.URL, BotID: "BOT", Secret: testSecret}
	})
	log := new(bytes.Buffer)
	b.log = slog.New(slog.NewTextHandler(log, &slog.HandlerOptions{Level: slog.LevelDebug}))
	return b, log
}

// serving 是在后台执行的 bot run。
type serving struct {
	t      *testing.T
	cancel context.CancelFunc
	done   chan struct{}
	err    error // done 关闭后才能读
}

// serve 在后台执行 fn，如 responder.run，给用户的文字用中文。测试结束时取消它的 ctx，等它返回。
func serve(t *testing.T, fn func(ctx context.Context) error) *serving {
	t.Helper()
	ctx, cancel := context.WithCancel(langContext(t, "zh-CN"))
	s := &serving{t: t, cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(s.done)
		s.err = fn(ctx)
	}()
	t.Cleanup(func() { _ = s.stop() })
	return s
}

// stop 取消 ctx，返回 fn 的返回值。
func (s *serving) stop() error {
	s.t.Helper()
	s.cancel()
	return s.wait()
}

// wait 等 fn 返回，返回它的返回值。
func (s *serving) wait() error {
	s.t.Helper()
	receive(s.t, s.done)
	return s.err
}

// receive 从 ch 收一个值，一直收不到时测试失败。
func receive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(testTimeout):
		require.FailNow(t, "timed out waiting on a channel")
		panic("unreachable")
	}
}

// TestRunAnswers 检查单聊和群里的问答：群里的 @机器人名 去掉了，每个人在每个会话里的历史是分开的。
func TestRunAnswers(t *testing.T) {
	srv, cli := iwecomtest.New(t), newGate()
	b, _ := wecomBot(srv, cli)
	s := serve(t, newResponder(b).run)

	const noHistory = "# Instructions\n\nAnswer briefly.\n\n# Question\n\n"
	for _, tc := range []struct {
		name   string
		send   iwecomtest.Message
		answer string
		prompt string // CLI 应该收到的
	}{
		{
			"single chat",
			iwecomtest.Message{UserID: "U1", Text: "最多借几本书？"}, "5 本",
			noHistory + "最多借几本书？",
		},
		{
			"group chat",
			iwecomtest.Message{ChatID: "G1", UserID: "U1", Text: "@图书馆助手 能续借吗？"}, "能",
			noHistory + "能续借吗？",
		},
		{
			"another user in the same group",
			iwecomtest.Message{ChatID: "G1", UserID: "U2", Text: "@图书馆助手 几点关门？"}, "21 点",
			noHistory + "几点关门？",
		},
		{
			"the first user in the group again",
			iwecomtest.Message{ChatID: "G1", UserID: "U1", Text: "@图书馆助手 能续几次？"}, "1 次",
			"# Instructions\n\nAnswer briefly.\n\n" +
				"# Earlier questions and answers in this conversation\n\nQuestion: 能续借吗？\nAnswer: 能\n\n" +
				"# Question\n\n能续几次？",
		},
		{
			"voice",
			iwecomtest.Message{UserID: "U3", Type: "voice", Text: "几点开门"}, "9 点",
			noHistory + "几点开门",
		},
	} {
		reqID := srv.Send(tc.send)
		run := receive(t, cli.runs)
		assert.Equal(t, tc.prompt, run.prompt, tc.name)
		run.finish(tc.answer, nil)
		assert.Equal(t, tc.answer, srv.WaitFinish(reqID).Content, tc.name)
	}
	require.NoError(t, s.stop())
	requireIdle(t, b)
}

// TestRunProgress 检查先回复“正在思考”，再刷新已用的时间，最后换成回答：几次用同一个 streamID，只有最后一次 Finish。
func TestRunProgress(t *testing.T) {
	srv, cli := iwecomtest.New(t), newGate()
	b, _ := wecomBot(srv, cli)
	r := newResponder(b)
	r.refreshInterval = 10 * time.Millisecond
	s := serve(t, r.run)

	reqID := srv.Send(iwecomtest.Message{UserID: "U1", Text: "question"})
	run := receive(t, cli.runs)
	srv.WaitReplies(reqID, 2) // 过了 1 秒，文字变了才会发第二次
	run.finish("answer", nil)
	srv.WaitFinish(reqID)
	require.NoError(t, s.stop())

	replies := srv.Replies(reqID)
	last := len(replies) - 1
	assert.Equal(t, "正在思考……", replies[0].Content)
	for i, reply := range replies {
		assert.NotEmpty(t, reply.StreamID)
		assert.Equal(t, replies[0].StreamID, reply.StreamID, "reply %d", i)
		assert.Equal(t, i == last, reply.Finish, "reply %d", i)
		if 0 < i && i < last {
			assert.Regexp(t, `^正在思考……已用 \d+ 秒$`, reply.Content)
		}
	}
	assert.Equal(t, "answer", replies[last].Content)
}

// TestRunWithoutAsking 检查不用交给 CLI 的消息：不支持的类型、空的问题，以及重复收到的消息。
func TestRunWithoutAsking(t *testing.T) {
	srv, cli := iwecomtest.New(t), newGate()
	b, _ := wecomBot(srv, cli)
	s := serve(t, newResponder(b).run)

	for _, tc := range []struct {
		name string
		send iwecomtest.Message
		want string
	}{
		{"image", iwecomtest.Message{UserID: "U1", Type: "image"}, "目前只支持文字"},
		{"text and image", iwecomtest.Message{UserID: "U1", Type: "mixed"}, "目前只支持文字"},
		{"blank", iwecomtest.Message{UserID: "U1", Text: " \n"}, "问题是空的，请写上要问的内容"},
		{"only a mention", iwecomtest.Message{ChatID: "G1", UserID: "U1", Text: "@图书馆助手 "}, "问题是空的，请写上要问的内容"},
	} {
		reqID := srv.Send(tc.send)
		assert.Equal(t, tc.want, srv.WaitFinish(reqID).Content, tc.name)
		assert.Len(t, srv.Replies(reqID), 1, tc.name)
	}
	require.Empty(t, cli.runs)

	first := srv.Send(iwecomtest.Message{MsgID: "M1", UserID: "U1", Text: "question"})
	run := receive(t, cli.runs)
	again := srv.Send(iwecomtest.Message{MsgID: "M1", UserID: "U1", Text: "question"})
	run.finish("answer", nil)
	assert.Equal(t, "answer", srv.WaitFinish(first).Content)
	// 消息按先后收到，所以这一条答完时重复的那条已经在处理；bot run 返回时它也处理完了
	srv.WaitFinish(srv.Send(iwecomtest.Message{UserID: "U1", Type: "image"}))
	require.NoError(t, s.stop())
	assert.Empty(t, srv.Replies(again), "a duplicate gets no reply")
	assert.Empty(t, cli.runs, "a duplicate is not answered again")
}

// TestRunLogs 检查 CLI 失败时用户看不到它的输出，日志里有查问题要用的，没有问题、回答和 Secret。
func TestRunLogs(t *testing.T) {
	srv, cli := iwecomtest.New(t), newGate()
	b, log := wecomBot(srv, cli)
	s := serve(t, newResponder(b).run)

	answered := srv.Send(iwecomtest.Message{MsgID: "M1", UserID: "U1", Text: "private question"})
	receive(t, cli.runs).finish("private answer", nil)
	assert.Equal(t, "private answer", srv.WaitFinish(answered).Content)

	failed := srv.Send(iwecomtest.Message{MsgID: "M2", ChatID: "G1", UserID: "U2", Text: "@bot private question"})
	receive(t, cli.runs).finish("", &iagent.ExitError{Code: 3, Stderr: "private question, private answer", StdoutBytes: 13})
	assert.Equal(t, "暂时答不了，请稍后再试", srv.WaitFinish(failed).Content)

	unsupported := srv.Send(iwecomtest.Message{MsgID: "M3", UserID: "U3", Type: "image"})
	srv.WaitFinish(unsupported)
	require.NoError(t, s.stop())

	out := log.String()
	assert.Regexp(t, `level=INFO msg="message handled" msg_id=M1 user_id=U1 chat_type=single duration=\S+ result=answered\n`, out)
	assert.Regexp(t, `level=ERROR msg="message handled" msg_id=M2 user_id=U2 chat_type=group duration=\S+ result=failed exit_code=3 stdout_bytes=13\n`, out)
	assert.Regexp(t, `level=INFO msg="message handled" msg_id=M3 user_id=U3 chat_type=single duration=\S+ result=unsupported\n`, out)
	assert.NotContains(t, out, "private")
	assert.NotContains(t, out, testSecret)
}

// TestRunLongAnswer 检查太长的回答截断后才发出去。
func TestRunLongAnswer(t *testing.T) {
	srv, cli := iwecomtest.New(t), newGate()
	b, _ := wecomBot(srv, cli)
	serve(t, newResponder(b).run)

	reqID := srv.Send(iwecomtest.Message{UserID: "U1", Text: "question"})
	receive(t, cli.runs).finish(strings.Repeat("答", maxReplyBytes), nil)
	got := srv.WaitFinish(reqID).Content
	assert.LessOrEqual(t, len(got), maxReplyBytes)
	assert.True(t, utf8.ValidString(got))
	assert.True(t, strings.HasSuffix(got, "答\n\n（回答太长，后面省略了）"))
}

// TestRunReconnect 检查答完时正好断线，重连后把回答发出去，还是同一条。
func TestRunReconnect(t *testing.T) {
	srv, cli := iwecomtest.New(t), newGate()
	b, _ := wecomBot(srv, cli)
	r := newResponder(b)
	r.retryInterval = 10 * time.Millisecond
	s := serve(t, r.run)

	reqID := srv.Send(iwecomtest.Message{UserID: "U1", Text: "question"})
	run := receive(t, cli.runs)
	first := srv.WaitReplies(reqID, 1)[0]
	srv.Disconnect()
	run.finish("answer", nil)

	last := srv.WaitFinish(reqID)
	assert.Equal(t, "answer", last.Content)
	assert.Equal(t, 1, first.Conn)
	assert.Equal(t, 2, last.Conn, "it is sent over the new connection")
	assert.Equal(t, first.StreamID, last.StreamID)
	require.NoError(t, s.stop())
}

// TestRunKicked 检查被新连接踢掉时正常结束，不重连，日志里说明原因。
func TestRunKicked(t *testing.T) {
	srv, cli := iwecomtest.New(t), newGate()
	b, log := wecomBot(srv, cli)
	s := serve(t, newResponder(b).run)

	reqID := srv.Send(iwecomtest.Message{UserID: "U1", Text: "question"})
	receive(t, cli.runs) // 还没答完
	srv.Kick()
	require.NoError(t, s.wait())
	assert.Equal(t, 1, srv.Connections(), "it does not connect again")
	assert.Contains(t, log.String(), `level=WARN msg="stopped: another process connected to wecom with the same bot"`)
	for _, reply := range srv.Replies(reqID) {
		assert.False(t, reply.Finish, "it cannot reply any more")
	}
	requireIdle(t, b)
}

// TestRunSignal 真的给测试程序自己发信号，检查 bot run 命令告诉没答完的人机器人正在重启，然后正常结束。
func TestRunSignal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("windows cannot send these signals to a process")
	}
	for _, sig := range []os.Signal{os.Interrupt, syscall.SIGTERM} {
		t.Run(sig.String(), func(t *testing.T) {
			srv, cli := iwecomtest.New(t), newGate()
			b, _ := wecomBot(srv, cli)
			s := serve(t, func(ctx context.Context) error {
				cmd := runCommand(ctx, func() *Bot { return b })
				cmd.SetArgs([]string{}) // 不设的话 cobra 会用测试程序的参数
				cmd.SetOut(io.Discard)
				cmd.SetErr(io.Discard)
				return cmd.ExecuteContext(ctx)
			})

			running := srv.Send(iwecomtest.Message{UserID: "U1", Text: "first"})
			receive(t, cli.runs)
			queued := srv.Send(iwecomtest.Message{UserID: "U1", Text: "second"})
			srv.WaitReplies(queued, 2) // “正在思考”和“排队中”

			// 收到了消息，说明命令已经在处理信号，不会把测试程序结束掉
			self, err := os.FindProcess(os.Getpid())
			require.NoError(t, err)
			require.NoError(t, self.Signal(sig))
			require.NoError(t, s.wait())
			for _, reqID := range []string{running, queued} {
				assert.Equal(t, "机器人正在重启，请重新提问", srv.WaitFinish(reqID).Content)
			}
			requireIdle(t, b)
		})
	}
}

// TestRunRefuses 检查没填 BotID、Secret 或者 CLI 没装时直接报错，不连接；第一次订阅就失败时报出错误码。
func TestRunRefuses(t *testing.T) {
	const missing = "bot.wecom.bot_id 或 bot.wecom.secret 是空的，请在 .env 里填好 WECOM_BOT_ID 和 WECOM_BOT_SECRET"
	for _, tc := range []struct{ name, botID, secret, command, want string }{
		{"no bot id", "", testSecret, "", missing},
		{"no secret", "BOT", "", "", missing},
		{"cli not installed", "BOT", testSecret, "bot-no-such-cli", `cannot find command "bot-no-such-cli"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := iwecomtest.New(t)
			conf := botConfig(t, "echo")
			conf["wecom"] = map[string]any{"url": srv.URL, "bot_id": tc.botID, "secret": tc.secret}
			if tc.command != "" {
				conf["agent"] = map[string]any{"command": []string{tc.command}, "timeout": "1m"}
			}
			_, _, err := runApp(t, conf, "zh-CN", "bot", "run")
			require.ErrorContains(t, err, tc.want)
			assert.Zero(t, srv.Connections(), "it does not connect")
		})
	}

	t.Run("subscription rejected", func(t *testing.T) {
		srv := iwecomtest.New(t)
		srv.RejectSubscribe(853000, "invalid secret")
		b, _ := wecomBot(srv, newGate())
		err := serve(t, newResponder(b).run).wait()
		apiErr, ok := errors.AsType[*iwecom.APIError](err)
		require.True(t, ok, "%v", err)
		assert.Equal(t, 853000, apiErr.Code)
		assert.NotContains(t, err.Error(), testSecret)
	})
}

// sentReply 是 fakeReply 记下的一次回复。
type sentReply struct {
	after   time.Duration // 创建 fakeReply 以后过了多久
	content string
	finish  bool
}

// fakeReply 代替 iwecom.Client 的 ReplyStream，在 synctest 里用：记下每次回复，默认都成功。
type fakeReply struct {
	start time.Time
	fail  func(finish bool) error // 不是 nil 时由它决定结果，可以在里面睡一会儿，像等回执一样

	mu   sync.Mutex
	sent map[string][]sentReply // ReqID → 对它的回复
}

// newFakeResponder 创建用 b 回答的 responder，它的回复都记在返回的 fakeReply 里。
func newFakeResponder(b *Bot) (*responder, *fakeReply) {
	f := &fakeReply{start: time.Now(), sent: map[string][]sentReply{}}
	r := newResponder(b)
	r.reply = f.reply
	return r, f
}

// reply 的参数和 ReplyStream 一样；ctx 已经取消时也一样不发。
func (f *fakeReply) reply(ctx context.Context, reqID, _, content string, finish bool) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	f.mu.Lock()
	f.sent[reqID] = append(f.sent[reqID], sentReply{time.Since(f.start), content, finish})
	f.mu.Unlock()
	if f.fail == nil {
		return nil
	}
	return f.fail(finish)
}

// to 返回对用户 userID 那条消息的回复。
func (f *fakeReply) to(userID string) []sentReply {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.sent["req-"+userID])
}

// final 返回对用户 userID 那条消息的最后的回复，重发过的有好几次。
func (f *fakeReply) final(userID string) []sentReply {
	return slices.DeleteFunc(f.to(userID), func(s sentReply) bool { return !s.finish })
}

// textFrom 返回用户 userID 在单聊里问的一个问题。
func textFrom(userID string) *iwecom.Message {
	return &iwecom.Message{
		ReqID: "req-" + userID, MsgID: "msg-" + userID, ChatType: "single", UserID: userID, Type: "text", Text: "question",
	}
}

// handling 在后台执行 r.handle，处理完时关闭返回的通道。要在 synctest 里调用：返回时它已经停在等待的地方，或者处理完了。
func handling(ctx context.Context, r *responder, m *iwecom.Message) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.handle(ctx, m)
	}()
	synctest.Wait()
	return done
}

// TestProgress 检查每 5 秒刷新一次已用的时间，排队时换成“排队中”，轮到了再换回来，答完以后不再刷新。
func TestProgress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cli := newGate()
		r, f := newFakeResponder(newTestBot(cli, func(c *Config) { c.MaxConcurrent = 1 }))
		ctx := langContext(t, "zh-CN")
		first, second := handling(ctx, r, textFrom("U1")), handling(ctx, r, textFrom("U2"))

		time.Sleep(12 * time.Second)
		(<-cli.runs).finish("answer 1", nil)
		<-first
		time.Sleep(4 * time.Second)
		(<-cli.runs).finish("answer 2", nil)
		<-second
		time.Sleep(time.Minute) // 之后不再有刷新

		assert.Equal(t, []sentReply{
			{0, "正在思考……", false},
			{5 * time.Second, "正在思考……已用 5 秒", false},
			{10 * time.Second, "正在思考……已用 10 秒", false},
			{12 * time.Second, "answer 1", true},
		}, f.to("U1"))
		assert.Equal(t, []sentReply{
			{0, "正在思考……", false},
			{0, "排队中，轮到了就回答", false}, // 一直在排队，文字没有变，不用再发
			{12 * time.Second, "正在思考……已用 12 秒", false},
			{15 * time.Second, "正在思考……已用 15 秒", false},
			{16 * time.Second, "answer 2", true},
		}, f.to("U2"))
	})
}

// TestProgressFails 检查刷新失败不影响后面的刷新和最后的回答。
func TestProgressFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cli := newGate()
		r, f := newFakeResponder(newTestBot(cli))
		f.fail = func(finish bool) error {
			if finish {
				return nil
			}
			return iwecom.ErrDisconnected
		}
		done := handling(langContext(t, "zh-CN"), r, textFrom("U1"))
		time.Sleep(6 * time.Second)
		(<-cli.runs).finish("answer", nil)
		<-done
		assert.Equal(t, []sentReply{
			{0, "正在思考……", false},
			{5 * time.Second, "正在思考……已用 5 秒", false},
			{6 * time.Second, "answer", true},
		}, f.to("U1"))
	})
}

// TestFinalReplyRetries 检查最后的回复发不出去时：断线和等不到回执时每 3 秒再发一次，最晚到 9 分 30 秒；别的错误不再发。
func TestFinalReplyRetries(t *testing.T) {
	disconnected := fmt.Errorf("%w: offline", iwecom.ErrDisconnected)
	for _, tc := range []struct {
		name   string
		answer time.Duration // CLI 用多久才给出回答
		fail   func(attempt int, after time.Duration) error
		want   []time.Duration // 每次在什么时候发，nil 表示只看下面两项
		count  int
		last   time.Duration
	}{
		{
			name: "disconnected for a while",
			fail: func(_ int, after time.Duration) error {
				if after < 7*time.Second {
					return disconnected
				}
				return nil
			},
			want: []time.Duration{0, 3 * time.Second, 6 * time.Second, 9 * time.Second},
		},
		{
			name: "no ack",
			fail: func(attempt int, _ time.Duration) error {
				if attempt < 3 {
					time.Sleep(10 * time.Second)
					return fmt.Errorf("%w in 10s", iwecom.ErrNoAck)
				}
				return nil
			},
			want: []time.Duration{0, 13 * time.Second, 26 * time.Second},
		},
		{
			name: "rejected",
			fail: func(int, time.Duration) error { return &iwecom.APIError{Code: 45009, Msg: "too often"} },
			want: []time.Duration{0},
		},
		{
			name:  "disconnected all the time",
			fail:  func(int, time.Duration) error { return disconnected },
			count: 191, last: answerLimit,
		},
		{
			name:   "sent once even when it is late",
			answer: answerLimit + 4*time.Second,
			fail:   func(int, time.Duration) error { return disconnected },
			want:   []time.Duration{answerLimit + 4*time.Second},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var log bytes.Buffer
				b := newTestBot(agentFunc(func(context.Context, string) (string, error) {
					time.Sleep(tc.answer)
					return "answer", nil
				}))
				b.log = slog.New(slog.NewTextHandler(&log, nil))
				r, f := newFakeResponder(b)
				attempts := 0
				var last error
				f.fail = func(finish bool) error {
					if !finish {
						return nil
					}
					attempts++
					last = tc.fail(attempts, time.Since(f.start))
					return last
				}
				r.handle(langContext(t, "zh-CN"), textFrom("U1"))
				time.Sleep(time.Minute) // 之后不再发

				var at []time.Duration
				for _, s := range f.final("U1") {
					assert.Equal(t, "answer", s.content)
					at = append(at, s.after)
				}
				if tc.want != nil {
					assert.Equal(t, tc.want, at)
				} else {
					require.Len(t, at, tc.count)
					assert.Equal(t, tc.last, at[len(at)-1])
				}
				if last == nil {
					assert.NotContains(t, log.String(), "final reply not delivered")
				} else {
					assert.Contains(t, log.String(), `level=ERROR msg="final reply not delivered" msg_id=msg-U1`)
					assert.Contains(t, log.String(), last.Error())
				}
			})
		})
	}
}

// TestStopping 检查退出时最后的回复：不等 CLI 结束，已经有的回答不丢，正在等着重发的马上再发一次。
func TestStopping(t *testing.T) {
	const restarting = "机器人正在重启，请重新提问"

	t.Run("the cli cannot be stopped", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			exit := make(chan struct{})
			r, f := newFakeResponder(newTestBot(agentFunc(func(context.Context, string) (string, error) {
				<-exit // 不理 ctx，像用 sudo 换了账号执行的 CLI
				return "too late", nil
			})))
			ctx, cancel := context.WithCancel(langContext(t, "zh-CN"))
			defer cancel()
			done := handling(ctx, r, textFrom("U1"))
			time.Sleep(time.Second)
			cancel()
			synctest.Wait()
			assert.Equal(t, []sentReply{{time.Second, restarting, true}}, f.final("U1"), "the user is told at once")
			select {
			case <-done:
				assert.Fail(t, "it returned before the cli ended")
			default:
			}

			close(exit)
			<-done
			assert.Len(t, f.final("U1"), 1)
		})
	})

	t.Run("the cli got the signal too", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r, f := newFakeResponder(newTestBot(agentFunc(func(ctx context.Context, _ string) (string, error) {
				<-ctx.Done()
				return "", &iagent.ExitError{Code: 130}
			})))
			ctx, cancel := context.WithCancel(langContext(t, "zh-CN"))
			defer cancel()
			done := handling(ctx, r, textFrom("U1"))
			cancel()
			<-done
			assert.Equal(t, []sentReply{{0, restarting, true}}, f.final("U1"))
		})
	})

	t.Run("the answer is ready", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			cli := newGate()
			r, f := newFakeResponder(newTestBot(cli))
			f.fail = func(finish bool) error {
				if !finish {
					time.Sleep(time.Second) // 第一次回复还在等回执时，先答完了，再收到信号
				}
				return nil
			}
			ctx, cancel := context.WithCancel(langContext(t, "zh-CN"))
			defer cancel()
			done := handling(ctx, r, textFrom("U1"))
			(<-cli.runs).finish("answer", nil)
			synctest.Wait()
			cancel()
			<-done
			assert.Equal(t, []sentReply{{time.Second, "answer", true}}, f.final("U1"))
		})
	})

	t.Run("while waiting to send again", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r, f := newFakeResponder(newTestBot(agentFunc(func(context.Context, string) (string, error) {
				return "answer", nil
			})))
			f.fail = func(finish bool) error {
				if finish {
					return iwecom.ErrDisconnected
				}
				return nil
			}
			ctx, cancel := context.WithCancel(langContext(t, "zh-CN"))
			defer cancel()
			done := handling(ctx, r, textFrom("U1"))
			time.Sleep(4 * time.Second)
			cancel()
			<-done
			assert.Equal(t, 4*time.Second, time.Since(f.start), "it does not wait any more")
			assert.Equal(t, []sentReply{
				{0, "answer", true}, {3 * time.Second, "answer", true}, {4 * time.Second, "answer", true},
			}, f.final("U1"))
		})
	})
}

// TestOverdue 检查 CLI 一直结束不了时，在企业微信的 10 分钟之内告诉用户超时了，之后不再刷新。
func TestOverdue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		exit := make(chan struct{})
		r, f := newFakeResponder(newTestBot(agentFunc(func(context.Context, string) (string, error) {
			<-exit
			return "too late", nil
		})))
		done := handling(langContext(t, "zh-CN"), r, textFrom("U1"))
		time.Sleep(time.Hour)
		close(exit)
		<-done
		replies := f.to("U1")
		assert.Equal(t, sentReply{overdueLimit, "超时了，请重试", true}, replies[len(replies)-1])
		assert.Len(t, f.final("U1"), 1)
		assert.Less(t, overdueLimit, 10*time.Minute)
	})
}

// TestQuestionOf 检查从消息里取出问题：只有群里的消息去掉开头的 @机器人名。
func TestQuestionOf(t *testing.T) {
	for _, tc := range []struct{ name, chatType, text, want string }{
		{"single", "single", " 最多借几本？\n", "最多借几本？"},
		{"single starting with a mention", "single", "@张三 是谁？", "@张三 是谁？"},
		{"group", "group", "@机器人 最多借几本？", "最多借几本？"},
		{"group with a special space", "group", "@机器人\u2005最多借几本？", "最多借几本？"},
		{"group with more spaces", "group", " @机器人 \n 最多 借几本？ ", "最多 借几本？"},
		{"group with another mention", "group", "@机器人 @张三 能借吗？", "@张三 能借吗？"},
		{"group without a mention", "group", "最多借几本？", "最多借几本？"},
		{"group with only a mention", "group", "@机器人", ""},
		{"no text", "single", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, questionOf(&iwecom.Message{ChatType: tc.chatType, Text: tc.text}))
		})
	}
}

// TestTruncate 检查截断后不超过企业微信的限制，不留下半个字符，不太长的不变。
func TestTruncate(t *testing.T) {
	ctx := langContext(t, "zh-CN")
	const note = "\n\n（回答太长，后面省略了）"

	exact := strings.Repeat("a", maxReplyBytes)
	assert.True(t, exact == truncate(ctx, exact), "an answer of the maximum size is not changed")

	for name, text := range map[string]string{
		"one byte too long": exact + "a",
		"3-byte characters": strings.Repeat("答", maxReplyBytes),
		"shifted by 1":      "a" + strings.Repeat("答", maxReplyBytes),
		"shifted by 2":      "aa" + strings.Repeat("答", maxReplyBytes),
		"4-byte characters": "a" + strings.Repeat("📚", maxReplyBytes),
	} {
		t.Run(name, func(t *testing.T) {
			got := truncate(ctx, text)
			assert.LessOrEqual(t, len(got), maxReplyBytes)
			assert.Greater(t, len(got), maxReplyBytes-utf8.UTFMax, "it keeps as much as possible")
			assert.True(t, utf8.ValidString(got))
			body, ok := strings.CutSuffix(got, note)
			require.True(t, ok)
			assert.True(t, strings.HasPrefix(text, body))
		})
	}

	t.Run("invalid bytes", func(t *testing.T) {
		assert.Equal(t, "a\uFFFDb", truncate(ctx, "a\xffb"))
		// 换成替换字符以后才超过
		got := truncate(ctx, strings.Repeat("a\xff", maxReplyBytes/2))
		assert.LessOrEqual(t, len(got), maxReplyBytes)
		assert.True(t, utf8.ValidString(got))
		assert.True(t, strings.HasSuffix(got, note))
	})
}

// TestRecentIDs 检查 10 分钟内见过的消息 ID 认得出来，过期的删掉，不会一直增长。
func TestRecentIDs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ids := recentIDs{ids: map[string]time.Time{}}
		assert.False(t, ids.add("M1"))
		time.Sleep(seenTTL - time.Second)
		assert.True(t, ids.add("M1"))
		assert.False(t, ids.add("M2"))
		time.Sleep(seenTTL - time.Second)
		assert.True(t, ids.add("M1"), "counted from the last time it was seen")
		time.Sleep(seenTTL)
		assert.False(t, ids.add("M3"))
		assert.Len(t, ids.ids, 1, "expired ids are removed")
	})
}
