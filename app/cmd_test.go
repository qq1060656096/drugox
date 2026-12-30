package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mconfig"
	"github.com/qq1060656096/drugox/mlang"
)

func TestConfigCheck(t *testing.T) {
	content := baseConfig(t) + `
database:
  default:
    default:
      driver: mysql
      dsn: "root:s3cret@tcp(127.0.0.1:3306)/shop?parseTime=true"
redis:
  default:
    addrs: ["127.0.0.1:6379"]
    password: "${APP_TEST_REDIS_PASSWORD:-hunter2}"
hello:
  api_token: tok-123
  client_secret: ""
  greeting: hi
quiet: {}
`
	cfg, env := writeConfig(t, content)
	out, _, err := execute(t, testContext(t), []Module{{Name: "hello"}, {Name: "quiet"}}, "config", "check", "--config", cfg, "--env-file", env)
	require.NoError(t, err)

	for _, want := range []string{
		cfg + ": ok",
		"root:******@tcp(127.0.0.1:3306)/shop?parseTime=true",
		"password: '******'",
		"api_token: '******'",
		"client_secret: \"\"", // 空值不用打码
		"greeting: hi",
		"read_header_timeout: 10s", // 默认值也打印
		"env: test",
		"quiet: {}", // 空的段也打印
	} {
		assert.Contains(t, out, want)
	}
	for _, secret := range []string{"s3cret", "hunter2", "tok-123"} {
		assert.NotContains(t, out, secret)
	}

	t.Run("invalid config", func(t *testing.T) {
		cfg, env := writeConfig(t, "app: {name: x}\nhttp: {addr: \"\"}\n")
		_, _, err := execute(t, testContext(t), nil, "config", "check", "--config", cfg, "--env-file", env)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "http.addr: required")
	})

	t.Run("module sections", func(t *testing.T) {
		cfg, env := writeConfig(t, baseConfig(t)+"hello: {greeting: hi}\nquiet: {greeting: hi}\n")
		check := func(name string) func(*App) error {
			return func(a *App) error {
				var c struct{ Greeting string }
				if err := a.Config.Decode(name, &c); err != nil {
					return err
				}
				assert.Equal(t, "test", a.Env)
				assert.Nil(t, a.DB, "no component is created")
				return errors.New(name + ".greeting: " + c.Greeting + " is not allowed")
			}
		}
		booted := func(context.Context, *App) error {
			t.Error("config check must not boot modules")
			return nil
		}
		out, _, err := execute(t, testContext(t), []Module{
			{Name: "hello", Boot: booted, CheckConfig: check("hello")},
			{Name: "quiet", CheckConfig: check("quiet")},
		}, "config", "check", "--config", cfg, "--env-file", env)
		require.Error(t, err)
		// 各个模块的错误一次报全
		assert.ErrorContains(t, err, "app: check config of module hello: hello.greeting: hi is not allowed")
		assert.ErrorContains(t, err, "app: check config of module quiet: quiet.greeting: hi is not allowed")
		assert.NotContains(t, out, ": ok")
	})
}

