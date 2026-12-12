package mdb_test

import (
	"database/sql"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
	gormmysql "gorm.io/driver/mysql"
	gormsqlite "gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mdb"
)

// 单元测试用的假驱动：用 gorm 的 MySQL 方言打开连接池，但跳过查询版本、关闭自动 ping，
// 打开时不连接数据库。fakeDSN 指向一个没有服务的端口，用它的单元测试不会真正执行语句；
// 要真正执行语句的单元测试用 sqliteDriver。
const (
	fakeDriverName = "fake"
	fakeDSN        = "root@tcp(127.0.0.1:1)/"
	// noUseDriverName 是不支持切库的假驱动（如 SQLite）。
	noUseDriverName = "fake_nouse"
	// rejectedPrefix 开头的库名会被假驱动的 UseStatement 拒绝，模拟驱动自己的库名限制。
	rejectedPrefix = "reject_"
	// noDSNPrefix 开头的库名，假驱动的 DSNWithDatabase 生成不了 DSN，返回 errNoDSN。
	noDSNPrefix = "nodsn_"
	// sqliteDriverName 是用 SQLite 真正执行语句的假驱动，Use、Ping 的单元测试用它。
	sqliteDriverName = "fake_sqlite"
	// missingPrefix 开头的库名在 sqliteDriver 里"不存在"：能生成切库语句，但执行时失败。
	missingPrefix = "missing_"
	// brokenDriverName 是 db.DB() 可能取不到 *sql.DB 的假驱动，见 brokenDriver。
	brokenDriverName = "fake_broken"
)

// errNoDSN 是假驱动的 DSNWithDatabase 对 noDSNPrefix 开头的库名返回的错误。
var errNoDSN = errors.New("fake: cannot build dsn")

func init() {
	mdb.Register(fakeDriverName, fakeDriver{})
	mdb.Register(noUseDriverName, noUseDriver{})
	mdb.Register(sqliteDriverName, sqliteDriver{})
	mdb.Register(brokenDriverName, brokenDriver{})
}

// opened 记录假驱动打开过的连接池：DSN → *sql.DB，用来检查连接池是否被关闭。
var opened sync.Map

type fakeDriver struct{}

func (fakeDriver) Dialector(dsn string) gorm.Dialector {
	d := gormmysql.New(gormmysql.Config{DSN: dsn, SkipInitializeWithVersion: true}).(*gormmysql.Dialector)
	return recordDialector{Dialector: d, dsn: dsn}
}

func (fakeDriver) DSNWithDatabase(dsn, database string) (string, error) {
	if strings.HasPrefix(database, noDSNPrefix) {
		return "", errNoDSN
	}
	return dsn + "|" + database, nil
}

func (fakeDriver) UseStatement(database string) (string, error) {
	if strings.HasPrefix(database, rejectedPrefix) {
		return "", errors.New("fake: rejected")
	}
	return "USE " + database, nil
}

// noUseDriver 和 fakeDriver 一样打开连接池，但不支持切库。
type noUseDriver struct {
	fakeDriver
}

func (noUseDriver) DSNWithDatabase(string, string) (string, error) {
	return "", mdb.ErrUseNotSupported
}

func (noUseDriver) UseStatement(string) (string, error) {
	return "", mdb.ErrUseNotSupported
}

// errUseRevoked 是 sqliteDriver 的 UseStatement 对 revokedDatabases 里的库名返回的错误。
var errUseRevoked = errors.New("fake_sqlite: use revoked")

// revokedDatabases 记录 sqliteDriver 到 Use 时才拒绝的库名（库名 → struct{}）。
// 这些库名在 Validate、AddDatabase 时还被接受，用来测试 Use 时 UseStatement 返回错误。
var revokedDatabases sync.Map

// sqliteDriver 用 SQLite 打开连接池，单元测试里可以真正执行语句。
// SQLite 不能切库，它的"切库语句"把库名写进连接私有的临时表 current_db，
// 回调里读这张表（见 currentDB），就能确认切库语句和回调在同一个连接上执行、切到了哪个库。
type sqliteDriver struct{}

func (sqliteDriver) Dialector(dsn string) gorm.Dialector {
	return gormsqlite.Open(dsn)
}

func (sqliteDriver) DSNWithDatabase(string, string) (string, error) {
	return "", errors.ErrUnsupported
}

func (sqliteDriver) UseStatement(database string) (string, error) {
	if _, revoked := revokedDatabases.Load(database); revoked {
		return "", errUseRevoked
	}
	if strings.HasPrefix(database, missingPrefix) {
		// 查询不存在的表，模拟切到不存在的库时语句执行失败
		return "SELECT * FROM " + database, nil
	}
	// 库名已经过 Validate 或 AddDatabase 的校验，只含字母、数字、下划线，可以直接拼进字面量
	return "CREATE TEMP TABLE IF NOT EXISTS current_db (name TEXT); " +
		"DELETE FROM current_db; " +
		"INSERT INTO current_db VALUES ('" + database + "')", nil
}

// recordDialector 在初始化成功后把连接池记到 opened 里。
type recordDialector struct {
	*gormmysql.Dialector
	dsn string
}

func (d recordDialector) Initialize(db *gorm.DB) error {
	if err := d.Dialector.Initialize(db); err != nil {
		return err
	}
	if sqlDB, ok := db.ConnPool.(*sql.DB); ok {
		opened.Store(d.dsn, sqlDB)
	}
	return nil
}

