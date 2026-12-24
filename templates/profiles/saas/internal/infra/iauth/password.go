package iauth

import (
	"fmt"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"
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

// HashPassword 用 bcrypt 算出密码的哈希，强度是 bcrypt.DefaultCost。
// 哈希里带着随机的盐，同一个密码每次算出来都不一样，验的时候用 CheckPassword。
// 密码超过 72 个字节时返回错；先用 PasswordProblem 检查过的密码不会遇到。
func HashPassword(plain string) (string, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(plain), bcrypt.DefaultCost)
	if err != nil {
		return "", fmt.Errorf("iauth: hash password: %w", err)
	}
	return string(hash), nil
}

// CheckPassword 验密码 plain 和哈希 hash 对不对得上，对上返回 true。
// hash 是空串或者不是 bcrypt 的哈希时返回 false，不会 panic。
// plain 超过 72 个字节时也返回 false：HashPassword 不收这么长的密码，它不可能是对的；
// 而 bcrypt 验的时候只看前 72 个字节，不拦的话，在一个 72 个字节的密码后面多写几个字也能验过。
func CheckPassword(hash, plain string) bool {
	if len(plain) > maxPasswordBytes {
		return false
	}
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(plain)) == nil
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