func TestMaskDSN(t *testing.T) {
	tests := []struct {
		dsn, want string
	}{
		{"root:secret@tcp(127.0.0.1:3306)/db?parseTime=true", "root:******@tcp(127.0.0.1:3306)/db?parseTime=true"},
		{"root:p@ss/w0rd@tcp(db:3306)/db", "root:******@tcp(db:3306)/db"},
		{"root:secret@tcp(127.0.0.1:3306)/", "root:******@tcp(127.0.0.1:3306)/"},
		{"root@tcp(127.0.0.1:3306)/db", "root@tcp(127.0.0.1:3306)/db"},
		{"tcp(127.0.0.1:3306)/db", "tcp(127.0.0.1:3306)/db"},
		{"redis://user:secret@127.0.0.1:6379/0", "redis://user:******@127.0.0.1:6379/0"},
		{"redis://:secret@127.0.0.1:6379", "redis://:******@127.0.0.1:6379"},
		{"redis://127.0.0.1:6379/0?a=b", "redis://127.0.0.1:6379/0?a=b"},
		{"host=db user=app password=s3cret dbname=shop", "host=db user=app password=****** dbname=shop"},
		{"host=db password = 's3 cret' dbname=shop", "host=db password = '******' dbname=shop"},
		{`user="app" password="p@ss/w" connectString="db:1521/ORCL"`, `user="app" password="******" connectString="db:1521/ORCL"`},
		{"server=db;user id=sa;Password=s3cret;database=shop", "server=db;user id=sa;Password=******;database=shop"},
		{"server=db;pwd={a;b};database=shop", "server=db;pwd={******};database=shop"},
		{"server=db;pwd={a}};b};database=shop", "server=db;pwd={******};database=shop"}, // }} 是转义的 }
		{"odbc:pwd=a b;server=db", "odbc:pwd=******;server=db"},
		{"server=db;password=my s3cret;user id=sa", "server=db;password=******;user id=sa"},
		{"sqlserver://sa@db:1433?database=shop&password=s3cret", "sqlserver://sa@db:1433?database=shop&password=******"},
		{"postgres://app:s3cret@db/shop?sslmode=disable", "postgres://app:******@db/shop?sslmode=disable"},
		{"host=db password= dbname=shop", "host=db password= ******"}, // libpq 允许 = 后有空白，值是 dbname=shop
		{"host=db old_password=x dbname=shop", "host=db old_password=x dbname=shop"},
		{"host=db user=app@server dbname=shop", "host=db user=app@server dbname=shop"},
		{"runtime/app.db?_busy_timeout=5000", "runtime/app.db?_busy_timeout=5000"},
		{"file:runtime/app.db?cache=shared", "file:runtime/app.db?cache=shared"},
		{":memory:", ":memory:"},
		{"", ""},

		// URL 里的密码没有转义：打码到最后一个 @
		{"postgres://app:Pass/w0rd@db:5432/shop", "postgres://app:******@db:5432/shop"},
		{"postgres://app:Pass?w0rd@db:5432/shop", "postgres://app:******@db:5432/shop"},
		{"postgres://app:Pass#w0rd@db:5432/shop", "postgres://app:******@db:5432/shop"},
		{"postgres://app:p@ss/w0rd@db:5432/shop", "postgres://app:******@db:5432/shop"},
		{"postgres://app:1234/w0rd@db:5432/shop?password=x", "postgres://app:******@db:5432/shop?password=******"},
		{"sqlserver://sa:s3cret@db?password=x", "sqlserver://sa:******@db?password=******"},
		{"redis://127.0.0.1:6379/0?a=b@c", "redis://127.0.0.1:******@c"}, // 分不清是不是密码

		// 认不出密码在哪里：整串打码
		{"root:p@ssword(127.0.0.1:3306)/db", masked},
		{"root:password(127.0.0.1:3306)/db", masked},
		{"root:secret@127.0.0.1:3306/db", masked},
		{"scott/tiger@db:1521/orclpdb1", masked},
		{"host=db password=my s3cret dbname=shop", masked},
		{"host=db password='it\\'s s3cret' dbname=shop", "host=db password='******' dbname=shop"},
		{"host=db password='it's s3cret' dbname=shop", masked},
		{"host=db password='s3cret dbname=shop", masked},
		{"server=db;password=a;s3cret;database=shop", masked},
		{"password=my s3cret;server=db", masked},
	}
	for _, tt := range tests {
		t.Run(tt.dsn, func(t *testing.T) {
			assert.Equal(t, tt.want, maskDSN(tt.dsn))
		})
	}
}

// TestMaskDSNSpecialCharacters 验证密码里有没转义的特殊字符时，后半段也不会漏出来。
func TestMaskDSNSpecialCharacters(t *testing.T) {
	for _, format := range []string{
		"postgres://app:%s@db:5432/shop?sslmode=disable",
		"root:%s@tcp(127.0.0.1:3306)/shop?parseTime=true",
		"root:%s@/shop",
		"root:%s(127.0.0.1:3306)/shop",
		"root:%s@127.0.0.1:3306/shop",
		"host=db user=app password=%s dbname=shop",
		"host=db password='%s' dbname=shop",
		"server=db;user id=sa;password=%s;database=shop",
		"odbc:server=db;pwd={%s};database=shop",
	} {
		for _, c := range "@/?#:;&%'\"{}()\\ \t+$" {
			dsn := fmt.Sprintf(format, "12"+string(c)+"s3cret")
			assert.NotContains(t, maskDSN(dsn), "s3cret", dsn)
		}
	}
}

func TestMaskSecrets(t *testing.T) {
	in := map[string]any{
		"database": map[string]any{"default": map[string]any{"default": map[string]any{
			"dsn": "u:p@tcp(h)/d", "max_open_conns": 10,
		}}},
		"redis":  map[string]any{"default": map[string]any{"password": "p", "addrs": []any{"h:1"}}},
		"tokens": []any{"a", "b"},
		"secret": 42,
		"token":  nil,
	}
	want := map[string]any{
		"database": map[string]any{"default": map[string]any{"default": map[string]any{
			"dsn": "u:******@tcp(h)/d", "max_open_conns": 10,
		}}},
		"redis":  map[string]any{"default": map[string]any{"password": masked, "addrs": []any{"h:1"}}},
		"tokens": []any{masked, masked},
		"secret": masked,
		"token":  nil,
	}
	assert.Equal(t, want, maskSecrets("", in))
	assert.Equal(t, "p", in["redis"].(map[string]any)["default"].(map[string]any)["password"], "input is not modified")
}