// noPing 关闭 gorm 打开连接池后的自动 ping，单元测试不连接数据库。
func noPing(c *gorm.Config) {
	c.DisableAutomaticPing = true
}

// fakeConn 返回使用假驱动的连接配置。
func fakeConn(dbNames ...string) mdb.ConnConfig {
	return mdb.ConnConfig{Driver: fakeDriverName, DSN: fakeDSN, DBNames: dbNames}
}

// newManager 用假驱动创建 Manager，测试结束时关闭。
func newManager(t *testing.T, cfg mdb.Config, opts ...mdb.Option) *mdb.Manager {
	t.Helper()
	m, err := mdb.New(cfg, append([]mdb.Option{mdb.WithGormConfig(noPing)}, opts...)...)
	require.NoError(t, err)
	t.Cleanup(func() { _ = m.Close() })
	return m
}

// sqlDB 返回 gorm DB 底层的 *sql.DB。
func sqlDB(t *testing.T, db *gorm.DB) *sql.DB {
	t.Helper()
	s, err := db.DB()
	require.NoError(t, err)
	return s
}

// sqliteConn 返回使用 sqliteDriver 的连接配置，库文件 file 放在目录 dir 下。
func sqliteConn(dir, file string, dbNames ...string) mdb.ConnConfig {
	return mdb.ConnConfig{Driver: sqliteDriverName, DSN: filepath.Join(dir, file), DBNames: dbNames}
}

// newSQLiteManager 用 sqliteDriver 创建只有一个连接 business.default 的 Manager，测试结束时关闭。
// maxOpen 是连接池的最大连接数，0 表示不限制。测试会故意执行失败的语句，gorm 的日志丢弃掉。
func newSQLiteManager(t *testing.T, maxOpen int, dbNames ...string) *mdb.Manager {
	t.Helper()
	cc := sqliteConn(t.TempDir(), "app.db", dbNames...)
	cc.MaxOpenConns = maxOpen
	return newManager(t, mdb.Config{"business": {"default": cc}}, mdb.WithLogger(slog.New(slog.DiscardHandler)))
}

// currentDB 返回 tx 所在连接上最近一次切库切到的库，即 sqliteDriver 的临时表 current_db 里的库名。
// tx 不在执行过切库语句的连接上时，表不存在，测试失败。
func currentDB(t *testing.T, tx *gorm.DB) string {
	t.Helper()
	var name string
	require.NoError(t, tx.Raw("SELECT name FROM current_db").Scan(&name).Error)
	return name
}

// errBrokenPool 是 brokenDriver 的连接池坏掉后 db.DB() 返回的错误。
var errBrokenPool = errors.New("fake_broken: no sql.DB")

// brokenStates 记录 brokenDriver 打开的连接池的状态：DSN → *brokenState。
var brokenStates sync.Map

// brokenState 控制 brokenDriver 的一个连接池：broken 为 true 时 db.DB() 返回 errBrokenPool；
// db 是底层的 *sql.DB，坏掉后 Manager 关不掉它，由测试关闭。
type brokenState struct {
	broken atomic.Bool
	db     atomic.Pointer[sql.DB]
}

// brokenDriver 用 SQLite 打开连接池，再把 gorm 的 ConnPool 换成 brokenPool，
// 用来模拟 db.DB() 取不到 *sql.DB（如 ConnPool 被换成了别的实现）。
type brokenDriver struct {
	sqliteDriver
}

func (brokenDriver) Dialector(dsn string) gorm.Dialector {
	return brokenDialector{Dialector: gormsqlite.Open(dsn), dsn: dsn}
}

// brokenDialector 在 SQLite 方言初始化之后包装 ConnPool。
type brokenDialector struct {
	gorm.Dialector
	dsn string
}

func (d brokenDialector) Initialize(db *gorm.DB) error {
	if err := d.Dialector.Initialize(db); err != nil {
		return err
	}
	v, ok := brokenStates.Load(d.dsn)
	if !ok {
		return errors.New("fake_broken: unknown dsn " + d.dsn)
	}
	st := v.(*brokenState)
	sqlDB := db.ConnPool.(*sql.DB)
	st.db.Store(sqlDB)
	db.ConnPool = &brokenPool{DB: sqlDB, state: st}
	return nil
}

// brokenPool 是 gorm 的 ConnPool，通过 gorm.GetDBConnector 交出底层的 *sql.DB，坏掉后改为返回错误。
type brokenPool struct {
	*sql.DB
	state *brokenState
}

func (p *brokenPool) GetDBConn() (*sql.DB, error) {
	if p.state.broken.Load() {
		return nil, errBrokenPool
	}
	return p.DB, nil
}

// brokenConn 返回使用 brokenDriver 的连接配置和控制它的状态，库文件放在临时目录。
// broken 为 true 时连接池一打开就是坏的。测试结束时关闭底层连接池。
func brokenConn(t *testing.T, broken bool) (mdb.ConnConfig, *brokenState) {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "broken.db")
	st := &brokenState{}
	st.broken.Store(broken)
	brokenStates.Store(dsn, st)
	t.Cleanup(func() {
		brokenStates.Delete(dsn)
		if db := st.db.Load(); db != nil {
			_ = db.Close()
		}
	})
	return mdb.ConnConfig{Driver: brokenDriverName, DSN: dsn}, st
}
