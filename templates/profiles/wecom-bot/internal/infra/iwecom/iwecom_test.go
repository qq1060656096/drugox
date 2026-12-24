package iwecom

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/templates/profiles/wecom-bot/internal/infra/iwecom/iwecomtest"
)

const (
	testBotID  = "BOT"
	testSecret = "top-secret"
	// testTimeout 是等一件事发生最多多久，只有测试要失败时才会等满。
	testTimeout = 20 * time.Second
)

// newClient 创建连 url 的客户端，重连的间隔改小；别的时间由测试在启动前自己改。
func newClient(t *testing.T, url string, log *slog.Logger) *Client {
	t.Helper()
	c, err := New(Config{URL: url, BotID: testBotID, Secret: testSecret}, log)
	require.NoError(t, err)
	c.minRetryDelay, c.maxRetryDelay = time.Millisecond, 10*time.Millisecond
	return c
}

// discard 是不要日志的测试用的。
var discard = slog.New(slog.DiscardHandler)

// running 是在后台执行的 Client.Run。
type running struct {
	t      *testing.T
	cancel context.CancelFunc
	done   chan struct{}
	err    error // done 关闭后才能读
}

// start 在后台执行 c.Run，测试结束时取消它并等它返回。
func start(t *testing.T, c *Client, handle func(ctx context.Context, m *Message)) *running {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	r := &running{t: t, cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(r.done)
		r.err = c.Run(ctx, handle)
	}()
	t.Cleanup(func() { _ = r.stop() })
	return r
}

// stop 取消 Run 的 ctx，返回 Run 的返回值。
func (r *running) stop() error {
	r.t.Helper()
	r.cancel()
	return r.wait()
}

// wait 等 Run 返回，返回它的返回值。
func (r *running) wait() error {
	r.t.Helper()
	receive(r.t, r.done)
	return r.err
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

// collect 返回一个把消息放进通道的处理函数。
func collect() (chan *Message, func(ctx context.Context, m *Message)) {
	ch := make(chan *Message, 16)
	return ch, func(_ context.Context, m *Message) { ch <- m }
}

func TestNew(t *testing.T) {
	valid := Config{URL: "wss://example.com", BotID: testBotID, Secret: testSecret}
	_, err := New(valid, discard)
	require.NoError(t, err)

	for name, tt := range map[string]struct {
		change func(cfg *Config)
		want   string
	}{
		"no url":    {func(cfg *Config) { cfg.URL = "" }, "iwecom: url is empty"},
		"no bot id": {func(cfg *Config) { cfg.BotID = "" }, "iwecom: bot id is empty"},
		"no secret": {func(cfg *Config) { cfg.Secret = "" }, "iwecom: secret is empty"},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := valid
			tt.change(&cfg)
			_, err := New(cfg, discard)
			require.EqualError(t, err, tt.want)
		})
	}
}

func TestRunSubscribes(t *testing.T) {
	srv := iwecomtest.New(t)
	_, handle := collect()
	r := start(t, newClient(t, srv.URL, discard), handle)

	srv.WaitSubscribed(1)
	frames := srv.Frames("")
	require.Len(t, frames, 1, "the first frame is the subscription")
	assert.Equal(t, iwecomtest.CmdSubscribe, frames[0].Cmd)
	assert.NotEmpty(t, frames[0].ReqID)
	assert.JSONEq(t, `{"bot_id":"BOT","secret":"top-secret"}`, string(frames[0].Body))
	require.NoError(t, r.stop())
}

func TestRunFirstConnectionFails(t *testing.T) {
	t.Run("subscription rejected", func(t *testing.T) {
		srv := iwecomtest.New(t)
		srv.RejectSubscribe(853000, "invalid secret")
		_, handle := collect()
		err := start(t, newClient(t, srv.URL, discard), handle).wait()

		var apiErr *APIError
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, APIError{Code: 853000, Msg: "invalid secret"}, *apiErr)
		assert.NotContains(t, err.Error(), testSecret)
		assert.Equal(t, 1, srv.Connections(), "it does not try again")
	})

	t.Run("not a websocket server", func(t *testing.T) {
		srv := httptest.NewServer(http.NotFoundHandler())
		t.Cleanup(srv.Close)
		_, handle := collect()
		err := start(t, newClient(t, srv.URL, discard), handle).wait()
		require.ErrorIs(t, err, websocket.ErrBadStatus)
		assert.ErrorContains(t, err, "iwecom: connect: ")
	})
}