func TestMaskSecretKeys(t *testing.T) {
	for _, key := range []string{
		"password", "db_passwd", "smtp_pwd", "key_passphrase", "app_secret", "access_token", "credentials",
		"api_key", "api-key", "apikey", "access_key", "accesskey", "access_key_id", "private_key", "privatekey", "API_KEY",
	} {
		assert.Equal(t, masked, maskSecrets(key, "s3cret"), key)
	}
	for _, key := range []string{"key", "prefix", "cache_key", "partition_key", "keyboard", "access_ttl", "private", "client_id", "username"} {
		assert.Equal(t, "plain", maskSecrets(key, "plain"), key)
	}
}

func TestMaskSecretURLs(t *testing.T) {
	for in, want := range map[string]string{
		"https://app:s3cret@gw.test/api":          "https://app:******@gw.test/api",
		"https://app:s3/cret@gw.test/api":         "https://app:******@gw.test/api",
		"https://s3cret@gw.test/api":              "https://******@gw.test/api",
		"https://h.test/?access_token=s3cret&x=1": "https://h.test/?access_token=******&x=1",
		"https://h.test/?x=1&API-Key=s3cret":      "https://h.test/?x=1&API-Key=******",
		"https://h.test/send?key=s3cret":          "https://h.test/send?key=******",
		"https://h.test/?token=&partition_key=1":  "https://h.test/?token=&partition_key=1",
		"https://h.test/@user?q=1":                "https://h.test/@user?q=1",
		"wss://openws.work.weixin.qq.com":         "wss://openws.work.weixin.qq.com",
		"mailto:app@h.test":                       "mailto:app@h.test",
		"see https://h.test/?token=x":             "see https://h.test/?token=x", // 整个值是 URL 才算
	} {
		assert.Equal(t, want, maskSecrets("url", in))
	}
	assert.Equal(t, []any{"https://app:******@a.test"}, maskSecrets("hosts", []any{"https://app:s3cret@a.test"}))
	// DSN 里只有用户名时照原样显示
	assert.Equal(t, "sqlserver://sa@db:1433", maskSecrets("dsn", "sqlserver://sa@db:1433"))
	assert.Equal(t, "postgres://app@db/shop?sslpassword=******", maskSecrets("dsn", "postgres://app@db/shop?sslpassword=s3cret"))
}

