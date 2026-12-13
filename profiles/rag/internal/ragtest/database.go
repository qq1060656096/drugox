//go:build integration || ragmodel

// Package ragtest 为带标签的集成测试创建专用临时库，不访问应用的业务库。
package ragtest

import (
	"crypto/rand"
	"database/sql"
	"net/url"
	"os"
	"strings"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/require"
)

// Database 返回新建的空库 URL；仅删除本次创建的库。
func Database(t *testing.T) string {
	t.Helper()
	dsn := os.Getenv("DRUGOX_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("DRUGOX_TEST_POSTGRES_DSN is not set")
	}
	u, err := url.Parse(dsn)
	require.NoError(t, err)
	require.Contains(t, []string{"postgres", "postgresql"}, u.Scheme, "use a PostgreSQL URL for the test server")
	admin, err := sql.Open("pgx", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, admin.Close()) })
	name := "rag_test_" + strings.ToLower(rand.Text())
	_, err = admin.ExecContext(t.Context(), "CREATE DATABASE "+name)
	require.NoError(t, err)
	t.Cleanup(func() { _, err := admin.Exec("DROP DATABASE " + name); require.NoError(t, err) })
	u.Path = "/" + name
	return u.String()
}
