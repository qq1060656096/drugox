package mconfig

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"
)

// ParseEnv 解析 .env 格式的内容，返回变量名到值的映射，同名变量以后出现的为准。
//
// 支持的写法：
//
//	# 注释行和空行会被忽略
//	KEY=VALUE
//	export KEY=VALUE
//	KEY=VALUE # 未加引号时，空白后面的 # 开始注释
//	KEY='原样保留，不处理转义，# 也是值的一部分'
//	KEY="支持 \n \r \t \" \\ 转义"
//
// 每个值只能写在一行里。格式错误时返回的错误里带行号。
func ParseEnv(r io.Reader) (map[string]string, error) {
	env, err := parseEnv(r)
	if err != nil {
		return nil, fmt.Errorf("mconfig: parse env: %w", err)
	}
	return env, nil
}

// parseEnv 是 ParseEnv 的实现，返回的错误不带包名前缀，方便调用方补充文件名。
func parseEnv(r io.Reader) (map[string]string, error) {
	env := make(map[string]string)
	sc := bufio.NewScanner(r)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] == '#' {
			continue
		}
		key, value, err := parseEnvLine(line)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", n, err)
		}
		env[key] = value
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return env, nil
}

// parseEnvLine 解析去掉首尾空白后的一行 KEY=VALUE。
func parseEnvLine(line string) (key, value string, err error) {
	if rest, ok := strings.CutPrefix(line, "export"); ok && rest != "" && isBlank(rest[0]) {
		line = strings.TrimLeft(rest, " \t")
	}
	key, raw, ok := strings.Cut(line, "=")
	if !ok {
		return "", "", errors.New(`missing "="`)
	}
	key = strings.TrimSpace(key)
	if !isValidName(key) {
		return "", "", fmt.Errorf("invalid key %q", key)
	}
	value, err = parseEnvValue(raw)
	return key, value, err
}

// parseEnvValue 解析等号后面的部分。
func parseEnvValue(raw string) (string, error) {
	v := strings.TrimLeft(raw, " \t")
	if v == "" {
		return "", nil
	}
	switch v[0] {
	case '\'':
		end := strings.IndexByte(v[1:], '\'')
		if end < 0 {
			return "", errors.New("unterminated single-quoted value")
		}
		return v[1 : end+1], checkTrailing(v[end+2:])
	case '"':
		return parseDoubleQuoted(v)
	}
	// 未加引号：前面是空白的 # 开始注释，值里其他位置的 # 原样保留
	for i := 1; i < len(raw); i++ {
		if raw[i] == '#' && isBlank(raw[i-1]) {
			raw = raw[:i]
			break
		}
	}
	return strings.TrimSpace(raw), nil
}

// parseDoubleQuoted 解析以双引号开头的值，处理转义。不认识的转义原样保留。
func parseDoubleQuoted(v string) (string, error) {
	var b strings.Builder
	for i := 1; i < len(v); i++ {
		c := v[i]
		switch {
		case c == '"':
			return b.String(), checkTrailing(v[i+1:])
		case c == '\\' && i+1 < len(v):
			i++
			switch v[i] {
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			case 't':
				b.WriteByte('\t')
			case '"', '\\':
				b.WriteByte(v[i])
			default:
				b.WriteByte('\\')
				b.WriteByte(v[i])
			}
		default:
			b.WriteByte(c)
		}
	}
	return "", errors.New("unterminated double-quoted value")
}

// checkTrailing 检查引号结束后的内容，只允许空白和 # 注释。
func checkTrailing(rest string) error {
	rest = strings.TrimLeft(rest, " \t")
	if rest == "" || rest[0] == '#' {
		return nil
	}
	return fmt.Errorf("unexpected %q after quoted value", rest)
}

func isBlank(c byte) bool {
	return c == ' ' || c == '\t'
}
