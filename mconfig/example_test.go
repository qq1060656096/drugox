package mconfig_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/qq1060656096/drugox/mconfig"
)

// noProcessEnv 不读进程环境变量，让示例的结果不受运行环境影响。
// 实际项目里不用传 WithLookupEnv，默认就是 os.LookupEnv。
func noProcessEnv(string) (string, bool) { return "", false }

// 加载配置文件和 .env，展开 ${VAR}，再按段解码成组件自己的结构体。
func ExampleLoad() {
	// 示例把配置写到临时目录；实际项目里是 config/config.yaml 和 .env
	dir, err := os.MkdirTemp("", "config-example")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer os.RemoveAll(dir)

	file := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(file, []byte(`
app:
  name: myshop
http:
  addr: "${HTTP_ADDR:-:8080}"   # default value when HTTP_ADDR is not set
  shutdown_timeout: 30s
database:
  default:
    default:
      driver: mysql
      dsn: "${DB_DEFAULT_DSN}"  # sensitive values go in .env
      max_open_conns: 100
`), 0o644); err != nil {
		fmt.Println(err)
		return
	}
	envFile := filepath.Join(dir, ".env")
	if err := os.WriteFile(envFile, []byte("DB_DEFAULT_DSN=root:secret@tcp(127.0.0.1:3306)/shop\n"), 0o644); err != nil {
		fmt.Println(err)
		return
	}

	src, err := mconfig.Load(file, mconfig.WithEnvFile(envFile), mconfig.WithLookupEnv(noProcessEnv))
	if err != nil {
		fmt.Println(err)
		return
	}

	// 组件只定义自己的 Config 结构体，用 mapstructure 标签对应小写 snake_case 的 key
	var httpCfg struct {
		Addr            string        `mapstructure:"addr"`
		ShutdownTimeout time.Duration `mapstructure:"shutdown_timeout"`
	}
	if err := src.Decode("http", &httpCfg); err != nil {
		fmt.Println(err)
		return
	}
	var dsn string
	if err := src.Decode("database.default.default.dsn", &dsn); err != nil {
		fmt.Println(err)
		return
	}

	fmt.Println(src.Keys())
	fmt.Println(httpCfg.Addr, httpCfg.ShutdownTimeout)
	fmt.Println(dsn)
	fmt.Println(src.Has("database.default"), src.Has("redis"))
	// Output:
	// [app database http]
	// :8080 30s
	// root:secret@tcp(127.0.0.1:3306)/shop
	// true false
}

// Decode 是严格模式：配置里有、结构体里没有的字段会报错，用来发现拼写错误。
func ExampleSource_Decode_strict() {
	dir, err := os.MkdirTemp("", "config-example")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer os.RemoveAll(dir)

	file := filepath.Join(dir, "config.yaml")
	// max_open_conn 少写了一个 s
	if err := os.WriteFile(file, []byte("pool:\n  max_open_conn: 10\n"), 0o644); err != nil {
		fmt.Println(err)
		return
	}
	src, err := mconfig.Load(file, mconfig.WithLookupEnv(noProcessEnv))
	if err != nil {
		fmt.Println(err)
		return
	}

	var pool struct {
		MaxOpenConns int `mapstructure:"max_open_conns"`
	}
	err = src.Decode("pool", &pool)
	// 错误信息里列出了未知的 key：... has invalid keys: max_open_conn
	fmt.Println(strings.Contains(fmt.Sprint(err), "invalid keys: max_open_conn"))
	// Output:
	// true
}

// 只认 ${NAME} 和 ${NAME:-默认值}，$$ 是字面量 $，其他 $ 原样保留。
func ExampleExpand() {
	lookup := func(name string) (string, bool) {
		if name == "DB_HOST" {
			return "db.local", true
		}
		return "", false
	}

	s, _ := mconfig.Expand("tcp(${DB_HOST}:${DB_PORT:-3306})", lookup)
	fmt.Println(s)
	s, _ = mconfig.Expand("pa$$word$abc", lookup)
	fmt.Println(s)

	// 缺失的变量一次全部列出（按名字排序）
	_, err := mconfig.Expand("${DB_USER}:${DB_PASSWORD}@${DB_HOST}", lookup)
	fmt.Println(errors.Is(err, mconfig.ErrMissingEnv))
	fmt.Println(err)
	// Output:
	// tcp(db.local:3306)
	// pa$word$abc
	// true
	// mconfig: missing environment variables: DB_PASSWORD, DB_USER
}

// Validate 依次校验多个配置，所有错误一次返回。
func ExampleValidate() {
	err := mconfig.Validate(
		portConfig{Port: 0},
		portConfig{Port: 70000},
		portConfig{Port: 8080},
	)
	fmt.Println(err)
	// Output:
	// port: 0 out of range
	// port: 70000 out of range
}

// portConfig 是示例用的配置结构体，实现 mconfig.Validator。
type portConfig struct {
	Port int `mapstructure:"port"`
}

// Validate 校验端口范围。
func (c portConfig) Validate() error {
	if c.Port < 1 || c.Port > 65535 {
		return fmt.Errorf("port: %d out of range", c.Port)
	}
	return nil
}
