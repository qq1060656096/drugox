package mtenant

import (
	"context"
	"fmt"
	"strconv"
)

// maxIDLen 是租户 ID 的最大长度。
const maxIDLen = 64

// ctxKey 是 ctx 里保存租户 ID 的 key。
type ctxKey struct{}

// WithID 返回带上租户 ID 的新 ctx。不校验 id：ID、IDInt64 取出时用 ValidID 检查。
// 不经过 HTTP 时（命令行、任务、测试）用它放进租户，业务从登录凭证、域名等自己确定的租户也用它放进去。
func WithID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, ctxKey{}, id)
}

// ID 返回 ctx 里通过 WithID 保存的租户 ID。
// ctx 为 nil、没有租户 ID 或租户 ID 为空字符串时返回 ErrNotFound；
// 租户 ID 没有通过 ValidID 时返回包装 ErrInvalidID 的错误。
func ID(ctx context.Context) (string, error) {
	var id string
	if ctx != nil {
		id, _ = ctx.Value(ctxKey{}).(string)
	}
	if id == "" {
		return "", ErrNotFound
	}
	if !ValidID(id) {
		return "", fmt.Errorf("%w %q", ErrInvalidID, id)
	}
	return id, nil
}

// IDInt64 返回 ctx 里的租户 ID 对应的整数，给用整数做租户 ID 的业务用；出错的情况同 ID。
// 租户 ID 还必须是规范写法的正整数：只有数字、第一位不是 0、不超过 int64 的范围，否则返回包装 ErrInvalidID 的错误。
// 这样一个整数只有一种写法（不会有 7 和 007 两个 ID），缓存 key、日志、消息 header 里的 ID 和整数一一对应。
func IDInt64(ctx context.Context) (int64, error) {
	id, err := ID(ctx)
	if err != nil {
		return 0, err
	}
	if id[0] < '1' || id[0] > '9' {
		return 0, fmt.Errorf("%w %q: not a positive integer", ErrInvalidID, id)
	}
	n, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%w %q: not a positive integer", ErrInvalidID, id)
	}
	return n, nil
}

// MustID 和 ID 一样，出错时 panic。只用在一定有租户的地方，如任务里用 WithID 放进租户之后的代码；
// 处理请求和消息时用 ID：客户端没带租户是请求的错误，应该返回 400，不该 panic。
func MustID(ctx context.Context) string {
	id, err := ID(ctx)
	if err != nil {
		panic(err)
	}
	return id
}

// MustIDInt64 和 IDInt64 一样，出错时 panic。使用场合同 MustID。
func MustIDInt64(ctx context.Context) int64 {
	n, err := IDInt64(ctx)
	if err != nil {
		panic(err)
	}
	return n
}

// ValidID 判断 id 是否是合法的租户 ID：长度 1~64，第一个字符是字母或数字，其余是字母、数字或 _ . @ + -。
//
// 这是传输层面的检查：挡住空白、控制字符、: / # 这类会破坏日志、缓存 key、URL 的字符，
// 以及 . 开头、拼进路径会跳到上级目录的 ID（如 ..）。ID 还要满足什么（如只能是数字、只能小写）由业务决定。
// 查询参数里的 + 会被解码成空格，客户端要写成 %2B。
func ValidID(id string) bool {
	if id == "" || len(id) > maxIDLen {
		return false
	}
	for i := range len(id) {
		switch c := id[i]; {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9':
		case i > 0 && (c == '_' || c == '.' || c == '@' || c == '+' || c == '-'):
		default:
			return false
		}
	}
	return true
}
