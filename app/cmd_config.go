package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v3"

	"github.com/qq1060656096/drugox/internal/clilang"
	"github.com/qq1060656096/drugox/mlang"
)

// masked 是打码后的值。
const masked = "******"

// sensitiveWords 是敏感配置 key 包含的词，这些 key 的值打码输出。
var sensitiveWords = []string{"password", "secret", "token"}

// configCommand 返回 config 命令及其子命令。
func configCommand(lctx context.Context, opts *Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: mlang.T(lctx, "Inspect the configuration"),
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "check",
		Short: mlang.T(lctx, "Load and validate the configuration, print the effective configuration with secrets masked"),
		Long: mlang.T(lctx, "Load the config file and env file, expand ${VAR}, check section names and validate every section;\n"+
			"a module checks its own section when it declares CheckConfig.\n"+
			"On success print the effective configuration (app and http with defaults filled in) as YAML;\n"+
			"values of keys containing password, secret or token, and passwords in DSNs are masked."),
		Args: clilang.NoArgs(lctx),
		RunE: func(cmd *cobra.Command, _ []string) error {
			src, s, err := loadConfig(*opts)
			if err != nil {
				return err
			}
			if err := checkModuleConfigs(&App{Name: s.app.Name, Env: s.app.Env, Config: src, Modules: opts.Modules}); err != nil {
				return err
			}
			all := src.AllSettings() // 副本，可以修改；空的段也在里面
			all["app"] = map[string]any{"name": s.app.Name, "env": s.app.Env}
			all["http"] = s.http.settings()

			// 和 viper 写 YAML 用的是同一个包，key 按字母排序
			out, err := yaml.Marshal(maskSecrets("", all))
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "# %s: ok\n", cmp.Or(opts.ConfigFile, defaultConfigFile))
			_, err = cmd.OutOrStdout().Write(out)
			return err
		},
	})
	return cmd
}

// checkModuleConfigs 对每个有 CheckConfig 的模块调用它，所有错误一起返回，每条带着模块名。
func checkModuleConfigs(a *App) error {
	var errs []error
	for _, m := range a.Modules {
		if m.CheckConfig == nil {
			continue
		}
		if err := m.CheckConfig(a); err != nil {
			errs = append(errs, fmt.Errorf("app: check config of module %s: %w", m.Name, err))
		}
	}
	return errors.Join(errs...)
}

// settings 返回填好默认值的 http 段，时间写成 "30s" 这样的字符串。
func (c HTTPConfig) settings() map[string]any {
	return map[string]any{
		"addr":                c.Addr,
		"read_header_timeout": c.ReadHeaderTimeout.String(),
		"read_timeout":        c.ReadTimeout.String(),
		"write_timeout":       c.WriteTimeout.String(),
		"idle_timeout":        c.IdleTimeout.String(),
		"shutdown_timeout":    c.ShutdownTimeout.String(),
		"request_timeout":     c.RequestTimeout.String(),
	}
}

// maskSecrets 返回 v 打码后的副本：key 含 password、secret、token 的非空值换成 ******，
// key 含 dsn 的字符串只把里面的密码换成 ******。列表里的元素按所在的 key 判断。
func maskSecrets(key string, v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = maskSecrets(k, val)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = maskSecrets(key, val)
		}
		return out
	case nil:
		return nil
	case string:
		if x == "" {
			return x
		}
	}

	k := strings.ToLower(key)
	for _, w := range sensitiveWords {
		if strings.Contains(k, w) {
			return masked
		}
	}
	if s, ok := v.(string); ok && strings.Contains(k, "dsn") {
		return maskDSN(s)
	}
	return v
}

// maskDSN 把 DSN 里的密码换成 ******，支持这些形式：
//
//	scheme://user:password@host/...       URL 形式，userinfo 在第一个 / ? # 之前
//	user:password@tcp(host:port)/dbname   MySQL 形式，同 go-sql-driver：最后一个 / 之前的最后一个 @
//	host=h password=p dbname=d            键值对形式（PostgreSQL、Oracle），值可以带引号
//	server=h;password=p;database=d        分号分隔形式（SQL Server），值可以用 {} 括起来
//
// 键值对里有 password、passwd 或 pwd（不区分大小写，URL 的查询参数也算）时只打码这些值；
// 否则打码 userinfo 里的密码。没有密码时原样返回。
func maskDSN(dsn string) string {
	if out, ok := maskPasswordParams(dsn); ok {
		return out
	}
	start, end := 0, len(dsn)
	if i := strings.Index(dsn, "://"); i >= 0 {
		start = i + len("://")
		if j := strings.IndexAny(dsn[start:], "/?#"); j >= 0 {
			end = start + j
		}
	} else if j := strings.LastIndex(dsn, "/"); j >= 0 {
		end = j
	}
	at := strings.LastIndex(dsn[start:end], "@")
	if at < 0 {
		return dsn
	}
	at += start
	colon := strings.Index(dsn[start:at], ":")
	if colon < 0 {
		return dsn
	}
	colon += start
	return dsn[:colon+1] + masked + dsn[at:]
}

// passwordKeys 是键值对形式的 DSN 里表示密码的键，比较时不区分大小写。
var passwordKeys = []string{"password", "passwd", "pwd"}

// maskPasswordParams 把 dsn 里 passwordKeys 中的键的值换成 ******，返回结果和有没有找到这样的键。
// 键要在开头，或者前面是空白、; & ?；键和 = 之间、= 和值之间可以有空白。
// 值以 " 或 ' 开头时到相同的引号为止，以 { 开头时到 } 为止，引号和括号保留；否则到空白、; 或 & 为止。
func maskPasswordParams(dsn string) (string, bool) {
	lower := strings.ToLower(dsn)
	var b strings.Builder
	last, found := 0, false
	for i := 0; i < len(dsn); i++ {
		if i > 0 && !strings.ContainsRune(" \t;&?", rune(dsn[i-1])) {
			continue
		}
		key := ""
		for _, k := range passwordKeys {
			if strings.HasPrefix(lower[i:], k) {
				key = k
				break
			}
		}
		if key == "" {
			continue
		}
		j := skipBlank(dsn, i+len(key))
		if j >= len(dsn) || dsn[j] != '=' {
			continue
		}
		start := skipBlank(dsn, j+1)
		end := len(dsn)
		switch {
		case start < len(dsn) && (dsn[start] == '"' || dsn[start] == '\''):
			start++
			if k := strings.IndexByte(dsn[start:], dsn[start-1]); k >= 0 {
				end = start + k
			}
		case start < len(dsn) && dsn[start] == '{':
			start++
			if k := strings.IndexByte(dsn[start:], '}'); k >= 0 {
				end = start + k
			}
		default:
			if k := strings.IndexAny(dsn[start:], " \t;&"); k >= 0 {
				end = start + k
			}
		}
		found = true
		if start < end {
			b.WriteString(dsn[last:start])
			b.WriteString(masked)
			last = end
		}
		i = end
	}
	b.WriteString(dsn[last:])
	return b.String(), found
}

// skipBlank 返回 s 里从 i 开始第一个不是空格或制表符的位置。
func skipBlank(s string, i int) int {
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	return i
}