func TestLangExtract(t *testing.T) {
	base := baseConfig(t) // languages: [en, zh-CN]，源语言 en

	tests := []struct {
		name  string
		args  []string
		files []string // 应该生成的文件
		none  []string // 不应该生成的文件
	}{
		{
			name:  "languages from config without source language",
			files: []string{"internal/module/hello/translations/zh-CN.toml", "translations/zh-CN.toml"},
			none:  []string{"internal/module/hello/translations/en.toml", "translations/en.toml"},
		},
		{
			name:  "explicit languages",
			args:  []string{"--lang", "ja,zh_TW"},
			files: []string{"internal/module/hello/translations/ja.toml", "translations/zh-TW.toml"},
			none:  []string{"translations/zh-CN.toml"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Chdir(dir) // 和真实项目一样在项目根目录执行
			writeFile(t, "config/config.yaml", base)
			writeFile(t, "go.mod", "module example.com/shop\n")
			writeFile(t, "main.go", "package main\n\nfunc main() { mlang.T(ctx, \"Project text\") }\n")
			writeFile(t, "internal/module/hello/handler.go",
				"package hello\n\nfunc f() { mlang.T(ctx, \"Hello from module\"); mlang.T(ctx, name) }\n")

			out, errOut, err := execute(t, testContext(t), nil, append([]string{"lang", "extract"}, tt.args...)...)
			require.NoError(t, err)
			assert.Contains(t, errOut, "warning:", "non-literal text is reported")

			for _, f := range tt.files {
				b, err := os.ReadFile(f)
				require.NoError(t, err, f)
				assert.Contains(t, out, filepath.FromSlash(f)+": 1 added")
				if strings.HasPrefix(f, "internal/") {
					assert.Contains(t, string(b), `["Hello from module"]`)
					assert.NotContains(t, string(b), "Project text")
				} else {
					assert.Contains(t, string(b), `["Project text"]`)
				}
			}
			for _, f := range tt.none {
				assert.NoFileExists(t, f)
			}
		})
	}

	t.Run("dry-run", func(t *testing.T) {
		t.Chdir(t.TempDir())
		writeFile(t, "config/config.yaml", base)
		writeFile(t, "go.mod", "module example.com/shop\n")
		writeFile(t, "main.go", "package main\n\nfunc main() { mlang.T(ctx, \"Project text\"); mlang.T(ctx, \"Two\\nlines\") }\n")
		writeFile(t, "internal/module/hello/handler.go", "package hello\n\nfunc f() { mlang.T(ctx, \"Hello from module\") }\n")
		const project = "[\"Old text\"]\nother = \"旧文字\"\n\n[\"Project text\"]\nother = \"项目文字\"\n"
		writeFile(t, "translations/zh-CN.toml", project)
		projectFile := filepath.FromSlash("translations/zh-CN.toml")
		moduleFile := filepath.FromSlash("internal/module/hello/translations/zh-CN.toml")

		out, _, err := execute(t, testContext(t), nil, "lang", "extract", "--dry-run")
		require.NoError(t, err)
		assert.Equal(t, ""+
			"would update "+projectFile+": 1 added, 1 kept, 1 obsolete, 0 pruned\n"+
			"  added: \"Two\\nlines\"\n"+
			"  obsolete: \"Old text\"\n"+
			"would create "+moduleFile+": 1 added, 0 kept, 0 obsolete, 0 pruned\n"+
			"  added: \"Hello from module\"\n", out)
		out, _, err = execute(t, testContext(t), nil, "lang", "extract", "--dry-run", "--prune")
		require.NoError(t, err)
		assert.Contains(t, out, "would update "+projectFile+": 1 added, 1 kept, 1 obsolete, 1 pruned\n"+
			"  added: \"Two\\nlines\"\n"+
			"  pruned: \"Old text\"\n")
		b, err := os.ReadFile(projectFile)
		require.NoError(t, err)
		assert.Equal(t, project, string(b), "the dry run writes nothing")
		assert.NoFileExists(t, moduleFile)
		assert.Equal(t, []string{"zh-CN.toml"}, dirNames(t, "translations"), "nothing else is written there")

		// 真的执行之后没有要改的；只是多了注释也会重写文件，注释不保留
		_, _, err = execute(t, testContext(t), nil, "lang", "extract", "--prune")
		require.NoError(t, err)
		out, _, err = execute(t, testContext(t), nil, "lang", "extract", "--dry-run", "--prune", "--lang", "zh-CN")
		require.NoError(t, err)
		assert.Contains(t, out, "would leave "+projectFile+" unchanged: 0 added, 2 kept, 0 obsolete, 0 pruned\n")
		b, err = os.ReadFile(projectFile)
		require.NoError(t, err)
		writeFile(t, projectFile, "# translated by hand\n"+string(b))
		out, _, err = execute(t, testContext(t), nil, "lang", "extract", "--dry-run", "--lang", "zh-CN")
		require.NoError(t, err)
		assert.Contains(t, out, "would update "+projectFile+": 0 added, 2 kept, 0 obsolete, 0 pruned\n")
	})

	t.Run("overrides of built-in texts are kept", func(t *testing.T) {
		t.Chdir(t.TempDir())
		writeFile(t, "config/config.yaml", base)
		writeFile(t, "go.mod", "module example.com/shop\n")
		writeFile(t, "main.go", "package main\n\nfunc main() { mlang.T(ctx, \"Project text\") }\n")
		// "Not Found" 是 mhttpx 自带的原文，项目的代码里没有；项目写它是在覆盖自带的译文
		const project = "[\"Not Found\"]\nother = \"页面不存在\"\n\n[\"Old text\"]\nother = \"旧文字\"\n\n[\"Project text\"]\nother = \"项目文字\"\n"
		writeFile(t, "translations/zh-CN.toml", project)
		projectFile := filepath.FromSlash("translations/zh-CN.toml")

		out, _, err := execute(t, testContext(t), nil, "lang", "extract", "--dry-run", "--prune")
		require.NoError(t, err)
		assert.Equal(t, "would update "+projectFile+": 0 added, 2 kept, 1 obsolete, 1 pruned\n"+
			"  pruned: \"Old text\"\n", out)
		_, _, err = execute(t, testContext(t), nil, "lang", "extract", "--prune")
		require.NoError(t, err)
		b, err := os.ReadFile(projectFile)
		require.NoError(t, err)
		assert.Contains(t, string(b), "[\"Not Found\"]\nother = \"页面不存在\"", "the override stays")
		assert.NotContains(t, string(b), "Old text")
	})

	t.Run("no target languages", func(t *testing.T) {
		cfg, env := writeConfig(t, "app: {name: x}\nlog: {level: error}\n")
		t.Chdir(t.TempDir())
		_, errOut, err := execute(t, testContext(t), nil, "lang", "extract", "--config", cfg, "--env-file", env)
		require.NoError(t, err)
		assert.Contains(t, errOut, "no target languages")
	})
}

