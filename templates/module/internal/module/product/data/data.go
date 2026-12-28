//drugox:file crud

package data

import "time"

// now 返回截断到毫秒的当前时间（UTC），和表里时间列的精度一致：写入后留在结构体里的时间和之后从库里读出来的相同。
func now() time.Time { return time.Now().UTC().Truncate(time.Millisecond) }
