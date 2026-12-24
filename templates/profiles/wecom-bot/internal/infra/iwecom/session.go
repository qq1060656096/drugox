package iwecom

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/coder/websocket"
)

const (
	// readLimit 是收到的一帧最大多少字节；库默认只收 32 KiB，长一点的消息会让它断开连接。
	readLimit = 1 << 20
	// maxMissedPings 是连续几次心跳没有回执就当断线。
	maxMissedPings = 2
)

// errClosed 是自己正常关闭连接时的断开原因。
var errClosed = errors.New("closed")

// session 是一条连接，断开后不能再用，重连时另建一个。
//
// WebSocket 库在传给它的 ctx 取消时会关掉整条连接，所以读写都用 session 自己的 ctx，不用调用方的：
// 一条消息的处理取消了，不能连累别的消息。
type session struct {
	ws  *websocket.Conn
	log *slog.Logger

	ctx  context.Context         // 连接断开时取消，断开的原因用 context.Cause 取
	fail context.CancelCauseFunc // 把连接标成断开；多次调用时以第一次的原因为准

	early []inFrame      // 订阅的回执之前就收到的帧，由 read 最先处理
	wg    sync.WaitGroup // 收帧和心跳的 goroutine

	mu    sync.Mutex
	lanes map[string]*lane // req_id → 在用它的请求
}

// lane 让同一个 req_id 的请求一次只有一个在等回执。
type lane struct {
	turn chan struct{} // 容量 1，放得进去就是轮到了；放不进去的按先后排队
	refs int           // 有几个请求在用，归零时从 lanes 里删掉；由 session.mu 保护
	ack  chan inFrame  // 正在等回执的请求从这里收，没有请求在等时是 nil；由 session.mu 保护
}

// newSession 用已经连上的 ws 创建 session。ctx 只用来带日志字段，它取消时连接不会断。
func newSession(ctx context.Context, ws *websocket.Conn, log *slog.Logger) *session {
	ws.SetReadLimit(readLimit)
	ctx, fail := context.WithCancelCause(context.WithoutCancel(ctx))
	return &session{ws: ws, log: log, ctx: ctx, fail: fail, lanes: map[string]*lane{}}
}

// subscribe 订阅机器人的消息，等到回执才返回。只在 read 开始之前调用：这时收帧的只有它自己。
//
// 订阅没有用 request：Run 要先记下这条连接，read 才能开始把消息交出去，不然处理函数马上回复时会以为没连上。
func (s *session) subscribe(ctx context.Context, body subscribeBody, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	reqID := rand.Text()
	data, err := json.Marshal(outFrame{Cmd: cmdSubscribe, Headers: headers{ReqID: reqID}, Body: body})
	if err != nil {
		return fmt.Errorf("iwecom: subscribe: %w", err)
	}
	if err := s.ws.Write(ctx, websocket.MessageText, data); err != nil {
		return fmt.Errorf("iwecom: subscribe: %w", err)
	}
	for {
		_, data, err := s.ws.Read(ctx)
		if errors.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("%w in %s (while subscribing)", ErrNoAck, timeout)
		}
		if err != nil {
			return fmt.Errorf("iwecom: subscribe: %w", err)
		}
		f, ok := s.decode(data)
		switch {
		case !ok:
		case f.Cmd == "" && f.Headers.ReqID == reqID:
			if err := f.err(); err != nil {
				return fmt.Errorf("%w (while subscribing)", err)
			}
			return nil
		default:
			s.early = append(s.early, f)
		}
	}
}

// start 开始收帧和发心跳，用户的消息交给 receive。receive 要马上返回：回执也靠收帧的 goroutine 收。
func (s *session) start(receive func(m *Message), pingInterval, ackTimeout time.Duration) {
	s.wg.Go(func() { s.read(receive) })
	s.wg.Go(func() { s.heartbeat(pingInterval, ackTimeout) })
}

// drop 马上断开，等收帧和心跳的 goroutine 结束后返回。
func (s *session) drop(cause error) {
	s.fail(cause)
	_ = s.ws.CloseNow()
	s.wg.Wait()
}

// close 先和企业微信握手再断开，对方不理会时最多等 10 秒左右。
func (s *session) close() {
	_ = s.ws.Close(websocket.StatusNormalClosure, "")
	s.drop(errClosed)
}

// lost 返回连接断开时给调用方的错误，带上断开的原因。
func (s *session) lost() error {
	return fmt.Errorf("%w: %w", ErrDisconnected, context.Cause(s.ctx))
}

// read 一直收帧，直到连接断开。
func (s *session) read(receive func(m *Message)) {
	for _, f := range s.early {
		s.dispatch(f, receive)
	}
	s.early = nil
	for s.ctx.Err() == nil { // 被踢掉后不再收
		_, data, err := s.ws.Read(s.ctx)
		if err != nil {
			s.fail(err)
			return
		}
		if f, ok := s.decode(data); ok {
			s.dispatch(f, receive)
		}
	}
}

// decode 解析一帧，看不懂时返回 false。日志只写长度，不写内容和解析的错误，里面可能有用户的话。
func (s *session) decode(data []byte) (inFrame, bool) {
	var f inFrame
	if err := json.Unmarshal(data, &f); err != nil {
		s.log.LogAttrs(s.ctx, slog.LevelDebug, "unreadable wecom frame ignored", slog.Int("size", len(data)))
		return inFrame{}, false
	}
	return f, true
}

