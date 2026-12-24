//go:build e2e

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	// agentAnswer 是假 CLI 的回答。
	agentAnswer = "每位读者最多同时借 5 本书。"
	// answeringAgent 是马上回答的假 CLI：记下收到的提示、工作目录和环境变量，过程写到标准错误，回答写到标准输出。
	answeringAgent = `cat > "$dir/prompt"
pwd -P > "$dir/cwd"
env > "$dir/env"
echo "reading library.md" >&2
echo "writing the answer" >&2
echo "` + agentAnswer + `"
`
	// failingAgent 是出错的假 CLI：像没有登录的 Claude Code，错误打在标准输出，退出码是 1。
	failingAgent = `cat > /dev/null
echo "Not logged in"
exit 1
`
	// slowAgent 是答不完的假 CLI，开始执行后创建文件 started。用 exec，收到 SIGTERM 的就是 sleep，马上结束。
	slowAgent = `cat > /dev/null
: > "$dir/started"
exec sleep 60
`
)

// TestE2EWeComBot 验证企业微信机器人 wecom-bot：用假的 agent CLI 在终端里问答，再连上假的企业微信，
// 在群里回答、记住上一轮，被新连接踢掉时自己退出，收到 SIGINT 时先告诉没答完的人再退出。
func TestE2EWeComBot(t *testing.T) {
	t.Parallel()
	p := newProject(t, "--profile", "wecom-bot")
	assert.Contains(t, p.read(".drugox.yaml"), "db: none")
	p.check()
	p.build()
	help := p.app("--help")
	assert.Regexp(t, `(?m)^  bot\s`, help)
	assert.NotRegexp(t, `(?m)^  serve\s`, help, "the project has no HTTP server")

	// 不能选数据库：报错，什么都不生成
	dir := filepath.Join(t.TempDir(), "demo")
	stdout, stderr, err := runIn("", drugoxBin, "new", dir, "-m", demoModule, "--replace", repoRoot, "--profile", "wecom-bot", "--db", "mysql")
	require.Error(t, err, "drugox new --profile wecom-bot --db mysql should fail:\n%s%s", stdout, stderr)
	assert.Contains(t, stderr, `profile "wecom-bot" has no database, cache or message queue, so it cannot be used with --db`)
	assert.NoDirExists(t, dir)

	// bot ask：标准输出只有回答，CLI 在资料目录里运行，收到配置里的要求和问题
	const question = "最多借几本书？"
	agent := p.useAgent(answeringAgent)
	stdout, stderr, err = p.exec("bot", "ask", question)
	require.NoError(t, err, "bot ask:\n%s%s", stdout, stderr)
	assert.Equal(t, agentAnswer+"\n", stdout)
	assert.Contains(t, stderr, "正在思考……")
	prompt := agent.read("prompt")
	assert.Contains(t, prompt, "只根据当前目录里的文件回答，不要用别的知识补充。", "the prompt has bot.instructions")
	assert.True(t, strings.HasSuffix(prompt, "# Question\n\n"+question), "the prompt ends with the question:\n%s", prompt)
	knowledge, err := filepath.EvalSymlinks(filepath.Join(p.dir, "knowledge"))
	require.NoError(t, err)
	assert.Equal(t, knowledge, strings.TrimSpace(agent.read("cwd")), "the working directory of the agent CLI")

	// CLI 出错时 bot ask 失败，它打在标准输出的内容不会当成回答
	p.useAgent(failingAgent)
	stdout, stderr, err = p.exec("bot", "ask", question)
	require.Error(t, err, "bot ask should fail:\n%s%s", stdout, stderr)
	assert.Empty(t, stdout)
	assert.Contains(t, stderr, "exit code 1")

	// bot run：用填的 BotID 和 Secret 订阅，在群里先回复“正在思考”，再把同一条回复换成完整的回答
	agent = p.useAgent(answeringAgent)
	bot := p.startWeComBot()
	subscribe := bot.wecom.received("aibot_subscribe")
	require.Len(t, subscribe, 1)
	assert.Equal(t, wecomBotID, subscribe[0].Body.BotID)
	assert.Equal(t, wecomSecret, subscribe[0].Body.Secret)

	bot.wecom.sendText("req-1", "group-1", "reader-1", "@Library "+question)
	replies := bot.waitFinish("req-1")
	last := len(replies) - 1
	require.Positive(t, last, "at least one reply before the answer: %+v", replies)
	for _, r := range replies[:last] {
		assert.False(t, r.Finish)
		assert.Contains(t, r.Content, "正在思考……")
		assert.Equal(t, replies[last].ID, r.ID, "all replies refresh the same message")
	}
	assert.Equal(t, agentAnswer, replies[last].Content)
	prompt = agent.read("prompt")
	assert.True(t, strings.HasSuffix(prompt, "# Question\n\n"+question), "the mention of the bot is removed:\n%s", prompt)
	assert.NotContains(t, prompt, agentAnswer, "no earlier questions yet")

	// CLI 看不到 Secret。失败时不能打印内容：里面是运行测试的机器的全部环境变量
	env := agent.read("env")
	assert.True(t, strings.Contains(env, "PATH="), "the agent CLI gets the other environment variables")
	assert.False(t, strings.Contains(env, wecomSecret), "the agent CLI must not see the secret")

	// 同一个人在同一个群里接着问，提示里有上一轮的问答
	const next = "那可以借多久？"
	bot.wecom.sendText("req-2", "group-1", "reader-1", "@Library "+next)
	replies = bot.waitFinish("req-2")
	assert.Equal(t, agentAnswer, replies[len(replies)-1].Content)
	prompt = agent.read("prompt")
	assert.Contains(t, prompt, "Question: "+question+"\nAnswer: "+agentAnswer+"\n")
	assert.True(t, strings.HasSuffix(prompt, "# Question\n\n"+next), "the prompt ends with the new question:\n%s", prompt)

	// 被新连接踢掉：自己退出，退出码是 0，没有再连
	bot.wecom.kick()
	select {
	case <-bot.exited:
	case <-time.After(time.Minute):
		t.Fatalf("bot run is still running after it was kicked:\n%s", bot.output())
	}
	out := bot.output()
	require.NoError(t, bot.err, "exit code 0 after being kicked:\n%s", out)
	assert.Equal(t, 1, bot.wecom.connected(), "no reconnect after being kicked:\n%s", out)
	assert.Contains(t, out, "message handled")
	for _, private := range []string{wecomSecret, question, next, agentAnswer, "reading library.md"} {
		assert.NotContains(t, out, private, "no secret, question, answer or CLI output in the log")
	}

	// 还没答完时收到 SIGINT：先告诉提问的人，再以 0 退出
	agent = p.useAgent(slowAgent)
	bot = p.startWeComBot()
	bot.wecom.sendText("req-1", "", "reader-1", question)
	bot.waitUntil("the agent CLI to start and the first reply", func() bool {
		_, err := os.Stat(agent.path("started"))
		return err == nil && len(bot.wecom.repliesTo("req-1")) > 0
	})
	bot.stop()
	out = bot.output()
	// exec.Cmd 发过信号后，进程以 0 退出时 Wait 返回的是 context.Canceled，不是 0 时才是 *exec.ExitError
	require.ErrorIs(t, bot.err, context.Canceled, "exit code 0 after SIGINT:\n%s", out)
	replies = bot.wecom.repliesTo("req-1")
	last = len(replies) - 1
	for _, r := range replies[:last] {
		assert.False(t, r.Finish)
	}
	assert.True(t, replies[last].Finish, "the question gets a final reply: %+v", replies)
	assert.Contains(t, replies[last].Content, "机器人正在重启")
}

