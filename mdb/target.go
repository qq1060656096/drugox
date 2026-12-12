package mdb

import (
	"fmt"
	"maps"
	"slices"
)

// Target 是一个要单独处理（如跑迁移）的目标库。
type Target struct {
	// Group 是分组名。
	Group string
	// Conn 是连接名。
	Conn string
	// Database 是库名，为空表示用连接 DSN 自带的库。
	Database string
}

// Targets 返回分组 group 的所有目标库，按连接名、库名排序：
// 注册了库（db_names 或 AddDatabase）的连接每个库一个目标；没有注册库的连接一个目标，Database 为空。
func (m *Manager) Targets(group string) ([]Target, error) {
	g, err := m.lookupGroup(group)
	if err != nil {
		return nil, err
	}
	byConn := make(map[*conn][]string)
	m.mu.RLock()
	for db, c := range g.dbs {
		byConn[c] = append(byConn[c], db)
	}
	m.mu.RUnlock()

	var targets []Target
	for _, name := range slices.Sorted(maps.Keys(g.conns)) {
		dbs := byConn[g.conns[name]]
		if len(dbs) == 0 {
			targets = append(targets, Target{Group: group, Conn: name})
			continue
		}
		slices.Sort(dbs)
		for _, db := range dbs {
			targets = append(targets, Target{Group: group, Conn: name, Database: db})
		}
	}
	return targets, nil
}

// TargetDSN 返回直接连到目标库的 DSN：Database 为空时返回连接的原 DSN，
// 否则用驱动的 DSNWithDatabase 换成目标库。Database 必须注册在这个连接上，否则返回 ErrDatabaseNotFound。
func (m *Manager) TargetDSN(t Target) (string, error) {
	c, err := m.lookupConn(t.Group, t.Conn)
	if err != nil {
		return "", err
	}
	if t.Database == "" {
		return c.dsn, nil
	}
	if owner, err := m.lookupDatabase(t.Group, t.Database); err != nil || owner != c {
		return "", fmt.Errorf("%w: %s.%s.%s", ErrDatabaseNotFound, t.Group, t.Conn, t.Database)
	}
	dsn, err := c.driver.DSNWithDatabase(c.dsn, t.Database)
	if err != nil {
		return "", fmt.Errorf("mdb: target %s.%s.%s: %w", t.Group, t.Conn, t.Database, err)
	}
	return dsn, nil
}
