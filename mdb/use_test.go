package mdb_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mdb"
)

// TestUseNotFound 验证分组或库不在白名单里时直接返回错误，不借连接也不调用 fn。
// 假驱动指向没有服务的端口，如果借了连接会返回连接错误而不是期望的哨兵错误。
func TestUseNotFound(t *testing.T) {
	m := newManager(t, mdb.Config{
		"default":  {"default": fakeConn()},
		"business": {"cluster_1": fakeConn("t1")},
	})
	tests := []struct {
		name     string
		group    string
		database string
		wantErr  error
	}{
		{name: "group does not exist", group: "nope", database: "t1", wantErr: mdb.ErrGroupNotFound},
		{name: "database not registered", group: "business", database: "t2", wantErr: mdb.ErrDatabaseNotFound},
		{name: "database registered in another group", group: "default", database: "t1", wantErr: mdb.ErrDatabaseNotFound},
		{name: "injection string is not in the allowlist", group: "business", database: "t1`; DROP DATABASE `t1", wantErr: mdb.ErrDatabaseNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			called := false
			err := m.Use(t.Context(), tt.group, tt.database, func(*gorm.DB) error {
				called = true
				return nil
			})
			require.ErrorIs(t, err, tt.wantErr)
			assert.False(t, called)
		})
	}
}

// TestAddDatabase 按顺序执行每一步，验证 AddDatabase 的校验和白名单索引。
func TestAddDatabase(t *testing.T) {
	m := newManager(t, mdb.Config{
		"default": {"default": fakeConn()},
		"business": {
			"cluster_1": fakeConn("t1"),
			"cluster_2": fakeConn("t2"),
		},
		"local": {"default": {Driver: noUseDriverName, DSN: fakeDSN}},
	})
	steps := []struct {
		name     string
		group    string
		conn     string
		database string
		wantErr  error
		wantMsg  string // 非空时检查完整错误信息
	}{
		{name: "register on a connection with db_names", group: "business", conn: "cluster_1", database: "t3"},
		{name: "register on a connection without db_names", group: "default", conn: "default", database: "p1"},
		{name: "another group may have a database with the same name", group: "default", conn: "default", database: "t1"},
		{name: "group does not exist", group: "nope", conn: "cluster_1", database: "t4", wantErr: mdb.ErrGroupNotFound},
		{name: "connection does not exist", group: "business", conn: "nope", database: "t4", wantErr: mdb.ErrConnNotFound},
		{name: "invalid database name", group: "business", conn: "cluster_1", database: "a`b", wantErr: mdb.ErrInvalidName, wantMsg: "mdb: invalid name \"a`b\""},
		{name: "empty database name", group: "business", conn: "cluster_1", database: "", wantErr: mdb.ErrInvalidName},
		{
			name: "database name rejected by the driver", group: "business", conn: "cluster_1", database: rejectedPrefix + "t4",
			wantErr: mdb.ErrInvalidName, wantMsg: `mdb: invalid name "reject_t4": fake: rejected`,
		},
		{
			name: "driver cannot switch databases", group: "local", conn: "default", database: "t4",
			wantErr: mdb.ErrUseNotSupported, wantMsg: `mdb: use not supported by driver "fake_nouse" (local.default)`,
		},
		{
			name: "duplicates a configured database (same connection)", group: "business", conn: "cluster_1", database: "t1",
			wantErr: mdb.ErrDuplicateDatabase, wantMsg: `mdb: duplicate database "t1": already in business.cluster_1`,
		},
		{
			name: "duplicates a configured database (another connection)", group: "business", conn: "cluster_1", database: "t2",
			wantErr: mdb.ErrDuplicateDatabase, wantMsg: `mdb: duplicate database "t2": already in business.cluster_2`,
		},
		{
			name: "duplicates a database registered at runtime", group: "business", conn: "cluster_2", database: "t3",
			wantErr: mdb.ErrDuplicateDatabase, wantMsg: `mdb: duplicate database "t3": already in business.cluster_1`,
		},
	}
	for _, st := range steps {
		t.Run(st.name, func(t *testing.T) {
			err := m.AddDatabase(st.group, st.conn, st.database)
			if st.wantErr == nil {
				assert.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, st.wantErr)
			if st.wantMsg != "" {
				assert.EqualError(t, err, st.wantMsg)
			}
		})
	}

	// 失败的注册不应改变白名单，成功的注册进入了对应连接
	targets, err := m.Targets("business")
	require.NoError(t, err)
	assert.Equal(t, []mdb.Target{
		{Group: "business", Conn: "cluster_1", Database: "t1"},
		{Group: "business", Conn: "cluster_1", Database: "t3"},
		{Group: "business", Conn: "cluster_2", Database: "t2"},
	}, targets)
}

