//go:build e2e

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	// answeringAgent 是回答问题的假 CLI：记下收到的提示、工作目录和环境变量，过程写到标准错误，回答写到标准输出。
	answeringAgent = `cat > "$dir/prompt"
pwd -P > "$dir/cwd"
env > "$dir/env"
echo "reading library.md" >&2
echo "最多借 5 本。"
`
	// failingAgent 是出错的假 CLI：像没有登录的 Claude Code，错误打在标准输出，退出码是 1。
	failingAgent = `cat > /dev/null
echo "Not logged in"
exit 1
`
	// slowAgent 是要一会儿才答完的假 CLI，开始执行时创建文件 started。
	slowAgent = `cat > /dev/null
: > "$dir/started"
sleep 2
echo "答完了"
`
)

// TestE2EWeComBot 验证企业微信机器人 wecom-bot：用假的 agent CLI 在终端里问答；连上假的企业微信，收到的问题先进队列，
// 消费者启动后才回答，回答发到消息带的 response_url；停止消费者时先答完手上的问题；被新连接踢掉时自己退出；日志里没有问题、回答和密钥。
func TestE2EWeComBot(t *testing.T) {
	t.Parallel()
	p := newProject(t, "--profile", "wecom-bot")
	p.check()
	p.build()
	p.init()

	const question = "最多借几本书？"
	agentDir := t.TempDir()
	useAgent := func(script string) {
		require.NoError(t, os.WriteFile(filepath.Join(agentDir, "agent.sh"), []byte("dir=$(dirname \"$0\")\n"+script), 0o644))
	}
	recorded := func(name string) string {
		data, err := os.ReadFile(filepath.Join(agentDir, name))
		require.NoError(t, err)
		return strings.TrimSpace(string(data))
	}
	const codex = `[codex, exec, --sandbox, read-only, --skip-git-repo-check, --ephemeral, --ignore-user-config, "-"]`
	p.edit("config/config.yaml", "    command: "+codex, "    command: [sh, "+strconv.Quote(filepath.Join(agentDir, "agent.sh"))+"]")

	// bot ask：标准输出只有回答，CLI 在资料目录里运行，收到配置里的要求和问题
	useAgent(answeringAgent)
	stdout, stderr, err := p.exec("bot", "ask", question)
	require.NoError(t, err, "bot ask:\n%s%s", stdout, stderr)
	assert.Equal(t, "最多借 5 本。\n", stdout)
	assert.Contains(t, stderr, "reading library.md")
	assert.Contains(t, recorded("prompt"), "只根据当前目录里的文件回答")
	assert.Contains(t, recorded("prompt"), "# Question\n\n"+question)
	knowledge, err := filepath.EvalSymlinks(filepath.Join(p.dir, "knowledge"))
	require.NoError(t, err)
	assert.Equal(t, knowledge, recorded("cwd"))

	// CLI 出错时失败，它打在标准输出的内容不当回答
	useAgent(failingAgent)
	out := p.appFails("bot", "ask", question)
	assert.Contains(t, out, "exit status 1")
	assert.NotContains(t, out, "Not logged in")
	assert.Contains(t, p.appFails("bot", "run"), "WECOM_BOT_ID", "bot run without a bot ID says what to set")

	// bot run 只收问题：消费者没启动时，问题积压在队列里
	useAgent(answeringAgent)
	wecom := newFakeWeCom(t)
	env := []string{"WECOM_BOT_URL=" + wecom.url, "WECOM_BOT_ID=e2e-bot-id", "WECOM_BOT_SECRET=e2e-wecom-secret"}
	bot := p.start(env, "bot", "run")
	ws := wecom.connected(bot)
	assert.Equal(t, "目前只支持文字", wecom.send(ws, `{"msgid":"m0","from":{"userid":"U1"},"msgtype":"image"}`))
	assert.Equal(t, "收到，正在思考……", wecom.send(ws, `{"msgid":"m1","chatid":"G1","from":{"userid":"U1"},"msgtype":"text",
		"text":{"content":"@Bot `+question+`"},"response_url":"`+wecom.url+`/response?response_code=c1"}`))
	assert.Equal(t, 1, tableSum(t, p.app("queue", "status"), "bot.answerer", "LAG"))

	// 消费者执行 CLI，把回答发到 response_url；CLI 看不到机器人的密钥
	consumer := p.start(env, "queue", "consumer", "run", "--all")
	assert.Equal(t, "c1: 最多借 5 本。", wecom.answer(consumer))
	assert.Contains(t, recorded("env"), "PATH=")
	assert.NotContains(t, recorded("env"), "WECOM_BOT_SECRET")

	// CLI 出错时用户只看到暂时答不了，日志里有原因
	useAgent(failingAgent)
	wecom.send(ws, `{"msgid":"m2","from":{"userid":"U1"},"msgtype":"text","text":{"content":"`+question+`"},"response_url":"`+wecom.url+`/response?response_code=c2"}`)
	assert.Equal(t, "c2: 暂时答不了，请稍后再试", wecom.answer(consumer))
	assert.Regexp(t, `level=ERROR msg="agent failed".* msg_id=m2 .*exit status 1`, consumer.output())

	// 停止消费者时先答完手上的问题
	useAgent(slowAgent)
	wecom.send(ws, `{"msgid":"m3","from":{"userid":"U1"},"msgtype":"text","text":{"content":"`+question+`"},"response_url":"`+wecom.url+`/response?response_code=c3"}`)
	waitFor(t, 30*time.Second, func() (bool, string) {
		_, err := os.Stat(filepath.Join(agentDir, "started"))
		return err == nil, "the agent has not started"
	})
	consumer.stop()
	assert.Equal(t, "c3: 答完了", wecom.answer(consumer))
	assert.Contains(t, consumer.output(), `msg="consumer stopped"`)

	// 别的进程用同一个机器人连上时，bot run 自己退出，退出码是 0
	require.NoError(t, ws.Write(t.Context(), websocket.MessageText, []byte(`{"cmd":"aibot_event_callback","body":{"event":{"eventtype":"disconnected_event"}}}`)))
	select {
	case <-bot.exited:
	case <-time.After(10 * time.Second):
		require.Fail(t, "bot run does not exit after it is kicked", bot.output())
	}
	require.NoError(t, bot.err, bot.output())
	assert.Contains(t, bot.output(), "stopped: another process connected to wecom with the same bot")

	for _, secret := range []string{question, "最多借 5 本", "答完了", "Not logged in", "e2e-wecom-secret", "response_code"} {
		assert.NotContains(t, bot.output()+consumer.output(), secret, "the logs keep no questions, answers or secrets")
	}
}

