package idb

import (
	"net/url"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mdb"
)

// TestPrepareConnections 检查只推迟默认业务库的开池时间，其他连接保留。
func TestPrepareConnections(t *testing.T) {
	dbs := mdb.Config{
		"default":  {"default": {Driver: "sqlite", DSN: "public.db"}},
		"business": {"default": {Driver: "sqlite", DSN: "runtime/data_1.db"}, "data_2": {Driver: "sqlite", DSN: "runtime/data_2.db"}},
		"queue":    {"default": {Driver: "sqlite", DSN: "queue.db"}},
	}
	require.NoError(t, PrepareConnections(dbs))
	assert.Equal(t, "public.db", dbs["default"]["default"].DSN)
	assert.Equal(t, "queue.db", dbs["queue"]["default"].DSN)
	assert.Equal(t, map[string]mdb.ConnConfig{"data_2": {Driver: "sqlite", DSN: "runtime/data_2.db"}}, dbs["business"])
	dbs["business"]["default"] = mdb.ConnConfig{Driver: "sqlite", DSN: "runtime/data_2.db"}
	require.ErrorContains(t, PrepareConnections(dbs), "duplicate business connection")
}

// TestBusinessConnectionConfig 检查新库只替换地址和库名，保留凭据、驱动参数和池参数。
func TestBusinessConnectionConfig(t *testing.T) {
	c := BusinessConfig{Driver: "mysql", DSN: "business:p@ss:/?&%@tcp(db.example.org:3306)/data_1?parseTime=true&loc=UTC&charset=utf8mb4&timeout=5s", MaxOpenConns: 17, MaxIdleConns: 9, ConnMaxLifetime: 1024, ConnMaxIdleTime: 120}
	first, err := c.defaultAddress()
	require.NoError(t, err)
	assert.Equal(t, address{"data_1", "db.example.org", 3306}, first)
	cfg, err := c.connectionConfig("shop_3", "2001:db8::1", 3307)
	require.NoError(t, err)
	d, err := mysql.ParseDSN(cfg.DSN)
	require.NoError(t, err)
	assert.Equal(t, "[2001:db8::1]:3307", d.Addr)
	assert.Equal(t, "shop_3", d.DBName)
	assert.Equal(t, "business", d.User)
	assert.Equal(t, "p@ss:/?&%", d.Passwd)
	assert.True(t, d.ParseTime)
	assert.Equal(t, time.UTC, d.Loc)
	assert.Equal(t, 5*time.Second, d.Timeout)
	assert.Contains(t, cfg.DSN, "charset=utf8mb4")
	cfg.DSN = c.DSN
	assert.Equal(t, mdb.ConnConfig(c), cfg)
	for _, tt := range []struct{ driver, path, key, value string }{
		{"postgres", "/shop?sslmode=disable&search_path=data_1", "search_path", `"shop_3"`},
		{"oracle", "/FREEPDB1?alterSession=CURRENT_SCHEMA%3Ddata_1&standaloneConnection=1", "alterSession", `CURRENT_SCHEMA="SHOP_3"`},
		{"sqlserver", "?database=data_1&encrypt=disable", "database", "shop_3"},
	} {
		t.Run(tt.driver, func(t *testing.T) {
			c := BusinessConfig{Driver: tt.driver, DSN: tt.driver + "://business:p%40ss%2Fword@localhost:1234" + tt.path + "&extra=foo%26bar"}
			first, err := c.defaultAddress()
			require.NoError(t, err)
			assert.Equal(t, address{"data_1", "localhost", 1234}, first)
			cfg, err := c.connectionConfig("shop_3", "db.example.org", 5678)
			require.NoError(t, err)
			u, err := url.Parse(cfg.DSN)
			require.NoError(t, err)
			assert.Equal(t, "db.example.org:5678", u.Host)
			assert.Equal(t, "business", u.User.Username())
			password, ok := u.User.Password()
			assert.True(t, ok)
			assert.Equal(t, "p@ss/word", password)
			assert.Equal(t, tt.value, u.Query().Get(tt.key))
			assert.Equal(t, "foo&bar", u.Query().Get("extra"))
		})
	}
}

// TestInvalidBusinessAddress 检查无效 DSN 和登记地址的错误不带凭据。
func TestInvalidBusinessAddress(t *testing.T) {
	for _, bad := range []BusinessConfig{
		{Driver: "mysql", DSN: "user:sensitive@tcp(db:3306)/"},
		{Driver: "mysql", DSN: "user:sensitive@unix(/tmp/mysql.sock)/test"},
		{Driver: "mysql", DSN: "user:sensitive@tcp(host:99999)/test"},
		{Driver: "postgres", DSN: "postgres://user:sensitive@host:5432/test"},
		{Driver: "sqlserver", DSN: "sqlserver://user:sensitive@host:1433"},
		{Driver: "oracle", DSN: "oracle://user:sensitive@host:1521/svc?alterSession=invalid"},
		{Driver: "sqlite", DSN: "runtime/app.db"},
	} {
		err := PrepareConnections(mdb.Config{"business": {"default": mdb.ConnConfig(bad)}})
		require.ErrorIs(t, err, errInvalidDSN)
		assert.NotContains(t, err.Error(), "sensitive")
	}
	c := BusinessConfig{Driver: "mysql", DSN: "user:sensitive@tcp(db:3306)/data_1"}
	for _, tt := range []struct {
		host string
		port int
	}{
		{"", 3306}, {"127.0.0.1", 0}, {"localhost", 65536}, {"host:3306", 3306}, {"host)/other?x=", 3306},
	} {
		_, err := c.connectionConfig("shop", tt.host, tt.port)
		require.ErrorIs(t, err, ErrDatabaseNotConfigured)
		assert.NotContains(t, err.Error(), "sensitive")
	}
	files := BusinessConfig{Driver: "sqlite", DSN: "runtime/data_1.db?_busy_timeout=5000", MaxOpenConns: 1}
	for _, name := range []string{"../other", "app", "QUEUE", "shop?mode=memory"} {
		_, err := files.connectionConfig(name, "", 0)
		require.ErrorIs(t, err, ErrDatabaseNotConfigured)
	}
	cfg, err := files.connectionConfig("shop_3", "", 0)
	require.NoError(t, err)
	assert.Equal(t, filepath.Join("runtime", "shop_3.db")+"?_busy_timeout=5000", cfg.DSN)
}