// dispatch 处理一帧：回执交给在等它的请求，用户的消息交给 receive，被踢掉时断开。
func (s *session) dispatch(f inFrame, receive func(m *Message)) {
	switch f.Cmd {
	case "":
		s.acknowledge(f)
		return
	case cmdMessage:
		if m, err := f.message(); err == nil {
			receive(m)
			return
		}
	case cmdEvent:
		if f.eventType() == eventDisconnected {
			s.fail(ErrKicked)
			return
		}
	}
	s.log.LogAttrs(s.ctx, slog.LevelDebug, "wecom frame ignored",
		slog.String("cmd", f.Cmd), slog.String("event", f.eventType()), slog.String("req_id", f.Headers.ReqID))
}

// acknowledge 把回执交给在等它的请求；没有请求在等的（如等够了时间才到的）丢掉。
func (s *session) acknowledge(f inFrame) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if l := s.lanes[f.Headers.ReqID]; l != nil && l.ack != nil {
		l.ack <- f // 容量 1，而且只放一次，不会卡住收帧的循环
		l.ack = nil
	}
}

// heartbeat 每隔 interval 发一次心跳，连续 maxMissedPings 次没有回执就断开连接。
func (s *session) heartbeat(interval, ackTimeout time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for missed := 0; missed < maxMissedPings; {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
		}
		err := s.request(s.ctx, outFrame{Cmd: cmdPing, Headers: headers{ReqID: rand.Text()}}, min(interval, ackTimeout))
		if errors.Is(err, ErrNoAck) {
			missed++
		} else {
			missed = 0 // 收到了回执，哪怕是错误码，连接也是通的；断开了的话下一圈就退出
		}
	}
	s.fail(fmt.Errorf("no ack for %d heartbeats in a row", maxMissedPings))
}

// request 发一帧，等同一个 req_id 的回执，从发出去算起最多等 timeout。
//
// 同一条消息的几次回复用的是同一个 req_id，回执只能靠它认，同时发两个就分不清是谁的，所以一次只发一个，后来的排队。
// 等够了 timeout 还没有回执时会让给下一个，这之后才到的回执只能算在下一个头上；timeout 是 10 秒，正常不会这样。
func (s *session) request(ctx context.Context, f outFrame, timeout time.Duration) error {
	data, err := json.Marshal(f)
	if err != nil {
		return fmt.Errorf("iwecom: %w", err)
	}
	l, err := s.acquire(ctx, f.Headers.ReqID)
	if err != nil {
		return err
	}
	// 发送和等待放在另一个 goroutine：调用方取消时马上返回，而这个 req_id 要占到回执到了为止，
	// 不然取消的那次的回执会算到下一次头上。它最多再活 timeout，连接断开时马上结束
	done := make(chan error, 1)
	go func() {
		err := s.roundTrip(l, data, timeout)
		s.release(f.Headers.ReqID, l)
		done <- err
	}()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return fmt.Errorf("iwecom: %w", ctx.Err())
	}
}

// acquire 排队等轮到自己用 reqID，用完调用 release。
func (s *session) acquire(ctx context.Context, reqID string) (*lane, error) {
	l := s.enter(reqID)
	select {
	case l.turn <- struct{}{}:
		if ctx.Err() == nil {
			return l, nil
		}
		s.release(reqID, l) // 轮到和取消同时发生时 select 随便选一个，取消了的不能再发出去
		return nil, fmt.Errorf("iwecom: %w", ctx.Err())
	case <-ctx.Done():
		s.leave(reqID, l)
		return nil, fmt.Errorf("iwecom: %w", ctx.Err())
	case <-s.ctx.Done():
		s.leave(reqID, l)
		return nil, s.lost()
	}
}

// release 让给下一个排队的请求。
func (s *session) release(reqID string, l *lane) {
	<-l.turn
	s.leave(reqID, l)
}

// roundTrip 发出一帧并等它的回执，轮到了才能调用。
func (s *session) roundTrip(l *lane, data []byte, timeout time.Duration) error {
	ack := make(chan inFrame, 1)
	s.expect(l, ack)
	defer s.expect(l, nil)

	ctx, cancel := context.WithTimeout(s.ctx, timeout)
	defer cancel()
	if err := s.ws.Write(ctx, websocket.MessageText, data); err != nil {
		s.fail(err) // 可能只写了一半，这条连接不能再用
		return s.lost()
	}
	select {
	case f := <-ack:
		return f.err()
	case <-ctx.Done():
	}
	select {
	case f := <-ack: // 收到回执后马上断线：以回执为准
		return f.err()
	default:
	}
	if s.ctx.Err() != nil {
		return s.lost()
	}
	return fmt.Errorf("%w in %s", ErrNoAck, timeout)
}

// expect 设置 l 的回执交给谁，nil 表示没有请求在等。
func (s *session) expect(l *lane, ack chan inFrame) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l.ack = ack
}

// enter 返回 reqID 的 lane，没有时新建；不用了调用 leave。
func (s *session) enter(reqID string) *lane {
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.lanes[reqID]
	if l == nil {
		l = &lane{turn: make(chan struct{}, 1)}
		s.lanes[reqID] = l
	}
	l.refs++
	return l
}

// leave 表示一个请求不再用 l，最后一个离开时删掉它。
func (s *session) leave(reqID string, l *lane) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l.refs--
	if l.refs == 0 {
		delete(s.lanes, reqID)
	}
}
