package icontact

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// 手机号或邮箱的类型。取值和表 verification_code.contact_type、tenant_account.login_name_type 里的写法一致。
const (
	// Mobile 是手机号。
	Mobile int8 = 1
	// Email 是邮箱。
	Email int8 = 2
)

const (
	// mainlandCode 是大陆的区号：整理大陆手机号时去掉它，境外手机号不能以它开头。
	mainlandCode = "+86"
	// mainlandDigits 是大陆手机号的位数。
	mainlandDigits = 11
	// overseasMinDigits 是境外手机号 + 后面最少有几位数字，区号也算在里面。
	overseasMinDigits = 7
	// overseasMaxDigits 是境外手机号 + 后面最多有几位数字，区号也算在里面。
	overseasMaxDigits = 15
	// emailMaxChars 是邮箱最多有几个字符：库里存它的列最多放 128 个字符。
	emailMaxChars = 128
)

// ErrInvalid 表示手机号或邮箱不合格式，或者类型不认识。
var ErrInvalid = errors.New("icontact: invalid")

// Normalize 把 raw 整理成库里存的样子；不合格式时返回的错误用 errors.Is(err, ErrInvalid) 能认出来。
//
// contactType 是 Mobile 或 Email，是别的值也返回包着 ErrInvalid 的错误。怎么整理、整理后要是什么样：
//
//	大陆手机号  去掉空白和横线，开头有 +86 的去掉；要是 11 位数字，以 1 开头
//	境外手机号  去掉空白和横线；要是 + 开头，后面 7 到 15 位数字，不是 +86 开头
//	邮箱        去掉首尾空白，转成小写；要有且只有一个 @，两边都不空，中间没有空白，不超过 128 个字符
//
// 类型和内容对不上也是错：类型是 Mobile，内容里有 @。
// 错误的文字里写明是哪一种不对，给看日志的人用；里面不带 raw，手机号和邮箱不会跟着错误进日志。
func Normalize(contactType int8, raw string) (string, error) {
	switch contactType {
	case Mobile:
		return normalizeMobile(raw)
	case Email:
		return normalizeEmail(raw)
	}
	return "", fmt.Errorf("%w: unknown contact type %d", ErrInvalid, contactType)
}

// IsOverseas 报告整理过的手机号是不是境外的：以 + 开头就是。
func IsOverseas(normalized string) bool {
	return strings.HasPrefix(normalized, "+")
}

// normalizeMobile 整理并检查手机号。
func normalizeMobile(raw string) (string, error) {
	// 去掉空白和横线
	s := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || r == '-' {
			return -1
		}
		return r
	}, raw)
	if strings.Contains(s, "@") {
		return "", fmt.Errorf("%w: mobile number contains @", ErrInvalid)
	}
	// +86 开头的只能是大陆手机号，不会再当成境外的
	if rest, ok := strings.CutPrefix(s, mainlandCode); ok {
		if !isMainland(rest) {
			return "", fmt.Errorf("%w: mobile number after %s must be %d digits starting with 1", ErrInvalid, mainlandCode, mainlandDigits)
		}
		return rest, nil
	}
	if digits, ok := strings.CutPrefix(s, "+"); ok {
		if n := len(digits); n < overseasMinDigits || n > overseasMaxDigits || !isDigits(digits) {
			return "", fmt.Errorf("%w: overseas mobile number must be + followed by %d to %d digits", ErrInvalid, overseasMinDigits, overseasMaxDigits)
		}
		return s, nil
	}
	if !isMainland(s) {
		return "", fmt.Errorf("%w: mobile number must be %d digits starting with 1", ErrInvalid, mainlandDigits)
	}
	return s, nil
}

// normalizeEmail 整理并检查邮箱。
func normalizeEmail(raw string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if strings.Count(s, "@") != 1 {
		return "", fmt.Errorf("%w: email must have exactly one @", ErrInvalid)
	}
	if strings.HasPrefix(s, "@") || strings.HasSuffix(s, "@") {
		return "", fmt.Errorf("%w: email has nothing before or after @", ErrInvalid)
	}
	// 首尾的空白上面已经去掉，还有就是在中间
	if strings.ContainsFunc(s, unicode.IsSpace) {
		return "", fmt.Errorf("%w: email contains whitespace", ErrInvalid)
	}
	if utf8.RuneCountInString(s) > emailMaxChars {
		return "", fmt.Errorf("%w: email is longer than %d characters", ErrInvalid, emailMaxChars)
	}
	return s, nil
}

// isMainland 报告 s 是不是大陆手机号整理后的样子：11 位数字，以 1 开头。
func isMainland(s string) bool {
	return len(s) == mainlandDigits && s[0] == '1' && isDigits(s)
}

// isDigits 报告 s 是不是只由数字 0 到 9 组成，空串也算；全角数字、别的文字里的数字不算。
func isDigits(s string) bool {
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
