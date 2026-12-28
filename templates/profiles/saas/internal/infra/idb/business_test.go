package idb

import (
	"net/url"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestBusinessConnectionConfig 检查地址来自登记表，账号、密码和连接池参数来自配置。
func TestBusinessConnectionConfig(t *testing.T) {
	c := BusinessConfig{Driver: "mysql", Username: "business", Password: "p@ss:/?&%", Options: "charset=utf8mb4&timeout=5s", MaxOpenConns: 17}
	cfg, err := c.connectionConfig("shop_3", "2001:db8::1", 3307)
	require.NoError(t, err)
	assert.Equal(t, 17, cfg.MaxOpenConns)
	d, err := mysql.ParseDSN(cfg.DSN)
	require.NoError(t, err)
	assert.Equal(t, "[2001:db8::1]:3307", d.Addr)
	assert.Equal(t, "shop_3", d.DBName)
	assert.Equal(t, c.Username, d.User)
	assert.Equal(t, c.Password, d.Passwd)
	assert.True(t, d.ParseTime)
	assert.Equal(t, time.UTC, d.Loc)
	assert.Equal(t, 5*time.Second, d.Timeout)

	for _, tt := range []struct{ driver, db, key, value string }{
		{"postgres", "shop", "search_path", `"shop_3"`},
		{"oracle", "FREEPDB1", "alterSession", `CURRENT_SCHEMA="SHOP_3"`},
		{"sqlserver", "", "database", "shop_3"},
	} {
		t.Run(tt.driver, func(t *testing.T) {
			c := BusinessConfig{Driver: tt.driver, Database: tt.db, Username: c.Username, Password: c.Password}
			cfg, err := c.connectionConfig("shop_3", "db.example.org", 1234)
			require.NoError(t, err)
			u, err := url.Parse(cfg.DSN)
			require.NoError(t, err)
			assert.Equal(t, "db.example.org:1234", u.Host)
			assert.Equal(t, c.Username, u.User.Username())
			password, ok := u.User.Password()
			assert.True(t, ok)
			assert.Equal(t, c.Password, password)
			assert.Equal(t, tt.value, u.Query().Get(tt.key))
		})
	}
}

// TestInvalidBusinessAddress 检查从登记表读出的地址也受校验，错误不带凭据。
func TestInvalidBusinessAddress(t *testing.T) {
	c := BusinessConfig{Driver: "mysql", Username: "business", Password: "sensitive"}
	for _, tt := range []struct {
		host string
		port int
	}{
		{"", 3306}, {"127.0.0.1", 0}, {"localhost", 65536}, {"host:3306", 3306}, {"host)/other?x=", 3306},
	} {
		_, err := c.connectionConfig("shop", tt.host, tt.port)
		require.ErrorIs(t, err, ErrDatabaseNotConfigured)
		assert.NotContains(t, err.Error(), c.Password)
	}
	c.Password = ""
	require.Error(t, c.Validate())
	files := BusinessConfig{Driver: "sqlite", Directory: t.TempDir()}
	for _, name := range []string{"../other", "app", "QUEUE", "shop?mode=memory"} {
		_, err := files.connectionConfig(name, "", 0)
		require.ErrorIs(t, err, ErrDatabaseNotConfigured)
	}
}
