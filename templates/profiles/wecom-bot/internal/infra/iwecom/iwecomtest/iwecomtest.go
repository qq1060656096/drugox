// Package iwecomtest 是测试用的假企业微信：在本机起一个长连接服务，替用户发消息，记下机器人发来的每一帧。
// 测试不需要真的机器人，也不访问外网。
//
//	srv := iwecomtest.New(t)
//	client, err := iwecom.New(iwecom.Config{URL: srv.URL, BotID: "BOT", Secret: "SECRET"}, log)
//	// 在后台执行 client.Run(ctx, handle)
//	reqID := srv.Send(iwecomtest.Message{UserID: "U1", Text: "最多借几本？"})
//	answer := srv.WaitFinish(reqID) // 等到 finish 为 true 的那次回复
//
// 和真的一样：连上后要先订阅，一个机器人只有一条连接，新的连接订阅成功时踢掉旧的，每个请求都有回执。
// 不校验 BotID 和 Secret，也不限制频率。要模拟出错时用 RejectSubscribe、RejectReplies、IgnoreReplies、
// IgnorePings、Disconnect 和 Kick。
//
// 发消息、断开连接和名字以 Wait 开头的方法会等条件满足，等 10 秒还没有就让测试失败；
// 它们用 tb.Fatalf，只能在测试自己的 goroutine 里调用，不能在处理消息的函数里调用。
//
// Wait 开头的方法等到一次回复时，它的回执已经发出去了，这时断开连接也不会丢；但是客户端可能还没收到。
// 要等 ReplyStream 返回以后再做的事（如取消传给它的 ctx），由测试自己等它返回。
package iwecomtest

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

const (
	// waitTimeout 是等一个条件满足最多多久，只有测试要失败时才会等满。
	waitTimeout = 10 * time.Second
	// readLimit 是收到的一帧最大多少字节。
	readLimit = 1 << 20
)

// 协议里 cmd 的取值，传给 Frames 和 WaitFrames。
const (
	// CmdSubscribe 是订阅，连上后的第一帧。
	CmdSubscribe = "aibot_subscribe"
	// CmdPing 是心跳。
	CmdPing = "ping"
	// CmdReply 是回复一条消息，也可以用 Replies 看解析好的内容。
	CmdReply = "aibot_respond_msg"
)

// Server 是假的企业微信，用 New 创建。方法可以在多个 goroutine 里同时调用，除了包文档里说的那些。
type Server struct {
	// URL 是长连接的地址，填进 iwecom.Config 的 URL。
	URL string

	tb  testing.TB
	ctx context.Context // 测试结束时取消，断开所有连接
	wg  sync.WaitGroup  // 每条连接一个 goroutine

	mu            sync.Mutex
	changed       chan struct{} // 下面有变化时关闭，并换成新的，见 update 和 wait
	frames        []*record
	connections   int
	subscribed    int
	current       *conn // 订阅成功的那条连接，没有时是 nil
	ids           int   // 生成 ReqID、MsgID 用的序号
	subscribeAck  ack
	replyAck      ack
	ignoreReplies bool
	ignorePings   bool
}

// conn 是一条连接。
type conn struct {
	no int // 第几条，从 1 开始
	ws *websocket.Conn
}

// ack 是回执里的错误码和说明，零值表示成功。
type ack struct {
	code int
	msg  string
}

// record 是记下来的一帧。answered 表示回执已经发出去了，不回执的帧一收到就算。
type record struct {
	Frame
	answered bool
}

// Message 是用户发给机器人的一条消息，见 Send。
type Message struct {
	// ReqID 是请求 ID，机器人回复时带着它；为空时自动生成。
	ReqID string
	// MsgID 是消息 ID，为空时自动生成；测试重复的消息时两次填一样的。
	MsgID string
	// ChatID 是群 ID，为空时是单聊。
	ChatID string
	// UserID 是发消息的人。
	UserID string
	// Type 是消息类型，如 text、voice、image，为空时是 text。
	Type string
	// Text 是 text 和 voice 的文字，其他类型不用填。
	Text string
}

// Frame 是机器人发来的一帧。
type Frame struct {
	// Conn 是从第几条连接收到的，从 1 开始。
	Conn int
	// Cmd 是这一帧的类型，如 CmdSubscribe。
	Cmd string
	// ReqID 是帧头里的请求 ID。
	ReqID string
	// Body 是 body 的原文，没有 body 时为空。
	Body json.RawMessage
}

