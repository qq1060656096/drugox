package mconfig

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/go-viper/mapstructure/v2"
	"github.com/spf13/viper"
	"go.yaml.in/yaml/v3"

	"github.com/qq1060656096/drugox/internal/decodehook"
)

var (
	// ErrNotFound 表示配置文件不存在。
	ErrNotFound = errors.New("mconfig: file not found")
	// ErrMissingEnv 表示配置引用的环境变量没有设置，也没有写默认值。
	ErrMissingEnv = errors.New("mconfig: missing environment variables")
)

// Option 是 Load 的可选参数。
type Option func(*options)

type options struct {
	envFile   string
	lookupEnv func(string) (string, bool)
}

// WithEnvFile 指定要加载的 .env 文件，文件不存在时忽略。多次调用以最后一次为准。
//
// .env 里的变量只用于展开配置里的 ${VAR}，不会写进进程环境变量；
// 进程环境变量里已有同名变量时，以进程环境变量为准。
func WithEnvFile(path string) Option {
	return func(o *options) { o.envFile = path }
}

// WithLookupEnv 替换读取进程环境变量的函数，默认是 os.LookupEnv，主要用于测试。
func WithLookupEnv(fn func(string) (string, bool)) Option {
	return func(o *options) {
		if fn != nil {
			o.lookupEnv = fn
		}
	}
}

// Source 是加载并展开好环境变量的配置源，可以按段解码成各组件的配置结构体。
type Source struct {
	v *viper.Viper
	// settings 是展开后的整个配置，保留了空的段：viper 的 AllSettings 会丢掉空映射，
	// 拼错的空段（如 typo: {}）就查不出来了
	settings map[string]any
}

// Load 读取 YAML 配置文件 file，加载 env 文件，展开 ${VAR}，返回配置源。
//
// 文件不存在时返回包装了 ErrNotFound 的错误；引用的环境变量缺失时返回包装了
// ErrMissingEnv 的错误，错误里列出所有缺失的变量名。
func Load(file string, opts ...Option) (*Source, error) {
	o := options{lookupEnv: os.LookupEnv}
	for _, opt := range opts {
		opt(&o)
	}

	fileEnv, err := readEnvFile(o.envFile)
	if err != nil {
		return nil, err
	}
	// 进程环境变量优先，其次是 env 文件
	lookup := func(name string) (string, bool) {
		if v, ok := o.lookupEnv(name); ok {
			return v, true
		}
		v, ok := fileEnv[name]
		return v, ok
	}

	data, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, file)
	}
	if err != nil {
		return nil, fmt.Errorf("mconfig: %w", err)
	}
	// 先解析 YAML 再展开字符串，环境变量的值里有 #、": " 也不会破坏 YAML 结构
	settings, err := parseYAML(data)
	if err != nil {
		return nil, fmt.Errorf("mconfig: parse %s: %w", file, err)
	}
	e := expander{lookup: lookup}
	e.value(settings) // 就地展开
	if err := e.err(); err != nil {
		return nil, err
	}

	v := viper.New()
	// viper（v1.21）的 MergeConfigMap 总是返回 nil，签名里的 error 用不上
	_ = v.MergeConfigMap(settings)
	return &Source{v: v, settings: settings}, nil
}

// parseYAML 解析 YAML 配置。key 统一成小写（和 viper 一样不区分大小写），空的映射原样保留。
func parseYAML(data []byte) (map[string]any, error) {
	var m map[string]any
	if err := yaml.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	if m == nil { // 空文件
		return map[string]any{}, nil
	}
	return normalize(m).(map[string]any), nil
}

// normalize 把映射的 key 转成小写字符串，key 不全是字符串的映射（如 1: x）也转成 map[string]any。
func normalize(v any) any {
	switch v := v.(type) {
	case map[string]any:
		m := make(map[string]any, len(v))
		for k, x := range v {
			m[strings.ToLower(k)] = normalize(x)
		}
		return m
	case map[any]any:
		m := make(map[string]any, len(v))
		for k, x := range v {
			m[strings.ToLower(fmt.Sprint(k))] = normalize(x)
		}
		return m
	case []any:
		for i, x := range v {
			v[i] = normalize(x)
		}
	}
	return v
}

// readEnvFile 读取并解析 env 文件，path 为空或文件不存在时返回 nil。
func readEnvFile(path string) (map[string]string, error) {
	if path == "" {
		return nil, nil
	}
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("mconfig: %w", err)
	}
	defer f.Close()

	env, err := parseEnv(f)
	if err != nil {
		return nil, fmt.Errorf("mconfig: parse env file %s: %w", path, err)
	}
	return env, nil
}