// agentCommand 匹配 config/config.yaml 里 bot.agent.command 那一行，不匹配注释里的写法。
var agentCommand = regexp.MustCompile(`(?m)^    command: .*$`)

// fakeAgent 是一个假的 agent CLI，用 useAgent 创建。
type fakeAgent struct {
	t   *testing.T
	dir string // 脚本所在的目录，脚本写的文件也在里面
}

// useAgent 把配置里的 agent CLI 换成执行 shell 脚本 script 的假 CLI。脚本用 $dir 引用自己所在的目录，
// 每次调用都是新的空目录，要给测试看的东西写在里面。
func (p *project) useAgent(script string) *fakeAgent {
	p.t.Helper()
	a := &fakeAgent{t: p.t, dir: p.t.TempDir()}
	file := a.path("agent.sh")
	require.NoError(p.t, os.WriteFile(file, []byte("dir=$(dirname \"$0\")\n"+script), 0o644))
	const config = "config/config.yaml"
	text := p.read(config)
	require.Len(p.t, agentCommand.FindAllString(text, -1), 1, "%s has one bot.agent.command", config)
	// 写绝对路径：CLI 在资料目录里运行
	p.write(config, agentCommand.ReplaceAllLiteralString(text, "    command: [sh, "+strconv.Quote(file)+"]"))
	return a
}