// TestRunHandshakeHeaderNames 检查握手请求头的大小写：企业微信的服务器只认 Sec-WebSocket-Key 这一种写法，别的返回 404。
// net/http 的服务端会把收到的名字统一写法，看不出原来的，所以这里直接读连接。
func TestRunHandshakeHeaderNames(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })
	received := make(chan []string, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		var names []string
		for r := bufio.NewReader(conn); ; {
			line, err := r.ReadString('\n')
			if err != nil || line == "\r\n" {
				break
			}
			if name, _, ok := strings.Cut(line, ": "); ok {
				names = append(names, name)
			}
		}
		received <- names
		_, _ = io.WriteString(conn, "HTTP/1.1 404 Not Found\r\nContent-Length: 0\r\n\r\n")
	}()

	_, handle := collect()
	r := start(t, newClient(t, "ws://"+ln.Addr().String(), discard), handle)
	names := receive(t, received)
	require.ErrorContains(t, r.wait(), "got 404")
	assert.Contains(t, names, "Sec-WebSocket-Key")
	assert.Contains(t, names, "Sec-WebSocket-Version")
	assert.NotContains(t, names, "Sec-Websocket-Key", "each header is sent once")
}

func TestRunDeliversMessages(t *testing.T) {
	long := strings.Repeat("问", 100<<10/3) // 库默认只收 32 KiB 以内的
	for name, tt := range map[string]struct {
		send iwecomtest.Message
		want Message
	}{
		"single": {
			iwecomtest.Message{ReqID: "R", MsgID: "M", UserID: "U", Text: "最多借几本？"},
			Message{ReqID: "R", MsgID: "M", ChatType: "single", UserID: "U", Type: "text", Text: "最多借几本？"},
		},
		"group": {
			iwecomtest.Message{ReqID: "R", MsgID: "M", ChatID: "C", UserID: "U", Text: "@机器人 最多借几本？"},
			Message{ReqID: "R", MsgID: "M", ChatID: "C", ChatType: "group", UserID: "U", Type: "text", Text: "@机器人 最多借几本？"},
		},
		"voice": {
			iwecomtest.Message{ReqID: "R", MsgID: "M", UserID: "U", Type: "voice", Text: "几点开门"},
			Message{ReqID: "R", MsgID: "M", ChatType: "single", UserID: "U", Type: "voice", Text: "几点开门"},
		},
		"image has no text": {
			iwecomtest.Message{ReqID: "R", MsgID: "M", UserID: "U", Type: "image"},
			Message{ReqID: "R", MsgID: "M", ChatType: "single", UserID: "U", Type: "image"},
		},
		"larger than 32 KiB": {
			iwecomtest.Message{ReqID: "R", MsgID: "M", UserID: "U", Text: long},
			Message{ReqID: "R", MsgID: "M", ChatType: "single", UserID: "U", Type: "text", Text: long},
		},
	} {
		t.Run(name, func(t *testing.T) {
			srv := iwecomtest.New(t)
			messages, handle := collect()
			start(t, newClient(t, srv.URL, discard), handle)

			assert.Equal(t, "R", srv.Send(tt.send))
			got := receive(t, messages)
			assert.True(t, tt.want == *got, "every field matches") // 长消息不整段打印出来
		})
	}
}