// memo 是 TestUseWriteThenRead 用的模型。
type memo struct {
	ID   int64
	Text string
}

// TestUse 验证 Use 先在借出的连接上执行切库语句再调用 fn，以及切库失败、fn 出错时的返回值。
func TestUse(t *testing.T) {
	const revoked = "revoked_t4"
	m := newSQLiteManager(t, 2, "t1", "t2", missingPrefix+"t3", revoked)
	// 注册时驱动还接受这个库名，之后才拒绝
	revokedDatabases.Store(revoked, struct{}{})
	t.Cleanup(func() { revokedDatabases.Delete(revoked) })

	errFn := errors.New("mdb_test: fn failed")
	tests := []struct {
		name       string
		database   string
		fnErr      error  // fn 返回的错误
		wantCalled bool   // fn 是否应该被调用
		wantIs     error  // 期望 errors.Is 匹配的错误
		wantMsg    string // 非空时检查完整错误信息
	}{
		{name: "database 1", database: "t1", wantCalled: true},
		{name: "database 2", database: "t2", wantCalled: true},
		{name: "fn error is returned unchanged", database: "t1", fnErr: errFn, wantCalled: true},
		{
			name: "use statement fails and fn is not called", database: missingPrefix + "t3",
			wantMsg: "mdb: use business.missing_t3: no such table: missing_t3",
		},
		{
			name: "driver rejects the database at use time and fn is not called", database: revoked,
			wantIs: errUseRevoked, wantMsg: "mdb: use business.revoked_t4: fake_sqlite: use revoked",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			called := false
			err := m.Use(t.Context(), "business", tt.database, func(tx *gorm.DB) error {
				called = true
				assert.Equal(t, tt.database, currentDB(t, tx), "fn should run on the connection the use statement ran on")
				return tt.fnErr
			})

			assert.Equal(t, tt.wantCalled, called)
			switch {
			case tt.wantMsg != "":
				if tt.wantIs != nil {
					require.ErrorIs(t, err, tt.wantIs)
				}
				assert.EqualError(t, err, tt.wantMsg)
			case tt.fnErr != nil:
				assert.Same(t, tt.fnErr, err, "fn error should be returned unchanged, not wrapped")
			default:
				assert.NoError(t, err)
			}
		})
	}

	assert.Zero(t, sqlDB(t, m.MustConn("business", "default")).Stats().InUse, "all connections should have been returned")
}

// TestUseSwitchesOnEveryBorrow 验证每次借出连接都先切库：连接的当前库由上一个使用者决定，不能跳过。
// 连接池只有一个连接，每次 Use 借到的都是同一个连接。
func TestUseSwitchesOnEveryBorrow(t *testing.T) {
	m := newSQLiteManager(t, 1, "t1", "t2")
	ctx := t.Context()
	use := func(database string) {
		t.Helper()
		require.NoError(t, m.Use(ctx, "business", database, func(tx *gorm.DB) error {
			assert.Equal(t, database, currentDB(t, tx))
			return nil
		}))
	}

	use("t1")
	use("t2")
	use("t1")
	// 直接用连接池改掉连接的当前库，再 Use 同一个库也要重新切库
	require.NoError(t, m.MustConn("business", "default").WithContext(ctx).Exec("UPDATE current_db SET name = 'changed'").Error)
	use("t1")
}

// TestUseWriteThenRead 验证回调里先写再查，查询仍在固定连接上。
// 写操作默认开事务，事务结束时 gorm 会重置 Statement 的连接；如果交给 fn 的不是新会话，
// 之后的查询会离开固定连接，落到连接池新开的连接上，那里没有临时表 current_db。
func TestUseWriteThenRead(t *testing.T) {
	m := newSQLiteManager(t, 0, "t1")
	ctx := t.Context()
	require.NoError(t, m.MustConn("business", "default").WithContext(ctx).AutoMigrate(&memo{}))

	err := m.Use(ctx, "business", "t1", func(tx *gorm.DB) error {
		require.NoError(t, tx.Create(&memo{Text: "hello"}).Error)
		assert.Equal(t, "t1", currentDB(t, tx), "still on the pinned connection after the write")

		require.NoError(t, tx.Model(&memo{}).Where("text = ?", "hello").Update("text", "world").Error)
		assert.Equal(t, "t1", currentDB(t, tx), "still on the pinned connection after the second write")
		return nil
	})
	require.NoError(t, err)

	var got []memo
	require.NoError(t, m.MustConn("business", "default").WithContext(ctx).Find(&got).Error)
	assert.Equal(t, []memo{{ID: 1, Text: "world"}}, got)
}

