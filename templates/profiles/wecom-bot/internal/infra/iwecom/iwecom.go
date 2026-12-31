package iwecom

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/qq1060656096/drugox/mlog"
)

// 长连接里每一帧都是一个 JSON 对象，cmd 说明它是什么；回执没有 cmd，靠 headers.req_id 对应到请求。
const (
	cmdSubscribe = "aibot_subscribe"      // 发：连上后的第一帧，说明是哪个机器人
	cmdPing      = "ping"                 // 发：心跳
	cmdRespond   = "aibot_respond_msg"    // 发：回复一条消息
	cmdMessage   = "aibot_msg_callback"   // 收：用户发来的消息
	cmdEvent     = "aibot_event_callback" // 收：事件
)

const (
	// requestTimeout 是建立连接、发一次 HTTP 请求最多用多久。
	requestTimeout = 10 * time.Second
	// maxReplyBytes 是企业微信规定的一次回答最多多少字节。
	maxReplyBytes = 20480
)

// errKicked 表示同一个机器人在别处建了新连接，这条连接被企业微信断开了。
var errKicked = errors.New("kicked by a new connection of the same bot")

// APIError 是企业微信返回的错误，再试一次也不会成功。
type APIError struct {
	Code int    // 错误码 errcode
	Msg  string // 错误说明 errmsg
}

// Error 返回错误码和错误说明。
func (e *APIError) Error() string { return fmt.Sprintf("iwecom: errcode %d: %s", e.Code, e.Msg) }

// Config 说明连哪个机器人。
type Config struct {
	// URL 是长连接的地址，如 wss://openws.work.weixin.qq.com。
	URL string `mapstructure:"url"`
	// BotID 是智能机器人的 BotID。
	BotID string `mapstructure:"bot_id"`
	// Secret 是智能机器人长连接的 Secret。
	Secret string `mapstructure:"secret"`
}

// Message 是用户发给机器人的一条消息。
type Message struct {
	// ID 是消息 ID。
	ID string
	// ChatID 说明是哪个会话：群里是群 ID，单聊是用户 ID。
	ChatID string
	// Text 是文字消息的原文，语音是企业微信转好的文字，图片等其他消息为空。
	Text string
	// ResponseURL 是回答这条消息的地址，传给 Reply：1 小时内有效，只能用一次。
	ResponseURL string
}

// Handler 处理一条消息，返回马上回给用户的文字，如“正在思考”；出错时也可以有回复，错误只写日志。
type Handler func(ctx context.Context, m *Message) (reply string, err error)

// Result 是一条消息的即时回复和处理错误。
type Result struct {
	Reply string
	Err   error
}

// BatchHandler 按顺序处理一批已收到的消息，每条消息对应一个同序的结果。
type BatchHandler func(ctx context.Context, messages []*Message) []Result

// Client 是一个智能机器人的长连接客户端，用 New 创建。
type Client struct {
	cfg          Config
	log          *slog.Logger
	pingInterval time.Duration // 心跳的间隔，测试里改短
	retryDelay   time.Duration // 断线后等多久重连，测试里改短
}

// New 按 cfg 创建 Client，日志写到 log。这时还不连接，见 Run。
func New(cfg Config, log *slog.Logger) *Client {
	return &Client{cfg: cfg, log: log, pingInterval: 30 * time.Second, retryDelay: 5 * time.Second} // 企业微信建议 30 秒一次心跳
}

// Run 连上企业微信，收到的消息按顺序一条一条交给 handle，直到 ctx 取消。断线后自己重连。
//
// 第一次就没连上（如 Secret 填错）时返回错误。被新连接踢掉时不重连，写一条日志后返回 nil：
// 这是别的进程接手了，重连的话两个进程会互相踢。
func (c *Client) Run(ctx context.Context, handle Handler) error {
	return c.RunBatch(ctx, func(ctx context.Context, messages []*Message) []Result {
		out := make([]Result, len(messages))
		for j, m := range messages {
			out[j].Reply, out[j].Err = handle(ctx, m)
		}
		return out
	})
}

// RunBatch 与 Run 一样，但允许把已收到的连续消息一起处理，不为凑批次等待下一条。
func (c *Client) RunBatch(ctx context.Context, handle BatchHandler) error {
	if c.cfg.BotID == "" || c.cfg.Secret == "" {
		return errors.New("iwecom: bot_id or secret is empty, set WECOM_BOT_ID and WECOM_BOT_SECRET in .env")
	}
	for connected := false; ; {
		ok, err := c.serve(ctx, handle)
		connected = connected || ok
		switch {
		case ctx.Err() != nil:
			return nil
		case errors.Is(err, errKicked):
			c.log.WarnContext(ctx, "stopped: another process connected to wecom with the same bot")
			return nil
		case !connected:
			return err
		}
		c.log.WarnContext(ctx, "disconnected from wecom", slog.Duration("retry_in", c.retryDelay), mlog.Err(err))
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(c.retryDelay):
		}
	}
}

