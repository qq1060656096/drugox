package iwecom

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"github.com/qq1060656096/drugox/mlog"
)

var (
	// ErrKicked 表示同一个机器人在别处建了新连接，这条连接被企业微信断开了。
	ErrKicked = errors.New("iwecom: kicked by a new connection of the same bot")
	// ErrDisconnected 表示现在没有连上企业微信，或者还没等到回执连接就断了，回复多半没有发到。
	// 重连后可以用同一个 streamID 再发一次，不会变成两条。
	ErrDisconnected = errors.New("iwecom: not connected")
	// ErrNoAck 表示发出去了，但是等不到企业微信的回执，不知道有没有发到。
	ErrNoAck = errors.New("iwecom: no ack from wecom")
)

// APIError 是企业微信返回的错误。
type APIError struct {
	// Code 是错误码，即回执里的 errcode。
	Code int
	// Msg 是错误说明，即回执里的 errmsg。
	Msg string
}

// Error 返回错误码和错误说明。
func (e *APIError) Error() string {
	return fmt.Sprintf("iwecom: errcode %d: %s", e.Code, e.Msg)
}

// Config 是连接企业微信要用的配置。
type Config struct {
	// URL 是长连接的地址，如 wss://openws.work.weixin.qq.com。
	URL string
	// BotID 是智能机器人的 BotID。
	BotID string
	// Secret 是智能机器人长连接的 Secret。
	Secret string
}

// Message 是用户发给机器人的一条消息。
type Message struct {
	// ReqID 是这条消息的请求 ID，回复时传给 ReplyStream。
	ReqID string
	// MsgID 是消息 ID，用来认出重复收到的消息。
	MsgID string
	// ChatID 是群 ID，单聊时为空。
	ChatID string
	// ChatType 是会话类型：single 是单聊，group 是群聊。
	ChatType string
	// UserID 是发消息的人的用户 ID。
	UserID string
	// Type 是消息类型，如 text、voice、image。
	Type string
	// Text 是消息的文字：text 是原文，语音是企业微信转好的文字，其他类型为空。
	Text string
}

// Client 是一个智能机器人的长连接客户端，用 New 创建。
type Client struct {
	cfg Config
	log *slog.Logger

	session atomic.Pointer[session] // 现在的连接，没连上时是 nil

	// 下面的时间由 New 设好，只有测试会改小，要在 Run 之前改
	connectTimeout time.Duration // 建立连接、等订阅的回执，各最多等多久
	ackTimeout     time.Duration // 等一次回复或心跳的回执最多等多久
	pingInterval   time.Duration // 每隔多久发一次心跳
	minRetryDelay  time.Duration // 断线后第一次重连前等多久，之后每次翻倍
	maxRetryDelay  time.Duration // 翻倍到这么久为止
	drainTimeout   time.Duration // 退出时最多等正在处理的消息多久
}

// New 按 cfg 创建 Client，这时还不连接，见 Run。日志写到 log。cfg 有一项是空的就返回错误。
func New(cfg Config, log *slog.Logger) (*Client, error) {
	switch {
	case cfg.URL == "":
		return nil, errors.New("iwecom: url is empty")
	case cfg.BotID == "":
		return nil, errors.New("iwecom: bot id is empty")
	case cfg.Secret == "":
		return nil, errors.New("iwecom: secret is empty")
	}
	return &Client{
		cfg:            cfg,
		log:            log,
		connectTimeout: 10 * time.Second,
		ackTimeout:     10 * time.Second,
		pingInterval:   30 * time.Second,
		minRetryDelay:  time.Second,
		maxRetryDelay:  30 * time.Second,
		drainTimeout:   10 * time.Second,
	}, nil
}

// Run 连上企业微信，收到的每条用户消息都交给 handle，直到 ctx 取消或者被新连接踢掉。
// 每条消息在自己的 goroutine 里调用 handle，不限制同时有几个。一个 Client 同时只能有一个 Run。
//
// 第一次连接或订阅就失败时（如 Secret 填错）直接返回错误，企业微信给了错误码的是 *APIError；
// 连上过以后再断线就一直重连，这时正在处理的消息不受影响，重连后还能回复。
//
// 退出有两种情况，传给 handle 的 ctx 都会取消，然后等正在执行的 handle 返回，最多等 10 秒：
//
//   - ctx 取消：不再接新消息，等的时候连接还留着，handle 可以再回复一次，然后关闭连接，返回 nil。
//   - 被新连接踢掉：不重连，返回 ErrKicked。这时已经不能回复；handle 里 context.Cause(ctx) 也是 ErrKicked。
func (c *Client) Run(ctx context.Context, handle func(ctx context.Context, m *Message)) error {
	handleCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	h := &handlers{}
	err := c.keepConnected(ctx, func(m *Message) {
		if ctx.Err() != nil || !h.start(func() { handle(handleCtx, m) }) {
			c.log.LogAttrs(ctx, slog.LevelInfo, "message ignored while stopping", slog.String("msg_id", m.MsgID))
		}
	})
	if err != nil {
		cancel(err)
	}
	if !h.stop(c.drainTimeout) {
		c.log.LogAttrs(ctx, slog.LevelWarn, "stopped before all messages were handled", slog.Duration("waited", c.drainTimeout))
	}
	if s := c.session.Swap(nil); s != nil {
		s.close()
	}
	return err
}