// Reply 是机器人的一次回复，从 CmdReply 的帧里解析出来。
type Reply struct {
	// Conn 是从第几条连接收到的，从 1 开始。
	Conn int
	// ReqID 是它回复的那条消息的请求 ID。
	ReqID string
	// StreamID 相同的几次回复，在企业微信里显示成同一条，后面的刷新前面的。
	StreamID string
	// Content 是这一次的全文。
	Content string
	// Finish 表示答完了。
	Finish bool
}

// New 启动一个假服务，测试结束时用 tb.Cleanup 关闭。客户端也在 Cleanup 里停的话，先调用 New 再启动客户端：
// Cleanup 是后注册的先执行，这样客户端先停，不会因为服务关了一直重连。
func New(tb testing.TB) *Server {
	tb.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	s := &Server{tb: tb, ctx: ctx, changed: make(chan struct{})}
	hs := httptest.NewServer(http.HandlerFunc(s.serve))
	s.URL = "ws" + strings.TrimPrefix(hs.URL, "http")
	tb.Cleanup(func() {
		cancel()
		hs.Close() // 返回后不会再有新的连接，才能等 wg
		s.wg.Wait()
	})
	return s
}

// Send 替用户发一条消息，返回它的 ReqID；ReqID、MsgID、Type 为空时先补上。还没有连接订阅成功时先等着，
// 所以断开连接后可以直接调用，消息会发给重连后的那条连接。
func (s *Server) Send(m Message) string {
	s.tb.Helper()
	s.mu.Lock()
	s.ids++
	id := s.ids
	s.mu.Unlock()
	if m.ReqID == "" {
		m.ReqID = fmt.Sprintf("req-%d", id)
	}
	if m.MsgID == "" {
		m.MsgID = fmt.Sprintf("msg-%d", id)
	}
	if m.Type == "" {
		m.Type = "text"
	}
	body := map[string]any{
		"msgid":    m.MsgID,
		"aibotid":  "BOT",
		"chattype": "single",
		"from":     map[string]any{"userid": m.UserID},
		"msgtype":  m.Type,
	}
	if m.ChatID != "" {
		body["chatid"], body["chattype"] = m.ChatID, "group"
	}
	if m.Type == "text" || m.Type == "voice" {
		body[m.Type] = map[string]any{"content": m.Text}
	} else {
		body[m.Type] = map[string]any{}
	}
	s.send(map[string]any{"cmd": "aibot_msg_callback", "headers": map[string]any{"req_id": m.ReqID}, "body": body})
	return m.ReqID
}

// SendRaw 把 frame 原样发给机器人，用来测试别的事件、看不懂的帧，或者自己写回执。
// 和 Send 一样，还没有连接订阅成功时先等着。
func (s *Server) SendRaw(frame string) {
	s.tb.Helper()
	s.send(json.RawMessage(frame))
}

// Disconnect 直接断开现在的连接，不打招呼，像断网一样。之后客户端可以重新连上；
// 要让它一直连不上，先调用 RejectSubscribe。
func (s *Server) Disconnect() {
	s.tb.Helper()
	_ = s.take().ws.CloseNow()
}

// Kick 踢掉现在的连接：发 disconnected_event 再断开，和有别的进程用同一个机器人连上时一样。
// 要测试真的有两个客户端时不用它，直接启动第二个。
func (s *Server) Kick() {
	s.tb.Helper()
	s.kick(s.take())
}

// RejectSubscribe 让之后的订阅都失败，回执里是这个错误码和说明；code 为 0 时恢复成功。
func (s *Server) RejectSubscribe(code int, msg string) {
	s.update(func() { s.subscribeAck = ack{code: code, msg: msg} })
}

// RejectReplies 让之后的回复都失败，回执里是这个错误码和说明；code 为 0 时恢复成功。被拒绝的回复也会记下来。
func (s *Server) RejectReplies(code int, msg string) {
	s.update(func() { s.replyAck = ack{code: code, msg: msg} })
}

// IgnoreReplies 设置要不要不理会之后的回复：ignore 为 true 时照样记下来，但是不回执。
func (s *Server) IgnoreReplies(ignore bool) {
	s.update(func() { s.ignoreReplies = ignore })
}

