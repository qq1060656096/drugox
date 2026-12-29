// Package decodehook 是解码配置用的 mapstructure 钩子，mconfig、mcache、mqueue 共用，同一个配置项在哪里解码规则都一样。
package decodehook

import (
	"fmt"
	"reflect"
	"strconv"
	"time"

	"github.com/go-viper/mapstructure/v2"
)

var durationType = reflect.TypeFor[time.Duration]()

// Duration 返回把配置值解码成 time.Duration 的钩子：字符串按 time.ParseDuration 解析，如 "30s"。
// 没写单位的数字（包括 ${VAR} 展开出的 "30"）返回错误，0 除外：mapstructure 会把它当成纳秒，30 就成了 30ns。
func Duration() mapstructure.DecodeHookFunc {
	parse := mapstructure.StringToTimeDurationHookFunc().(func(reflect.Type, reflect.Type, any) (any, error))
	return func(from, to reflect.Type, data any) (any, error) {
		if to != durationType || from == durationType {
			return data, nil
		}
		s := fmt.Sprint(data)
		if n, err := strconv.ParseFloat(s, 64); err == nil && n != 0 {
			return nil, fmt.Errorf("duration %s has no unit, write it with one, such as 30s or 24h", s)
		}
		return parse(from, to, data)
	}
}
