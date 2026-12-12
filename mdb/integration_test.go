//go:build integration

package mdb_test

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"math/rand/v2"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	gosqlmysql "github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/internal/testutil"
	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mdb/mysql"
)

// dbPrefix 是本包集成测试建库用的前缀，库名形如 drugox_mdb_1a2b3c4d。
const dbPrefix = "drugox_mdb"

// item 对应每个测试库里的 items 表。
type item struct {
	ID    int64
	Owner string
}

// setupDatabases 建 n 个库（测试结束自动删除），每个库建 items 表并插入一行 owner=<库名>，返回库名列表。
func setupDatabases(t *testing.T, dsn string, n int) []string {
	t.Helper()
	names := make([]string, 0, n)
	for range n {
		name := testutil.CreateDatabase(t, dsn, dbPrefix)
		db, err := sql.Open("mysql", testutil.DSNWithDatabase(t, dsn, name))
		require.NoError(t, err)
		_, err = db.Exec("CREATE TABLE items (id BIGINT PRIMARY KEY AUTO_INCREMENT, owner VARCHAR(64) NOT NULL)")
		require.NoError(t, err)
		_, err = db.Exec("INSERT INTO items (owner) VALUES (?)", name)
		require.NoError(t, err)
		require.NoError(t, db.Close())
		names = append(names, name)
	}
	return names
}

