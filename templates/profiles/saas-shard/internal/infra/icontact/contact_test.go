package icontact_test

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/infra/icontact"
)

// TestNormalize 检查手机号、邮箱整理出来的样子，以及不合格式、类型不认识时返回的错误认得出 ErrInvalid。
func TestNormalize(t *testing.T) {
	const domain = "@example.com"
	email128 := strings.Repeat("a", 128-len(domain)) + domain // 总长 128，刚好不超
	email129 := strings.Repeat("a", 129-len(domain)) + domain // 总长 129，多 1 个字符
	cjk128 := strings.Repeat("王", 128-len(domain)) + domain   // 128 个字符，360 个字节：长度按字符算
	cjk129 := strings.Repeat("王", 129-len(domain)) + domain   // 129 个字符
	require.Len(t, email128, 128)
	require.Len(t, email129, 129)
	require.Equal(t, 128, utf8.RuneCountInString(cjk128))
	require.Equal(t, 129, utf8.RuneCountInString(cjk129))

	for _, tc := range []struct {
		name        string
		contactType int8
		raw         string
		want        string // 整理后的样子，wantErr 是 true 时不看
		wantErr     bool
	}{
		// 大陆手机号
		{"mainland with spaces", icontact.Mobile, "138 0000 0000", "13800000000", false},
		{"mainland with +86 and hyphens", icontact.Mobile, "+86 138-0000-0000", "13800000000", false},
		{"mainland already normalized", icontact.Mobile, "13800000000", "13800000000", false},
		{"mainland surrounded by tab and newline", icontact.Mobile, "\t138 0000 0000\n", "13800000000", false},
		{"11 digits not starting with 1", icontact.Mobile, "23800000000", "", true},
		{"only 10 digits", icontact.Mobile, "1380000000", "", true},
		{"11 characters ending with a letter", icontact.Mobile, "1380000000a", "", true},
		{"+86 with a trailing letter", icontact.Mobile, "+8613800000000a", "", true},
		{"+86 with too few digits", icontact.Mobile, "+8612345678", "", true},
		{"+86 with 11 digits not starting with 1", icontact.Mobile, "+8623800000000", "", true},
		{"mobile is empty", icontact.Mobile, "", "", true},
		{"mobile is only spaces", icontact.Mobile, "   ", "", true},
		{"mobile type with an email", icontact.Mobile, "wang@example.com", "", true},

		// 境外手机号
		{"overseas with spaces", icontact.Mobile, "+44 7911 123456", "+447911123456", false},
		{"overseas without +", icontact.Mobile, "447911123456", "", true},
		{"overseas with 7 digits", icontact.Mobile, "+1234567", "+1234567", false},
		{"overseas with 6 digits", icontact.Mobile, "+123456", "", true},
		{"overseas with 15 digits", icontact.Mobile, "+123456789012345", "+123456789012345", false},
		{"overseas with 16 digits", icontact.Mobile, "+1234567890123456", "", true},
		{"overseas with a letter", icontact.Mobile, "+44 7911 12345a", "", true},
		{"only a +", icontact.Mobile, "+", "", true},

		// 邮箱
		{"email with a leading space and upper case", icontact.Email, " Wang@Example.com", "wang@example.com", false},
		{"email surrounded by whitespace", icontact.Email, "  Wang@Example.COM\n", "wang@example.com", false},
		{"email with two @", icontact.Email, "wang@@example.com", "", true},
		{"email with nothing before @", icontact.Email, "@example.com", "", true},
		{"email with nothing after @", icontact.Email, "wang@", "", true},
		{"email is only an @", icontact.Email, "@", "", true},
		{"email without @", icontact.Email, "wang.example.com", "", true},
		{"email with a space before @", icontact.Email, "wa ng@example.com", "", true},
		{"email with a space after @", icontact.Email, "wang@ example.com", "", true},
		{"email is empty", icontact.Email, "", "", true},
		{"email type with a mobile number", icontact.Email, "13800000000", "", true},
		{"email with 128 characters", icontact.Email, email128, email128, false},
		{"email with 129 characters", icontact.Email, email129, "", true},
		{"email with 128 characters including CJK", icontact.Email, cjk128, cjk128, false},
		{"email with 129 characters including CJK", icontact.Email, cjk129, "", true},

		// 类型不认识
		{"contact type 3", 3, "13800000000", "", true},
		{"contact type 0", 0, "13800000000", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := icontact.Normalize(tc.contactType, tc.raw)
			if tc.wantErr {
				require.ErrorIs(t, err, icontact.ErrInvalid)
				assert.Empty(t, got)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

// TestNormalizeErrorOmitsContact 检查每一种错误的文字里都没有原来的号码，免得手机号、邮箱跟着错误进日志：
// 填的样子、去掉空白和横线的样子、其中一段都不能有。
func TestNormalizeErrorOmitsContact(t *testing.T) {
	long := strings.Repeat("a", 128) + "@example.com"
	for _, tc := range []struct {
		name        string
		contactType int8
		raw         string
		part        string // 号码里能认出人的一段
	}{
		{"mainland", icontact.Mobile, "138-0000-000a", "0000"},
		{"mainland with +86", icontact.Mobile, "+86 238 0000 0000", "0000"},
		{"overseas", icontact.Mobile, "+44 7911 12345a", "7911"},
		{"mobile type with an email", icontact.Mobile, "wang@example.com", "wang"},
		{"email with two @", icontact.Email, "wang@@example.com", "wang"},
		{"email with nothing before @", icontact.Email, "@example.com", "example"},
		{"email with nothing after @", icontact.Email, "wang@", "wang"},
		{"email with whitespace", icontact.Email, "wa ng@example.com", "example"},
		{"email too long", icontact.Email, long, "example"},
		{"email type with a mobile number", icontact.Email, "13800000000", "0000"},
		{"unknown contact type", 3, "13800000000", "0000"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := icontact.Normalize(tc.contactType, tc.raw)
			require.ErrorIs(t, err, icontact.ErrInvalid)
			assert.NotContains(t, err.Error(), tc.raw)
			assert.NotContains(t, err.Error(), strings.NewReplacer(" ", "", "-", "").Replace(tc.raw))
			assert.NotContains(t, err.Error(), tc.part)
		})
	}
}

// TestIsOverseas 检查只有 + 开头的才算境外手机号。
func TestIsOverseas(t *testing.T) {
	assert.True(t, icontact.IsOverseas("+447911123456"))
	assert.False(t, icontact.IsOverseas("13800000000"))
	assert.False(t, icontact.IsOverseas("wang@example.com"))
	assert.False(t, icontact.IsOverseas(""))
}