// path 返回脚本所在目录里文件 name 的路径。
func (a *fakeAgent) path(name string) string { return filepath.Join(a.dir, name) }

// read 返回脚本写的文件 name 的内容。
func (a *fakeAgent) read(name string) string {
	a.t.Helper()
	data, err := os.ReadFile(a.path(name))
	require.NoError(a.t, err)
	return string(data)
}

// 连假企业微信用的 BotID 和 Secret。
const (
	wecomBotID  = "e2e-bot-id"
	wecomSecret = "e2e-wecom-secret"
)

// wecomBot 是一个运行中的 bot run，和它连的假企业微信。
type wecomBot struct {
	*proc
	wecom *fakeWeCom
}

// startWeComBot 启动一个假企业微信，再启动 bot run，等它订阅成功。
func (p *project) startWeComBot() *wecomBot {
	p.t.Helper()
	s := newFakeWeCom(p.t) // 先启动它：测试结束时后启动的先停，bot run 才不会一直重连
	b := &wecomBot{wecom: s, proc: p.start([]string{
		"WECOM_BOT_URL=" + s.url, "WECOM_BOT_ID=" + wecomBotID, "WECOM_BOT_SECRET=" + wecomSecret,
	}, "bot", "run")}
	b.waitUntil("the bot to subscribe", func() bool { return s.conn() != nil })
	return b
}

// waitUntil 等到 cond 返回 true。bot run 提前退出，或者等了一分钟还没有时，让测试失败，带上它的输出。
func (b *wecomBot) waitUntil(what string, cond func() bool) {
	b.t.Helper()
	waitFor(b.t, time.Minute, func() (bool, string) {
		if cond() {
			return true, ""
		}
		select {
		case <-b.exited:
			b.t.Fatalf("bot run exited while waiting for %s: %v\n%s", what, b.err, b.output())
		default:
		}
		return false, "waiting for " + what + "\n" + b.output()
	})
}

// waitFinish 等到对 reqID 这条消息的回复答完，返回对它的全部回复，最后一次的 Finish 是 true。
func (b *wecomBot) waitFinish(reqID string) []wecomStream {
	b.t.Helper()
	var replies []wecomStream
	b.waitUntil("the final reply to "+reqID, func() bool {
		replies = b.wecom.repliesTo(reqID)
		return len(replies) > 0 && replies[len(replies)-1].Finish
	})
	return replies
}

// fakeWeCom 是最小的假企业微信：一个 WebSocket 服务，记下收到的每一帧，都回执成功。用 newFakeWeCom 创建。
// 项目里的 iwecomtest 在它的 internal 目录下，这里不能导入。
type fakeWeCom struct {
	t   *testing.T
	url string
	ctx context.Context // 测试结束时取消，断开所有连接
	wg  sync.WaitGroup  // 每条连接一个 goroutine

	mu          sync.Mutex
	connections int             // 一共有过几条连接
	ws          *websocket.Conn // 最近订阅成功的连接，没有时是 nil
	frames      []wecomFrame    // 收到的帧，从早到晚
}

// wecomFrame 是机器人发来的一帧，只解析测试要看的：订阅的 BotID 和 Secret，回复的内容。
type wecomFrame struct {
	Cmd     string       `json:"cmd"`
	Headers wecomHeaders `json:"headers"`
	Body    struct {
		BotID  string      `json:"bot_id"`
		Secret string      `json:"secret"`
		Stream wecomStream `json:"stream"`
	} `json:"body"`
}

// wecomHeaders 是帧头。
type wecomHeaders struct {
	ReqID string `json:"req_id"`
}

// wecomStream 是一次回复的内容，ID 相同的几次显示成同一条。
type wecomStream struct {
	ID      string `json:"id"`
	Finish  bool   `json:"finish"`
	Content string `json:"content"`
}

