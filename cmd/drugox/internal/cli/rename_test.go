package cli

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/profiles"
)

func TestCamelAndPlural(t *testing.T) {
	tests := []struct {
		name   string
		camel  string
		plural string
	}{
		{name: "article", camel: "Article", plural: "articles"},
		{name: "order_item", camel: "OrderItem", plural: "order_items"},
		{name: "category", camel: "Category", plural: "categories"},
		{name: "product_category", camel: "ProductCategory", plural: "product_categories"},
		{name: "day", camel: "Day", plural: "days"},
		{name: "key", camel: "Key", plural: "keys"},
		{name: "status", camel: "Status", plural: "statuses"},
		{name: "box", camel: "Box", plural: "boxes"},
		{name: "quiz", camel: "Quiz", plural: "quizes"},
		{name: "match", camel: "Match", plural: "matches"},
		{name: "dish", camel: "Dish", plural: "dishes"},
		{name: "hello", camel: "Hello", plural: "hellos"},
		{name: "item2", camel: "Item2", plural: "item2s"},
		{name: "order_2", camel: "Order2", plural: "order_2s"},
		{name: "y", camel: "Y", plural: "ys"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.camel, camel(tt.name))
			assert.Equal(t, tt.plural, plural(tt.name))
		})
	}
}

func TestCheckModuleName(t *testing.T) {
	tests := []struct {
		name    string
		wantErr string
	}{
		{name: "order_item"},
		{name: "article2"},
		{name: "a"},
		{name: "", wantErr: "invalid name"},
		{name: "OrderItem", wantErr: "invalid name"},
		{name: "order-item", wantErr: "invalid name"},
		{name: "2order", wantErr: "invalid name"},
		{name: "_order", wantErr: "invalid name"},
		{name: "order_", wantErr: "invalid name"},
		{name: "order__item", wantErr: "invalid name"},
		{name: "type", wantErr: "Go keyword"},
		{name: "func", wantErr: "Go keyword"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkModuleName(t.Context(), tt.name)
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tt.wantErr)
		})
	}
}

func TestCheckProjectNameAndModulePath(t *testing.T) {
	tests := []struct {
		value   string
		check   func(context.Context, string) error
		wantErr bool
	}{
		{value: "myshop", check: checkProjectName},
		{value: "my-shop_2", check: checkProjectName},
		{value: "MyShop", check: checkProjectName, wantErr: true},
		{value: "-shop", check: checkProjectName, wantErr: true},
		{value: "my.shop", check: checkProjectName, wantErr: true},
		{value: "", check: checkProjectName, wantErr: true},

		{value: "myshop", check: checkModulePath},
		{value: "example.com/demo", check: checkModulePath},
		{value: "github.com/Acme/my-shop_v2/v2", check: checkModulePath},
		{value: "", check: checkModulePath, wantErr: true},
		{value: "/tmp/demo", check: checkModulePath, wantErr: true},
		{value: "../demo", check: checkModulePath, wantErr: true},
		{value: "example.com//demo", check: checkModulePath, wantErr: true},
		{value: "example.com/demo/", check: checkModulePath, wantErr: true},
		{value: "example.com/my demo", check: checkModulePath, wantErr: true},
		{value: "example.com/demo.", check: checkModulePath, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.value, func(t *testing.T) {
			err := tt.check(t.Context(), tt.value)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestProjectPairs(t *testing.T) {
	p := profiles.Profile{Name: "standard"}
	r := strings.NewReplacer(projectPairs(p, "example.com/my-shop", "my-shop")...)
	tests := []struct {
		in   string
		want string
	}{
		{
			in:   `"github.com/qq1060656096/drugox/profiles/standard/internal/module/article"`,
			want: `"example.com/my-shop/internal/module/article"`,
		},
		{in: `"github.com/qq1060656096/drugox/app"`, want: `"github.com/qq1060656096/drugox/app"`},
		{in: `"github.com/qq1060656096/drugox/profiles/hello/x"`, want: `"github.com/qq1060656096/drugox/profiles/hello/x"`},
		{in: "APP_NAME := drugox-standard", want: "APP_NAME := my-shop"},
		{in: `prefix: "${CACHE_PREFIX:-drugox-standard}"`, want: `prefix: "${CACHE_PREFIX:-my-shop}"`},
		{in: "tcp(mysql:3306)/drugox_standard?parseTime=true", want: "tcp(mysql:3306)/my_shop?parseTime=true"},
		{in: `"drugox_standard_test_" + x`, want: `"my_shop_test_" + x`},
		{in: "# drugox-hello", want: "# drugox-hello"},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			assert.Equal(t, tt.want, r.Replace(tt.in))
		})
	}
}

func TestFormsPairs(t *testing.T) {
	tests := []struct {
		name string
		from forms
		to   forms
		in   string
		want string
	}{
		{
			name: "article to order_item",
			from: forms{"article", "articles"},
			to:   forms{"order_item", "order_items"},
			in:   `package article; func (Article) TableName() string { return "articles" }; ListArticles; r.Get("/articles/{id}"); "article:" + id`,
			want: `package order_item; func (OrderItem) TableName() string { return "order_items" }; ListOrderItems; r.Get("/order_items/{id}"); "order_item:" + id`,
		},
		{
			name: "plural does not start with singular",
			from: forms{"category", "categories"},
			to:   forms{"person", "people"},
			in:   "Category categories CATEGORY",
			want: "Person people CATEGORY",
		},
		{
			name: "hello to greeting",
			from: forms{"hello", "hellos"},
			to:   forms{"greeting", "greetings"},
			in:   `func handleHello(); r.Get("/hello"); mlang.T(ctx, "Hello, {{.Name}}!")`,
			want: `func handleGreeting(); r.Get("/greeting"); mlang.T(ctx, "Greeting, {{.Name}}!")`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, strings.NewReplacer(tt.from.pairs(tt.to)...).Replace(tt.in))
		})
	}
}

func TestAppName(t *testing.T) {
	tests := []struct{ modulePath, want string }{
		{"example.com/demo", "demo"},
		{"github.com/acme/My-Shop", "my-shop"},
		{"myapp", "myapp"},
		{"example.com/shop.api", "shop-api"},
	}
	for _, tt := range tests {
		t.Run(tt.modulePath, func(t *testing.T) {
			assert.Equal(t, tt.want, appName(tt.modulePath))
		})
	}
}
