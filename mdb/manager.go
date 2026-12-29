// Package mdb 按分组名和连接名管理 GORM 连接池。
// 通过 Manager.Default 或 Manager.Conn 取得连接，用 Connection.DB 访问 GORM。
// 用 Database 在上下文中传递会话和事务，默认角色为 Default。
// 共享池切库时，在 GORM 的 Connection 回调内调用 Connection.Use。
package mdb

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"

	"gorm.io/gorm"
)

var (
	// ErrGroupNotFound 表示该分组没有已登记的连接。
	ErrGroupNotFound = errors.New("mdb: group not found")
	// ErrConnNotFound 表示指定的分组和连接名没有对应连接。
	ErrConnNotFound = errors.New("mdb: connection not found")
	// ErrConnExists 表示该分组已存在同名连接。
	ErrConnExists = errors.New("mdb: connection already exists")
	// ErrClosed 表示管理器已经关闭。
	ErrClosed = errors.New("mdb: manager closed")
)

// Manager 管理所有连接池，可以并发使用。用 New 创建，退出时调用 Close。
type Manager struct {
	opts      options
	mu        sync.RWMutex // 只保护登记，不在持有时访问数据库
	conns     map[key]*Connection
	openings  map[key]*opening // 正在打开的池，同一个 key 同时只开一个
	revision  uint64           // 每次登记新池时递增，受 mu 保护
	closeOnce sync.Once
	closeErr  error
}

// opening 是一次正在进行的开池。等它的调用共用结果，某个调用取消不影响其他调用。
type opening struct {
	cfg     ConnConfig
	fixed   bool
	cancel  context.CancelFunc
	waiters int           // 受 Manager.mu 保护，归零时放弃开池
	done    chan struct{} // 开池结束后关闭
	conn    *Connection   // 登记的池，在 mu 下写入
	err     error
}

// New 先校验全部配置，再按组名和连接名开池。失败时关闭已经打开的池。ctx 只限制开池，不影响已经打开的池。
func New(ctx context.Context, cfg Config, opts ...Option) (*Manager, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	m := &Manager{
		opts:     newOptions(opts...),
		conns:    make(map[key]*Connection),
		openings: make(map[key]*opening),
	}
	for _, group := range slices.Sorted(maps.Keys(cfg)) {
		for _, name := range slices.Sorted(maps.Keys(cfg[group])) {
			c, err := m.AddConn(ctx, group, name, cfg[group][name])
			if err != nil {
				return nil, errors.Join(err, m.Close())
			}
			c.declared = true
		}
	}
	return m, nil
}

// Default 取得 default 分组下名为 default 的连接。
func (m *Manager) Default() (*Connection, error) {
	return m.Conn("default", "default")
}

// MustDefault 取得默认连接，失败时 panic，适用于启动装配。
func (m *Manager) MustDefault() *Connection {
	return m.MustConn("default", "default")
}

// Groups 按名称列出当前有连接的分组。
func (m *Manager) Groups() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	groups := map[string]struct{}{}
	for k := range m.conns {
		groups[k.group] = struct{}{}
	}
	return slices.Sorted(maps.Keys(groups))
}

// Conns 按名称列出分组中已登记的连接。
func (m *Manager) Conns(group string) ([]string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.conns == nil {
		return nil, ErrClosed
	}
	var names []string
	for k := range m.conns {
		if k.group == group {
			names = append(names, k.name)
		}
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("%w: %s", ErrGroupNotFound, group)
	}
	slices.Sort(names)
	return names, nil
}

// Conn 获取当前已打开的连接。会在运行中更换配置的连接请用 AcquireConn。
func (m *Manager) Conn(group, name string) (*Connection, error) {
	k := key{group, name}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.conns == nil {
		return nil, ErrClosed
	}
	if c := m.conns[k]; c != nil {
		return c, nil
	}
	return nil, fmt.Errorf("%w: %s", ErrConnNotFound, k)
}

// MustConn 获取连接，失败时 panic，适用于启动装配。
func (m *Manager) MustConn(group, name string) *Connection {
	c, err := m.Conn(group, name)
	if err != nil {
		panic(err)
	}
	return c
}

// AddConn 打开并登记连接池。重名时保留原池并返回 ErrConnExists，开池失败可以重试。
// ctx 只限制排队和开池，不影响已经打开的池。
func (m *Manager) AddConn(ctx context.Context, group, name string, cfg ConnConfig) (*Connection, error) {
	k := key{group, name}
	for {
		m.mu.Lock()
		if m.conns == nil {
			m.mu.Unlock()
			return nil, ErrClosed
		}
		if m.conns[k] != nil {
			m.mu.Unlock()
			return nil, fmt.Errorf("%w: %s", ErrConnExists, k)
		}
		o, busy := m.openings[k]
		if !busy {
			o = m.start(ctx, k, cfg, true)
		}
		o.waiters++
		m.mu.Unlock()
		err := m.wait(ctx, k, o)
		if err != nil && (!busy || ctx.Err() != nil) {
			return nil, err
		}
		if !busy {
			return o.conn, nil
		}
		// 刚才在等另一次开池，结束后重新判断是否重名。
	}
}