// keepConnected 连上企业微信，断线就重连，收到的消息交给 receive。ctx 取消时返回 nil，如果这时连着，
// 连接留在 c.session 里由 Run 关闭；被踢掉时返回 ErrKicked；一次都没连上时返回失败的原因。
func (c *Client) keepConnected(ctx context.Context, receive func(m *Message)) error {
	delay := c.minRetryDelay
	for connected := false; ; {
		s, err := c.connect(ctx, receive)
		if err == nil {
			c.log.LogAttrs(ctx, slog.LevelInfo, "connected to wecom")
			connected, delay = true, c.minRetryDelay
			select {
			case <-ctx.Done():
				return nil
			case <-s.ctx.Done():
			}
			c.session.Store(nil)
			err = context.Cause(s.ctx)
			s.drop(err)
		}
		switch {
		case ctx.Err() != nil:
			return nil
		case errors.Is(err, ErrKicked):
			return ErrKicked
		case !connected:
			return err
		}
		wait := delay + rand.N(delay/5+1) // 加一点随机，免得很多进程同时重连
		if s != nil {
			c.log.LogAttrs(ctx, slog.LevelWarn, "connection to wecom lost", slog.Duration("retry_in", wait), mlog.Err(err))
		} else {
			c.log.LogAttrs(ctx, slog.LevelError, "reconnect to wecom failed", slog.Duration("retry_in", wait), mlog.Err(err))
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(wait):
		}
		delay = min(delay*2, c.maxRetryDelay)
	}
}

// connect 建一条连接，订阅成功后记进 c.session，再开始收消息。
func (c *Client) connect(ctx context.Context, receive func(m *Message)) (*session, error) {
	dialCtx, cancel := context.WithTimeout(ctx, c.connectTimeout)
	defer cancel()
	ws, _, err := websocket.Dial(dialCtx, c.cfg.URL, &websocket.DialOptions{HTTPClient: dialClient})
	if err != nil {
		return nil, fmt.Errorf("iwecom: connect: %w", err)
	}
	s := newSession(ctx, ws, c.log)
	if err := s.subscribe(ctx, subscribeBody{BotID: c.cfg.BotID, Secret: c.cfg.Secret}, c.connectTimeout); err != nil {
		s.drop(err)
		return nil, err
	}
	c.session.Store(s)
	s.start(receive, c.pingInterval, c.ackTimeout)
	return s, nil
}

// dialClient 是建立连接时发握手请求的 HTTP 客户端。
var dialClient = &http.Client{Transport: standardNames{}}

// standardNames 按 WebSocket 标准里的写法发握手的请求头：Sec-WebSocket-Key，不是 Sec-Websocket-Key。
//
// HTTP 的头本来不分大小写，net/http 会统一成后一种。但是企业微信的服务器只认前一种，收到后一种时返回 404。
type standardNames struct{}

// RoundTrip 改好请求头的名字，再用 http.DefaultTransport 发送。
func (standardNames) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context()) // RoundTripper 不能改收到的请求
	for name, values := range req.Header {
		if rest, ok := strings.CutPrefix(name, "Sec-Websocket-"); ok {
			delete(req.Header, name)
			req.Header["Sec-WebSocket-"+rest] = values // 不能用 Set，它会改回去
		}
	}
	return http.DefaultTransport.RoundTrip(req)
}

// ReplyStream 回复 reqID 对应的那条消息。content 是全文：同一个 streamID 再发一次就刷新上一次的内容，
// finish 为 true 时表示答完了，之后不能再刷新。
//
// 等到企业微信的回执才返回，最多等 10 秒，没等到返回 ErrNoAck；回执里有错误码时返回 *APIError。
// 没连上，或者等回执时断线，返回的错误包装了 ErrDisconnected，这里不重试，要不要再发由调用方决定。
// 同一个 reqID 的几次回复按调用的先后一个一个发。
//
// ctx 取消时马上返回，已经发出去的收不回来。Run 传给 handle 的 ctx 在退出时会取消，
// 那时还要回复的话，用 context.WithoutCancel 去掉取消再传进来。
func (c *Client) ReplyStream(ctx context.Context, reqID, streamID, content string, finish bool) error {
	s := c.session.Load()
	if s == nil {
		return fmt.Errorf("%w: reply not sent", ErrDisconnected)
	}
	return s.request(ctx, outFrame{
		Cmd:     cmdReply,
		Headers: headers{ReqID: reqID},
		Body: replyBody{
			MsgType: "stream",
			Stream:  streamBody{ID: streamID, Finish: finish, Content: content},
		},
	}, c.ackTimeout)
}

// handlers 记着正在执行的 handle，退出前等它们返回。
type handlers struct {
	mu      sync.Mutex
	stopped bool // stop 之后不能再 start：WaitGroup 不允许一边等一边从零加
	wg      sync.WaitGroup
}

// start 在新的 goroutine 里执行 fn；已经 stop 时不执行，返回 false。
func (h *handlers) start(fn func()) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.stopped {
		return false
	}
	h.wg.Go(fn)
	return true
}

// stop 不再接新的，等正在执行的都返回，最多等 timeout；没等到时返回 false。
func (h *handlers) stop(timeout time.Duration) bool {
	h.mu.Lock()
	h.stopped = true
	h.mu.Unlock()
	done := make(chan struct{})
	go func() {
		h.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-time.After(timeout):
		return false
	}
}