// Decode 把 key 对应的配置段解码到 out（结构体指针等），key 为空表示整个文件。
//
// 解码是严格的：配置里有、out 里没有的字段会报错，用来发现拼写错误。
// 字符串可以解码成 time.Duration（如 "30s"），没写单位的非 0 数字报错；数字形式的字符串可以解码成整数。
// key 不存在时 out 保持不变，可以先在 out 里填好默认值。
//
// 错误以出错的配置路径开头，每个出错的地方一行，如
// routing.regions.east.hosts[0]: mconfig: expected type 'string', got unconvertible type 'map[string]interface {}'、
// http: mconfig: has invalid keys: adr。
func (s *Source) Decode(key string, out any) error {
	strict := func(c *mapstructure.DecoderConfig) {
		c.ErrorUnused = true
		c.DecodeHook = decodehook.Duration()
	}
	var err error
	if key == "" {
		err = s.v.Unmarshal(out, strict)
	} else {
		err = s.v.UnmarshalKey(key, out, strict)
	}
	if err != nil {
		return decodeError(key, err)
	}
	return nil
}

// decodeError 把 mapstructure 的解码错误改写成以配置路径开头的错误，多个错误用 errors.Join 连接。
// 路径是 key 加上出错的字段，如 routing.regions.east.hosts[0]；整个文件顶层的错误没有路径，以 mconfig: decode: 开头。
// 不是逐个字段的解码错误时（如创建解码器失败）包成 mconfig: decode <key>: ……。
func decodeError(key string, err error) error {
	des := decodeErrors(err)
	if len(des) == 0 {
		if key == "" {
			return fmt.Errorf("mconfig: decode: %w", err)
		}
		return fmt.Errorf("mconfig: decode %s: %w", key, err)
	}
	errs := make([]error, len(des))
	for i, de := range des {
		if path := configPath(key, de.Name()); path != "" {
			errs[i] = fmt.Errorf("%s: mconfig: %w", path, de.Unwrap())
		} else {
			errs[i] = fmt.Errorf("mconfig: decode: %w", de.Unwrap())
		}
	}
	return errors.Join(errs...)
}

// decodeErrors 找出 err 里所有的 *mapstructure.DecodeError，包括 errors.Join 连接的多个错误。
func decodeErrors(err error) []*mapstructure.DecodeError {
	switch e := err.(type) {
	case *mapstructure.DecodeError:
		return []*mapstructure.DecodeError{e}
	case interface{ Unwrap() []error }:
		var des []*mapstructure.DecodeError
		for _, inner := range e.Unwrap() {
			des = append(des, decodeErrors(inner)...)
		}
		return des
	case interface{ Unwrap() error }:
		return decodeErrors(e.Unwrap())
	}
	return nil
}

// configPath 把 mapstructure 的字段名接在 key 后面，写成配置路径：映射的 key 用 . 连接，列表的下标留在方括号里。
// 如 key 是 routing、name 是 [regions][east].hosts[0] 时返回 routing.regions.east.hosts[0]。
func configPath(key, name string) string {
	var b strings.Builder
	b.WriteString(key)
	for name != "" {
		switch {
		case strings.HasPrefix(name, "["):
			end := strings.IndexByte(name, ']')
			if end < 0 {
				end = len(name) - 1
			}
			part := name[1:end]
			if part != "" && strings.Trim(part, "0123456789") == "" {
				b.WriteString("[" + part + "]")
			} else {
				if b.Len() > 0 {
					b.WriteByte('.')
				}
				b.WriteString(part)
			}
			name = name[end+1:]
		case strings.HasPrefix(name, "."):
			name = name[1:]
		default:
			end := strings.IndexAny(name, ".[")
			if end < 0 {
				end = len(name)
			}
			if b.Len() > 0 {
				b.WriteByte('.')
			}
			b.WriteString(name[:end])
			name = name[end:]
		}
	}
	return b.String()
}

// Has 报告 key 是否在配置里，嵌套的 key 用 . 分隔，如 "database.default"。
func (s *Source) Has(key string) bool {
	return s.v.IsSet(key)
}

// Keys 返回排好序的顶层 key，包括空的段（如 cache: {}）。
func (s *Source) Keys() []string {
	return slices.Sorted(maps.Keys(s.settings))
}

// AllSettings 返回展开后的整个配置的副本，可以修改。和 viper 的 AllSettings 不同，空的段（如 cache: {}）也在里面。
func (s *Source) AllSettings() map[string]any {
	return copyValue(s.settings).(map[string]any)
}

// copyValue 深拷贝解析出的配置值：映射和列表复制一份，其他值原样返回。
func copyValue(v any) any {
	switch v := v.(type) {
	case map[string]any:
		m := make(map[string]any, len(v))
		for k, x := range v {
			m[k] = copyValue(x)
		}
		return m
	case []any:
		l := make([]any, len(v))
		for i, x := range v {
			l[i] = copyValue(x)
		}
		return l
	}
	return v
}

// Viper 返回底层的 viper 实例，供本包没有覆盖到的场景兜底使用，不要修改它。
func (s *Source) Viper() *viper.Viper {
	return s.v
}
