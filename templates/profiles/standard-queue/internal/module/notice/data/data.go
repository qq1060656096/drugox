package data

import "time"

// now 返回截断到毫秒的当前时间（UTC），和表里时间列的精度一致。
func now() time.Time { return time.Now().UTC().Truncate(time.Millisecond) }

// utc 把可以为空的时间 t 换成 UTC。
func utc(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}