// IgnorePings 设置要不要不理会之后的心跳：ignore 为 true 时照样记下来，但是不回执。
func (s *Server) IgnorePings(ignore bool) {
	s.update(func() { s.ignorePings = ignore })
}

// Connections 返回一共有过几条连接，包括订阅失败的和已经断开的。
func (s *Server) Connections() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.connections
}

// Frames 按收到的顺序返回 cmd 的帧，如 CmdSubscribe；cmd 为空时返回所有的帧。
func (s *Server) Frames(cmd string) []Frame {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.framesOf(cmd, false)
}

// Replies 按收到的顺序返回对 reqID 这条消息的回复；reqID 为空时返回所有的回复。
func (s *Server) Replies(reqID string) []Reply {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.repliesTo(reqID, false)
}

// WaitSubscribed 等到一共订阅成功过 n 次：1 是第一次连上，2 是重连了一次。
func (s *Server) WaitSubscribed(n int) {
	s.tb.Helper()
	s.wait(fmt.Sprintf("subscription %d", n), func() bool { return s.subscribed >= n })
}

// WaitFrames 等到至少收到 n 个 cmd 的帧，返回收到的这些帧。
func (s *Server) WaitFrames(cmd string, n int) []Frame {
	s.tb.Helper()
	var frames []Frame
	s.wait(fmt.Sprintf("%d %s frames", n, cmd), func() bool {
		frames = s.framesOf(cmd, true)
		return len(frames) >= n
	})
	return frames
}

// WaitReplies 等到对 reqID 这条消息至少有 n 次回复，返回收到的这些回复。
func (s *Server) WaitReplies(reqID string, n int) []Reply {
	s.tb.Helper()
	var replies []Reply
	s.wait(fmt.Sprintf("%d replies to %s", n, reqID), func() bool {
		replies = s.repliesTo(reqID, true)
		return len(replies) >= n
	})
	return replies
}

// WaitFinish 等到对 reqID 这条消息的回复答完，返回第一个 Finish 为 true 的回复。
func (s *Server) WaitFinish(reqID string) Reply {
	s.tb.Helper()
	var last Reply
	s.wait("the final reply to "+reqID, func() bool {
		replies := s.repliesTo(reqID, true)
		i := slices.IndexFunc(replies, func(r Reply) bool { return r.Finish })
		if i < 0 {
			return false
		}
		last = replies[i]
		return true
	})
	return last
}

// serve 处理一条连接，直到它断开。
func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	s.wg.Add(1)
	defer s.wg.Done()
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer func() { _ = ws.CloseNow() }()
	ws.SetReadLimit(readLimit)
	c := &conn{ws: ws}
	s.update(func() {
		s.connections++
		c.no = s.connections
	})
	defer s.update(func() {
		if s.current == c {
			s.current = nil
		}
	})
	for {
		_, data, err := ws.Read(s.ctx)
		if err != nil {
			return
		}
		var f struct {
			Cmd     string `json:"cmd"`
			Headers struct {
				ReqID string `json:"req_id"`
			} `json:"headers"`
			Body json.RawMessage `json:"body"`
		}
		if err := json.Unmarshal(data, &f); err != nil {
			s.tb.Errorf("iwecomtest: received a frame that is not JSON: %v", err)
			continue
		}
		s.handle(c, Frame{Conn: c.no, Cmd: f.Cmd, ReqID: f.Headers.ReqID, Body: f.Body})
	}
}

// handle 记下一帧并发回执。怎么回执在记下来的同时就定了：测试看到这一帧以后再改设置，只影响后面的帧。
func (s *Server) handle(c *conn, f Frame) {
	var a ack
	answer := false
	r := &record{Frame: f}
	s.update(func() {
		s.frames = append(s.frames, r)
		switch f.Cmd {
		case CmdSubscribe:
			a, answer = s.subscribeAck, true
		case CmdPing:
			answer = !s.ignorePings
		case CmdReply:
			a, answer = s.replyAck, !s.ignoreReplies
		default:
			s.tb.Errorf("iwecomtest: received an unknown cmd %q", f.Cmd)
		}
	})
	if answer {
		// 写失败说明连接断了，下一次读会发现，这里不用管
		_ = s.write(c, map[string]any{"headers": map[string]any{"req_id": f.ReqID}, "errcode": a.code, "errmsg": a.msg})
	}
	var old *conn
	s.update(func() {
		r.answered = true
		if f.Cmd == CmdSubscribe && a.code == 0 {
			old, s.current = s.current, c
			s.subscribed++
		}
	})
	if old != nil && old != c {
		s.wg.Go(func() { s.kick(old) }) // 旧连接不理会时要等几秒，不能耽误新连接
	}
}

