//go:build integration

// Package mdbtest 是 mdb 各驱动共用的集成测试。
//
// 同一套用例验证 Use 切到正确的库、白名单、切库失败、先写后读、事务、并发不串库、嵌套检测、
// AddDatabase、Targets、TargetDSN、Ping 和 Close，还有各数据库上“已经有就不插入”的结果一样。各驱动的集成测试提供一个 Backend 后调用 Run：
//
//	func TestIntegrationUse(t *testing.T) {
//		mdbtest.Run(t, mdbtest.Backend{Driver: "mysql", DSN: dsn, NewDatabase: ..., CurrentDatabase: "SELECT DATABASE()", ConnID: "SELECT CONNECTION_ID()"})
//	}
//
// 本包只给集成测试用，只在 integration 构建标签下编译，普通的 go build、go test 不包含它。
package mdbtest

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"math/rand/v2"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/qq1060656096/drugox/mdb"
)

// Backend 描述一个要验证切库的数据库。
type Backend struct {
	// Driver 是 mdb 的驱动名，如 mysql。
	Driver string
	// DSN 是多租户连接的 DSN，通常不带库名。
	DSN string
	// NewDatabase 新建一个库（PostgreSQL、Oracle 是 schema），测试结束时删除，返回写进 db_names 的库名。
	// 库里要有 Item 对应的表（gorm 默认的表名、列名，id 自增），并且已经插入一行 id=1、owner=<库名>。
	NewDatabase func(t *testing.T) string
	// CurrentDatabase 是返回当前库名的 SQL，如 MySQL 的 SELECT DATABASE()；和库名比较时不区分大小写。
	CurrentDatabase string
	// ConnID 是返回当前连接在服务端的 ID 的 SQL，如 MySQL 的 SELECT CONNECTION_ID()。
	ConnID string
}

// Item 对应每个测试库里的 items 表。
type Item struct {
	ID    int64
	Owner string
}

// group、conn 是测试用的分组名和连接名。
const (
	group = "business"
	conn  = "cluster_1"
)

// Run 在 b 上执行全部用例。
func Run(t *testing.T, b Backend) {
	t.Helper()
	t.Run("Use", func(t *testing.T) { testUse(t, b) })
	t.Run("WriteThenRead", func(t *testing.T) { testWriteThenRead(t, b) })
	t.Run("Transaction", func(t *testing.T) { testTransaction(t, b) })
	t.Run("Concurrent", func(t *testing.T) { testConcurrent(t, b) })
	t.Run("Nested", func(t *testing.T) { testNested(t, b) })
	t.Run("AddDatabaseTargets", func(t *testing.T) { testAddDatabaseTargets(t, b) })
	t.Run("InsertIfAbsent", func(t *testing.T) { testInsertIfAbsent(t, b) })
	t.Run("PingClose", func(t *testing.T) { testPingClose(t, b) })
}

// newDatabases 新建 n 个库，返回库名。
func newDatabases(t *testing.T, b Backend, n int) []string {
	t.Helper()
	names := make([]string, n)
	for i := range names {
		names[i] = b.NewDatabase(t)
	}
	return names
}

// open 创建 Manager：group.conn 用 b.DSN，注册 dbNames，连接池最多 maxOpen 个连接。
// gorm 日志丢弃，避免预期中的错误刷屏。测试结束时关闭。
func open(t *testing.T, b Backend, maxOpen int, dbNames ...string) *mdb.Manager {
	t.Helper()
	m, err := mdb.New(mdb.Config{group: {conn: {
		Driver:       b.Driver,
		DSN:          b.DSN,
		MaxOpenConns: maxOpen,
		MaxIdleConns: maxOpen,
		DBNames:      dbNames,
	}}}, mdb.WithLogger(slog.New(slog.DiscardHandler)))
	require.NoError(t, err)
	t.Cleanup(func() { _ = m.Close() })
	return m
}

// timeoutCtx 返回带超时的 ctx，防止连接泄漏或嵌套卡死时测试挂住。
func timeoutCtx(t *testing.T, d time.Duration) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), d)
	t.Cleanup(cancel)
	return ctx
}

// inUse 返回连接池里正在使用的连接数。
func inUse(t *testing.T, m *mdb.Manager) int {
	t.Helper()
	sqlDB, err := m.MustConn(group, conn).DB()
	require.NoError(t, err)
	return sqlDB.Stats().InUse
}

