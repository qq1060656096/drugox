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
	if inUse(ctx) {
		return ErrNestedUse
	}
	c, err := m.lookupDatabase(group, database)
	if err != nil {
		return err
	}
	stmt, err := c.driver.UseStatement(database)
	if err != nil {
		return fmt.Errorf("mdb: use %s.%s: %w", group, database, err)
	}

	mark := &useMark{}
	mark.active.Store(true)
	defer mark.active.Store(false)
	ctx = context.WithValue(ctx, useKey{}, mark)

	// 切库语句和回调里的 SQL 日志另带库名。换的是借出的这个会话的日志器，不能把库名放进 ctx：
	// 回调里的 ctx 可能被带去查别的连接。WithGormConfig 换掉了日志器时不动它
	db := c.db.WithContext(ctx)
	if db.Logger == c.sqlLog {
		db = db.Session(&gorm.Session{Logger: newSQLLogger(c.log.With(slog.String("database", database)))})
	}

	// DB.Connection 用 defer 归还连接，fn panic 或 ctx 取消时连接也会归还
	return db.Connection(func(tx *gorm.DB) error {
		// 每次借出都先切库，不能因为连接"已经在这个库"而跳过：连接的当前库由上一个使用者决定
		if err := tx.Exec(stmt).Error; err != nil {
			return fmt.Errorf("mdb: use %s.%s: %w", group, database, err)
		}
		// 必须交新会话：DB.Connection 给的 tx 共享 Statement，写操作结束事务时
		// 会把 Statement 的连接重置成连接池，之后的语句会离开固定连接
		return fn(tx.Session(&gorm.Session{NewDB: true}))
	})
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
