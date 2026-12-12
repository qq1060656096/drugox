package mcache

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"sync"
	"time"
)

var (
	// ErrBinNotFound 表示没有配置这个 bin。
	ErrBinNotFound = errors.New("mcache: bin not found")
	// ErrUnknownDriver 表示 bin 使用的驱动没有注册。
	ErrUnknownDriver = errors.New("mcache: unknown driver")
)

// binNameRE 匹配合法的 bin 名。
var binNameRE = regexp.MustCompile(`^[a-z0-9_]+$`)

// Config 是缓存配置。
type Config struct {
	// Prefix 是全局 key 前缀，通常写应用名；为空时 key 里不带这一段。
	Prefix string `mapstructure:"prefix"`
	// Bins 是 bin 名 → bin 配置，bin 名只能是小写字母、数字、下划线。
	Bins map[string]BinConfig `mapstructure:"bins"`
}

// BinConfig 是一个 bin 的配置。
type BinConfig struct {
	// Driver 是驱动名，如 memory、redis。
	Driver string `mapstructure:"driver"`
	// Scope 是隔离范围：global（默认）或 tenant，见 ScopeGlobal、ScopeTenant。
	Scope string `mapstructure:"scope"`
	// TTL 是默认过期时间，0 表示不过期。
	TTL time.Duration `mapstructure:"ttl"`
	// Options 收集其余的 key，是驱动自己的参数。
	Options map[string]any `mapstructure:",remain"`
}

// Validate 校验配置：bin 名只能是小写字母、数字、下划线；driver 必填且已注册；
// scope 只能是 global、tenant 或空；ttl 不能为负。驱动自己的参数在 New 创建 Store 时校验。
// 所有错误用 errors.Join 一次返回，每条错误都带配置路径，如 cache.bins.default.driver: required。
func (c Config) Validate() error {
	var errs []error
	for _, name := range slices.Sorted(maps.Keys(c.Bins)) {
		path := "cache.bins." + name
		if !binNameRE.MatchString(name) {
			errs = append(errs, fmt.Errorf("%s: invalid bin name, only a-z, 0-9 and _ are allowed", path))
		}
		errs = append(errs, c.Bins[name].validate(path)...)
	}
	return errors.Join(errs...)
}

// validate 校验单个 bin 的配置，path 是这个 bin 的配置路径。
func (bc BinConfig) validate(path string) []error {
	var errs []error
	if bc.Driver == "" {
		errs = append(errs, fmt.Errorf("%s.driver: required", path))
	} else if _, ok := lookupDriver(bc.Driver); !ok {
		errs = append(errs, fmt.Errorf("%s.driver: %w %q", path, ErrUnknownDriver, bc.Driver))
	}
	switch bc.Scope {
	case "", ScopeGlobal, ScopeTenant:
	default:
		errs = append(errs, fmt.Errorf("%s.scope: invalid scope %q, must be global or tenant", path, bc.Scope))
	}
	if bc.TTL < 0 {
		errs = append(errs, fmt.Errorf("%s.ttl: must not be negative", path))
	}
	return errs
}

// Manager 管理所有缓存 bin，可以并发使用。
type Manager struct {
	bins  map[string]*bin // bin 名 → bin，New 之后不再变化
	names []string        // 排好序的 bin 名，Close 按相反顺序关闭

	closeOnce sync.Once
	closeErr  error
}

// New 校验配置，按 bin 名的顺序用各自的驱动创建 Store。
// 某个 bin 创建失败时，会关闭已创建的 Store 再返回错误。
func New(cfg Config, env Env) (*Manager, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	m := &Manager{bins: make(map[string]*bin, len(cfg.Bins))}
	for _, name := range slices.Sorted(maps.Keys(cfg.Bins)) {
		bc := cfg.Bins[name]
		f, _ := lookupDriver(bc.Driver) // Validate 已经保证驱动已注册
		s, err := f(bc.Options, env)
		if err != nil {
			return nil, errors.Join(fmt.Errorf("mcache: open bin %s: %w", name, err), m.closeAll())
		}
		m.bins[name] = newBin(cfg.Prefix, name, bc, s)
		m.names = append(m.names, name)
	}
	return m, nil
}

// Bin 返回名为 name 的 bin，同一个名字每次返回同一个实例；没有配置时返回 ErrBinNotFound。
func (m *Manager) Bin(name string) (Cache, error) {
	b, ok := m.bins[name]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrBinNotFound, name)
	}
	return b, nil
}

// MustBin 同 Bin，出错时 panic，只在启动装配阶段使用。
func (m *Manager) MustBin(name string) Cache {
	c, err := m.Bin(name)
	if err != nil {
		panic(err)
	}
	return c
}

// Close 关闭所有 bin 的 Store，多次调用安全，之后的调用返回第一次的结果。
func (m *Manager) Close() error {
	m.closeOnce.Do(func() {
		m.closeErr = m.closeAll()
	})
	return m.closeErr
}

// closeAll 按创建的相反顺序关闭已创建的 Store，汇总所有错误。
func (m *Manager) closeAll() error {
	var errs []error
	for _, name := range slices.Backward(m.names) {
		if err := m.bins[name].store.Close(); err != nil {
			errs = append(errs, fmt.Errorf("mcache: close bin %s: %w", name, err))
		}
	}
	return errors.Join(errs...)
}
