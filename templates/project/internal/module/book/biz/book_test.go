package biz

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestNormalizeISBN 检查去掉空格和连字符后同一本书的不同写法相同。
func TestNormalizeISBN(t *testing.T) {
	assert.Equal(t, "9780132350884", NormalizeISBN("978-0-13-235088-4"))
	assert.Equal(t, "9780132350884", NormalizeISBN(" 978 0132 350884 "))
	assert.Equal(t, "invalid", NormalizeISBN("invalid"))
}

// TestValidISBN 检查 ISBN-13 的长度、数字和校验码。
func TestValidISBN(t *testing.T) {
	for isbn, want := range map[string]bool{
		"9780132350884": true,
		"9780134190440": true,
		"9780132350885": false, // 校验码不对
		"978013235088":  false, // 12 位
		"97801323508X4": false,
		"invalid":       false,
		"":              false,
	} {
		assert.Equal(t, want, ValidISBN(isbn), isbn)
	}
}
