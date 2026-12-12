//go:build integration

package tenantdb

import (
	"crypto/rand"
	"database/sql"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mdb"
	_ "github.com/qq1060656096/drugox/mdb/mysql" // 注册 mysql 数据库驱动
	"github.com/qq1060656096/drugox/mtenant"
)

// createTenant 在 DRUGOX_TEST_MYSQL_DSN（不带库名）指向的 MySQL 上建一个随机租户的空库，测试结束时删除，
// 返回租户 ID 和库名。没有设置环境变量时跳过测试。
func createTenant(t *testing.T, db *sql.DB) (id, name string) {
	t.Helper()
	id = "drugox_saas_test_" + strings.ToLower(rand.Text()[:8])
	name, err := Database(id)
	require.NoError(t, err)
	_, err = db.ExecContext(t.Context(), "CREATE DATABASE `"+name+"`")
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := db.Exec("DROP DATABASE `" + name + "`")
		assert.NoError(t, err)
	})
	return id, name
}

func TestUse(t *testing.T) {
	dsn := os.Getenv("DRUGOX_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("DRUGOX_TEST_MYSQL_DSN is not set")
	}
	raw, err := sql.Open("mysql", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, raw.Close()) })
	id1, name1 := createTenant(t, raw)
	id2, name2 := createTenant(t, raw)

	dbs, err := mdb.New(mdb.Config{Group: {"cluster_1": {Driver: "mysql", DSN: dsn, DBNames: []string{name1, name2}}}},
		mdb.WithLogger(slog.New(slog.DiscardHandler)))
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, dbs.Close()) })
	db := New(dbs)

	current := func(t *testing.T, id string) (string, error) {
		t.Helper()
		var got string
		err := db.Use(mtenant.WithID(t.Context(), id), func(tx *gorm.DB) error {
			return tx.Raw("SELECT DATABASE()").Scan(&got).Error
		})
		return got, err
	}

	t.Run("each tenant in its own database", func(t *testing.T) {
		for id, want := range map[string]string{id1: name1, id2: name2} {
			got, err := current(t, id)
			require.NoError(t, err)
			assert.Equal(t, want, got)
		}
	})

	t.Run("tenant not registered", func(t *testing.T) {
		_, err := current(t, "drugox_saas_test_missing")
		assert.ErrorIs(t, err, ErrUnknownTenant)
		assert.ErrorIs(t, err, mdb.ErrDatabaseNotFound)
	})
}