func TestLangExtractErrors(t *testing.T) {
	base := baseConfig(t)
	tests := []struct {
		name  string
		files map[string]string // 项目里除 config/config.yaml 外的文件
		args  []string
		is    error
		want  string
	}{
		{name: "invalid language", args: []string{"--lang", "!!"}, want: `app: invalid language "!!"`},
		{name: "config not found", args: []string{"--config", "missing.yaml"}, is: mconfig.ErrNotFound},
		{name: "source directory not found", args: []string{"--lang", "zh-CN", "--src", "missing"}, is: fs.ErrNotExist},
		{
			// 配置能通过校验，但 go-i18n 没有 tlh 的复数规则，创建翻译器时才报错
			name:  "configured language without plural rules",
			files: map[string]string{"tlh.yaml": tlhConfig},
			args:  []string{"--config", "tlh.yaml"},
			want:  `mlang: language "tlh": no plural rule`,
		},
		{
			name: "invalid translation file",
			files: map[string]string{
				"main.go":                 "package main\n\nfunc main() { mlang.T(ctx, \"Project text\") }\n",
				"translations/zh-CN.toml": "[\"Project text\"\n",
			},
			args: []string{"--lang", "zh-CN"},
			want: "extract: parse " + filepath.Join("translations", "zh-CN.toml"),
		},
		{
			name: "invalid translation file with --dry-run",
			files: map[string]string{
				"main.go":                 "package main\n\nfunc main() { mlang.T(ctx, \"Project text\") }\n",
				"translations/zh-CN.toml": "[\"Project text\"\n",
			},
			args: []string{"--lang", "zh-CN", "--dry-run"},
			want: "extract: parse " + filepath.Join("translations", "zh-CN.toml") + ": ",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			writeFile(t, "config/config.yaml", base)
			for name, content := range tt.files {
				writeFile(t, name, content)
			}

			out, _, err := execute(t, testContext(t), nil, append([]string{"lang", "extract"}, tt.args...)...)
			require.Error(t, err)
			if tt.is != nil {
				assert.ErrorIs(t, err, tt.is)
			}
			if tt.want != "" {
				assert.ErrorContains(t, err, tt.want)
			}
			assert.Empty(t, out, "no file is written")
		})
	}
}

func TestVersion(t *testing.T) {
	out, _, err := execute(t, testContext(t), nil, "version")
	require.NoError(t, err)
	assert.Contains(t, out, "app:")
	assert.Contains(t, out, "drugox:")
	assert.Contains(t, out, "go:")
}

// TestVersionBuildInfo 替换 readBuildInfo，检查 version 命令从各种编译信息里取出的应用和 drugox 版本。
// 测试替换了包级变量，不能并行。
func TestVersionBuildInfo(t *testing.T) {
	shop := debug.Module{Path: "example.com/shop", Version: "v0.1.0"}
	cobraDep := &debug.Module{Path: "github.com/spf13/cobra", Version: "v1.9.1"}
	tests := []struct {
		name       string
		bi         *debug.BuildInfo // nil 表示没有编译信息
		wantApp    string
		wantDrugox string
	}{
		{name: "no build info", wantApp: "unknown unknown", wantDrugox: "unknown"},
		{
			name:       "go run a single file",
			bi:         &debug.BuildInfo{}, // 主模块没有路径和版本
			wantApp:    "unknown (devel)",
			wantDrugox: "unknown",
		},
		{
			name:       "drugox is the main module",
			bi:         &debug.BuildInfo{Main: debug.Module{Path: drugoxPath, Version: "v1.0.0"}},
			wantApp:    drugoxPath + " v1.0.0",
			wantDrugox: "v1.0.0",
		},
		{
			name:       "drugox is not a dependency",
			bi:         &debug.BuildInfo{Main: shop, Deps: []*debug.Module{cobraDep}},
			wantApp:    "example.com/shop v0.1.0",
			wantDrugox: "unknown",
		},
		{
			name:       "drugox is a dependency",
			bi:         &debug.BuildInfo{Main: shop, Deps: []*debug.Module{cobraDep, {Path: drugoxPath, Version: "v1.2.3"}}},
			wantApp:    "example.com/shop v0.1.0",
			wantDrugox: "v1.2.3",
		},
		{
			name: "drugox replaced by another module version",
			bi: &debug.BuildInfo{Main: shop, Deps: []*debug.Module{{
				Path: drugoxPath, Version: "v1.2.3",
				Replace: &debug.Module{Path: "example.com/fork/drugox", Version: "v1.2.4"},
			}}},
			wantApp:    "example.com/shop v0.1.0",
			wantDrugox: "v1.2.4",
		},
		{
			name: "drugox replaced by a local directory",
			bi: &debug.BuildInfo{Main: shop, Deps: []*debug.Module{{
				Path: drugoxPath, Version: "v1.2.3",
				Replace: &debug.Module{Path: "../drugox"}, // 本地目录没有版本
			}}},
			wantApp:    "example.com/shop v0.1.0",
			wantDrugox: "(devel)",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			orig := readBuildInfo
			t.Cleanup(func() { readBuildInfo = orig })
			readBuildInfo = func() (*debug.BuildInfo, bool) { return tt.bi, tt.bi != nil }

			out, _, err := execute(t, testContext(t), nil, "version")
			require.NoError(t, err)
			want := fmt.Sprintf("app:    %s\ndrugox: %s\ngo:     %s\n", tt.wantApp, tt.wantDrugox, runtime.Version())
			assert.Equal(t, want, out)
		})
	}
}