// currentDB 返回当前连接所在的库。
func currentDB(b Backend, tx *gorm.DB) (string, error) {
	var name sql.NullString
	err := tx.Raw(b.CurrentDatabase).Scan(&name).Error
	return name.String, err
}

// owner 返回当前库 items 表 id=1 那一行的 owner，即这一行数据属于哪个库。
func owner(tx *gorm.DB) (string, error) {
	var it Item
	err := tx.Where(&Item{ID: 1}).Take(&it).Error
	return it.Owner, err
}

// connID 返回当前连接在服务端的 ID。
func connID(b Backend, tx *gorm.DB) (string, error) {
	var id string
	err := tx.Raw(b.ConnID).Scan(&id).Error
	return id, err
}

// assertAt 断言 tx 当前在库 name 上：当前库名和 id=1 那一行的 owner 都是 name。
func assertAt(t *testing.T, b Backend, tx *gorm.DB, name string) {
	t.Helper()
	got, err := currentDB(b, tx)
	require.NoError(t, err)
	assert.True(t, strings.EqualFold(name, got), "current database should be %s, got %s", name, got)
	o, err := owner(tx)
	require.NoError(t, err)
	assert.Equal(t, name, o)
}

func mustConnID(t *testing.T, b Backend, tx *gorm.DB) string {
	t.Helper()
	id, err := connID(b, tx)
	require.NoError(t, err)
	return id
}

// countOwner 用 TargetDSN 单独连到 database，返回 owner 等于 o 的行数，不经过 Use。
func countOwner(t *testing.T, b Backend, m *mdb.Manager, database, o string) int64 {
	t.Helper()
	dsn, err := m.TargetDSN(mdb.Target{Group: group, Conn: conn, Database: database})
	require.NoError(t, err)
	single, err := mdb.New(mdb.Config{"target": {"default": {Driver: b.Driver, DSN: dsn}}},
		mdb.WithLogger(slog.New(slog.DiscardHandler)))
	require.NoError(t, err)
	defer single.Close()

	var n int64
	require.NoError(t, single.MustConn("target", "default").Model(&Item{}).Where(&Item{Owner: o}).Count(&n).Error)
	return n
}

// testUse 验证 Use 切到正确的库、fn 的错误原样返回、白名单和切库失败的处理。
func testUse(t *testing.T, b Backend) {
	names := newDatabases(t, b, 3)
	m := open(t, b, 2, names...)
	ctx := timeoutCtx(t, time.Minute)

	// 注册一个服务端不存在的库：通过白名单，但切库会失败
	missing := "drugox_mdb_not_exist"
	require.NoError(t, m.AddDatabase(group, conn, missing))

	errFn := errors.New("mdbtest: fn failed")
	tests := []struct {
		name       string
		database   string
		fnErr      error  // fn 返回的错误
		wantCalled bool   // fn 是否应该被调用
		wantIs     error  // 期望 errors.Is 匹配的错误
		wantPrefix string // 期望错误信息的前缀
	}{
		{name: "database 1", database: names[0], wantCalled: true},
		{name: "database 2", database: names[1], wantCalled: true},
		{name: "database 3", database: names[2], wantCalled: true},
		{name: "fn error is returned unchanged", database: names[1], fnErr: errFn, wantCalled: true},
		{name: "unregistered database is not switched to", database: "drugox_mdb_not_registered", wantIs: mdb.ErrDatabaseNotFound},
		{name: "registered but missing database fails to switch and fn is not called", database: missing, wantPrefix: "mdb: use " + group + "." + missing + ": "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			called := false
			err := m.Use(ctx, group, tt.database, func(tx *gorm.DB) error {
				called = true
				assertAt(t, b, tx, tt.database)
				return tt.fnErr
			})

			assert.Equal(t, tt.wantCalled, called)
			switch {
			case tt.wantIs != nil:
				require.ErrorIs(t, err, tt.wantIs)
			case tt.wantPrefix != "":
				require.Error(t, err)
				assert.True(t, strings.HasPrefix(err.Error(), tt.wantPrefix), err.Error())
			case tt.fnErr != nil:
				assert.Same(t, tt.fnErr, err, "fn error should be returned unchanged, not wrapped")
			default:
				assert.NoError(t, err)
			}
		})
	}

	// 切库失败之后连接还能正常使用
	require.NoError(t, m.Use(ctx, group, names[0], func(tx *gorm.DB) error {
		assertAt(t, b, tx, names[0])
		return nil
	}))
	assert.Zero(t, inUse(t, m), "all connections should have been returned")
}

