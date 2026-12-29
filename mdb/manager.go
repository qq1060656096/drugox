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
	opts     options
	write    sync.Mutex   // 注册与关闭串行；开池期间可以读取其他连接
	mu       sync.RWMutex // 保护连接表和各池的使用计数
	conns    map[key]*Connection
	revision uint64 // 每次登记新池时递增，受 mu 保护
	closeErr error
}

// New 先校验全部配置，再按组名和连接名开池。失败时关闭已经打开的池。
func New(cfg Config, opts ...Option) (*Manager, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	m := &Manager{
		opts:  newOptions(opts...),
		conns: make(map[key]*Connection),
	}
	for _, group := range slices.Sorted(maps.Keys(cfg)) {
		for _, name := range slices.Sorted(maps.Keys(cfg[group])) {
			if _, err := m.AddConn(group, name, cfg[group][name]); err != nil {
				return nil, errors.Join(err, m.Close())
			}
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
func (m *Manager) AddConn(group, name string, cfg ConnConfig) (*Connection, error) {
	k := key{group, name}
	m.write.Lock()
	defer m.write.Unlock()
	if m.conns == nil {
		return nil, ErrClosed
	}
	if m.conns[k] != nil {
		return nil, fmt.Errorf("%w: %s", ErrConnExists, k)
	}
	c, err := m.open(k, cfg)
	if err != nil {
		return nil, err
	}
	c.fixed = true
	m.mu.Lock()
	m.publish(k, c)
	m.mu.Unlock()
	return c, nil
}

func (m *Manager) open(k key, cfg ConnConfig) (*Connection, error) {
	if err := cfg.validate(k); err != nil {
		return nil, err
	}
	c, err := m.opts.open(k, cfg)
	if err != nil {
		return nil, fmt.Errorf("mdb: open %s: %w", k, err)
	}
	return c, nil
}

// publish 在持有 mu 写锁时登记新池。
func (m *Manager) publish(k key, c *Connection) {
	m.revision++
	c.revision = m.revision
	m.conns[k] = c
}

// AcquireConn 按配置取得连接，首次使用或配置变化时先开新池，成功后才替换。
// 传入零值配置时，只取得由 New 或 AddConn 显式登记的池。
// 调用方应在整个请求结束时调用返回的 release。旧池等最后一个使用者释放后关闭。
func (m *Manager) AcquireConn(group, name string, cfg ConnConfig) (*Connection, func(), error) {
	return m.ResolveConn(group, func() (string, ConnConfig, error) { return name, cfg, nil })
}

var errLookupChanged = errors.New("mdb: pool changed during lookup")

// ResolveConn 按 lookup 返回的连接名和配置取池，调用方在请求结束时释放。
// 若查询期间同名池已换成不同配置，重新执行 lookup，避免迟到的查询把连接切回旧地址。
// lookup 在锁外执行，只做查询，可能调用多次。
func (m *Manager) ResolveConn(group string, lookup func() (string, ConnConfig, error)) (*Connection, func(), error) {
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
		c, err := m.acquire(k, cfg, since)
		if c == nil && err == nil {
			c, err = m.replace(k, cfg, since)
		}
		if err == errLookupChanged {
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		return c, sync.OnceFunc(func() { m.release(k, c) }), nil
	}
}

// acquire 在同一把锁下检查配置并计数，避免刚取到的池被并发替换关闭。
func (m *Manager) acquire(k key, cfg ConnConfig, since uint64) (*Connection, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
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

func (m *Manager) replace(k key, cfg ConnConfig, since uint64) (*Connection, error) {
	m.write.Lock()
	defer m.write.Unlock()
	// 等待开池时，其他请求可能已经完成了切换。
	if c, err := m.acquire(k, cfg, since); c != nil || err != nil {
		return c, err
	}
	c, err := m.open(k, cfg)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	old := m.conns[k]
	c.users = 1
	m.publish(k, c)
	closeOld := old != nil && old.users == 0
	m.mu.Unlock()
	if closeOld {
		m.closeRetired(k, old)
	}
	return c, nil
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

// Ping 检查调用时已登记的连接池，汇总所有错误。
func (m *Manager) Ping(ctx context.Context) error {
	m.mu.Lock()
	conns := maps.Clone(m.conns)
	for k, c := range conns {
		c.users++
		defer m.release(k, c)
	}
	m.mu.Unlock()
	if conns == nil {
		return ErrClosed
	}
	return visit(conns, "ping", func(db *gorm.DB) error {
		pool, err := db.DB()
		if err != nil {
			return err
		}
		return pool.PingContext(ctx)
	})
}

// Close 停止接收新连接并关闭所有池。仍在使用的池等释放后关闭。多次调用返回第一次的结果。
func (m *Manager) Close() error {
	m.write.Lock()
	defer m.write.Unlock()
	if m.conns != nil {
		m.mu.Lock()
		conns := m.conns
		m.conns = nil
		// 使用中的池由最后一个 release 关闭。
		for k, c := range conns {
			if c.users > 0 {
				delete(conns, k)
			}
		}
		m.mu.Unlock()
		m.closeErr = visit(conns, "close", closeDB)
	}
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
