package mmigrate

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"testing"

	"github.com/godror/godror"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mdb"
	_ "github.com/qq1060656096/drugox/mdb/oracle" // 注册 mdb 的 oracle 驱动
)

// recordPool 是不连数据库的 ConnPool，记下执行的语句和参数。
type recordPool struct {
	gorm.ConnPool // 没有实现的方法不会用到
	queries       []string
	args          [][]any
}

func (p *recordPool) ExecContext(_ context.Context, query string, args ...any) (sql.Result, error) {
	p.queries, p.args = append(p.queries, query), append(p.args, args)
	return driver.RowsAffected(1), nil
}

// TestOracleMigrationArgs 验证从 mdb 的 Oracle 连接派生的会话上，迁移语句都带着 godror 的 WarningAsError，语句原样执行；
// 写记录表的语句和之后同一个会话上的语句不带。不连数据库；编译失败真的会报错由集成测试验证。
func TestOracleMigrationArgs(t *testing.T) {
	mgr, err := mdb.New(t.Context(), mdb.Config{"default": {"default": {Driver: "oracle", DSN: `user="scott" password="tiger" connectString="dbhost:1521/orclpdb1"`}}},
		mdb.WithGormConfig(func(c *gorm.Config) { c.DisableAutomaticPing = true }))
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, mgr.Close()) })

	pool := &recordPool{}
	tx := mgr.MustDefault().DB().Session(&gorm.Session{NewDB: true, Context: t.Context()})
	tx.Statement.ConnPool = pool
	statements := []string{"CREATE TABLE notes (id INTEGER)", "CREATE PROCEDURE p AS BEGIN log('ok?', 'a@b'); END;"}
	require.NoError(t, apply(tx, false, "default", step{version: 1, name: "20261210_create_notes", module: "note", script: script{statements: statements}}))
	require.NoError(t, tx.Exec("UPDATE notes SET id = 1").Error)

	require.Len(t, pool.queries, 4)
	assert.Equal(t, statements, pool.queries[:2])
	for _, args := range pool.args[:2] {
		require.Len(t, args, 1)
		assert.IsType(t, godror.WarningAsError(), args[0])
	}
	assert.Contains(t, pool.queries[2], historyTable)
	for _, args := range pool.args[2:] {
		for _, arg := range args {
			_, isOption := arg.(godror.Option)
			assert.False(t, isOption)
		}
	}
}