// fakeWeCom 是最小的假企业微信：/ 是长连接，只负责订阅，之后由测试收发；/response 收回答。用 newFakeWeCom 创建。
type fakeWeCom struct {
	t       *testing.T
	url     string
	conns   chan *websocket.Conn // 订阅成功的连接
	answers chan string          // 收到的回答，如 "<response_code>: <内容>"
}

// newFakeWeCom 启动一个假企业微信，测试结束时关闭。
func newFakeWeCom(t *testing.T) *fakeWeCom {
	t.Helper()
	s := &fakeWeCom{t: t, conns: make(chan *websocket.Conn, 1), answers: make(chan string, 10)}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		var f struct {
			Headers json.RawMessage   `json:"headers"`
			Body    map[string]string `json:"body"`
		}
		assert.NoError(t, wsjson.Read(r.Context(), ws, &f))
		assert.Equal(t, map[string]string{"bot_id": "e2e-bot-id", "secret": "e2e-wecom-secret"}, f.Body)
		assert.NoError(t, wsjson.Write(r.Context(), ws, map[string]any{"headers": f.Headers, "errcode": 0, "errmsg": "ok"}))
		s.conns <- ws
	})
	mux.HandleFunc("POST /response", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Markdown struct {
				Content string `json:"content"`
			} `json:"markdown"`
		}
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		_, _ = w.Write([]byte(`{"errcode":0,"errmsg":"ok"}`))
		s.answers <- r.URL.Query().Get("response_code") + ": " + body.Markdown.Content
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	s.url = srv.URL
	return s
}

// connected 等机器人 bot 订阅成功，返回它的连接。
func (s *fakeWeCom) connected(bot *proc) *websocket.Conn {
	s.t.Helper()
	return receiveFrom(s.t, s.conns, bot)
}

// answer 等消费者 consumer 把一个回答发到 response_url。
func (s *fakeWeCom) answer(consumer *proc) string {
	s.t.Helper()
	return receiveFrom(s.t, s.answers, consumer)
}

// receiveFrom 从 ch 收一个值，30 秒收不到时让测试失败，打印进程 pr 的输出。
func receiveFrom[T any](t *testing.T, ch <-chan T, pr *proc) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(30 * time.Second):
		require.Fail(t, "timed out", pr.output())
		panic("unreachable")
	}
}

// send 通过长连接 ws 替用户发一条消息，body 是消息的 JSON，返回机器人马上回复的文字。
func (s *fakeWeCom) send(ws *websocket.Conn, body string) string {
	s.t.Helper()
	ctx, cancel := context.WithTimeout(s.t.Context(), 30*time.Second)
	defer cancel()
	require.NoError(s.t, ws.Write(ctx, websocket.MessageText, []byte(`{"cmd":"aibot_msg_callback","headers":{"req_id":"r1"},"body":`+body+`}`)))
	for {
		var f struct {
			Cmd  string `json:"cmd"`
			Body struct {
				Stream struct {
					Finish  bool   `json:"finish"`
					Content string `json:"content"`
				} `json:"stream"`
			} `json:"body"`
		}
		require.NoError(s.t, wsjson.Read(ctx, ws, &f))
		if f.Cmd == "aibot_respond_msg" { // 跳过心跳
			assert.True(s.t, f.Body.Stream.Finish)
			return f.Body.Stream.Content
		}
	}
}