// kick 告诉 c 它被踢掉了，再断开。先握手再断开，保证 c 收得到事件。
func (s *Server) kick(c *conn) {
	_ = s.write(c, map[string]any{
		"cmd":     "aibot_event_callback",
		"headers": map[string]any{"req_id": fmt.Sprintf("kick-%d", c.no)},
		"body":    map[string]any{"msgtype": "event", "event": map[string]any{"eventtype": "disconnected_event"}},
	})
	_ = c.ws.Close(websocket.StatusNormalClosure, "")
}

// send 把 v 发给现在的连接，没有时先等着。
func (s *Server) send(v any) {
	s.tb.Helper()
	var c *conn
	s.wait("a subscribed connection", func() bool {
		c = s.current
		return c != nil
	})
	if err := s.write(c, v); err != nil {
		s.tb.Fatalf("iwecomtest: send: %v", err)
	}
}

// write 往 c 写一帧：v 是 json.RawMessage 时原样写，不要求是合法的 JSON，其他的编码成 JSON。
func (s *Server) write(c *conn, v any) error {
	data, raw := v.(json.RawMessage)
	if !raw {
		var err error
		if data, err = json.Marshal(v); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(s.ctx, waitTimeout)
	defer cancel()
	return c.ws.Write(ctx, websocket.MessageText, data)
}

// take 等到有连接，把它取出来：之后的 Send 等下一条连接，不会再发给它。
func (s *Server) take() *conn {
	s.tb.Helper()
	var c *conn
	s.wait("a subscribed connection", func() bool {
		c, s.current = s.current, nil
		return c != nil
	})
	return c
}

// framesOf 返回 cmd 的帧，cmd 为空时返回所有的帧；answered 为 true 时只要发过回执的。调用时要拿着锁。
func (s *Server) framesOf(cmd string, answered bool) []Frame {
	var frames []Frame
	for _, r := range s.frames {
		if (cmd == "" || r.Cmd == cmd) && (r.answered || !answered) {
			frames = append(frames, r.Frame)
		}
	}
	return frames
}

// repliesTo 返回对 reqID 的回复，reqID 为空时返回所有的回复；answered 为 true 时只要发过回执的。调用时要拿着锁。
func (s *Server) repliesTo(reqID string, answered bool) []Reply {
	var replies []Reply
	for _, f := range s.framesOf(CmdReply, answered) {
		if reqID != "" && f.ReqID != reqID {
			continue
		}
		var body struct {
			Stream struct {
				ID      string `json:"id"`
				Finish  bool   `json:"finish"`
				Content string `json:"content"`
			} `json:"stream"`
		}
		if err := json.Unmarshal(f.Body, &body); err != nil {
			s.tb.Errorf("iwecomtest: received a reply with an invalid body: %v", err)
			continue
		}
		replies = append(replies, Reply{
			Conn: f.Conn, ReqID: f.ReqID,
			StreamID: body.Stream.ID, Content: body.Stream.Content, Finish: body.Stream.Finish,
		})
	}
	return replies
}

// update 拿着锁执行 fn，再叫醒正在 wait 的。
func (s *Server) update(fn func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn()
	close(s.changed)
	s.changed = make(chan struct{})
}

// wait 等到 cond 返回 true，每次有变化就再看一次；等了 waitTimeout 还没有就让测试失败。cond 执行时拿着锁。
func (s *Server) wait(what string, cond func() bool) {
	s.tb.Helper()
	timeout := time.After(waitTimeout)
	for {
		s.mu.Lock()
		ok, changed := cond(), s.changed
		s.mu.Unlock()
		if ok {
			return
		}
		select {
		case <-changed:
		case <-timeout:
			s.tb.Fatalf("iwecomtest: timed out waiting for %s", what)
		}
	}
}
