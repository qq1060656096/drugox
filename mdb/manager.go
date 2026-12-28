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
	mu       sync.RWMutex // 仅保护连接表
	conns    map[key]*Connection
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

// Conn 获取已打开的连接，同一分组和连接名总是返回同一个对象。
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
	if err := cfg.validate(k); err != nil {
		return nil, err
	}
	c, err := m.opts.open(k, cfg)
	if err != nil {
		return nil, fmt.Errorf("mdb: open %s: %w", k, err)
	}
	m.mu.Lock()
	m.conns[k] = c
	m.mu.Unlock()
	return c, nil
}

// Ping 检查调用时已登记的连接池，汇总所有错误。
func (m *Manager) Ping(ctx context.Context) error {
	m.mu.RLock()
	conns := maps.Clone(m.conns)
	m.mu.RUnlock()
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

// Close 停止接收新连接并关闭所有池。多次调用返回第一次的结果。
func (m *Manager) Close() error {
	m.write.Lock()
	defer m.write.Unlock()
	if m.conns != nil {
		m.mu.Lock()
		conns := m.conns
		m.conns = nil
		m.mu.Unlock()
		m.closeErr = visit(conns, "close", func(db *gorm.DB) error {
			pool, err := db.DB()
			return errors.Join(err, closePool(db, pool))
		})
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
