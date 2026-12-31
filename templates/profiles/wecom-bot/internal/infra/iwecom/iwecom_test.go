package iwecom

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// frame 是假企业微信收到的一帧。
type frame struct {
	Cmd     string            `json:"cmd"`
	Headers map[string]string `json:"headers"`
	Body    json.RawMessage   `json:"body"`
}

// server 起一个假企业微信，每条连接交给 serve 处理，serve 返回时断开；返回连它的 Client，断线后马上重连。
func server(t *testing.T, serve func(ctx context.Context, ws *websocket.Conn)) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = ws.CloseNow() }()
		serve(r.Context(), ws)
	}))
	t.Cleanup(srv.Close)
	c := New(Config{URL: srv.URL, BotID: "BOT", Secret: "SECRET"}, slog.New(slog.DiscardHandler))
	c.retryDelay = time.Millisecond
	return c
}

// read 收机器人发来的一帧。
func read(ctx context.Context, t *testing.T, ws *websocket.Conn) frame {
	var f frame
	assert.NoError(t, wsjson.Read(ctx, ws, &f))
	return f
}

// write 发一帧给机器人。
func write(ctx context.Context, t *testing.T, ws *websocket.Conn, f string) {
	assert.NoError(t, ws.Write(ctx, websocket.MessageText, []byte(f)))
}

// subscribe 收下订阅，回执里的错误码是 code。
func subscribe(ctx context.Context, t *testing.T, ws *websocket.Conn, code string) {
	f := read(ctx, t, ws)
	assert.Equal(t, cmdSubscribe, f.Cmd)
	assert.JSONEq(t, `{"bot_id":"BOT","secret":"SECRET"}`, string(f.Body))
	write(ctx, t, ws, `{"headers":{"req_id":"`+f.Headers["req_id"]+`"},"errcode":`+code+`,"errmsg":"m"}`)
}

// kick 通知机器人被新连接踢掉了，Run 会因此返回。
const kick = `{"cmd":"aibot_event_callback","body":{"event":{"eventtype":"disconnected_event"}}}`

// TestRun 检查收到的消息交给处理函数，返回的文字带着原来的 req_id 回给用户；断线后重连，被踢掉时返回。
func TestRun(t *testing.T) {
	var connections atomic.Int32
	c := server(t, func(ctx context.Context, ws *websocket.Conn) {
		first := connections.Add(1) == 1
		subscribe(ctx, t, ws, "0")
		if first {
			return // 断线，机器人应该重连
		}
		for _, body := range []string{
			`{"msgid":"m1","chatid":"G1","from":{"userid":"U1"},"msgtype":"text","text":{"content":"@Bot hi"},"response_url":"https://reply"}`,
			`{"msgid":"m2","from":{"userid":"U1"},"msgtype":"voice","voice":{"content":"hello"}}`,
			`{"msgid":"m3","from":{"userid":"U1"},"msgtype":"image","image":{"url":"https://image"}}`,
		} {
			write(ctx, t, ws, `{"cmd":"aibot_msg_callback","headers":{"req_id":"req"},"body":`+body+`}`)
			f := read(ctx, t, ws)
			assert.Equal(t, cmdRespond, f.Cmd)
			assert.Equal(t, "req", f.Headers["req_id"])
			assert.Contains(t, string(f.Body), `"content":"thinking"`)
			assert.Contains(t, string(f.Body), `"finish":true`)
		}
		write(ctx, t, ws, kick)
	})
	var got []Message
	err := c.Run(t.Context(), func(_ context.Context, m *Message) (string, error) {
		got = append(got, *m)
		return "thinking", errors.New("still replied")
	})
	require.NoError(t, err)
	assert.EqualValues(t, 2, connections.Load())
	assert.Equal(t, []Message{
		{ID: "m1", ChatID: "G1", Text: "@Bot hi", ResponseURL: "https://reply"},
		{ID: "m2", ChatID: "U1", Text: "hello"},
		{ID: "m3", ChatID: "U1"},
	}, got)
}

// TestRunHeartbeat 检查定时发心跳；心跳有回执时一直连着，没有回执、什么都收不到时重连。
func TestRunHeartbeat(t *testing.T) {
	var connections atomic.Int32
	c := server(t, func(ctx context.Context, ws *websocket.Conn) {
		first := connections.Add(1) == 1
		subscribe(ctx, t, ws, "0")
		if !first {
			write(ctx, t, ws, kick)
			return
		}
		for range 10 {
			f := read(ctx, t, ws)
			assert.Equal(t, cmdPing, f.Cmd)
			write(ctx, t, ws, `{"headers":{"req_id":"`+f.Headers["req_id"]+`"},"errcode":0,"errmsg":"ok"}`)
		}
		assert.EqualValues(t, 1, connections.Load())
		for { // 不再回执，等机器人自己断开
			if _, _, err := ws.Read(ctx); err != nil {
				return
			}
		}
	})
	c.pingInterval = 50 * time.Millisecond
	require.NoError(t, c.Run(t.Context(), nil))
	assert.EqualValues(t, 2, connections.Load())
}