// park 同时占住连接池的 n 个连接并都切到 database，再一起归还，让它们都停在 database 上。
func park(t *testing.T, m *mdb.Manager, ctx context.Context, n int, database string) {
	t.Helper()
	var entered, release sync.WaitGroup
	entered.Add(n)
	release.Add(1)
	errs := make(chan error, n)
	for range n {
		go func() {
			errs <- m.Use(ctx, group, database, func(*gorm.DB) error {
				entered.Done()
				release.Wait()
				return nil
			})
		}()
	}
	entered.Wait()
	release.Done()
	for range n {
		require.NoError(t, <-errs)
	}
}

// testWriteThenRead 验证回调里先写再查，查询仍在固定连接和目标库上。
// 写操作默认开事务，事务结束时 gorm 会重置 Statement 的连接；如果交给 fn 的不是新会话，之后的查询会离开固定连接。
func testWriteThenRead(t *testing.T, b Backend) {
	names := newDatabases(t, b, 2)
	m := open(t, b, 2, names...)
	ctx := timeoutCtx(t, time.Minute)

	// 两个连接都停在 names[1] 上：查询如果离开了固定连接，会落到另一个停在 names[1] 的连接上
	park(t, m, ctx, 2, names[1])

	const o = "write_then_read"
	err := m.Use(ctx, group, names[0], func(tx *gorm.DB) error {
		id := mustConnID(t, b, tx)
		require.NoError(t, tx.Create(&Item{Owner: o}).Error)

		var n int64
		require.NoError(t, tx.Model(&Item{}).Where(&Item{Owner: o}).Count(&n).Error)
		assert.Equal(t, int64(1), n)
		assert.Equal(t, id, mustConnID(t, b, tx), "still on the pinned connection after the write")
		assertAt(t, b, tx, names[0])

		require.NoError(t, tx.Model(&Item{}).Where(&Item{Owner: o}).Update("owner", o+"_2").Error)
		assert.Equal(t, id, mustConnID(t, b, tx))
		assertAt(t, b, tx, names[0])
		return nil
	})
	require.NoError(t, err)

	assert.Equal(t, int64(1), countOwner(t, b, m, names[0], o+"_2"))
	assert.Zero(t, countOwner(t, b, m, names[1], o+"_2"))
	assert.Zero(t, inUse(t, m), "all connections should have been returned")
}

// testTransaction 验证回调里的事务在固定连接上，提交落在目标库，回滚生效。
func testTransaction(t *testing.T, b Backend) {
	names := newDatabases(t, b, 3)
	// 只有一个连接：事务如果另借连接会卡到超时
	m := open(t, b, 1, names...)
	ctx := timeoutCtx(t, time.Minute)

	errRollback := errors.New("mdbtest: rollback")
	tests := []struct {
		name      string
		database  string
		owner     string
		txErr     error // 事务回调返回的错误，非 nil 时回滚
		wantCount int64 // 事务结束后目标库里 owner 行的数量
	}{
		{name: "commit", database: names[0], owner: "tx_commit", wantCount: 1},
		{name: "rollback", database: names[1], owner: "tx_rollback", txErr: errRollback, wantCount: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := m.Use(ctx, group, tt.database, func(tx *gorm.DB) error {
				id := mustConnID(t, b, tx)
				err := tx.Transaction(func(tx *gorm.DB) error {
					assert.Equal(t, id, mustConnID(t, b, tx), "transaction should run on the same pinned connection")
					assertAt(t, b, tx, tt.database)
					require.NoError(t, tx.Create(&Item{Owner: tt.owner}).Error)

					var n int64
					require.NoError(t, tx.Model(&Item{}).Where(&Item{Owner: tt.owner}).Count(&n).Error)
					assert.Equal(t, int64(1), n, "the transaction should see the row it wrote")
					return tt.txErr
				})
				assertAt(t, b, tx, tt.database)
				return err
			})
			if tt.txErr != nil {
				require.ErrorIs(t, err, tt.txErr)
			} else {
				require.NoError(t, err)
			}

			// 用 TargetDSN 独立核对每个库：只有目标库在提交时多一行
			for _, name := range names {
				want := int64(0)
				if name == tt.database {
					want = tt.wantCount
				}
				assert.Equal(t, want, countOwner(t, b, m, name, tt.owner), name)
			}
		})
	}
	assert.Zero(t, inUse(t, m), "all connections should have been returned")
}

