package mlog

import (
	"errors"
	"fmt"
	"log/slog"

	"github.com/go-viper/mapstructure/v2"
)

var (
	// ErrNoOutputs 表示配置里没有任何输出。
	ErrNoOutputs = errors.New("mlog: no outputs")
	// ErrUnknownDriver 表示输出使用的驱动没有注册。
	ErrUnknownDriver = errors.New("mlog: unknown driver")
	// ErrInvalidLevel 表示级别字符串无法解析。
	ErrInvalidLevel = errors.New("mlog: invalid level")
	// ErrInvalidFormat 表示输出格式不是 text 或 json。
	ErrInvalidFormat = errors.New("mlog: invalid format")
)

// 输出格式。
const (
	formatText = "text"
	formatJSON = "json"
)

// Config 是日志配置。
type Config struct {
	// Level 是全局默认级别，为空时是 info。可以写 debug、info、warn（warning）、error，
	// 不区分大小写，也可以带偏移，如 info+2。
	Level string `mapstructure:"level"`
	// Outputs 是输出列表，没有配 Channels 的输出收到所有通道的日志。
	Outputs []OutputConfig `mapstructure:"outputs"`
}

// OutputConfig 是一个输出的配置。
type OutputConfig struct {
	// Driver 是驱动名，如 console、file。
	Driver string `mapstructure:"driver"`
	// Level 是这个输出单独的级别，为空时使用全局级别。
	Level string `mapstructure:"level"`
	// Format 是输出格式：text 或 json，为空时由驱动决定默认值。
	Format string `mapstructure:"format"`
	// AddSource 为 true 时在日志里记下调用日志方法的源文件和行号（source 字段）。
	AddSource bool `mapstructure:"add_source"`
	// Priority 决定一条日志交给各输出的先后：数字大的先执行，默认 0，相同时按配置顺序。
	Priority int `mapstructure:"priority"`
	// Channels 不为空时这个输出只写这些通道（Logger.Channel 的名字）的日志，不带通道的日志（Logger.Slog）也不写；
	// 为空时写所有日志。
	Channels []string `mapstructure:"channels"`
	// Options 收集其余的 key，是驱动自己的参数。
	Options map[string]any `mapstructure:",remain"`
}

// Validate 校验配置：至少一个输出，级别合法，format 只能是 text、json 或空，驱动已注册。
// 所有错误用 errors.Join 一次返回，每条错误以配置路径开头，如 log.outputs[1].level。
func (c Config) Validate() error {
	var errs []error
	if len(c.Outputs) == 0 {
		errs = append(errs, fmt.Errorf("log.outputs: %w", ErrNoOutputs))
	}
	if _, err := parseLevel(c.Level, slog.LevelInfo); err != nil {
		errs = append(errs, fmt.Errorf("log.level: %w %q", ErrInvalidLevel, c.Level))
	}
	for i, o := range c.Outputs {
		if _, ok := lookupDriver(o.Driver); !ok {
			errs = append(errs, fmt.Errorf("log.outputs[%d].driver: %w %q", i, ErrUnknownDriver, o.Driver))
		}
		if _, err := parseLevel(o.Level, slog.LevelInfo); err != nil {
			errs = append(errs, fmt.Errorf("log.outputs[%d].level: %w %q", i, ErrInvalidLevel, o.Level))
		}
		switch o.Format {
		case "", formatText, formatJSON:
		default:
			errs = append(errs, fmt.Errorf("log.outputs[%d].format: %w %q", i, ErrInvalidFormat, o.Format))
		}
	}
	return errors.Join(errs...)
}

// decodeOptions 把驱动参数解码到 out（结构体指针）。
// 未知参数报错；字符串会自动转换成目标类型（配置里 ${VAR} 展开后都是字符串）。
// 参数里没有的字段保持原值，可以先在 out 里填好默认值。
func decodeOptions(in map[string]any, out any) error {
	d, err := mapstructure.NewDecoder(&mapstructure.DecoderConfig{
		ErrorUnused:      true,
		WeaklyTypedInput: true,
		Result:           out,
	})
	if err != nil {
		return err
	}
	if err := d.Decode(in); err != nil {
		return fmt.Errorf("decode options: %w", err)
	}
	return nil
}
