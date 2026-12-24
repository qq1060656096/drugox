package iauth_test

import (
	"encoding/base64"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/infra/iauth"
)

// hexHash 是哈希该有的样子：64 个小写十六进制字符。
var hexHash = regexp.MustCompile(`^[0-9a-f]{64}$`)

// TestNewRefreshToken 检查生成两次不一样，原文是 32 个字节的 base64 URL 写法、不带填充，哈希是原文算出来的。
func TestNewRefreshToken(t *testing.T) {
	plain1, hash1 := iauth.NewRefreshToken()
	plain2, hash2 := iauth.NewRefreshToken()

	assert.NotEqual(t, plain1, plain2)
	assert.NotEqual(t, hash1, hash2)

	for _, tc := range []struct{ plain, hash string }{
		{plain1, hash1},
		{plain2, hash2},
	} {
		assert.Len(t, tc.plain, 43)
		raw, err := base64.RawURLEncoding.DecodeString(tc.plain)
		require.NoError(t, err)
		assert.Len(t, raw, 32)

		assert.Regexp(t, hexHash, tc.hash)
		assert.Equal(t, iauth.HashRefreshToken(tc.plain), tc.hash)
		assert.NotEqual(t, tc.plain, tc.hash)
	}
}

// TestHashRefreshToken 检查哈希是 64 个小写十六进制字符，同一个原文哈希两次一样，不同的原文不一样。
func TestHashRefreshToken(t *testing.T) {
	for _, plain := range []string{"", "abc", "不是 ASCII 的原文"} {
		hash := iauth.HashRefreshToken(plain)
		assert.Regexp(t, hexHash, hash, "plain %q", plain)
		assert.Equal(t, hash, iauth.HashRefreshToken(plain), "plain %q", plain)
	}
	assert.NotEqual(t, iauth.HashRefreshToken("abc"), iauth.HashRefreshToken("abd"))

	// SHA-256 公开的标准例子：abc
	assert.Equal(t, "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad", iauth.HashRefreshToken("abc"))
}