// testConcurrent 验证连接池很小、多个 goroutine 随机切到不同库时不会串库（配合 -race）。
func testConcurrent(t *testing.T, b Backend) {
	names := newDatabases(t, b, 3)
	tests := []struct {
		name       string
		maxOpen    int
		goroutines int
		rounds     int // 每个 goroutine Use 的次数
	}{
		{name: "max_open_conns=1", maxOpen: 1, goroutines: 50, rounds: 10},
		{name: "max_open_conns=2", maxOpen: 2, goroutines: 50, rounds: 10},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := open(t, b, tt.maxOpen, names...)
			ctx := timeoutCtx(t, 3*time.Minute)

			var (
				total, wrong atomic.Int64
				mu           sync.Mutex
				served       = map[string]map[string]bool{} // 连接 ID → 这个连接先后服务过的库
				wg           sync.WaitGroup
			)
			for range tt.goroutines {
				wg.Go(func() {
					for range tt.rounds {
						name := names[rand.IntN(len(names))]
						err := m.Use(ctx, group, name, func(tx *gorm.DB) error {
							gotDB, err := currentDB(b, tx)
							if err != nil {
								return err
							}
							o, err := owner(tx)
							if err != nil {
								return err
							}
							id, err := connID(b, tx)
							if err != nil {
								return err
							}
							if !strings.EqualFold(gotDB, name) || o != name {
								wrong.Add(1)
							}
							mu.Lock()
							if served[id] == nil {
								served[id] = map[string]bool{}
							}
							served[id][name] = true
							mu.Unlock()
							return nil
						})
						total.Add(1)
						assert.NoError(t, err)
					}
				})
			}
			wg.Wait()

			sqlDB, err := m.MustConn(group, conn).DB()
			require.NoError(t, err)
			stats := sqlDB.Stats()
			t.Logf("Use called %d times, %d cross-database mix-ups, %d server connections used, waited for a connection %d times", total.Load(), wrong.Load(), len(served), stats.WaitCount)

			assert.Equal(t, int64(tt.goroutines*tt.rounds), total.Load())
			assert.Zero(t, wrong.Load(), "current database or owner does not match the target database")
			assert.Zero(t, stats.InUse, "all connections should have been returned")
			switched := false
			for _, dbs := range served {
				switched = switched || len(dbs) > 1
			}
			assert.True(t, switched, "some connection should have switched between databases")
		})
	}
}

// testNested 验证回调里用回调 tx 的 ctx 再 Use 时立即返回 ErrNestedUse，
// 而不是在只有一个连接的池上卡到超时；Use 返回后，回调里保存的 ctx 可以正常使用。
func testNested(t *testing.T, b Backend) {
	names := newDatabases(t, b, 2)
	m := open(t, b, 1, names...)
	ctx := timeoutCtx(t, time.Minute)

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
			nested: func(tx *gorm.DB) error { return m.Use(tx.Statement.Context, group, names[1], inner) },
		},
		{
			name:   "Use the same database with the callback tx ctx",
			nested: func(tx *gorm.DB) error { return m.Use(tx.Statement.Context, group, names[0], inner) },
		},
		{
			name: "Use with the transaction tx ctx inside the callback transaction",
			nested: func(tx *gorm.DB) error {
				return tx.Transaction(func(tx *gorm.DB) error {
					return m.Use(tx.Statement.Context, group, names[1], inner)
				})
			},
		},
		{
			name: "Use with a ctx derived from the callback ctx",
			nested: func(tx *gorm.DB) error {
				child, cancel := context.WithTimeout(tx.Statement.Context, 5*time.Second)
				defer cancel()
				return m.Use(child, group, names[1], inner)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var saved context.Context
			start := time.Now()
			err := m.Use(ctx, group, names[0], func(tx *gorm.DB) error {
				saved = tx.Statement.Context
				return tt.nested(tx)
			})
			require.ErrorIs(t, err, mdb.ErrNestedUse)
			assert.Less(t, time.Since(start), 10*time.Second, "should return immediately without waiting for a connection")
			assert.Zero(t, inUse(t, m), "all connections should have been returned")

			// Use 返回后标记失效：回调里保存的 ctx 可以正常 Use
			require.NoError(t, m.Use(saved, group, names[1], func(tx *gorm.DB) error {
				assertAt(t, b, tx, names[1])
				return nil
			}))
		})
	}
}