// TestNestedUse 验证用回调里 tx 的 ctx（或从它派生的 ctx）嵌套 Use 时立即返回 ErrNestedUse，
// 以及 Use 返回后回调里保存的 ctx 可以正常 Use。
// 连接池只有一个连接：如果没发现嵌套，内层 Use 会一直等外层归还连接，直到 ctx 超时。
func TestNestedUse(t *testing.T) {
	m := newSQLiteManager(t, 1, "t1", "t2")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	inner := func(*gorm.DB) error {
		assert.Fail(t, "the nested callback should not be called")
		return nil
	}
	tests := []struct {
		name   string
		nested func(tx *gorm.DB) error // 在外层回调里执行
	}{
		{
			name:   "Use another database with the callback tx ctx",
			nested: func(tx *gorm.DB) error { return m.Use(tx.Statement.Context, "business", "t2", inner) },
		},
		{
			name:   "Use the same database with the callback tx ctx",
			nested: func(tx *gorm.DB) error { return m.Use(tx.Statement.Context, "business", "t1", inner) },
		},
		{
			name: "Use with the transaction tx ctx inside the callback transaction",
			nested: func(tx *gorm.DB) error {
				return tx.Transaction(func(tx *gorm.DB) error {
					return m.Use(tx.Statement.Context, "business", "t2", inner)
				})
			},
		},
		{
			name: "Use with a ctx derived from the callback ctx",
			nested: func(tx *gorm.DB) error {
				child, cancel := context.WithTimeout(tx.Statement.Context, 5*time.Second)
				defer cancel()
				return m.Use(child, "business", "t2", inner)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var saved context.Context
			err := m.Use(ctx, "business", "t1", func(tx *gorm.DB) error {
				saved = tx.Statement.Context
				return tt.nested(tx)
			})
			require.ErrorIs(t, err, mdb.ErrNestedUse)
			assert.Zero(t, sqlDB(t, m.MustConn("business", "default")).Stats().InUse, "all connections should have been returned")

			// Use 返回后标记失效：回调里保存的 ctx 可以正常 Use，不会误报
			require.NoError(t, m.Use(saved, "business", "t2", func(tx *gorm.DB) error {
				assert.Equal(t, "t2", currentDB(t, tx))
				return nil
			}))
		})
	}
}

// TestUsePanic 验证 fn panic 时 panic 照常抛出，连接归还，嵌套标记失效。
func TestUsePanic(t *testing.T) {
	m := newSQLiteManager(t, 1, "t1", "t2")
	ctx := t.Context()

	var saved context.Context
	assert.PanicsWithValue(t, "mdb_test: boom", func() {
		_ = m.Use(ctx, "business", "t1", func(tx *gorm.DB) error {
			saved = tx.Statement.Context
			panic("mdb_test: boom")
		})
	})
	assert.Zero(t, sqlDB(t, m.MustConn("business", "default")).Stats().InUse, "the connection should have been returned")

	// 连接池只有一个连接：连接没归还的话这里会一直等下去
	require.NoError(t, m.Use(saved, "business", "t2", func(tx *gorm.DB) error {
		assert.Equal(t, "t2", currentDB(t, tx))
		return nil
	}))
}

// TestBorrowAfterAddDatabase 检查运行时登记业务库后不能再按旧的连接名单独借库。
func TestBorrowAfterAddDatabase(t *testing.T) {
	m := newSQLiteManager(t, 1)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	targets, err := m.Targets("business")
	require.NoError(t, err)
	require.Len(t, targets, 1)

	// 排队期间连接登记了库名，拿到连接后也要拒绝旧目标，并把连接还回去。
	pool := sqlDB(t, m.MustConn("business", "default"))
	held, err := pool.Conn(ctx)
	require.NoError(t, err)
	defer held.Close()
	done := make(chan error, 1)
	go func(target mdb.Target) {
		_, release, err := m.Borrow(ctx, target)
		if err == nil {
			release()
		}
		done <- err
	}(targets[0])
	require.Eventually(t, func() bool { return pool.Stats().WaitCount > 0 }, time.Second, time.Millisecond)
	require.NoError(t, m.AddDatabase("business", "default", "shop_a"))
	require.NoError(t, held.Close())
	require.ErrorIs(t, <-done, mdb.ErrDatabaseNotFound)
	require.Zero(t, pool.Stats().InUse)

	_, _, err = m.Borrow(ctx, targets[0])
	require.ErrorIs(t, err, mdb.ErrDatabaseNotFound)
	targets[0].Database = "shop_a"
	db, release, err := m.Borrow(ctx, targets[0])
	require.NoError(t, err)
	defer release()
	assert.Equal(t, "shop_a", currentDB(t, db))
	_, _, err = m.Borrow(db.Statement.Context, targets[0])
	require.ErrorIs(t, err, mdb.ErrNestedUse)
}