// TestVersionFromLDFlags 检查编译时写进 buildVersion 的版本优先于编译信息里的，而且生成项目的 Dockerfile 写的就是这个变量：
// 名字不对时链接器不报错，镜像里的程序只会显示 (devel)。测试替换了包级变量，不能并行。
func TestVersionFromLDFlags(t *testing.T) {
	origInfo, origVersion := readBuildInfo, buildVersion
	t.Cleanup(func() { readBuildInfo, buildVersion = origInfo, origVersion })
	readBuildInfo = func() (*debug.BuildInfo, bool) {
		return &debug.BuildInfo{Main: debug.Module{Path: "example.com/shop", Version: "(devel)"}}, true
	}
	buildVersion = "v1.2.0"
	out, _, err := execute(t, testContext(t), nil, "version")
	require.NoError(t, err)
	assert.Contains(t, out, "app:    example.com/shop v1.2.0\n")

	files, err := filepath.Glob("../templates/profiles/*/Dockerfile.tmpl")
	require.NoError(t, err)
	require.NotEmpty(t, files)
	for _, f := range files {
		text, err := os.ReadFile(f)
		require.NoError(t, err)
		assert.Contains(t, string(text), "-X '"+drugoxPath+"/app.buildVersion=${VERSION}'", f)
	}
}

func TestServe(t *testing.T) {
	rec := &recorder{}
	booted := make(chan struct{})
	m := recordedModule("hello", rec, nil)
	boot := m.Boot
	m.Boot = func(ctx context.Context, a *App) error {
		defer close(booted)
		return boot(ctx, a)
	}

	cfg, env := writeConfig(t, baseConfig(t))
	ctx, cancel := context.WithCancel(testContext(t))
	go func() {
		<-booted
		cancel() // 相当于收到 SIGTERM
	}()
	_, _, err := execute(t, ctx, []Module{m}, "serve", "--config", cfg, "--env-file", env)
	require.NoError(t, err)
	assert.Equal(t, []string{"boot hello", "routes hello", "shutdown hello"}, rec.take())

	t.Run("config not found", func(t *testing.T) {
		cfg := filepath.Join(t.TempDir(), "missing.yaml")
		_, _, err := execute(t, testContext(t), []Module{recordedModule("hello", rec, nil)}, "serve", "--config", cfg, "--env-file", env)
		assert.ErrorIs(t, err, mconfig.ErrNotFound)
		assert.Empty(t, rec.take(), "nothing is booted")
	})

	t.Run("listen error", func(t *testing.T) {
		cfg, env := writeConfig(t, "app: {name: x}\nhttp: {addr: \"127.0.0.1:-1\"}\nlog: {level: error}\n")
		_, _, err := execute(t, testContext(t), nil, "serve", "--config", cfg, "--env-file", env)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "app: listen")
	})
}

func TestModuleCommands(t *testing.T) {
	rec := &recorder{}
	m := recordedModule("hello", rec, nil)
	m.Commands = func(_ context.Context, a *App) []*cobra.Command {
		greet := &cobra.Command{
			Use: "greet",
			RunE: func(cmd *cobra.Command, _ []string) error {
				if tr, ok := mlang.FromContext(cmd.Context()); !ok || tr != a.Lang {
					return errors.New("a.Lang is not in the command context")
				}
				fmt.Fprintf(cmd.OutOrStdout(), "hello from %s (%s)", a.Name, a.Lang.Languages()[1])
				return nil
			},
		}
		fail := &cobra.Command{
			Use: "fail",
			Run: func(*cobra.Command, []string) { rec.add("fail ran") },
		}
		parent := &cobra.Command{Use: "hello"}
		parent.AddCommand(greet, fail)
		return []*cobra.Command{parent}
	}
	cfg, env := writeConfig(t, baseConfig(t))

	out, _, err := execute(t, testContext(t), []Module{m}, "hello", "greet", "--config", cfg, "--env-file", env)
	require.NoError(t, err)
	assert.Equal(t, "hello from testapp (zh-CN)", out)
	assert.Equal(t, []string{"boot hello", "routes hello", "shutdown hello"}, rec.take())

	_, _, err = execute(t, testContext(t), []Module{m}, "hello", "fail", "--config", cfg, "--env-file", env)
	require.NoError(t, err)
	assert.Equal(t, []string{"boot hello", "routes hello", "fail ran", "shutdown hello"}, rec.take(), "Run is wrapped too")

	t.Run("boot failure", func(t *testing.T) {
		boom := errors.New("boom")
		bad := recordedModule("hello", rec, boom)
		bad.Commands = m.Commands
		_, _, err := execute(t, testContext(t), []Module{bad}, "hello", "greet", "--config", cfg, "--env-file", env)
		assert.ErrorIs(t, err, boom)
		assert.Equal(t, []string{"boot hello"}, rec.take())
	})

	t.Run("config not found", func(t *testing.T) {
		cfg := filepath.Join(t.TempDir(), "missing.yaml")
		out, _, err := execute(t, testContext(t), []Module{m}, "hello", "greet", "--config", cfg, "--env-file", env)
		assert.ErrorIs(t, err, mconfig.ErrNotFound)
		assert.Empty(t, out, "the command does not run")
		assert.Empty(t, rec.take(), "the module is not booted")
	})

	t.Run("duplicate command name", func(t *testing.T) {
		dup := Module{Name: "dup", Commands: func(context.Context, *App) []*cobra.Command { return []*cobra.Command{{Use: "serve"}} }}
		assert.PanicsWithValue(t, `app: command "serve" of module dup has the name of a built-in command`, func() { Command(Options{Modules: []Module{dup}}) })
	})
}

