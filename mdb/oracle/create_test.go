package oracle

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"testing"

	gormoracle "github.com/oracle-samples/gorm-oracle/oracle"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/qq1060656096/drugox/mdb"
)

// TestDialector 验证 Dialector 带着原 DSN、名字不加引号，创建时不连接数据库。
func TestDialector(t *testing.T) {
	const s = `user="scott" password="tiger" connectString="dbhost:1521/orclpdb1"`
	d := Driver{}.Dialector(t.Context(), s)
	assert.Equal(t, "oracle", d.Name())
	assert.Equal(t, s, d.(dialector).DataSourceName)
	assert.True(t, d.(dialector).SkipQuoteIdentifiers)
	assert.Implements(t, (*gorm.SavePointerDialectorInterface)(nil), d)
}

// fakeConn 是不连数据库的连接：第 n 次执行返回 errs[n]，用完以后都成功、影响 0 行。
type fakeConn struct {
	driver.Conn // 没有实现的方法不会用到
	errs        []error
	queries     []string
}

func (c *fakeConn) Connect(context.Context) (driver.Conn, error) { return c, nil }
func (c *fakeConn) Driver() driver.Driver                        { return nil }
func (c *fakeConn) Close() error                                 { return nil }
func (c *fakeConn) CheckNamedValue(*driver.NamedValue) error     { return nil }

func (c *fakeConn) ExecContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Result, error) {
	c.queries = append(c.queries, query)
	if n := len(c.queries); n <= len(c.errs) {
		return nil, c.errs[n-1]
	}
	return driver.RowsAffected(0), nil
}

// oraError 是带错误码的 Oracle 错误；godror 的 *OraErr 只能由它自己造出来。
type oraError int

func (e oraError) Error() string { return fmt.Sprintf("ORA-%05d", int(e)) }
func (e oraError) Code() int     { return int(e) }

// TestCreateRetry 验证写了 DoNothing 的插入撞上唯一索引时只再执行一次，其他情况不重试。
func TestCreateRetry(t *testing.T) {
	const unique, other = oraError(uniqueViolation), oraError(1400)
	doNothing := clause.OnConflict{Columns: []clause.Column{{Name: "isbn"}}, DoNothing: true}
	update := clause.OnConflict{Columns: []clause.Column{{Name: "isbn"}}, DoUpdates: clause.AssignmentColumns([]string{"isbn"})}
	tests := []struct {
		name    string
		on      clause.OnConflict
		errs    []error
		wantErr error
		runs    int
	}{
		{name: "no conflict", on: doNothing, runs: 1},
		{name: "row committed by another transaction", on: doNothing, errs: []error{unique}, runs: 2},
		{name: "another unique index", on: doNothing, errs: []error{unique, unique}, wantErr: unique, runs: 2},
		{name: "other error", on: doNothing, errs: []error{other}, wantErr: other, runs: 1},
		{name: "without do nothing", on: update, errs: []error{unique}, wantErr: unique, runs: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testCreateRetry(t, tt.on, tt.errs, tt.wantErr, tt.runs, false)
			testCreateRetry(t, tt.on, tt.errs, tt.wantErr, tt.runs, true)
		})
	}
}

func testCreateRetry(t *testing.T, on clause.OnConflict, errs []error, wantErr error, runs int, translate bool) {
	t.Helper()
	type book struct {
		ID   uint64
		ISBN string
	}
	conn := &fakeConn{errs: errs}
	db, err := gorm.Open(dialector{&gormoracle.Dialector{Config: &gormoracle.Config{Conn: sql.OpenDB(conn), SkipQuoteIdentifiers: true}}},
		&gorm.Config{SkipDefaultTransaction: true, DisableAutomaticPing: true, TranslateError: translate})
	require.NoError(t, err)

	res := db.Clauses(on).Create(&book{ISBN: "1"})
	require.ErrorIs(t, res.Error, wantErr)
	assert.Equal(t, isUniqueViolation(wantErr), mdb.IsDuplicatedKey(db, res.Error))
	assert.Zero(t, res.RowsAffected)
	require.Len(t, conn.queries, runs)
	assert.Contains(t, conn.queries[0], "MERGE INTO books")
	assert.Equal(t, conn.queries[0], conn.queries[len(conn.queries)-1], "the same statement")
}
