//go:build integration

// Package testutil 提供集成测试用的辅助函数：读取测试用数据库 DSN、Redis 和 Kafka 地址、生成随机名字、建临时库。
//
// 集成测试文件第一行写 //go:build integration，设置环境变量后用 go test -tags integration 运行：
//
//	DRUGOX_TEST_REDIS_ADDR=127.0.0.1:6379 go test -tags integration ./cache/...
//	DRUGOX_TEST_MYSQL_DSN='root:secret@tcp(127.0.0.1:3306)/?parseTime=true' go test -tags integration ./mdb/...
//	DRUGOX_TEST_POSTGRES_DSN='postgres://postgres:secret@127.0.0.1:5432/postgres?sslmode=disable' go test -tags integration ./mdb/postgres/...
//	DRUGOX_TEST_SQLSERVER_DSN='sqlserver://sa:secret@127.0.0.1:1433?encrypt=disable' go test -tags integration ./mdb/sqlserver/...
//	DRUGOX_TEST_ORACLE_DSN='user="system" password="secret" connectString="127.0.0.1:1521/FREEPDB1"' go test -tags integration ./mdb/oracle/...
//	DRUGOX_TEST_KAFKA_BROKERS=127.0.0.1:9092 go test -tags integration ./mqueue/kafka/...
//
// 没有设置环境变量时，相关测试会被跳过。本包只在 integration 构建标签下编译，普通的 go build、go test 不包含它。
package testutil

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"os"
	"strings"
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	// EnvMySQLDSN 是测试用 MySQL DSN 的环境变量名，DSN 不带库名。
	EnvMySQLDSN = "DRUGOX_TEST_MYSQL_DSN"
	// EnvPostgresDSN 是测试用 PostgreSQL DSN 的环境变量名，账号要能建、删 schema。
	EnvPostgresDSN = "DRUGOX_TEST_POSTGRES_DSN"
	// EnvSQLServerDSN 是测试用 SQL Server DSN 的环境变量名，DSN 不带库名，账号要能建、删库。
	EnvSQLServerDSN = "DRUGOX_TEST_SQLSERVER_DSN"
	// EnvOracleDSN 是测试用 Oracle DSN（godror 格式）的环境变量名，账号要能建、删用户。
	EnvOracleDSN = "DRUGOX_TEST_ORACLE_DSN"
	// EnvRedisAddr 是测试用 Redis 地址的环境变量名。
	EnvRedisAddr = "DRUGOX_TEST_REDIS_ADDR"
	// EnvKafkaBrokers 是测试用 Kafka 的 broker 地址的环境变量名，多个用逗号分隔，要能建、删 topic 和消费组。
	EnvKafkaBrokers = "DRUGOX_TEST_KAFKA_BROKERS"
)

// MySQLDSN 返回测试用 MySQL 的 DSN（不带库名），没有配置时跳过测试。
func MySQLDSN(t testing.TB) string {
	t.Helper()
	return env(t, EnvMySQLDSN)
}

// PostgresDSN 返回测试用 PostgreSQL 的 DSN，没有配置时跳过测试。
func PostgresDSN(t testing.TB) string {
	t.Helper()
	return env(t, EnvPostgresDSN)
}

// SQLServerDSN 返回测试用 SQL Server 的 DSN（不带库名），没有配置时跳过测试。
func SQLServerDSN(t testing.TB) string {
	t.Helper()
	return env(t, EnvSQLServerDSN)
}

// OracleDSN 返回测试用 Oracle 的 DSN，没有配置时跳过测试。
func OracleDSN(t testing.TB) string {
	t.Helper()
	return env(t, EnvOracleDSN)
}

// env 返回环境变量 key 的值，没有设置时跳过测试。
func env(t testing.TB, key string) string {
	t.Helper()
	v := os.Getenv(key)
	if v == "" {
		t.Skipf("skip: %s is not set", key)
	}
	return v
}

// RandomName 返回 <prefix>_<8位随机十六进制>，用作临时库名、schema 名。
func RandomName(t testing.TB, prefix string) string {
	t.Helper()
	return prefix + "_" + randomHex(t, 4)
}

// RedisAddr 返回测试用 Redis 的地址，没有配置时跳过测试。
func RedisAddr(t testing.TB) string {
	t.Helper()
	return env(t, EnvRedisAddr)
}

// KafkaBrokers 返回测试用 Kafka 的 broker 地址，没有配置时跳过测试。
func KafkaBrokers(t testing.TB) []string {
	t.Helper()
	var brokers []string
	for b := range strings.SplitSeq(env(t, EnvKafkaBrokers), ",") {
		if b = strings.TrimSpace(b); b != "" {
			brokers = append(brokers, b)
		}
	}
	return brokers
}

// CreateDatabase 在 dsn 指向的 MySQL 上创建一个名为 <prefix>_<8位随机十六进制> 的库，
// 测试结束时自动删除，返回库名。
func CreateDatabase(t testing.TB, dsn, prefix string) string {
	t.Helper()
	name := RandomName(t, prefix)

	db, err := sql.Open("mysql", dsn)
	require.NoError(t, err, "testutil: open mysql")
	defer db.Close()

	_, err = db.Exec("CREATE DATABASE `" + name + "` CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_ai_ci")
	require.NoError(t, err, "testutil: create database %s", name)

	t.Cleanup(func() {
		db, err := sql.Open("mysql", dsn)
		if !assert.NoError(t, err, "testutil: open mysql for cleanup") {
			return
		}
		defer db.Close()
		_, err = db.Exec("DROP DATABASE IF EXISTS `" + name + "`")
		assert.NoError(t, err, "testutil: drop database %s", name)
	})
	return name
}

// DSNWithDatabase 返回把库名设置为 db 之后的 DSN。
func DSNWithDatabase(t testing.TB, dsn, db string) string {
	t.Helper()
	cfg, err := mysql.ParseDSN(dsn)
	require.NoError(t, err, "testutil: parse dsn")
	cfg.DBName = db
	return cfg.FormatDSN()
}

// randomHex 返回 n 个随机字节的十六进制字符串。
func randomHex(t testing.TB, n int) string {
	t.Helper()
	b := make([]byte, n)
	_, err := rand.Read(b)
	require.NoError(t, err, "testutil: random")
	return hex.EncodeToString(b)
}
