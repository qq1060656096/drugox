package iauth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
)

// refreshTokenBytes 是 refresh token 的原文用几个随机字节。
const refreshTokenBytes = 32

// NewRefreshToken 生成一个 refresh token，返回原文 plain 和它的哈希 hash。
// 原文是 32 个随机字节按 base64 的 URL 写法编码，不带填充，43 个字符，只交给调用方一次；
// 库里只存哈希，hash 就是 HashRefreshToken(plain)。
func NewRefreshToken() (plain string, hash string) {
	b := make([]byte, refreshTokenBytes)
	// rand.Read 从不返回错：真取不到随机数时程序直接崩溃，不会拿到一个猜得出来的 token
	_, _ = rand.Read(b)
	plain = base64.RawURLEncoding.EncodeToString(b)
	return plain, HashRefreshToken(plain)
}

// HashRefreshToken 算出 refresh token 原文的哈希：SHA-256，十六进制小写，64 个字符。
// 库里存的、拿来查的都是它。
func HashRefreshToken(plain string) string {
	sum := sha256.Sum256([]byte(plain))
	return hex.EncodeToString(sum[:])
}