// testAddDatabaseTargets 验证运行时注册的库可以 Use，并出现在 Targets 里，TargetDSN 能直接连到目标库。
func testAddDatabaseTargets(t *testing.T, b Backend) {
	names := newDatabases(t, b, 2)
	m := open(t, b, 2, names[0]) // 只配置第一个库
	ctx := timeoutCtx(t, time.Minute)

	use := func(name string) error {
		return m.Use(ctx, group, name, func(tx *gorm.DB) error {
			assertAt(t, b, tx, name)
			return nil
		})
	}
	require.ErrorIs(t, use(names[1]), mdb.ErrDatabaseNotFound, "cannot Use before registering")
	require.NoError(t, m.AddDatabase(group, conn, names[1]))
	require.NoError(t, use(names[1]))
	require.NoError(t, use(names[0]))

	targets, err := m.Targets(group)
	require.NoError(t, err)
	require.Len(t, targets, 2)
	for _, tg := range targets {
		dsn, err := m.TargetDSN(tg)
		require.NoError(t, err)
		single, err := mdb.New(mdb.Config{"target": {"default": {Driver: b.Driver, DSN: dsn}}})
		require.NoError(t, err)
		assertAt(t, b, single.MustConn("target", "default").WithContext(ctx), tg.Database)
		require.NoError(t, single.Close())
	}
}

// testInsertIfAbsent 验证 OnConflict 写了 Columns 和 DoNothing 时，已经有相同值的行就什么都不做、不返回错误；
// 几个事务同时插入同一个值时只有一个插进去。
func testInsertIfAbsent(t *testing.T, b Backend) {
	names := newDatabases(t, b, 1)
	m := open(t, b, 8, names...)
	ctx := timeoutCtx(t, time.Minute)
	insert := func(tx *gorm.DB, item *Item) (created bool, err error) {
		res := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "owner"}}, DoNothing: true}).Create(item)
		return res.RowsAffected > 0, res.Error
	}
	require.NoError(t, m.Use(ctx, group, names[0], func(tx *gorm.DB) error {
		return tx.Exec("CREATE UNIQUE INDEX uk_items_owner ON items (owner)").Error
	}))

	require.NoError(t, m.Use(ctx, group, names[0], func(tx *gorm.DB) error {
		return tx.Transaction(func(tx *gorm.DB) error {
			created, err := insert(tx, &Item{Owner: names[0]}) // 建库时已经插入
			require.NoError(t, err)
			assert.False(t, created, "existing owner")

			// 撞上之后同一个事务还能继续用
			item := Item{Owner: "absent"}
			created, err = insert(tx, &item)
			require.NoError(t, err)
			assert.True(t, created, "new owner")
			assert.NotZero(t, item.ID)
			return nil
		})
	}))

	// 第一个事务插入后先不提交，等其他事务都来插同一个值了再提交，这样一定会撞上
	const others = 7
	var created atomic.Int64
	errs := make(chan error, others)
	require.NoError(t, m.Use(ctx, group, names[0], func(tx *gorm.DB) error {
		return tx.Transaction(func(tx *gorm.DB) error {
			ok, err := insert(tx, &Item{Owner: "contended"})
			require.NoError(t, err)
			assert.True(t, ok, "first transaction")
			for range others {
				go func() {
					errs <- m.Use(ctx, group, names[0], func(tx *gorm.DB) error {
						return tx.Transaction(func(tx *gorm.DB) error {
							ok, err := insert(tx, &Item{Owner: "contended"})
							if ok {
								created.Add(1)
							}
							return err
						})
					})
				}()
			}
			time.Sleep(500 * time.Millisecond)
			return nil
		})
	}))
	for range others {
		assert.NoError(t, <-errs)
	}
	assert.Zero(t, created.Load(), "other transactions")
	for _, o := range []string{names[0], "absent", "contended"} {
		assert.EqualValues(t, 1, countOwner(t, b, m, names[0], o), o)
	}
}

// testPingClose 验证 Ping 和 Close。
func testPingClose(t *testing.T, b Backend) {
	names := newDatabases(t, b, 1)
	m, err := mdb.New(mdb.Config{group: {conn: {Driver: b.Driver, DSN: b.DSN, DBNames: names}}})
	require.NoError(t, err)
	ctx := timeoutCtx(t, time.Minute)

	require.NoError(t, m.Ping(ctx))
	require.NoError(t, m.Close())
	require.NoError(t, m.Close(), "calling Close more than once is safe")
	assert.ErrorContains(t, m.Ping(ctx), "mdb: ping "+group+"."+conn+": ")

	err = m.Use(ctx, group, names[0], func(*gorm.DB) error {
		assert.Fail(t, "the callback should not be called after close")
		return nil
	})
	assert.Error(t, err)
}
