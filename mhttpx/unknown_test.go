package mhttpx

import (
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// unknownAddress、unknownItem、unknownBase、unknownOrder 是查找未知字段的测试用的类型。
type unknownAddress struct {
	City string `json:"city"`
}

type unknownItem struct {
	SKU string `json:"sku"`
}

type unknownBase struct {
	ID   int            `json:"id"`
	Meta unknownAddress `json:"meta"`
}

type unknownOrder struct {
	unknownBase
	Name     string                    `json:"name"`
	Shipping unknownAddress            `json:"shipping_address"`
	Billing  *unknownAddress           `json:"billing"`
	Items    []unknownItem             `json:"items"`
	Grid     [][]unknownItem           `json:"grid"`
	ByCode   map[string]unknownAddress `json:"by_code"`
	At       time.Time                 `json:"at"`
	Any      any                       `json:"any"`
	Skipped  string                    `json:"-"`
	Plain    string
}

func TestUnknownFieldPath(t *testing.T) {
	tests := []struct {
		name, body, leaf, want string
	}{
		{"top level", `{"name":"a","extra":1}`, "extra", "extra"},
		{"nested", `{"shipping_address":{"city":"x","town":"y"}}`, "town", "shipping_address.town"},
		{"pointer", `{"billing":{"zip":1}}`, "zip", "billing.zip"},
		{"slice element", `{"items":[{"sku":"a"},{"qty":1}]}`, "qty", "items[1].qty"},
		{"nested slice", `{"grid":[[],[{},{"qty":1}]]}`, "qty", "grid[1][1].qty"},
		{"map value", `{"by_code":{"cn":{"zip":1}}}`, "zip", "by_code[cn].zip"},
		{"embedded struct", `{"id":1,"meta":{"zip":1}}`, "zip", "meta.zip"},
		{"case insensitive key", `{"Shipping_Address":{"town":1}}`, "town", "Shipping_Address.town"},
		{"field name without tag", `{"plain":"a","x":1}`, "x", "x"},
		{"tag dash", `{"Skipped":"a"}`, "Skipped", "Skipped"},
		{"skips values of known fields", `{"any":{"town":1},"at":"2026-01-01T00:00:00Z","x":1}`, "x", "x"},
		{"leaf differs", `{"extra":1}`, "other", ""},
		{"not found", `{"name":"a"}`, "x", ""},
		{"invalid json", `{"name":`, "name", ""},
	}
	typ := reflect.TypeFor[*unknownOrder]()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, unknownFieldPath([]byte(tt.body), typ, tt.leaf))
		})
	}
}