// TestRunMessageBeforeAck 检查消息比订阅的回执先到时也不会丢，而且处理函数马上回复也不会遇到“没连上”。
func TestRunMessageBeforeAck(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = ws.CloseNow() }()
		for {
			_, data, err := ws.Read(ctx)
			if err != nil {
				return
			}
			var f inFrame
			if !assert.NoError(t, json.Unmarshal(data, &f)) {
				return
			}
			if f.Cmd == cmdSubscribe {
				_ = ws.Write(ctx, websocket.MessageText, []byte(`{"cmd":"aibot_msg_callback","headers":{"req_id":"R"},`+
					`"body":{"msgid":"M","chattype":"single","from":{"userid":"U"},"msgtype":"text","text":{"content":"early"}}}`))
			}
			_ = ws.Write(ctx, websocket.MessageText, []byte(`{"headers":{"req_id":"`+f.Headers.ReqID+`"},"errcode":0,"errmsg":"ok"}`))
		}
	}))
	defer srv.Close()

	c := newClient(t, srv.URL, discard)
	replied := make(chan error, 1)
	r := start(t, c, func(ctx context.Context, m *Message) {
		assert.Equal(t, "early", m.Text)
		replied <- c.ReplyStream(ctx, m.ReqID, "S", "answer", true)
	})
	require.NoError(t, receive(t, replied))
	require.NoError(t, r.stop())
}

func TestReplyStream(t *testing.T) {
	srv := iwecomtest.New(t)
	c := newClient(t, srv.URL, discard)
	replied := make(chan error, 3)
	start(t, c, func(ctx context.Context, m *Message) {
		replied <- c.ReplyStream(ctx, m.ReqID, "S", "正在思考…", false)
		replied <- c.ReplyStream(ctx, m.ReqID, "S", "正在思考… 5 秒", false)
		replied <- c.ReplyStream(ctx, m.ReqID, "S", "最多 5 本。", true)
	})

	reqID := srv.Send(iwecomtest.Message{UserID: "U", Text: "最多借几本？"})
	for range 3 {
		require.NoError(t, receive(t, replied))
	}
	assert.Equal(t, []iwecomtest.Reply{
		{Conn: 1, ReqID: reqID, StreamID: "S", Content: "正在思考…"},
		{Conn: 1, ReqID: reqID, StreamID: "S", Content: "正在思考… 5 秒"},
		{Conn: 1, ReqID: reqID, StreamID: "S", Content: "最多 5 本。", Finish: true},
	}, srv.Replies(""))
	assert.JSONEq(t, `{"msgtype":"stream","stream":{"id":"S","finish":false,"content":"正在思考…"}}`,
		string(srv.Frames(iwecomtest.CmdReply)[0].Body))
}

func TestReplyStreamErrors(t *testing.T) {
	// connect 启动客户端，等它收到一条消息：这时一定能回复。
	connect := func(t *testing.T, srv *iwecomtest.Server, c *Client) *running {
		t.Helper()
		messages, handle := collect()
		r := start(t, c, handle)
		srv.Send(iwecomtest.Message{UserID: "U", Text: "hi"})
		receive(t, messages)
		return r
	}

	t.Run("errcode", func(t *testing.T) {
		srv := iwecomtest.New(t)
		c := newClient(t, srv.URL, discard)
		connect(t, srv, c)
		srv.RejectReplies(45009, "too frequent")
		err := c.ReplyStream(t.Context(), "R", "S", "answer", true)
		var apiErr *APIError
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, APIError{Code: 45009, Msg: "too frequent"}, *apiErr)

		srv.RejectReplies(0, "")
		require.NoError(t, c.ReplyStream(t.Context(), "R", "S", "answer", true), "the connection still works")
	})

	t.Run("no ack", func(t *testing.T) {
		srv := iwecomtest.New(t)
		c := newClient(t, srv.URL, discard)
		c.ackTimeout = 200 * time.Millisecond
		connect(t, srv, c)
		srv.IgnoreReplies(true)
		err := c.ReplyStream(t.Context(), "R", "S", "answer", true)
		require.ErrorIs(t, err, ErrNoAck)
		assert.NotErrorIs(t, err, ErrDisconnected)
		assert.Equal(t, 1, srv.Connections(), "one lost ack does not end the connection")
	})

	t.Run("not running", func(t *testing.T) {
		c := newClient(t, "ws://127.0.0.1:1", discard)
		require.ErrorIs(t, c.ReplyStream(t.Context(), "R", "S", "answer", true), ErrDisconnected)
	})

	t.Run("stopped", func(t *testing.T) {
		srv := iwecomtest.New(t)
		c := newClient(t, srv.URL, discard)
		require.NoError(t, connect(t, srv, c).stop())
		require.ErrorIs(t, c.ReplyStream(t.Context(), "R", "S", "answer", true), ErrDisconnected)
	})

	t.Run("connection lost before the ack", func(t *testing.T) {
		srv := iwecomtest.New(t)
		c := newClient(t, srv.URL, discard)
		connect(t, srv, c)
		srv.IgnoreReplies(true)
		replied := make(chan error, 1)
		go func() { replied <- c.ReplyStream(t.Context(), "R", "S", "answer", true) }()
		srv.WaitReplies("R", 1)
		srv.Disconnect()
		require.ErrorIs(t, receive(t, replied), ErrDisconnected)
	})

	t.Run("canceled", func(t *testing.T) {
		srv := iwecomtest.New(t)
		c := newClient(t, srv.URL, discard)
		connect(t, srv, c)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		require.ErrorIs(t, c.ReplyStream(ctx, "R", "S", "answer", true), context.Canceled)
		require.NoError(t, c.ReplyStream(t.Context(), "R", "S", "answer", true), "the connection still works")
		assert.Len(t, srv.Replies("R"), 1, "the canceled reply is not sent")
	})
}

