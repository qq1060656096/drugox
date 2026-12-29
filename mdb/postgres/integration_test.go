//go:build integration

package postgres_test

import (
	"database/sql"
	"log/slog"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib" // 注册 database/sql 的 pgx 驱动，建、删 schema 用
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/qq1060656096/drugox/internal/testutil"
	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mdb/internal/mdbtest"
	"github.com/qq1060656096/drugox/mdb/postgres"
)

// TestIntegrationUse 用共用的切库套件验证 PostgreSQL 驱动：每个租户是一个 schema。
func TestIntegrationUse(t *testing.T) {
	dsn := testutil.PostgresDSN(t)
	admin, err := sql.Open("pgx", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = admin.Close() })

	mdbtest.Run(t, mdbtest.Backend{
		Driver: postgres.Name,
		DSN:    dsn,
		NewDatabase: func(t *testing.T) string {
			name := testutil.RandomName(t, "drugox_mdb")
			ident := `"` + name + `"`
			_, err := admin.Exec("CREATE SCHEMA " + ident)
			require.NoError(t, err)
			t.Cleanup(func() {
				_, err := admin.Exec("DROP SCHEMA IF EXISTS " + ident + " CASCADE")
				assert.NoError(t, err)
			})
			_, err = admin.Exec("CREATE TABLE " + ident + ".items (id BIGSERIAL PRIMARY KEY, owner VARCHAR(64) NOT NULL)")
			require.NoError(t, err)
			_, err = admin.Exec("INSERT INTO "+ident+".items (owner) VALUES ($1)", name)
			require.NoError(t, err)
			return name
		},
		CurrentDatabase: "SELECT current_schema()",
		ConnID:          "SELECT pg_backend_pid()",
	})
}

// TestIntegrationAddColumn 验证表加列以后，已经执行过同样查询的连接照样能用。
// 手写的 SELECT * 和 RETURNING * 不行：连接上缓存的语句的结果列变了，每条连接会失败一次。
func TestIntegrationAddColumn(t *testing.T) {
	dsn := testutil.PostgresDSN(t)
	admin, err := sql.Open("pgx", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = admin.Close() })
	schema := `"` + testutil.RandomName(t, "drugox_mdb") + `"`
	_, err = admin.Exec("CREATE SCHEMA " + schema)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := admin.Exec("DROP SCHEMA " + schema + " CASCADE")
		assert.NoError(t, err)
	})
	table := schema + ".products"
	_, err = admin.Exec("CREATE TABLE " + table + " (id BIGSERIAL PRIMARY KEY, name TEXT NOT NULL, price BIGINT NOT NULL DEFAULT 0)")
	require.NoError(t, err)

	type product struct {
		ID    int64
		Name  string
		Price int64
	}
	m, err := mdb.New(t.Context(), mdb.Config{"default": {"default": {Driver: postgres.Name, DSN: dsn, MaxOpenConns: 1}}},
		mdb.WithLogger(slog.New(slog.DiscardHandler)))
	require.NoError(t, err)
	defer m.Close()
	db := m.MustDefault().DB().Table(table).Session(&gorm.Session{})
	const cached = "cached plan must not change result type"
	queries := []struct {
		name    string
		run     func() error
		wantErr string // 加列后第一次执行的错误
	}{
		{"take", func() error { return db.Take(&product{}).Error }, ""},
		{"find", func() error { return db.Where("price >= ?", 0).Order("id").Find(&[]product{}).Error }, ""},
		{"count", func() error { var n int64; return db.Count(&n).Error }, ""},
		{"create", func() error { return db.Create(&product{Name: "pen"}).Error }, ""},
		{"update", func() error { return db.Where("id = ?", 1).Updates(product{Name: "cup"}).Error }, ""},
		{"select star", func() error { return db.Raw("SELECT * FROM " + table).Scan(&[]product{}).Error }, cached},
		{"returning star", func() error {
			return db.Model(&[]product{}).Clauses(clause.Returning{}).Where("id = ?", 1).Update("price", 1).Error
		}, cached},
	}
	require.NoError(t, db.Create(&product{Name: "pen"}).Error)
	for _, q := range queries {
		for range 3 {
			require.NoError(t, q.run(), q.name)
		}
	}
	_, err = admin.Exec("ALTER TABLE " + table + " ADD COLUMN remark TEXT NOT NULL DEFAULT ''")
	require.NoError(t, err)
	for _, q := range queries {
		t.Run(q.name, func(t *testing.T) {
			err := q.run()
			if q.wantErr != "" {
				require.ErrorContains(t, err, q.wantErr)
				err = q.run() // 失败后语句从缓存里去掉，再执行就好了
			}
			require.NoError(t, err)
		})
	}
}
