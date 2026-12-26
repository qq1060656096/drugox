package cli

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
			assert.Equal(t, strings.ToLower(tt.camel[:1])+tt.camel[1:], lowerCamel(tt.name))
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
		{name: strings.Repeat("a", 64)},
		{name: strings.Repeat("a", 65), wantErr: "at most 64 characters"},
		{name: "queue", wantErr: "used by the app"},
		{name: "cache", wantErr: "used by the app"},
		{name: "migrate", wantErr: "used by the app"},
		{name: "serve", wantErr: "used by the app"},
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

func TestCheckNewModuleName(t *testing.T) {
	tests := []struct {
		name  string
		check func(context.Context, string) error
		ok    bool
	}{
		{name: "vendor", check: checkNewModuleDir},
		{name: "internal", check: checkNewModuleDir},
		{name: "testdata", check: checkNewModuleDir},
		{name: "main", check: checkNewModuleDir},
		{name: "init", check: checkNewModuleDir},
		{name: "migrations", check: checkNewModuleDir},
		{name: "true", check: checkNewModuleDir},
		{name: "vendors", check: checkNewModuleDir, ok: true},
		{name: "main_order", check: checkNewModuleDir, ok: true},

		{name: "ab_test", check: checkGoFileName},
		{name: "app_ios", check: checkGoFileName},
		{name: "config_linux", check: checkGoFileName},
		{name: "report_wasm", check: checkGoFileName},
		{name: "tool_windows_arm64", check: checkGoFileName},
		{name: "test", check: checkGoFileName, ok: true},
		{name: "linux", check: checkGoFileName, ok: true},
		{name: "ios_app", check: checkGoFileName, ok: true},
		{name: "unix_time", check: checkGoFileName, ok: true},
		{name: "order_item", check: checkGoFileName, ok: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.check(t.Context(), tt.name)
			if tt.ok {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, `invalid name "`+tt.name+`"`)
		})
	}
}

func TestCheckTableName(t *testing.T) {
	tests := []struct {
		db, table string
		ok        bool
	}{
		{db: "mysql", table: "groups"},
		{db: "mysql", table: "lines"},
		{db: "mysql", table: "order"},
		{db: "sqlite", table: "values"},
		{db: "sqlserver", table: "offsets"},
		{db: "oracle", table: "rows"},
		{db: "postgres", table: "user"},
		{db: "postgres", table: "groups", ok: true},
		{db: "sqlite", table: "groups", ok: true},
		{db: "mysql", table: "products", ok: true},
	}
	for _, tt := range tests {
		t.Run(tt.db+" "+tt.table, func(t *testing.T) {
			err := checkTableName(t.Context(), tt.db, tt.table)
			if tt.ok {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, `the table would be named "`+tt.table+`", which is a reserved word in `+dbNames[tt.db])
		})
	}
	// 每种能选的数据库都有名单
	for _, db := range dbChoices {
		require.NotEmpty(t, reservedTableWords[db], db)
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
		{value: "vendor", check: checkModulePath, wantErr: true},
		{value: "example.com/vendor/demo", check: checkModulePath, wantErr: true},
		{value: "example.com/vendors", check: checkModulePath},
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
			name: "product to order_item",
			from: forms{"product", "products"},
			to:   forms{"order_item", "order_items"},
			in:   `ProductRepo; NewProductUsecase; productRepo; productsByID; "/products/{id}"; "product:" + id; products; product.Module()`,
			want: `OrderItemRepo; NewOrderItemUsecase; orderItemRepo; orderItemsByID; "/order_items/{id}"; "order_item:" + id; order_items; order_item.Module()`,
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