// openManager 创建 Manager：business.cluster_1 是不带库名的 dsn，注册了 dbNames，连接池最多 maxOpen 个连接。
// gorm 日志丢弃，避免预期中的错误刷屏。测试结束时关闭。
func openManager(t *testing.T, dsn string, maxOpen int, dbNames ...string) *mdb.Manager {
	t.Helper()
	m, err := mdb.New(mdb.Config{"business": {"cluster_1": {
		Driver:       mysql.Name,
		DSN:          dsn,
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

// inUse 返回 business.cluster_1 连接池里正在使用的连接数。
func inUse(t *testing.T, m *mdb.Manager) int {
	t.Helper()
	return sqlDB(t, m.MustConn("business", "cluster_1")).Stats().InUse
}

// queryDB 返回当前连接选中的库名，没有选库时返回空字符串。
func queryDB(tx *gorm.DB) (string, error) {
	var name sql.NullString
	err := tx.Raw("SELECT DATABASE()").Scan(&name).Error
	return name.String, err
}

// queryOwner 返回当前库 items 表第一行的 owner，即这一行数据属于哪个库。
func queryOwner(tx *gorm.DB) (string, error) {
	var owner string
	err := tx.Raw("SELECT owner FROM items WHERE id = 1").Scan(&owner).Error
	return owner, err
}

// queryConnID 返回当前连接在 MySQL 服务端的连接 ID。
func queryConnID(tx *gorm.DB) (int64, error) {
	var id int64
	err := tx.Raw("SELECT CONNECTION_ID()").Scan(&id).Error
	return id, err
}

func mustDB(t *testing.T, tx *gorm.DB) string {
	t.Helper()
	name, err := queryDB(tx)
	require.NoError(t, err)
	return name
}

func mustOwner(t *testing.T, tx *gorm.DB) string {
	t.Helper()
	owner, err := queryOwner(tx)
	require.NoError(t, err)
	return owner
}

func mustConnID(t *testing.T, tx *gorm.DB) int64 {
	t.Helper()
	id, err := queryConnID(tx)
	require.NoError(t, err)
	return id
}

// countOwner 用带库名的 DSN 直接查询 name 库里 owner 等于 owner 的行数，不经过 Use。
func countOwner(t *testing.T, dsn, name, owner string) int64 {
	t.Helper()
	db, err := sql.Open("mysql", testutil.DSNWithDatabase(t, dsn, name))
	require.NoError(t, err)
	defer db.Close()

	var n int64
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM items WHERE owner = ?", owner).Scan(&n))
	return n
}

// TestIntegrationConn 验证单库连接（DSN 带库名）可以直接查询。
func TestIntegrationConn(t *testing.T) {
	dsn := testutil.MySQLDSN(t)
	names := setupDatabases(t, dsn, 1)
	m, err := mdb.New(mdb.Config{"default": {"default": {
		Driver: mysql.Name, DSN: testutil.DSNWithDatabase(t, dsn, names[0]), MaxOpenConns: 2,
	}}})
	require.NoError(t, err)
	defer m.Close()

	db := m.MustConn("default", "default").WithContext(timeoutCtx(t, 10*time.Second))
	assert.Equal(t, names[0], mustDB(t, db))
	assert.Equal(t, names[0], mustOwner(t, db))

	var items []item
	require.NoError(t, db.Find(&items).Error)
	assert.Equal(t, []item{{ID: 1, Owner: names[0]}}, items)
}

// TestIntegrationUse 验证 Use 切到正确的库、fn 的错误原样返回、白名单和切库失败的处理。
func TestIntegrationUse(t *testing.T) {
	dsn := testutil.MySQLDSN(t)
	names := setupDatabases(t, dsn, 3)
	m := openManager(t, dsn, 2, names...)
	ctx := timeoutCtx(t, 30*time.Second)

	// 注册一个服务端不存在的库：通过白名单，但 USE 会失败
	missing := dbPrefix + "_not_exist"
	require.NoError(t, m.AddDatabase("business", "cluster_1", missing))

	errFn := errors.New("mdb_test: fn failed")
	tests := []struct {
		name       string
		database   string
		fnErr      error  // fn 返回的错误
		wantCalled bool   // fn 是否应该被调用
		wantErr    error  // 期望 errors.Is 匹配的错误
		wantErrNum uint16 // 期望的 MySQL 错误号
	}{
		{name: "database 1", database: names[0], wantCalled: true},
		{name: "database 2", database: names[1], wantCalled: true},
		{name: "database 3", database: names[2], wantCalled: true},
		{name: "fn error is returned unchanged", database: names[1], fnErr: errFn, wantCalled: true},
		{name: "unregistered database does not run USE", database: "information_schema", wantErr: mdb.ErrDatabaseNotFound},
		{name: "registered but missing database fails USE and fn is not called", database: missing, wantErrNum: 1049},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			called := false
			err := m.Use(ctx, "business", tt.database, func(tx *gorm.DB) error {
				called = true
				assert.Equal(t, tt.database, mustDB(t, tx))
				assert.Equal(t, tt.database, mustOwner(t, tx))
				return tt.fnErr
			})

			assert.Equal(t, tt.wantCalled, called)
			switch {
			case tt.wantErr != nil:
				require.ErrorIs(t, err, tt.wantErr)
			case tt.wantErrNum != 0:
				var myErr *gosqlmysql.MySQLError
				require.ErrorAs(t, err, &myErr)
				assert.Equal(t, tt.wantErrNum, myErr.Number)
			case tt.fnErr != nil:
				assert.Same(t, tt.fnErr, err, "fn error should be returned unchanged, not wrapped")
			default:
				assert.NoError(t, err)
			}
		})
	}

	assert.Zero(t, inUse(t, m), "all connections should have been returned")
}

// TestIntegrationUseWriteThenRead 验证回调里先写再查，查询仍在固定连接和目标库上（ADR 约束 4）。
// 写操作默认开事务，事务结束时 gorm 会重置 Statement 的连接；如果交给 fn 的不是新会话，之后的查询会离开固定连接。
func TestIntegrationUseWriteThenRead(t *testing.T) {
	dsn := testutil.MySQLDSN(t)
	names := setupDatabases(t, dsn, 2)
	// 两个连接：如果查询离开了固定连接，会落到另一个连接上，连接 ID 和库都会不同
	m := openManager(t, dsn, 2, names...)
	ctx := timeoutCtx(t, 30*time.Second)

	// 先让连接池里的两个连接都停在 names[1] 上：查询如果离开固定连接，会落到另一个停在 names[1] 的连接上
	pool := sqlDB(t, m.MustConn("business", "cluster_1"))
	conns := make([]*sql.Conn, 2)
	for i := range conns {
		c, err := pool.Conn(ctx)
		require.NoError(t, err)
		conns[i] = c
	}
	for _, c := range conns {
		_, err := c.ExecContext(ctx, "USE `"+names[1]+"`")
		require.NoError(t, err)
		require.NoError(t, c.Close())
	}

	const owner = "write_then_read"
	err := m.Use(ctx, "business", names[0], func(tx *gorm.DB) error {
		connID := mustConnID(t, tx)
		require.NoError(t, tx.Create(&item{Owner: owner}).Error)

		var n int64
		require.NoError(t, tx.Model(&item{}).Where("owner = ?", owner).Count(&n).Error)
		assert.Equal(t, int64(1), n)
		assert.Equal(t, connID, mustConnID(t, tx), "still on the pinned connection after the write")
		assert.Equal(t, names[0], mustDB(t, tx))

		// 写完再做一次写和查询
		require.NoError(t, tx.Model(&item{}).Where("owner = ?", owner).Update("owner", owner+"_2").Error)
		assert.Equal(t, connID, mustConnID(t, tx))
		assert.Equal(t, names[0], mustDB(t, tx))
		return nil
	})
	require.NoError(t, err)

	assert.Equal(t, int64(1), countOwner(t, dsn, names[0], owner+"_2"))
	assert.Zero(t, countOwner(t, dsn, names[1], owner+"_2"))
	assert.Zero(t, inUse(t, m), "all connections should have been returned")
}

// TestIntegrationUseConcurrent 验证连接池很小、多个 goroutine 随机切到不同库时不会串库（配合 -race）。
func TestIntegrationUseConcurrent(t *testing.T) {
	dsn := testutil.MySQLDSN(t)
	names := setupDatabases(t, dsn, 3)

	tests := []struct {
		name       string
		maxOpen    int
		goroutines int
		rounds     int // 每个 goroutine Use 的次数
	}{
		{name: "max_open_conns=1", maxOpen: 1, goroutines: 100, rounds: 10},
		{name: "max_open_conns=2", maxOpen: 2, goroutines: 100, rounds: 10},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := openManager(t, dsn, tt.maxOpen, names...)
			ctx := timeoutCtx(t, time.Minute)

			var (
				total, wrong atomic.Int64
				mu           sync.Mutex
				served       = map[int64]map[string]bool{} // 连接 ID → 这个连接先后服务过的库
				wg           sync.WaitGroup
			)
			for range tt.goroutines {
				wg.Go(func() {
					for range tt.rounds {
						name := names[rand.IntN(len(names))]
						err := m.Use(ctx, "business", name, func(tx *gorm.DB) error {
							gotDB, err := queryDB(tx)
							if err != nil {
								return err
							}
							owner, err := queryOwner(tx)
							if err != nil {
								return err
							}
							id, err := queryConnID(tx)
							if err != nil {
								return err
							}
							if gotDB != name || owner != name {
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

			stats := sqlDB(t, m.MustConn("business", "cluster_1")).Stats()
			t.Logf("Use called %d times, %d cross-database mix-ups, %d connections used, waited for a connection %d times", total.Load(), wrong.Load(), len(served), stats.WaitCount)

			assert.Equal(t, int64(tt.goroutines*tt.rounds), total.Load())
			assert.Zero(t, wrong.Load(), "DATABASE() or owner does not match the target database")
			assert.Zero(t, stats.InUse, "all connections should have been returned")
			assert.LessOrEqual(t, len(served), tt.maxOpen)
			switched := false
			for _, dbs := range served {
				switched = switched || len(dbs) > 1
			}
			assert.True(t, switched, "some connection should have switched between databases")
		})
	}
}

// TestIntegrationUseTransaction 验证 Use 回调里的事务在固定连接上，提交落在目标库，回滚生效。
func TestIntegrationUseTransaction(t *testing.T) {
	dsn := testutil.MySQLDSN(t)
	names := setupDatabases(t, dsn, 3)
	// 只有一个连接：事务如果另借连接会卡到超时
	m := openManager(t, dsn, 1, names...)
	ctx := timeoutCtx(t, 30*time.Second)

	errRollback := errors.New("mdb_test: rollback")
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
			err := m.Use(ctx, "business", tt.database, func(tx *gorm.DB) error {
				connID := mustConnID(t, tx)
				err := tx.Transaction(func(tx *gorm.DB) error {
					assert.Equal(t, connID, mustConnID(t, tx), "transaction should run on the same pinned connection")
					assert.Equal(t, tt.database, mustDB(t, tx))
					require.NoError(t, tx.Create(&item{Owner: tt.owner}).Error)

					var n int64
					require.NoError(t, tx.Model(&item{}).Where("owner = ?", tt.owner).Count(&n).Error)
					assert.Equal(t, int64(1), n, "the transaction should see the row it wrote")
					return tt.txErr
				})
				assert.Equal(t, tt.database, mustDB(t, tx), "still on the target database after the transaction")
				return err
			})
			if tt.txErr != nil {
				require.ErrorIs(t, err, tt.txErr)
			} else {
				require.NoError(t, err)
			}

			// 用带库名的 DSN 独立核对每个库：只有目标库在提交时多一行
			for _, name := range names {
				want := int64(0)
				if name == tt.database {
					want = tt.wantCount
				}
				assert.Equal(t, want, countOwner(t, dsn, name, tt.owner), name)
			}
		})
	}

	assert.Zero(t, inUse(t, m), "all connections should have been returned")
}

// TestIntegrationAddDatabase 验证运行时注册的库可以 Use，并出现在 Targets 里，TargetDSN 能直接连上。
func TestIntegrationAddDatabase(t *testing.T) {
	dsn := testutil.MySQLDSN(t)
	names := setupDatabases(t, dsn, 2)
	m := openManager(t, dsn, 2, names[0]) // 只配置第一个库
	ctx := timeoutCtx(t, 30*time.Second)

	use := func(name string) error {
		return m.Use(ctx, "business", name, func(tx *gorm.DB) error {
			assert.Equal(t, name, mustDB(t, tx))
			assert.Equal(t, name, mustOwner(t, tx))
			return nil
		})
	}
	require.ErrorIs(t, use(names[1]), mdb.ErrDatabaseNotFound, "cannot Use before registering")
	require.NoError(t, m.AddDatabase("business", "cluster_1", names[1]))
	require.NoError(t, use(names[1]))
	require.NoError(t, use(names[0]))

	targets, err := m.Targets("business")
	require.NoError(t, err)
	require.Len(t, targets, 2)
	for _, tg := range targets {
		targetDSN, err := m.TargetDSN(tg)
		require.NoError(t, err)

		db, err := sql.Open("mysql", targetDSN)
		require.NoError(t, err)
		var got string
		require.NoError(t, db.QueryRowContext(ctx, "SELECT DATABASE()").Scan(&got))
		require.NoError(t, db.Close())
		assert.Equal(t, tg.Database, got)
	}
}

// TestIntegrationNestedUse 验证回调里用回调 tx 的 ctx 再 Use 时立即返回 ErrNestedUse，
// 而不是在只有一个连接的池上卡到超时；Use 返回后，回调里保存的 ctx 可以正常使用。
func TestIntegrationNestedUse(t *testing.T) {
	dsn := testutil.MySQLDSN(t)
	names := setupDatabases(t, dsn, 2)
	m := openManager(t, dsn, 1, names...)
	ctx := timeoutCtx(t, 10*time.Second)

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
			nested: func(tx *gorm.DB) error { return m.Use(tx.Statement.Context, "business", names[1], inner) },
		},
		{
			name:   "Use the same database with the callback tx ctx",
			nested: func(tx *gorm.DB) error { return m.Use(tx.Statement.Context, "business", names[0], inner) },
		},
		{
			name: "Use with the transaction tx ctx inside the callback transaction",
			nested: func(tx *gorm.DB) error {
				return tx.Transaction(func(tx *gorm.DB) error {
					return m.Use(tx.Statement.Context, "business", names[1], inner)
				})
			},
		},
		{
			name: "Use with a ctx derived from the callback ctx",
			nested: func(tx *gorm.DB) error {
				child, cancel := context.WithTimeout(tx.Statement.Context, 5*time.Second)
				defer cancel()
				return m.Use(child, "business", names[1], inner)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var saved context.Context
			start := time.Now()
			err := m.Use(ctx, "business", names[0], func(tx *gorm.DB) error {
				saved = tx.Statement.Context
				return tt.nested(tx)
			})
			require.ErrorIs(t, err, mdb.ErrNestedUse)
			assert.Less(t, time.Since(start), 2*time.Second, "should return immediately without waiting for a connection")
			assert.Zero(t, inUse(t, m), "all connections should have been returned")

			// Use 返回后标记失效：回调里保存的 ctx 可以正常 Use，不会误报
			require.NoError(t, m.Use(saved, "business", names[1], func(tx *gorm.DB) error {
				assert.Equal(t, names[1], mustDB(t, tx))
				return nil
			}))
		})
	}

	// 先后两次 Use 不是嵌套
	for _, name := range names {
		require.NoError(t, m.Use(ctx, "business", name, func(tx *gorm.DB) error {
			assert.Equal(t, name, mustDB(t, tx))
			return nil
		}))
	}
}

// TestIntegrationPingClose 验证 Ping 和 Close。
func TestIntegrationPingClose(t *testing.T) {
	dsn := testutil.MySQLDSN(t)
	names := setupDatabases(t, dsn, 1)
	m, err := mdb.New(mdb.Config{
		"default":  {"default": {Driver: mysql.Name, DSN: testutil.DSNWithDatabase(t, dsn, names[0])}},
		"business": {"cluster_1": {Driver: mysql.Name, DSN: dsn, DBNames: names}},
	})
	require.NoError(t, err)
	ctx := timeoutCtx(t, 10*time.Second)

	require.NoError(t, m.Ping(ctx))
	require.NoError(t, m.Close())
	require.NoError(t, m.Close(), "calling Close more than once is safe")

	err = m.Ping(ctx)
	require.Error(t, err)
	assert.ErrorContains(t, err, "mdb: ping business.cluster_1: ")
	assert.ErrorContains(t, err, "mdb: ping default.default: ")

	err = m.Use(ctx, "business", names[0], func(*gorm.DB) error {
		assert.Fail(t, "the callback should not be called after close")
		return nil
	})
	assert.Error(t, err)
}
