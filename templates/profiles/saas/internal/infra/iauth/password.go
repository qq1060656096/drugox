package iauth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"runtime"
	"runtime/debug"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/bcrypt"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/ilimit"
)

// PasswordProblem 的返回值。
const (
	PasswordOK       = ""          // 合格
	PasswordTooShort = "too_short" // 不到 8 个字符
	PasswordTooLong  = "too_long"  // 超过 72 个字节
)

// 密码长短的界线。
const (
	// minPasswordChars 是密码最少几个字符，按字符数算，一个汉字算一个。
	minPasswordChars = 8
	// maxPasswordBytes 是密码最多几个字节：bcrypt 最多只认 72 个字节。
	maxPasswordBytes = 72
)

// 新密码采用 Argon2id。参数固定在代码中，不能按数据库里的数字分配内存。
// 每次计算分配 12 MiB，单个进程最多同时计算 16 个，另受 CPU 和 Go 内存软上限约束。
const (
	passwordMemoryKiB = 12 * 1024
	passwordTime      = 3
	passwordThreads   = 1
	saltBytes         = 16
	keyBytes          = 32
)

var (
	passwordPrefix   = fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$", argon2.Version, passwordMemoryKiB, passwordTime, passwordThreads)
	passwordEncoding = base64.RawStdEncoding.Strict()
	passwordSlots    = ilimit.New(passwordConcurrency())
	passwordRequests = ilimit.New(2 * cap(passwordSlots))
	passwordWrites   = ilimit.New(passwordWriteLimit(cap(passwordSlots)))
)

// passwordIDKey 只在包初始化时选择实现。注册、员工创建和登录共用相同参数和格式。
var passwordIDKey = argon2.IDKey

func passwordKey(plain string, salt []byte) []byte {
	return passwordIDKey([]byte(plain), salt, passwordTime, passwordMemoryKiB, passwordThreads, keyBytes)
}

// passwordWriteLimit 只限制注册和创建员工。SQLite 公共库默认只有一个连接，
// 最多多放行四个请求，避免核验验证码的查询长时间排在注册事务后面。小实例最多多放行一批。
func passwordWriteLimit(workers int) int {
	return workers + min(workers, 4)
}

// passwordConcurrency 只读启动时的内存软上限，最多拿四分之一给密码计算，至少允许一次。
func passwordConcurrency() int {
	byMemory := debug.SetMemoryLimit(-1) / (4 * passwordMemoryKiB * 1024)
	return min(runtime.GOMAXPROCS(0), int(min(16, max(1, byMemory))))
}

// AcquireLoginRequest 申请密码登录请求名额。允许一批请求查库或保存凭证，
// 同时另一批计算密码。两批共用原来的计算上限，排队时不持有数据库连接。
func AcquireLoginRequest(ctx context.Context) (func(), error) {
	return passwordRequests.Acquire(ctx)
}

// AcquirePasswordRequest 为注册和创建员工申请名额。先限制多次写入的请求，
// 再加入与登录共用的队列，避免等待写入名额的请求占满登录队列。
func AcquirePasswordRequest(ctx context.Context) (func(), error) {
	writeDone, err := passwordWrites.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	done, err := passwordRequests.Acquire(ctx)
	if err != nil {
		writeDone()
		return nil, err
	}
	return func() {
		done()
		writeDone()
	}, nil
}

// AcquirePasswordSlot 只为一次密码计算申请名额。计算结束立即归还。
func AcquirePasswordSlot(ctx context.Context) (func(), error) {
	return passwordSlots.Acquire(ctx)
}

// HashPasswordContext 排队计算密码哈希，等待期间可以取消。不在拿到名额前生成盐或分配工作内存。
func HashPasswordContext(ctx context.Context, plain string) (string, error) {
	release, err := AcquirePasswordSlot(ctx)
	if err != nil {
		return "", err
	}
	defer release()
	hash, err := HashPassword(plain)
	if err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return hash, nil
}

// CheckPasswordContext 与注册共用计算名额，不存在的账号也要用假哈希走一遍。
func CheckPasswordContext(ctx context.Context, hash, plain string) (bool, error) {
	release, err := AcquirePasswordSlot(ctx)
	if err != nil {
		return false, err
	}
	defer release()
	matched := CheckPassword(hash, plain)
	if err := ctx.Err(); err != nil {
		return false, err
	}
	return matched, nil
}

// HashPassword 使用随机盐和 Argon2id，返回带版本和参数的 PHC 字符串。
// 与旧账号保持相同的 72 字节上限。
func HashPassword(plain string) (string, error) {
	if len(plain) > maxPasswordBytes {
		return "", fmt.Errorf("iauth: hash password: %w", bcrypt.ErrPasswordTooLong)
	}
	salt := make([]byte, saltBytes)
	rand.Read(salt)
	key := passwordKey(plain, salt)
	return passwordPrefix + passwordEncoding.EncodeToString(salt) + "$" + passwordEncoding.EncodeToString(key), nil
}

// CheckPassword 校验新格式或旧版 bcrypt 密码。格式不支持或密码超过 72 个字节时返回 false。
func CheckPassword(hash, plain string) bool {
	if len(plain) > maxPasswordBytes {
		return false
	}
	if strings.HasPrefix(hash, "$2") {
		return bcrypt.CompareHashAndPassword([]byte(hash), []byte(plain)) == nil
	}
	body, ok := strings.CutPrefix(hash, passwordPrefix)
	if !ok {
		return false
	}
	saltText, keyText, ok := strings.Cut(body, "$")
	if !ok || len(saltText) != passwordEncoding.EncodedLen(saltBytes) || len(keyText) != passwordEncoding.EncodedLen(keyBytes) {
		return false
	}
	salt, err := passwordEncoding.DecodeString(saltText)
	if err != nil || len(salt) != saltBytes {
		return false
	}
	key, err := passwordEncoding.DecodeString(keyText)
	if err != nil || len(key) != keyBytes {
		return false
	}
	got := passwordKey(plain, salt)
	return subtle.ConstantTimeCompare(got, key) == 1
}

// PasswordProblem 检查密码合不合格，合格返回 PasswordOK，不合格返回是哪一种。
// 先看长短：不到 8 个字符返回 PasswordTooShort，按字符数算，一个汉字算一个；
// 再看字节数：超过 72 个字节返回 PasswordTooLong。
func PasswordProblem(plain string) string {
	if utf8.RuneCountInString(plain) < minPasswordChars {
		return PasswordTooShort
	}
	if len(plain) > maxPasswordBytes {
		return PasswordTooLong
	}
	return PasswordOK
}
