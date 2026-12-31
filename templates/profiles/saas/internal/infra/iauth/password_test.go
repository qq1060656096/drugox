package iauth_test

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/bcrypt"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iauth"
)

// TestHashPassword 检查同一个密码哈希两次结果不一样、都能验过，错的密码验不过。
func TestHashPassword(t *testing.T) {
	const plain = "zhang-8888"

	h1, err := iauth.HashPassword(plain)
	require.NoError(t, err)
	h2, err := iauth.HashPassword(plain)
	require.NoError(t, err)

	assert.NotEqual(t, plain, h1, "hash must not be the plain password")
	assert.NotEqual(t, h1, h2, "two hashes of the same password must differ")
	assert.True(t, iauth.CheckPassword(h1, plain))
	assert.True(t, iauth.CheckPassword(h2, plain))

	assert.False(t, iauth.CheckPassword(h1, "zhang-8889"))
	assert.False(t, iauth.CheckPassword(h1, ""))
}

// TestPasswordInteroperability 用旧版 x/crypto 独立计算，检查两种实现能互读同一条记录。
// 参数直接按已发布的格式写，避免生产代码和测试同时改参数导致旧账号无法登录。
func TestPasswordInteroperability(t *testing.T) {
	const prefix = "$argon2id$v=19$m=12288,t=3,p=1$"
	enc := base64.RawStdEncoding.Strict()
	for _, plain := range []string{"test-password", "中文密码含有空格 和表情🚀", strings.Repeat("x", 72)} {
		salt := []byte("0123456789abcdef")
		want := argon2.IDKey([]byte(plain), salt, 3, 12288, 1, 32)
		old := prefix + enc.EncodeToString(salt) + "$" + enc.EncodeToString(want)
		require.True(t, iauth.CheckPassword(old, plain))
		require.False(t, iauth.CheckPassword(old, "another-password"))

		hash, err := iauth.HashPassword(plain)
		require.NoError(t, err)
		body, ok := strings.CutPrefix(hash, prefix)
		require.True(t, ok)
		saltText, keyText, ok := strings.Cut(body, "$")
		require.True(t, ok)
		salt, err = enc.DecodeString(saltText)
		require.NoError(t, err)
		require.Len(t, salt, 16)
		key := argon2.IDKey([]byte(plain), salt, 3, 12288, 1, 32)
		require.Equal(t, enc.EncodeToString(key), keyText)
	}
}

// TestHashPasswordTooLong 检查超过 72 个字节的密码算不出哈希，72 个字节的可以。
func TestHashPasswordTooLong(t *testing.T) {
	_, err := iauth.HashPassword(strings.Repeat("a", 73))
	assert.Error(t, err)

	hash, err := iauth.HashPassword(strings.Repeat("a", 72))
	require.NoError(t, err)
	assert.True(t, iauth.CheckPassword(hash, strings.Repeat("a", 72)))
	// 后面多写一个字，bcrypt 自己分不出来，CheckPassword 要拦住
	assert.False(t, iauth.CheckPassword(hash, strings.Repeat("a", 73)))
}

// TestCheckPasswordBadHash 检查空哈希、乱写的哈希都验不过，也不会 panic。
func TestCheckPasswordBadHash(t *testing.T) {
	for _, hash := range []string{
		"",
		"not-a-hash",
		"$2a$10$tooshort",
		strings.Repeat("x", 60),             // 长度够，但不是 $ 开头
		"$9a$10$" + strings.Repeat("a", 53), // 版本不认识
		"$2a$99$" + strings.Repeat("a", 53), // 强度不在范围里
		"$2a$xx$" + strings.Repeat("a", 53), // 强度不是数字
		"$2a$04$" + strings.Repeat("!", 53), // 盐里有不该有的字符
		"zhang-8888",                        // 明文当哈希
		"5e884898da28047151d0e56f8dc6292773603d0d6aabbdd62a11ef721d1542d8", // 别的算法的哈希
	} {
		assert.NotPanics(t, func() {
			assert.False(t, iauth.CheckPassword(hash, "zhang-8888"), "hash %q", hash)
		}, "hash %q", hash)
	}
}

// TestPasswordProblem 检查密码合不合格：先按字符数看够不够长，再按字节数看超没超。
func TestPasswordProblem(t *testing.T) {
	for _, tc := range []struct {
		name, plain, want string
	}{
		{"empty", "", iauth.PasswordTooShort},
		{"7 characters", "abcdefg", iauth.PasswordTooShort},
		{"8 characters", "abcdefgh", iauth.PasswordOK},
		{"7 Chinese characters, 21 bytes", "一二三四五六七", iauth.PasswordTooShort},
		{"8 Chinese characters, 24 bytes", "一二三四五六七八", iauth.PasswordOK},
		{"72 bytes", strings.Repeat("a", 72), iauth.PasswordOK},
		{"73 bytes", strings.Repeat("a", 73), iauth.PasswordTooLong},
		{"24 Chinese characters, 72 bytes", strings.Repeat("密", 24), iauth.PasswordOK},
		{"25 Chinese characters, 75 bytes", strings.Repeat("密", 25), iauth.PasswordTooLong},
	} {
		assert.Equal(t, tc.want, iauth.PasswordProblem(tc.plain), tc.name)
	}
}

// TestPasswordProblemValues 检查三个返回值的写法没有被改动。
func TestPasswordProblemValues(t *testing.T) {
	assert.Equal(t, "", iauth.PasswordOK)
	assert.Equal(t, "too_short", iauth.PasswordTooShort)
	assert.Equal(t, "too_long", iauth.PasswordTooLong)
}

// TestPasswordSlots 检查请求取消不会消耗名额，释放后其他请求可以继续。
func TestPasswordSlots(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	release, err := iauth.AcquirePasswordSlot(ctx)
	require.ErrorIs(t, err, context.Canceled)
	require.Nil(t, release)
	release, err = iauth.AcquirePasswordSlot(t.Context())
	require.NoError(t, err)
	release()
}

// TestPasswordFormats 检查旧账号仍能登录，新格式只接受约定的版本、参数和编码。
func TestPasswordFormats(t *testing.T) {
	plain := strings.Repeat("a", 72)
	old, err := bcrypt.GenerateFromPassword([]byte(plain), bcrypt.DefaultCost)
	require.NoError(t, err)
	require.True(t, iauth.CheckPassword(string(old), plain))
	require.False(t, iauth.CheckPassword(string(old), plain+"x"))
	require.False(t, iauth.CheckPassword(string(old), "wrong-password"))
	hash, err := iauth.HashPassword(plain)
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(hash, "$argon2id$v=19$m=12288,t=3,p=1$"))
	fields := strings.Split(hash, "$")
	require.Len(t, fields, 6)
	for _, bad := range []string{
		strings.Replace(hash, "v=19", "v=18", 1),
		strings.Replace(hash, "m=12288", "m=8192", 1),
		strings.Replace(hash, fields[4], "!", 1),
		strings.Replace(hash, fields[4], strings.Repeat("!", len(fields[4])), 1),
		hash[:len(hash)-1] + "!",
		hash[:len(hash)-1], hash + "$",
	} {
		require.False(t, iauth.CheckPassword(bad, plain))
	}
}
