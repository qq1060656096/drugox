package mdb_test

import (
	"database/sql"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	gormmysql "gorm.io/driver/mysql"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mdb"
)

// 单元测试用的假驱动：用 gorm 的 MySQL 方言打开连接池，但跳过查询版本、关闭自动 ping，
// 打开时不连接数据库。fakeDSN 指向一个没有服务的端口，单元测试不会真正执行语句。
const (
	fakeDriverName = "fake"
	fakeDSN        = "root@tcp(127.0.0.1:1)/"
	// noUseDriverName 是不支持切库的假驱动（如 SQLite）。
	noUseDriverName = "fake_nouse"
	// rejectedPrefix 开头的库名会被假驱动的 UseStatement 拒绝，模拟驱动自己的库名限制。
	rejectedPrefix = "reject_"
)

func init() {
	mdb.Register(fakeDriverName, fakeDriver{})
	mdb.Register(noUseDriverName, noUseDriver{})
}

// opened 记录假驱动打开过的连接池：DSN → *sql.DB，用来检查连接池是否被关闭。
var opened sync.Map

type fakeDriver struct{}

func (fakeDriver) Dialector(dsn string) gorm.Dialector {
	d := gormmysql.New(gormmysql.Config{DSN: dsn, SkipInitializeWithVersion: true}).(*gormmysql.Dialector)
	return recordDialector{Dialector: d, dsn: dsn}
}

func (fakeDriver) DSNWithDatabase(dsn, database string) (string, error) {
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