// inFrame 是收到的一帧：回执、用户的消息或者事件。
type inFrame struct {
	Cmd     string `json:"cmd"`
	Headers struct {
		ReqID string `json:"req_id"`
	} `json:"headers"`
	ErrCode int    `json:"errcode"`
	ErrMsg  string `json:"errmsg"`
	Body    struct {
		MsgID  string `json:"msgid"`
		ChatID string `json:"chatid"` // 单聊时没有
		From   struct {
			UserID string `json:"userid"`
		} `json:"from"`
		Text struct {
			Content string `json:"content"`
		} `json:"text"`
		Voice struct {
			Content string `json:"content"`
		} `json:"voice"`
		ResponseURL string `json:"response_url"`
		Event       struct {
			EventType string `json:"eventtype"`
		} `json:"event"`
	} `json:"body"`
}

// serve 建一条连接，订阅后一直收帧，直到断开。返回订阅成功没有、为什么断开。
func (c *Client) serve(ctx context.Context, handle BatchHandler) (subscribed bool, err error) {
	ws, _, err := websocket.Dial(ctx, c.cfg.URL, &websocket.DialOptions{HTTPClient: dialClient})
	if err != nil {
		return false, fmt.Errorf("iwecom: connect: %w", err)
	}
	defer func() { _ = ws.CloseNow() }()
	ws.SetReadLimit(1 << 20) // 库默认 32 KiB，长一点的消息会让它断开

	subscribeID := rand.Text()
	if err := send(ctx, ws, cmdSubscribe, subscribeID, map[string]string{"bot_id": c.cfg.BotID, "secret": c.cfg.Secret}); err != nil {
		return false, err
	}
	// 正在处理的一批应当回复完再退出。单独控制读取的取消，避免外部取消时读操作先关掉连接。
	connCtx, stop := context.WithCancel(context.WithoutCancel(ctx))
	defer stop()
	go c.ping(connCtx, ws)
	const batchSize = 32
	frames := make(chan frameResult, batchSize)
	go c.readFrames(connCtx, ws, frames)

	for {
		var first frameResult
		select {
		case <-ctx.Done():
			return subscribed, ctx.Err()
		case first = <-frames:
		}
		batch := []frameResult{first}
		for range min(len(frames), batchSize-1) {
			batch = append(batch, <-frames)
		}
		for len(batch) > 0 {
			next := batch[0]
			batch = batch[1:]
			if next.err != nil {
				return subscribed, next.err
			}
			f := next.frame
			switch {
			case f.Cmd == cmdMessage:
				group := []*inFrame{f}
				for len(batch) > 0 && batch[0].err == nil && batch[0].frame.Cmd == cmdMessage {
					group = append(group, batch[0].frame)
					batch = batch[1:]
				}
				if err := c.respond(connCtx, ws, group, handle); err != nil {
					return subscribed, err
				}
			case f.Cmd == cmdEvent && f.Body.Event.EventType == "disconnected_event":
				return subscribed, errKicked
			case f.Cmd == "" && f.ErrCode != 0:
				err := &APIError{Code: f.ErrCode, Msg: f.ErrMsg}
				if f.Headers.ReqID == subscribeID {
					return false, fmt.Errorf("%w (while subscribing)", err)
				}
				c.log.WarnContext(ctx, "wecom rejected a request", mlog.Err(err))
			case f.Cmd == "" && f.Headers.ReqID == subscribeID:
				subscribed = true
				c.log.InfoContext(ctx, "connected to wecom")
			}
		}
		if ctx.Err() != nil {
			return subscribed, ctx.Err()
		}
	}
}

type frameResult struct {
	frame *inFrame
	err   error
}

// readFrames 只读不处理。缓冲区满时停止读取，断线错误排在已收的消息之后。
func (c *Client) readFrames(ctx context.Context, ws *websocket.Conn, out chan<- frameResult) {
	for {
		// 三次心跳都没收到回执就当断线。
		f, err := receive(ctx, ws, 3*c.pingInterval)
		select {
		case <-ctx.Done():
			return
		case out <- frameResult{frame: f, err: err}:
			if err != nil {
				return
			}
		}
	}
}