// start 在持有 mu 写锁时开始开池。发起的调用取消后，其他调用还能等到结果，所以不随 ctx 取消。
func (m *Manager) start(ctx context.Context, k key, cfg ConnConfig, fixed bool) *opening {
	timeout := cfg.openTimeout()
	ctx, cancel := context.WithTimeoutCause(context.WithoutCancel(ctx), timeout,
		fmt.Errorf("no response within %s (open_timeout): %w", timeout, context.DeadlineExceeded))
	o := &opening{cfg: cfg, fixed: fixed, cancel: cancel, done: make(chan struct{})}
	m.openings[k] = o
	// 驱动可能不响应 ctx。超时后不再等它，晚到的池由 finish 关闭。
	context.AfterFunc(ctx, func() { m.finish(k, o, nil, openError(ctx, k, nil)) })
	go func() {
		c, err := m.open(ctx, k, cfg)
		m.finish(k, o, c, err)
	}()
	return o
}

// wait 等待开池的结果。ctx 先结束时直接返回，没有调用再等时放弃这次开池。
func (m *Manager) wait(ctx context.Context, k key, o *opening) error {
	select {
	case <-o.done:
		return o.err
	case <-ctx.Done():
		m.mu.Lock()
		defer m.mu.Unlock()
		if o.conn != nil {
			return nil // 已经登记，不能再报告失败
		}
		err := openError(ctx, k, nil)
		if o.waiters--; o.waiters == 0 {
			m.settle(k, o, err)
		}
		return err
	}
}

// settle 在持有 mu 写锁时结束一次开池，唤醒等待的调用。只有第一次有效。
func (m *Manager) settle(k key, o *opening, err error) {
	if m.openings[k] != o {
		return
	}
	delete(m.openings, k)
	if o.conn == nil { // 已经登记的池不再报告失败
		o.err = err
	}
	o.cancel()
	close(o.done)
}

// finish 登记打开的池并关闭被替换的池，再唤醒等待的调用。开池已经放弃时关闭晚到的池。
func (m *Manager) finish(k key, o *opening, c *Connection, err error) {
	retired := c
	m.mu.Lock()
	if m.openings[k] == o && err == nil {
		old := m.conns[k]
		c.fixed = o.fixed
		o.conn = c
		m.publish(k, c)
		retired = nil
		if old != nil && old.users == 0 {
			retired = old
		}
	}
	m.mu.Unlock()
	if retired != nil {
		m.closeRetired(k, retired)
	}
	m.mu.Lock()
	m.settle(k, o, err)
	m.mu.Unlock()
}

func (m *Manager) open(ctx context.Context, k key, cfg ConnConfig) (*Connection, error) {
	if err := cfg.validate(k); err != nil {
		return nil, err
	}
	c, err := m.opts.open(ctx, k, cfg)
	if err != nil {
		return nil, openError(ctx, k, err)
	}
	return c, nil
}

// openError 给开池错误带上连接名。ctx 已经结束时返回结束的原因，驱动此时的错误只说明连接被断开。
func openError(ctx context.Context, k key, err error) error {
	if ctx.Err() != nil {
		err = context.Cause(ctx)
		if !errors.Is(err, ctx.Err()) {
			err = fmt.Errorf("%w: %w", ctx.Err(), err)
		}
	}
	return fmt.Errorf("mdb: open %s: %w", k, err)
}

// publish 在持有 mu 写锁时登记新池。
func (m *Manager) publish(k key, c *Connection) {
	m.revision++
	c.revision = m.revision
	m.conns[k] = c
}

// AcquireConn 按配置取得连接，首次使用或配置变化时先开新池，成功后才替换。
// 传入零值配置时，只取得由 New 或 AddConn 显式登记的池。
// 开池时按连接名排队，配置相同的并发调用共用一次开池的结果。ctx 只限制排队和开池，不影响已经打开的池。
// 调用方应在整个请求结束时调用返回的 release。旧池等最后一个使用者释放后关闭。
func (m *Manager) AcquireConn(ctx context.Context, group, name string, cfg ConnConfig) (*Connection, func(), error) {
	return m.ResolveConn(ctx, group, func() (string, ConnConfig, error) { return name, cfg, nil })
}