func TestModuleList(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.yaml") // list 不读配置，配置文件不存在也能执行

	t.Run("modules", func(t *testing.T) {
		rec := &recorder{}
		user := recordedModule("user", rec, nil)
		user.Translations = fstest.MapFS{}
		article := Module{
			Name:     "article",
			Requires: []string{"user"},
			Boot:     func(context.Context, *App) error { rec.add("boot article"); return nil },
			Commands: func(context.Context, *App) []*cobra.Command {
				return []*cobra.Command{{Use: "article"}, {Use: "reindex"}}
			},
		}
		tag := Module{Name: "tag", Requires: []string{"user", "article"}}

		out, errOut, err := execute(t, testContext(t), []Module{user, article, tag}, "module", "list", "--config", missing)
		require.NoError(t, err)
		assert.Equal(t, ""+
			"NAME     REQUIRES       PROVIDES                              COMMANDS\n"+
			"user     -              translations, boot, routes, shutdown  -\n"+
			"article  user           boot                                  article, reindex\n"+
			"tag      user, article  -                                     -\n", out)
		assert.Empty(t, errOut)
		assert.Empty(t, rec.take(), "no module is booted")
	})

	t.Run("invalid modules", func(t *testing.T) {
		modules := []Module{{Name: "order_item", Requires: []string{"order"}}, {Name: "Bad"}}
		out, _, err := execute(t, testContext(t), modules, "module", "list", "--config", missing)
		assert.ErrorIs(t, err, ErrUnmetRequirement)
		assert.ErrorIs(t, err, ErrInvalidModule)
		assert.Equal(t, ""+
			"NAME        REQUIRES  PROVIDES  COMMANDS\n"+
			"order_item  order     -         -\n"+
			"Bad         -         -         -\n", out, "the list is printed before the check")
	})

	t.Run("no modules", func(t *testing.T) {
		out, errOut, err := execute(t, testContext(t), nil, "module", "list", "--config", missing)
		require.NoError(t, err)
		assert.Empty(t, out)
		assert.Equal(t, "no modules registered\n", errOut)
	})

	t.Run("arguments", func(t *testing.T) {
		_, _, err := execute(t, testContext(t), nil, "module", "list", "extra")
		assert.Error(t, err)
	})

	t.Run("write error", func(t *testing.T) {
		cmd := Command(Options{Modules: []Module{{Name: "user"}}})
		cmd.SetArgs([]string{"module", "list", "--config", missing})
		cmd.SetOut(errWriter{})
		assert.ErrorIs(t, cmd.ExecuteContext(testContext(t)), errWrite)
	})

	t.Run("module command name is taken", func(t *testing.T) {
		dup := Module{Name: "dup", Commands: func(context.Context, *App) []*cobra.Command { return []*cobra.Command{{Use: "module"}} }}
		assert.PanicsWithValue(t, `app: command "module" of module dup has the name of a built-in command`, func() { Command(Options{Modules: []Module{dup}}) })
	})
}

// errWrite 是 errWriter 每次写入都返回的错误。
var errWrite = errors.New("write failed")

// errWriter 是总是写入失败的 io.Writer，用来测试输出出错的分支。
type errWriter struct{}

func (errWriter) Write([]byte) (int, error) { return 0, errWrite }

func TestUnknownCommand(t *testing.T) {
	_, _, err := execute(t, testContext(t), nil, "nope")
	assert.Error(t, err)
}