// respond 在处理函数返回后，再按原始请求的顺序一条一条回复。
func (c *Client) respond(ctx context.Context, ws *websocket.Conn, frames []*inFrame, handle BatchHandler) error {
	messages := make([]*Message, len(frames))
	for j, f := range frames {
		b := f.Body
		m := &Message{ID: b.MsgID, ChatID: b.ChatID, Text: b.Text.Content + b.Voice.Content, ResponseURL: b.ResponseURL}
		if m.ChatID == "" {
			m.ChatID = b.From.UserID
		}
		messages[j] = m
	}
	results := handle(ctx, messages)
	if len(results) != len(frames) {
		return fmt.Errorf("iwecom: got %d results for %d messages", len(results), len(frames))
	}
	for j, result := range results {
		id := slog.String("msg_id", messages[j].ID)
		if result.Err != nil {
			c.log.ErrorContext(ctx, "message not handled", id, mlog.Err(result.Err))
		} else {
			c.log.InfoContext(ctx, "message received", id)
		}
		// 长连接里回复文字只能用流式消息，finish 表示已经发完。
		if err := send(ctx, ws, cmdRespond, frames[j].Headers.ReqID, map[string]any{
			"msgtype": "stream",
			"stream":  map[string]any{"id": rand.Text(), "finish": true, "content": result.Reply},
		}); err != nil {
			return err
		}
	}
	return nil
}

// ping 定时发心跳，直到 ctx 取消或者连接断开。
func (c *Client) ping(ctx context.Context, ws *websocket.Conn) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(c.pingInterval):
		}
		if send(ctx, ws, cmdPing, rand.Text(), nil) != nil {
			return // 连接断了，receive 也会返回错误
		}
	}
}

// send 发一帧。
func send(ctx context.Context, ws *websocket.Conn, cmd, reqID string, body any) error {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	f := map[string]any{"cmd": cmd, "headers": map[string]string{"req_id": reqID}}
	if body != nil {
		f["body"] = body
	}
	if err := wsjson.Write(ctx, ws, f); err != nil {
		return fmt.Errorf("iwecom: send %s: %w", cmd, err)
	}
	return nil
}

// receive 收一帧，最多等 timeout。
func receive(ctx context.Context, ws *websocket.Conn, timeout time.Duration) (*inFrame, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	f := new(inFrame)
	if err := wsjson.Read(ctx, ws, f); err != nil {
		return nil, fmt.Errorf("iwecom: receive: %w", err)
	}
	return f, nil
}

// dialClient 是建立长连接时发握手请求的 HTTP 客户端。
var dialClient = &http.Client{Transport: standardNames{}, Timeout: requestTimeout}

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

// 每个分区都可能向同一主机发送回答。保留足够的空闲连接，不改其他模块的 HTTP 连接池。
var replyClient = newReplyClient()

func newReplyClient() *http.Client {
	transport, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return http.DefaultClient
	}
	pool := transport.Clone()
	pool.MaxIdleConnsPerHost = max(8, pool.MaxIdleConnsPerHost)
	return &http.Client{Transport: pool}
}

// Reply 用消息带的 responseURL 回答，markdown 是回答的内容，太长时截断。群里会自动引用提问人的那条消息。
//
// 企业微信拒绝时（如地址过期了、已经用过）返回 *APIError。
func Reply(ctx context.Context, responseURL, markdown string) error {
	if len(markdown) > maxReplyBytes {
		markdown = strings.ToValidUTF8(markdown[:maxReplyBytes], "") // 去掉末尾的半个字符
	}
	body, err := json.Marshal(map[string]any{"msgtype": "markdown", "markdown": map[string]string{"content": markdown}})
	if err != nil {
		return fmt.Errorf("iwecom: reply: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, responseURL, bytes.NewReader(body))
	if err != nil {
		return errors.New("iwecom: reply: invalid response_url")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := replyClient.Do(req)
	if err != nil {
		if e, ok := errors.AsType[*url.Error](err); ok {
			err = e.Err // 去掉地址：拿到它的人就能替机器人回答，不能写进日志
		}
		return fmt.Errorf("iwecom: reply: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	var result struct {
		ErrCode int    `json:"errcode"`
		ErrMsg  string `json:"errmsg"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return fmt.Errorf("iwecom: reply: http status %d: %w", resp.StatusCode, err)
	}
	if result.ErrCode != 0 {
		return &APIError{Code: result.ErrCode, Msg: result.ErrMsg}
	}
	return nil
}