// TestReplyStreamOneAtATime 检查同一个 req_id 的回执不会对错：前一次还没有回执时，后一次不发出去，
// 前一次被调用方取消了也一样。回执由测试自己写。
func TestReplyStreamOneAtATime(t *testing.T) {
	for name, cancelFirst := range map[string]bool{"first waits": false, "first is canceled": true} {
		t.Run(name, func(t *testing.T) {
			srv := iwecomtest.New(t)
			c := newClient(t, srv.URL, discard)
			messages, handle := collect()
			start(t, c, handle)
			srv.Send(iwecomtest.Message{UserID: "U", Text: "hi"})
			receive(t, messages)
			srv.IgnoreReplies(true)

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			first, second := make(chan error, 1), make(chan error, 1)
			go func() { first <- c.ReplyStream(ctx, "R", "S", "thinking", false) }()
			srv.WaitReplies("R", 1)
			if cancelFirst {
				cancel()
				require.ErrorIs(t, receive(t, first), context.Canceled)
			}
			go func() { second <- c.ReplyStream(t.Context(), "R", "S", "answer", true) }()

			// 别的 req_id 不用排队；它的回执到了，说明收帧的循环没有卡住
			other := make(chan error, 1)
			go func() { other <- c.ReplyStream(t.Context(), "OTHER", "S2", "answer", true) }()
			srv.WaitReplies("OTHER", 1)
			srv.SendRaw(`{"headers":{"req_id":"OTHER"},"errcode":0,"errmsg":"ok"}`)
			require.NoError(t, receive(t, other))
			require.Len(t, srv.Replies("R"), 1, "the second reply waits for the ack of the first")

			srv.SendRaw(`{"headers":{"req_id":"R"},"errcode":1,"errmsg":"for the first"}`)
			if !cancelFirst {
				require.ErrorContains(t, receive(t, first), "for the first")
			}
			assert.Equal(t, "answer", srv.WaitReplies("R", 2)[1].Content)
			srv.SendRaw(`{"headers":{"req_id":"R"},"errcode":2,"errmsg":"for the second"}`)
			require.ErrorContains(t, receive(t, second), "for the second")
		})
	}
}