// newFakeWeCom 启动一个假企业微信，测试结束时关闭。
func newFakeWeCom(t *testing.T) *fakeWeCom {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	s := &fakeWeCom{t: t, ctx: ctx}
	hs := httptest.NewServer(http.HandlerFunc(s.serve))
	s.url = "ws" + strings.TrimPrefix(hs.URL, "http")
	t.Cleanup(func() {
		cancel()
		hs.Close() // 返回后不会再有新的连接，才能等 wg
		s.wg.Wait()
	})
	return s
}

// serve 处理一条连接，直到它断开。
func (s *fakeWeCom) serve(w http.ResponseWriter, r *http.Request) {
	s.wg.Add(1)
	defer s.wg.Done()
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer func() { _ = ws.CloseNow() }()
	s.mu.Lock()
	s.connections++
	s.mu.Unlock()
	for {
		_, data, err := ws.Read(s.ctx)
		if err != nil {
			return
		}
		var f wecomFrame
		if err := json.Unmarshal(data, &f); err != nil {
			s.t.Errorf("fake wecom: received a frame that is not valid: %v", err)
			return
		}
		// 先记下再回执：bot run 收到最后一个回执后就会退出，退出以后测试要看得到这一帧
		s.mu.Lock()
		s.frames = append(s.frames, f)
		s.mu.Unlock()
		if err := s.write(ws, map[string]any{"headers": f.Headers, "errcode": 0, "errmsg": "ok"}); err != nil {
			return
		}
		if f.Cmd == "aibot_subscribe" {
			s.mu.Lock()
			s.ws = ws
			s.mu.Unlock()
		}
	}
}

// write 往 ws 写一帧，可以和 serve 同时写。
func (s *fakeWeCom) write(ws *websocket.Conn, frame any) error {
	data, err := json.Marshal(frame)
	if err != nil {
		return err
	}
	return ws.Write(s.ctx, websocket.MessageText, data)
}

// conn 返回最近订阅成功的连接，没有时是 nil。
func (s *fakeWeCom) conn() *websocket.Conn {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ws
}

// connected 返回一共有过几条连接。
func (s *fakeWeCom) connected() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.connections
}

// received 按收到的顺序返回 cmd 的帧。
func (s *fakeWeCom) received(cmd string) []wecomFrame {
	s.mu.Lock()
	defer s.mu.Unlock()
	var frames []wecomFrame
	for _, f := range s.frames {
		if f.Cmd == cmd {
			frames = append(frames, f)
		}
	}
	return frames
}

// repliesTo 按收到的顺序返回对 reqID 这条消息的回复。
func (s *fakeWeCom) repliesTo(reqID string) []wecomStream {
	var replies []wecomStream
	for _, f := range s.received("aibot_respond_msg") {
		if f.Headers.ReqID == reqID {
			replies = append(replies, f.Body.Stream)
		}
	}
	return replies
}

// sendText 替用户 userID 发一条文字消息；chatID 是群 ID，为空时是单聊。机器人订阅成功后才能调用。
func (s *fakeWeCom) sendText(reqID, chatID, userID, text string) {
	s.t.Helper()
	body := map[string]any{
		"msgid":    "msg-" + reqID,
		"chattype": "single",
		"from":     map[string]any{"userid": userID},
		"msgtype":  "text",
		"text":     map[string]any{"content": text},
	}
	if chatID != "" {
		body["chatid"], body["chattype"] = chatID, "group"
	}
	require.NoError(s.t, s.write(s.conn(), map[string]any{
		"cmd": "aibot_msg_callback", "headers": wecomHeaders{ReqID: reqID}, "body": body,
	}))
}

// kick 踢掉机器人：告诉它有了新连接，再断开，和别的进程用同一个机器人连上时一样。机器人订阅成功后才能调用。
func (s *fakeWeCom) kick() {
	s.t.Helper()
	ws := s.conn()
	require.NoError(s.t, s.write(ws, map[string]any{
		"cmd": "aibot_event_callback", "headers": wecomHeaders{ReqID: "kick"},
		"body": map[string]any{"msgtype": "event", "event": map[string]any{"eventtype": "disconnected_event"}},
	}))
	_ = ws.Close(websocket.StatusNormalClosure, "") // 机器人收到事件后可能先断开，这时返回错误，不用管
}
