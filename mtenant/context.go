package mtenant

import "context"

// maxIDLen 是租户 ID 的最大长度。
const maxIDLen = 64

// ctxKey 是 ctx 里保存租户 ID 的 key。
type ctxKey struct{}

// WithID 返回带上租户 ID 的新 ctx。不校验 id，需要时先用 ValidID 检查。
func WithID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, ctxKey{}, id)
}

// IDFromContext 返回 ctx 里通过 WithID 保存的租户 ID。
// ctx 为 nil、没有租户 ID 或租户 ID 为空字符串时返回 false。
func IDFromContext(ctx context.Context) (string, bool) {
	if ctx == nil {
		return "", false
	}
	id, _ := ctx.Value(ctxKey{}).(string)
	return id, id != ""
}

// ValidID 判断 id 是否是合法的租户 ID：长度 1~64，只包含 A-Z、a-z、0-9、_ 和 -。
func ValidID(id string) bool {
	if id == "" || len(id) > maxIDLen {
		return false
	}
	for i := range len(id) {
		switch c := id[i]; {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9', c == '_', c == '-':
		default:
			return false
		}
	}
	return true
}