var errLookupChanged = errors.New("mdb: pool changed during lookup")

// ResolveConn 按 lookup 返回的连接名和配置取池，ctx 的作用和释放方式同 AcquireConn。
// 若查询期间同名池已换成不同配置，重新执行 lookup，避免迟到的查询把连接切回旧地址。
// lookup 在锁外执行，只做查询，可能调用多次。
func (m *Manager) ResolveConn(ctx context.Context, group string, lookup func() (string, ConnConfig, error)) (*Connection, func(), error) {
	for {
		m.mu.RLock()
		since, closed := m.revision, m.conns == nil
		m.mu.RUnlock()
		if closed {
			return nil, nil, ErrClosed
		}
		name, cfg, err := lookup()
		if err != nil {
			return nil, nil, err
		}
		k := key{group, name}
		c, err := m.acquire(ctx, k, cfg, since)
		if err == errLookupChanged {
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		return c, sync.OnceFunc(func() { m.release(k, c) }), nil
	}
}

// acquire 取得并计数配置相同的池，没有时开池或等待正在进行的开池，再重新检查。
func (m *Manager) acquire(ctx context.Context, k key, cfg ConnConfig, since uint64) (*Connection, error) {
	for {
		m.mu.Lock()
		c, err := m.pick(k, cfg, since)
		if c != nil || err != nil {
			m.mu.Unlock()
			return c, err
		}
		o := m.openings[k]
		if o == nil {
			o = m.start(ctx, k, cfg, false)
		}
		o.waiters++
		m.mu.Unlock()
		if err := m.wait(ctx, k, o); err != nil && (o.cfg == cfg || ctx.Err() != nil) {
			return nil, err
		}
	}
}

// pick 在持有 mu 写锁时检查配置并计数，避免刚取到的池被并发替换关闭。需要开池时返回两个 nil。
func (m *Manager) pick(k key, cfg ConnConfig, since uint64) (*Connection, error) {
	if m.conns == nil {
		return nil, ErrClosed
	}
	c := m.conns[k]
	fixed := cfg == (ConnConfig{})
	if c != nil {
		if c.cfg == cfg || (fixed && c.fixed) {
			c.users++
			return c, nil
		}
		if c.revision > since {
			return nil, errLookupChanged
		}
	}
	if fixed {
		return nil, fmt.Errorf("%w: %s", ErrConnNotFound, k)
	}
	return nil, nil
}

func (m *Manager) release(k key, c *Connection) {
	m.mu.Lock()
	c.users--
	closeOld := c.users == 0 && m.conns[k] != c
	m.mu.Unlock()
	if closeOld {
		m.closeRetired(k, c)
	}
}

func (m *Manager) closeRetired(k key, c *Connection) {
	if err := closeDB(c.db); err != nil {
		m.opts.log.Error("mdb: close retired pool", "group", k.group, "connection", k.name, "error", err)
	}
}

// Ping 检查 New 按配置打开的连接池，汇总所有错误。运行中用 AddConn、AcquireConn 或 ResolveConn 打开的池不检查：
// 每个进程打开过哪些取决于收到的请求，把它们算进来，几个进程对同一个故障会给出不同的结果。
func (m *Manager) Ping(ctx context.Context) error {
	m.mu.Lock()
	if m.conns == nil {
		m.mu.Unlock()
		return ErrClosed
	}
	conns := make(map[key]*Connection)
	for k, c := range m.conns {
		if c.declared {
			conns[k] = c
			c.users++
			defer m.release(k, c)
		}
	}
	m.mu.Unlock()
	return visit(conns, "ping", func(db *gorm.DB) error {
		pool, err := db.DB()
		if err != nil {
			return err
		}
		return pool.PingContext(ctx)
	})
}

// Close 停止接收新连接并关闭所有池，正在进行的开池随之放弃。仍在使用的池等释放后关闭。多次调用返回第一次的结果。
func (m *Manager) Close() error {
	m.closeOnce.Do(func() {
		m.mu.Lock()
		conns := m.conns
		m.conns = nil
		for k, o := range m.openings {
			m.settle(k, o, ErrClosed)
		}
		// 使用中的池由最后一个 release 关闭。
		for k, c := range conns {
			if c.users > 0 {
				delete(conns, k)
			}
		}
		m.mu.Unlock()
		m.closeErr = visit(conns, "close", closeDB)
	})
	return m.closeErr
}

func visit(conns map[key]*Connection, op string, fn func(*gorm.DB) error) error {
	var errs []error
	for k, c := range conns {
		if err := fn(c.db); err != nil {
			errs = append(errs, fmt.Errorf("mdb: %s %s: %w", op, k, err))
		}
	}
	return errors.Join(errs...)
}
