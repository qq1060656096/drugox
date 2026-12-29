package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v3"

	"github.com/qq1060656096/drugox/internal/clilang"
	"github.com/qq1060656096/drugox/mlang"
)

// masked 是打码后的值。
const masked = "******"

// sensitiveWords 是敏感配置 key 包含的词，这些 key 的值打码输出。
var sensitiveWords = []string{"password", "passwd", "pwd", "passphrase", "secret", "token", "credential",
	"api_key", "apikey", "access_key", "accesskey", "private_key", "privatekey"}

// sensitiveKey 报告 key 里有没有 sensitiveWords 中的词，不区分大小写，- 和 _ 当作一样。
func sensitiveKey(key string) bool {
	key = strings.ReplaceAll(strings.ToLower(key), "-", "_")
	return slices.ContainsFunc(sensitiveWords, func(w string) bool { return strings.Contains(key, w) })
}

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
			"values of keys that look sensitive (such as password, secret, token, api_key) and passwords and tokens\n"+
			"in DSNs and URLs are masked."),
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

// maskSecrets 返回 v 打码后的副本：敏感的 key（见 sensitiveKey）的非空值换成 ******，
// key 含 dsn 的字符串只把里面的密码换成 ******，其他 URL 只把用户信息和 token 这类参数换成 ******。
// 列表里的元素按所在的 key 判断。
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

	if sensitiveKey(key) {
		return masked
	}
	switch s, ok := v.(string); {
	case ok && strings.Contains(strings.ToLower(key), "dsn"):
		return maskDSN(s)
	case ok && urlRe.MatchString(s):
		return maskURL(s, true)
	}
	return v
}

// urlRe 匹配 URL 的开头。
var urlRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*://`)

// urlParamRe 匹配 URL 的一个查询参数，两组分别是名字和值。
var urlParamRe = regexp.MustCompile(`[?&]([^=&]*)=([^&]*)`)

// maskURL 打码 URL 里的密码（第一个 : 到最后一个 @），还有名字敏感的查询参数，包括名字就是 key 的，如 ?key=……。
// maskUser 为 true 时，没有密码的用户信息也打码：https://<token>@host 里它就是令牌。
func maskURL(s string, maskUser bool) string {
	var spans []int
	start := strings.Index(s, "://") + len("://")
	if at := strings.LastIndex(s, "@"); at >= start {
		if colon := strings.Index(s[start:at], ":"); colon >= 0 {
			spans = append(spans, start+colon+1, at)
		} else if maskUser && !strings.ContainsAny(s[start:at], "/?#") {
			spans = append(spans, start, at)
		}
	}
	for _, m := range urlParamRe.FindAllStringSubmatchIndex(s, -1) {
		if name := s[m[2]:m[3]]; sensitiveKey(name) || strings.EqualFold(name, "key") {
			spans = append(spans, m[4], m[5])
		}
	}
	return maskSpans(s, spans)
}

// 识别 DSN 的形式用的正则表达式。
var (
	// dsnMySQLRe 匹配写了 tcp(……) 等地址的 MySQL 形式，第一组是密码：第一个 : 到最后一个 @。
	dsnMySQLRe = regexp.MustCompile(`(?s)^(?:[^:@]*(?::(.*))?@)?(?:tcp[46]?|unix)?\([^()@]*\)/[^@]*$`)
	// dsnMySQLNoAddrRe 匹配没写地址的 MySQL 形式，如 user:password@/dbname。
	dsnMySQLNoAddrRe = regexp.MustCompile(`(?s)^[^:@]*(?::(.*))?@(?:tcp[46]?|unix)?/[^@]*$`)
	// dsnPairsRe 匹配键值对形式的开头。
	dsnPairsRe = regexp.MustCompile(`^\s*(?i:odbc:)?[A-Za-z_][\w .-]*=`)
	// dsnFileRe 匹配 SQLite 的数据库文件：文件路径、file: 开头的写法和 :memory:。
	dsnFileRe = regexp.MustCompile(`^(?:file:|:memory:|[A-Za-z]:[\\/]|[^:@]*$)`)
	// dsnPasswordRe 匹配键值对里到密码的值之前的部分，第一组是键前面的分隔符。
	dsnPasswordRe = regexp.MustCompile(`(?i)(^(?:\s*odbc:)?\s*|[;\s]\s*)(?:password|passwd|pwd)\s*=\s*`)
)

