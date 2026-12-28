package mdb

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync/atomic"

	"gorm.io/gorm"
)

// ErrNestedUse 表示在 Use 的回调里又调用了 Use。
// 每层 Use 都独占一个连接，嵌套在连接池不够时会互相等待，一直卡到 ctx 超时。
var ErrNestedUse = errors.New("mdb: nested use")

// useKey 是 Use 放进 ctx 的标记的 key。
type useKey struct{}

// useMark 标记 ctx 来自一次进行中的 Use；Use 返回后 active 变为 false，
// 这样回调里保存下来的 ctx 在 Use 结束后还能正常使用。
type useMark struct {
	active atomic.Bool
}

// inUse 判断 ctx 是否来自一次进行中的 Use 的回调。
func inUse(ctx context.Context) bool {
	mark, ok := ctx.Value(useKey{}).(*useMark)
	return ok && mark.active.Load()
}

// Use 从分组 group 里找到注册了库 database 的连接，借出一个固定连接，
// 先执行驱动生成的切库语句（MySQL 是 USE `库名`），再在这个连接上调用 fn，结束后归还连接。
// 切库只在回调期间生效。
//
// database 必须在分组的白名单里（配置的 db_names 和 AddDatabase 注册的库），否则返回 ErrDatabaseNotFound。
// 切库失败时不调用 fn，返回包装后的驱动错误；fn 返回的错误原样返回。
//
// 交给 fn 的 tx 是固定连接上的新会话，只能在回调里使用，回调里的规矩见包文档。
// ctx 控制借连接和回调里的每条语句，建议带截止时间。
//
// 回调里不要再调用 Use。如果嵌套的 Use 收到的 ctx 来自回调里的 tx（tx.Statement.Context），
// 会立即返回 ErrNestedUse；直接用外层 ctx 嵌套时发现不了，见包文档。
func (m *Manager) Use(ctx context.Context, group, database string, fn func(tx *gorm.DB) error) error {
	db, release, err := m.Borrow(ctx, Target{Group: group, Database: database})
	if err != nil {
		return err
	}
	defer release()
	return fn(db)
}

// Borrow 借出目标库的一条固定连接，供回调以外有明确归还时机的调用方使用。
// Database 非空时按白名单切库，Conn 可以省略。只给 Conn 时该连接不能登记过其他库。
// 成功后必须调用 release 归还连接。归还前先结束事务，归还后不能再用 db。一般用 Use 即可。
func (m *Manager) Borrow(ctx context.Context, t Target) (*gorm.DB, func(), error) {
	if t.Database == "" && t.Conn != "" {
		c, err := m.lookupConn(t.Group, t.Conn)
		if err != nil {
			return nil, nil, err
		}
		if err := m.checkDirect(c); err != nil {
			return nil, nil, err
		}
		db, release, err := acquireConn(ctx, c.db)
		if err != nil {
			return nil, nil, err
		}
		// 排队借连接期间可能有人调用 AddDatabase 并切过库。
		if err := m.checkDirect(c); err != nil {
			release()
			return nil, nil, err
		}
		return db, release, nil
	}
	if inUse(ctx) {
		return nil, nil, ErrNestedUse
	}
	c, err := m.lookupDatabase(t.Group, t.Database)
	if err != nil {
		return nil, nil, err
	}
	if t.Conn != "" && t.Conn != c.name {
		return nil, nil, fmt.Errorf("%w: %s.%s.%s", ErrDatabaseNotFound, t.Group, t.Conn, t.Database)
	}
	stmt, err := c.driver.UseStatement(t.Database)
	if err != nil {
		return nil, nil, fmt.Errorf("mdb: use %s.%s: %w", t.Group, t.Database, err)
	}
	mark := &useMark{}
	ctx = context.WithValue(ctx, useKey{}, mark)
	db := c.db
	if db.Logger == c.sqlLog {
		db = db.Session(&gorm.Session{Logger: newSQLLogger(c.log.With(slog.String("database", t.Database)))})
	}
	tx, closeConn, err := acquireConn(ctx, db)
	if err != nil {
		return nil, nil, err
	}
	mark.active.Store(true)
	release := func() {
		if mark.active.Swap(false) {
			closeConn()
		}
	}
	// 切库失败或驱动 panic 时，调用方还没拿到 release。
	ready := false
	defer func() {
		if !ready {
			release()
		}
	}()
	if err := tx.Exec(stmt).Error; err != nil {
		return nil, nil, fmt.Errorf("mdb: use %s.%s: %w", t.Group, t.Database, err)
	}
	ready = true
	return tx, release, nil
}

// checkDirect 拒绝直接借用登记过库名的连接，避免读写上一个使用者切到的库。
func (m *Manager) checkDirect(c *conn) error {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, owner := range m.groups[c.group].dbs {
		if owner == c {
			return fmt.Errorf("%w: database required for %s", ErrDatabaseNotFound, c.path())
		}
	}
	return nil
}

// acquireConn 只改新会话，写操作的默认事务结束时 GORM 会把 Statement.ConnPool 重置为 Config.ConnPool。
func acquireConn(ctx context.Context, db *gorm.DB) (*gorm.DB, func(), error) {
	pool, err := db.DB()
	if err != nil {
		return nil, nil, err
	}
	conn, err := pool.Conn(ctx)
	if err != nil {
		return nil, nil, err
	}
	tx := db.Session(&gorm.Session{Context: ctx, NewDB: true})
	tx.Statement.ConnPool = conn
	tx.Config.ConnPool = conn
	return tx, func() { _ = conn.Close() }, nil
}

// AddDatabase 在运行时把库 database 注册到分组 group 的连接 conn 上，之后就可以 Use 到这个库。
// 只登记库名，不检查库是否存在，也不建库。
//
// 连接必须存在；库名规则同配置里的 db_names；同一分组内库名已注册（不管在哪个连接上）时返回 ErrDuplicateDatabase；
// 连接的驱动不支持切库时返回 ErrUseNotSupported。
func (m *Manager) AddDatabase(group, conn, database string) error {
	c, err := m.lookupConn(group, conn)
	if err != nil {
		return err
	}
	if !validDatabaseName(database) {
		return fmt.Errorf("%w %q", ErrInvalidName, database)
	}
	if err := checkUse(c.driver, c.driverName, database); errors.Is(err, ErrUseNotSupported) {
		return fmt.Errorf("%w (%s)", err, c.path())
	} else if err != nil {
		return err
	}

	g := m.groups[group]
	m.mu.Lock()
	defer m.mu.Unlock()
	if prev, dup := g.dbs[database]; dup {
		return fmt.Errorf("%w %q: already in %s", ErrDuplicateDatabase, database, prev.path())
	}
	g.dbs[database] = c
	return nil
}

// lookupDatabase 在分组的白名单里查找库所在的连接。
func (m *Manager) lookupDatabase(group, database string) (*conn, error) {
	g, err := m.lookupGroup(group)
	if err != nil {
		return nil, err
	}
	m.mu.RLock()
	c, ok := g.dbs[database]
	m.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("%w: %s.%s", ErrDatabaseNotFound, group, database)
	}
	return c, nil
}