// TestBuiltinCommands 检查 Options.BuiltinCommands 只挂列出的自带命令：没挂的不在帮助里、不能执行，名字也不能给模块用。
// 测试按编译时有没有 drugox_app_all_commands 标签（allCommands）检查，两种都要跑。
func TestBuiltinCommands(t *testing.T) {
	// names 返回根命令下的命令名，排好序
	names := func(opts Options) []string {
		var out []string
		for _, c := range Command(opts).Commands() {
			out = append(out, c.Name())
		}
		slices.Sort(out)
		return out
	}
	all := []string{"completion", "config", "help", "job", "lang", "migrate", "module", "queue", "route", "serve", "version"}
	assert.Equal(t, all, names(Options{}), "nil mounts every built-in command")

	// 不认识的名字、模块用了自带命令的名字（没挂的也算：带 drugox_app_all_commands 编译时它会挂上），两种编译都 panic
	assert.PanicsWithValue(t, `app: unknown built-in command "jobs" in BuiltinCommands; `+
		`choose from completion, config, job, lang, migrate, module, queue, route, serve, version`, func() {
		Command(Options{BuiltinCommands: []string{"version", "jobs"}})
	})
	dup := Module{Name: "agent", Commands: func(context.Context, *App) []*cobra.Command { return []*cobra.Command{{Use: "config"}} }}
	assert.PanicsWithValue(t, `app: command "config" of module agent has the name of a built-in command`, func() {
		Command(Options{Modules: []Module{dup}, BuiltinCommands: []string{}})
	})

	agent := Module{Name: "agent", Commands: func(context.Context, *App) []*cobra.Command { return []*cobra.Command{{Use: "ask"}} }}
	only := Options{Modules: []Module{agent}, BuiltinCommands: []string{"version"}}
	if allCommands {
		withAsk := append([]string{"ask"}, all...)
		assert.Equal(t, withAsk, names(only), "built with drugox_app_all_commands, BuiltinCommands is ignored")
		assert.Equal(t, withAsk, names(Options{Modules: []Module{agent}, BuiltinCommands: []string{}}))
		return
	}
	assert.Equal(t, []string{"ask", "help", "version"}, names(only), "the modules' commands are always mounted")
	out, _, err := executeOptions(t, testContext(t), only, "version")
	require.NoError(t, err)
	assert.Contains(t, out, "drugox:")
	out, _, err = executeOptions(t, testContext(t), only, "--help")
	require.NoError(t, err)
	assert.NotContains(t, out, "serve")
	assert.NotContains(t, out, "completion")
	for _, args := range [][]string{{"serve"}, {"migrate", "up"}, {"completion", "bash"}} {
		_, _, err = executeOptions(t, testContext(t), only, args...)
		assert.ErrorContains(t, err, `unknown command "`+args[0]+`"`, args)
	}

	// 一个都不挂：只剩模块的命令
	assert.Equal(t, []string{"ask", "help"}, names(Options{Modules: []Module{agent}, BuiltinCommands: []string{}}))
	assert.Equal(t, []string{"completion", "help", "migrate"}, names(Options{BuiltinCommands: []string{"migrate", "completion"}}))
}

// TestMainRunsCommand 检查 Main 按 os.Args 执行根命令：version 不读配置，输出写到标准输出。
func TestMainRunsCommand(t *testing.T) {
	args, stdout := os.Args, os.Stdout
	t.Cleanup(func() { os.Args, os.Stdout = args, stdout })
	out, err := os.Create(filepath.Join(t.TempDir(), "stdout"))
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, out.Close()) })

	os.Args, os.Stdout = []string{"app", "version"}, out
	Main(Options{})
	os.Stdout = stdout

	b, err := os.ReadFile(out.Name())
	require.NoError(t, err)
	assert.Contains(t, string(b), "app:    ")
	assert.Contains(t, string(b), "drugox: ")
	assert.Contains(t, string(b), "go:     "+runtime.Version())
}

// mainExitEnv 设为 1 时，TestMainExitsOnError 在子进程里执行出错的 Main。
const mainExitEnv = "APP_TEST_MAIN_EXIT"

// TestMainExitsOnError 检查命令出错时 Main 把错误打印到标准错误并以状态码 1 退出。
// Main 会调用 os.Exit，所以重新执行测试程序，在子进程里调用 Main。
func TestMainExitsOnError(t *testing.T) {
	if os.Getenv(mainExitEnv) == "1" {
		os.Args = []string{"app", "nope"}
		Main(Options{})
		return // 走到这里说明 Main 没有退出，父进程会因为退出码是 0 而失败
	}

	cmd := exec.CommandContext(testContext(t), os.Args[0], "-test.run=^TestMainExitsOnError$")
	cmd.Env = append(os.Environ(), mainExitEnv+"=1")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	err := cmd.Run()

	var exitErr *exec.ExitError
	require.ErrorAs(t, err, &exitErr, stderr.String())
	assert.Equal(t, 1, exitErr.ExitCode())
	assert.Contains(t, stderr.String(), `Error: unknown command "nope" for "app"`)
}

// dirNames 返回目录 dir 下的文件名，按名字排序。
func dirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.Name()
	}
	return names
}

// writeFile 在当前目录下写文件 name，目录不存在时创建。
func writeFile(t *testing.T, name, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(name), 0o755))
	require.NoError(t, os.WriteFile(name, []byte(content), 0o600))
}