// maskDSN 把 DSN 里的密码换成 ******，支持这些形式：
//
//	scheme://user:password@host/...       URL 形式，查询参数里的密码也打码
//	user:password@tcp(host:port)/dbname   MySQL 形式，同 go-sql-driver：第一个 : 到最后一个 @ 是密码
//	host=h password=p dbname=d            键值对形式（PostgreSQL、Oracle），值可以带引号
//	server=h;password=p;database=d        分号分隔形式（SQL Server），值可以带引号或用 {} 括起来
//
// 键值对里表示密码的键是 password、passwd、pwd，不区分大小写。没有密码的 DSN 和 SQLite 的文件路径原样返回。
// 宁可多打码也不漏出密码：URL 里没转义的密码看不出在哪里结束，打码到最后一个 @；认不出形式或密码的边界时整串换成 ******。
func maskDSN(dsn string) string {
	switch {
	case dsnMySQLRe.MatchString(dsn):
		return maskSpans(dsn, dsnMySQLRe.FindStringSubmatchIndex(dsn)[2:])
	case urlRe.MatchString(dsn):
		return maskURL(dsn, false)
	case dsnPairsRe.MatchString(dsn):
		return maskPairs(dsn)
	case dsnMySQLNoAddrRe.MatchString(dsn):
		return maskSpans(dsn, dsnMySQLNoAddrRe.FindStringSubmatchIndex(dsn)[2:])
	case dsnFileRe.MatchString(dsn):
		return dsn
	}
	return masked
}

// maskPairs 打码键值对形式的 DSN 里的密码，引号和括号保留。值到分隔符为止：分号分隔的形式是 ;，其他形式是空白。
// 值后面不是下一个键值对时，多半是密码里有没加引号的分隔符，这时整串打码。
func maskPairs(dsn string) string {
	var spans []int
	for pos := 0; ; {
		m := dsnPasswordRe.FindStringSubmatchIndex(dsn[pos:])
		if m == nil {
			return maskSpans(dsn, spans)
		}
		before, start := strings.ToLower(dsn[:pos+m[3]]), pos+m[1]
		semicolons := strings.HasSuffix(strings.TrimSpace(before), ";") || strings.HasPrefix(strings.TrimSpace(before), "odbc:")
		if strings.TrimSpace(before) == "" { // 密码是第一项，看值后面先出现哪种分隔符
			i := strings.IndexAny(dsn[start:], "; \t\n")
			semicolons = i >= 0 && dsn[start+i] == ';'
		}
		end, next := pairValue(dsn, start, semicolons)
		if next < 0 {
			return masked
		}
		if next > end { // 值带引号或括号
			start++
		}
		spans = append(spans, start, end)
		pos = next
	}
}

// pairValue 返回 dsn 里从 start 开始的值的结尾 end（不含结尾的引号、括号），和值后面的位置 next。
// 引号没有闭合，或者后面不是分隔符加下一个键值对时 next 是 -1。
func pairValue(dsn string, start int, semicolons bool) (end, next int) {
	quote := byte(0)
	if start < len(dsn) {
		switch c := dsn[start]; {
		case c == '"' || c == '\'':
			quote = c
		case c == '{' && semicolons:
			quote = '}'
		}
	}
	separators, keyExcludes := " \t\r\n", " \t\r\n;"
	if semicolons {
		separators, keyExcludes = ";", ";"
	}
	if quote == 0 {
		end = len(dsn)
		if i := strings.IndexAny(dsn[start:], separators); i >= 0 {
			end = start + i
		}
		next = end
	} else {
		for end = start + 1; ; end++ {
			switch {
			case end >= len(dsn):
				return 0, -1
			case dsn[end] == '\\' && !semicolons, strings.HasPrefix(dsn[end:], string([]byte{quote, quote})): // 转义的字符
				end++
				continue
			case dsn[end] != quote:
				continue
			}
			break
		}
		next = end + 1
	}
	rest := dsn[next:]
	if semicolons {
		rest = strings.TrimLeft(rest, " \t\r\n")
	}
	if rest == "" {
		return end, next
	}
	if !strings.ContainsRune(separators, rune(rest[0])) {
		return 0, -1
	}
	rest = strings.Trim(rest, separators+" \t\r\n")
	if rest == "" {
		return end, next
	}
	key, _, found := strings.Cut(rest, "=")
	if !found || strings.ContainsAny(strings.TrimSpace(key), keyExcludes) {
		return 0, -1
	}
	return end, next
}

// maskSpans 把 s 里的各段换成 ******，spans 两个一组，是一段的开头和结尾；重叠的段合成一段，空的和没匹配上的（-1）跳过。
func maskSpans(s string, spans []int) string {
	hide := make([]bool, len(s))
	for i := 0; i+1 < len(spans); i += 2 {
		for j := max(spans[i], 0); j < spans[i+1]; j++ {
			hide[j] = true
		}
	}
	var b strings.Builder
	for i := range len(s) {
		switch {
		case !hide[i]:
			b.WriteByte(s[i])
		case i == 0 || !hide[i-1]:
			b.WriteString(masked)
		}
	}
	return b.String()
}
