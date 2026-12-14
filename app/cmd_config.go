package app

import (
	"cmp"
	"context"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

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
		Long: mlang.T(lctx, "Load the config file and env file, expand ${VAR}, check section names and validate every section.\n"+
			"On success print the effective configuration (app and http with defaults filled in) as YAML;\n"+
			"values of keys containing password, secret or token, and passwords in DSNs are masked."),
		Args: clilang.NoArgs(lctx),
		RunE: func(cmd *cobra.Command, _ []string) error {
			src, s, err := loadConfig(*opts)
			if err != nil {
				return err
			}
			all := src.Viper().AllSettings() // 每次返回新的 map，可以修改
			all["app"] = map[string]any{"name": s.app.Name, "env": s.app.Env}
			all["http"] = s.http.settings()

			v := viper.New()
			v.SetConfigType("yaml")
			_ = v.MergeConfigMap(maskSecrets("", all).(map[string]any)) // viper 的 MergeConfigMap 只合并 map，总是返回 nil
			fmt.Fprintf(cmd.OutOrStdout(), "# %s: ok\n", cmp.Or(opts.ConfigFile, defaultConfigFile))
			return v.WriteConfigTo(cmd.OutOrStdout())
		},
	})
	return cmd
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

// maskDSN 把 DSN 里的密码换成 ******，支持两种形式：
//
//	scheme://user:password@host/...       URL 形式，userinfo 在第一个 / ? # 之前
//	user:password@tcp(host:port)/dbname   MySQL 形式，同 go-sql-driver：最后一个 / 之前的最后一个 @
//
// 没有密码时原样返回。
func maskDSN(dsn string) string {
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