func TestRunReconnects(t *testing.T) {
	t.Run("connection lost", func(t *testing.T) {
		srv := iwecomtest.New(t)
		c := newClient(t, srv.URL, discard)
		release := make(chan struct{})
		replied := make(chan error, 3)
		start(t, c, func(ctx context.Context, m *Message) {
			if m.Text == "slow" {
				<-release // 断线时正在处理的消息，重连后还能回复
			}
			replied <- c.ReplyStream(ctx, m.ReqID, "S", "answer", true)
		})

		slow := srv.Send(iwecomtest.Message{UserID: "U", Text: "slow"})
		before := srv.Send(iwecomtest.Message{UserID: "U", Text: "before"})
		require.NoError(t, receive(t, replied))
		srv.Disconnect()
		after := srv.Send(iwecomtest.Message{UserID: "U", Text: "after"})
		require.NoError(t, receive(t, replied))
		close(release)
		require.NoError(t, receive(t, replied))
		assert.Equal(t, 1, srv.WaitFinish(before).Conn)
		assert.Equal(t, 2, srv.WaitFinish(after).Conn)
		assert.Equal(t, 2, srv.WaitFinish(slow).Conn)
	})

	t.Run("subscription rejected while reconnecting", func(t *testing.T) {
		srv := iwecomtest.New(t)
		var logs bytes.Buffer
		messages, handle := collect()
		r := start(t, newClient(t, srv.URL, slog.New(slog.NewJSONHandler(&logs, nil))), handle)

		srv.WaitSubscribed(1)
		srv.RejectSubscribe(45009, "too frequent")
		srv.Disconnect()
		srv.WaitFrames(iwecomtest.CmdSubscribe, 3) // 第一次成功，后面至少两次被拒绝
		srv.RejectSubscribe(0, "")
		srv.Send(iwecomtest.Message{UserID: "U", Text: "after"})
		assert.Equal(t, "after", receive(t, messages).Text)

		require.NoError(t, r.stop())
		assert.Contains(t, logs.String(), `"level":"ERROR","msg":"reconnect to wecom failed"`)
		assert.Contains(t, logs.String(), "errcode 45009: too frequent")
	})

	t.Run("no ack for heartbeats", func(t *testing.T) {
		srv := iwecomtest.New(t)
		srv.IgnorePings(true)
		c := newClient(t, srv.URL, discard)
		c.pingInterval = 20 * time.Millisecond
		_, handle := collect()
		start(t, c, handle)
		srv.WaitSubscribed(2)
		assert.NotEmpty(t, srv.Frames(iwecomtest.CmdPing))
	})

	t.Run("heartbeats keep the connection", func(t *testing.T) {
		srv := iwecomtest.New(t)
		c := newClient(t, srv.URL, discard)
		c.pingInterval = 200 * time.Millisecond
		_, handle := collect()
		start(t, c, handle)
		pings := srv.WaitFrames(iwecomtest.CmdPing, 3)
		assert.Empty(t, pings[0].Body)
		assert.NotEqual(t, pings[0].ReqID, pings[1].ReqID)
		assert.Equal(t, 1, srv.Connections())
	})

	t.Run("stopped while waiting to reconnect", func(t *testing.T) {
		srv := iwecomtest.New(t)
		c := newClient(t, srv.URL, discard)
		c.minRetryDelay, c.maxRetryDelay = time.Hour, time.Hour
		messages, handle := collect()
		r := start(t, c, handle)
		srv.Send(iwecomtest.Message{UserID: "U", Text: "hi"})
		receive(t, messages)
		srv.Disconnect()
		require.Eventually(t, func() bool { return c.session.Load() == nil }, testTimeout, time.Millisecond)
		require.NoError(t, r.stop())
		assert.Equal(t, 1, srv.Connections())
	})
}

func TestRunKicked(t *testing.T) {
	t.Run("stops and cancels messages", func(t *testing.T) {
		srv := iwecomtest.New(t)
		c := newClient(t, srv.URL, discard)
		handling, cause := make(chan struct{}), make(chan error, 1)
		r := start(t, c, func(ctx context.Context, _ *Message) {
			close(handling)
			<-ctx.Done()
			cause <- context.Cause(ctx)
		})
		srv.Send(iwecomtest.Message{UserID: "U", Text: "hi"})
		receive(t, handling)
		srv.Kick()

		require.ErrorIs(t, r.wait(), ErrKicked)
		require.ErrorIs(t, receive(t, cause), ErrKicked)
		assert.Equal(t, 1, srv.Connections(), "it does not reconnect")
		assert.ErrorIs(t, c.ReplyStream(t.Context(), "R", "S", "answer", true), ErrDisconnected)
	})

	t.Run("by another client of the same bot", func(t *testing.T) {
		srv := iwecomtest.New(t)
		_, handle := collect()
		first := start(t, newClient(t, srv.URL, discard), handle)
		srv.WaitSubscribed(1)
		messages, handle := collect()
		start(t, newClient(t, srv.URL, discard), handle)

		require.ErrorIs(t, first.wait(), ErrKicked)
		srv.Send(iwecomtest.Message{UserID: "U", Text: "for the second"})
		assert.Equal(t, "for the second", receive(t, messages).Text)
		assert.Equal(t, 2, srv.Connections())
	})
}