// TestRunStops 检查 ctx 取消时返回 nil。
func TestRunStops(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	c := server(t, func(ctx context.Context, ws *websocket.Conn) {
		subscribe(ctx, t, ws, "0")
		cancel()
		_, _, _ = ws.Read(ctx)
	})
	require.NoError(t, c.Run(ctx, nil))
}

// TestRunRejected 检查没填 Secret、Secret 填错时直接返回错误，不重连。
func TestRunRejected(t *testing.T) {
	var connections atomic.Int32
	c := server(t, func(ctx context.Context, ws *websocket.Conn) {
		connections.Add(1)
		subscribe(ctx, t, ws, "40001")
		_, _, _ = ws.Read(ctx)
	})
	err := c.Run(t.Context(), nil)
	apiErr, ok := errors.AsType[*APIError](err)
	require.True(t, ok, "%v", err)
	assert.Equal(t, 40001, apiErr.Code)
	assert.EqualValues(t, 1, connections.Load())

	c.cfg.Secret = ""
	require.ErrorContains(t, c.Run(t.Context(), nil), "WECOM_BOT_SECRET")
}

// TestHandshakeHeaderNames 检查握手的请求头按标准的大小写发送：企业微信只认 Sec-WebSocket-Key，不然返回 404。
// 用 net/http 写的服务看不出大小写，所以换掉 http.DefaultTransport，看交给它的请求。
func TestHandshakeHeaderNames(t *testing.T) {
	real := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = real })
	var sent http.Header
	http.DefaultTransport = roundTripper(func(req *http.Request) (*http.Response, error) {
		sent = req.Header
		return nil, errors.New("stop here")
	})
	c := New(Config{URL: "ws://wecom.test", BotID: "BOT", Secret: "SECRET"}, slog.New(slog.DiscardHandler))
	require.ErrorContains(t, c.Run(t.Context(), nil), "stop here")
	assert.Contains(t, sent, "Sec-WebSocket-Key")
	assert.Contains(t, sent, "Sec-WebSocket-Version")
	assert.NotContains(t, sent, "Sec-Websocket-Key")
}

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

// TestReply 检查回答发到 response_url，太长时截断；企业微信拒绝时返回 *APIError；连不上时错误里没有地址。
func TestReply(t *testing.T) {
	var got struct {
		MsgType  string `json:"msgtype"`
		Markdown struct {
			Content string `json:"content"`
		} `json:"markdown"`
	}
	result := `{"errcode":0,"errmsg":"ok"}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "code", r.URL.Query().Get("response_code"))
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&got))
		_, _ = w.Write([]byte(result))
	}))
	to := srv.URL + "/response?response_code=code"

	require.NoError(t, Reply(t.Context(), to, "**5** books"))
	assert.Equal(t, "markdown", got.MsgType)
	assert.Equal(t, "**5** books", got.Markdown.Content)

	require.NoError(t, Reply(t.Context(), to, "a"+strings.Repeat("书", maxReplyBytes)))
	assert.LessOrEqual(t, len(got.Markdown.Content), maxReplyBytes)
	assert.True(t, strings.HasSuffix(got.Markdown.Content, "书"), "cut at a whole character")

	result = `{"errcode":60140,"errmsg":"used"}`
	apiErr, ok := errors.AsType[*APIError](Reply(t.Context(), to, "again"))
	require.True(t, ok)
	assert.Equal(t, 60140, apiErr.Code)

	srv.Close()
	err := Reply(t.Context(), to, "x")
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "response_code")
}

// TestRunBatch 检查连续帧的回复各自带着正确的请求号，处理到断开事件为止。
func TestRunBatch(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	c := server(t, func(ctx context.Context, ws *websocket.Conn) {
		subscribe(ctx, t, ws, "0")
		for _, id := range []string{"a", "b", "c"} {
			write(ctx, t, ws, `{"cmd":"aibot_msg_callback","headers":{"req_id":"`+id+`"},"body":{"msgid":"`+id+`"}}`)
		}
		write(ctx, t, ws, kick)
		for _, id := range []string{"a", "b", "c"} {
			f := read(ctx, t, ws)
			assert.Equal(t, id, f.Headers["req_id"])
			assert.Contains(t, string(f.Body), `"content":"`+id+`"`)
		}
	})
	var got []string
	err := c.RunBatch(ctx, func(_ context.Context, messages []*Message) []Result {
		var out []Result
		for _, m := range messages {
			got = append(got, m.ID)
			out = append(out, Result{Reply: m.ID})
		}
		return out
	})
	require.NoError(t, err)
	require.NoError(t, ctx.Err())
	assert.Equal(t, []string{"a", "b", "c"}, got)
}

// TestReplyPool 检查机器人可以复用多个连接，其他模块的默认连接池保持不变。
func TestReplyPool(t *testing.T) {
	original := http.DefaultTransport.(*http.Transport)
	prev := original.MaxIdleConnsPerHost
	client := newReplyClient()
	defer client.CloseIdleConnections()
	pool := client.Transport.(*http.Transport)
	require.NotSame(t, original, pool)
	require.GreaterOrEqual(t, pool.MaxIdleConnsPerHost, 8)
	require.Equal(t, prev, original.MaxIdleConnsPerHost)
}