func TestRunStops(t *testing.T) {
	t.Run("messages being handled can still reply", func(t *testing.T) {
		srv := iwecomtest.New(t)
		c := newClient(t, srv.URL, discard)
		handled := make(chan string, 16)
		canceled, release := make(chan struct{}, 16), make(chan struct{})
		r := start(t, c, func(ctx context.Context, m *Message) {
			handled <- m.Text
			<-ctx.Done()
			canceled <- struct{}{}
			<-release
			assert.ErrorIs(t, c.ReplyStream(ctx, m.ReqID, "S", "too late", true), context.Canceled)
			assert.NoError(t, c.ReplyStream(context.WithoutCancel(ctx), m.ReqID, "S", "restarting", true))
		})
		reqID := srv.Send(iwecomtest.Message{UserID: "U", Text: "first"})
		assert.Equal(t, "first", receive(t, handled))
		r.cancel()
		receive(t, canceled)
		srv.Send(iwecomtest.Message{UserID: "U", Text: "second"}) // 已经在退出，不再接
		close(release)

		require.NoError(t, r.wait())
		require.Len(t, srv.Replies(""), 1)
		assert.Equal(t, "restarting", srv.WaitFinish(reqID).Content)
		assert.Empty(t, handled, "no new message is handled while stopping")
	})

	t.Run("gives up on messages that take too long", func(t *testing.T) {
		srv := iwecomtest.New(t)
		c := newClient(t, srv.URL, discard)
		c.drainTimeout = 20 * time.Millisecond
		handling, release := make(chan struct{}), make(chan struct{})
		defer close(release)
		r := start(t, c, func(context.Context, *Message) {
			close(handling)
			<-release
		})
		srv.Send(iwecomtest.Message{UserID: "U", Text: "hi"})
		receive(t, handling)
		require.NoError(t, r.stop())
	})
}

// TestLogs 检查最详细的日志里也没有消息的内容、回答和 Secret，认不出的帧不影响后面的消息。
func TestLogs(t *testing.T) {
	srv := iwecomtest.New(t)
	var logs bytes.Buffer // 处理函数自己加锁写，Run 返回后才读
	c := newClient(t, srv.URL, slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	replied := make(chan error, 2)
	r := start(t, c, func(ctx context.Context, m *Message) {
		replied <- c.ReplyStream(ctx, m.ReqID, "S", "private answer", true)
	})

	srv.SendRaw(`private question`)
	srv.SendRaw(`{"cmd":"aibot_unknown","headers":{"req_id":"X1"},"body":{"text":"private question"}}`)
	srv.SendRaw(`{"cmd":"aibot_msg_callback","headers":{"req_id":"X2"},"body":"private question"}`)
	srv.SendRaw(`{"cmd":"aibot_event_callback","headers":{"req_id":"X3"},"body":{"event":{"eventtype":"enter_chat"}}}`)
	srv.Send(iwecomtest.Message{UserID: "U", Text: "private question"})
	require.NoError(t, receive(t, replied))
	srv.Disconnect() // 断线和重连的日志也查
	srv.Send(iwecomtest.Message{UserID: "U", Text: "private question"})
	require.NoError(t, receive(t, replied))
	require.NoError(t, r.stop())

	got := logs.String()
	for _, want := range []string{"unreadable wecom frame ignored", "aibot_unknown", "X2", "enter_chat", "connection to wecom lost"} {
		assert.Contains(t, got, want)
	}
	assert.NotContains(t, got, "private")
	assert.NotContains(t, got, testSecret)
}
