package cli

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mainSrc 是测试用的 main.go：import 块、一个 app.Options 和 Modules 字面量 modules。
func mainSrc(modules string) string {
	return `package main

import (
	"os"

	"github.com/qq1060656096/drugox/app"
)

// options 返回应用的选项。
func options() app.Options {
	return app.Options{
		Modules: []app.Module{` + modules + `},
	}
}

func main() { os.Exit(app.Main(options())) }
`
}

func TestRegister(t *testing.T) {
	product := registration{Import: "example.com/demo/internal/module/product", Expr: "product.Module()"}
	order := registration{Import: "example.com/demo/internal/module/order_item", Expr: "order_item.Module()"}

	t.Run("empty modules", func(t *testing.T) {
		got, err := register([]byte(mainSrc("")), []registration{product})
		require.NoError(t, err)
		assert.Contains(t, string(got), "\t\"example.com/demo/internal/module/product\"\n\t\"github.com/qq1060656096/drugox/app\"\n)", "imports stay sorted")
		assert.Contains(t, string(got), "Modules: []app.Module{\n\t\t\tproduct.Module(),\n\t\t},")
		assert.Contains(t, string(got), "// options 返回应用的选项。", "comments are kept")
	})
	t.Run("twice in a row", func(t *testing.T) {
		once, err := register([]byte(mainSrc("")), []registration{product})
		require.NoError(t, err)
		twice, err := register(once, []registration{order})
		require.NoError(t, err)
		assert.Contains(t, string(twice), "Modules: []app.Module{\n\t\t\tproduct.Module(),\n\t\t\torder_item.Module(),\n\t\t},", "no blank line between the elements")
	})
	t.Run("several at once, after elements on one line", func(t *testing.T) {
		got, err := register([]byte(mainSrc("book.Module()")), []registration{product, order})
		require.NoError(t, err)
		assert.Contains(t, string(got), "book.Module(),\n\t\t\tproduct.Module(),\n\t\t\torder_item.Module(),\n")
	})
	t.Run("hook arguments", func(t *testing.T) {
		got, err := register([]byte(mainSrc("")), []registration{
			{Import: "example.com/demo/internal/module/lending", Expr: "lending.Module(notice.ReturnHook)"},
			{Import: "example.com/demo/internal/module/notice", Expr: "notice.Module()"},
		})
		require.NoError(t, err)
		assert.Contains(t, string(got), "lending.Module(notice.ReturnHook),\n\t\t\tnotice.Module(),")
	})
	t.Run("single import line", func(t *testing.T) {
		src := "package main\n\nimport \"github.com/qq1060656096/drugox/app\"\n\nvar o = app.Options{Modules: []app.Module{}}\n"
		got, err := register([]byte(src), []registration{product})
		require.NoError(t, err)
		assert.Contains(t, string(got), "import \"github.com/qq1060656096/drugox/app\"\n\nimport (\n\t\"example.com/demo/internal/module/product\"\n)")
		assert.Contains(t, string(got), "product.Module(),")
	})
	t.Run("app imported with another name", func(t *testing.T) {
		src := "package main\n\nimport drugoxapp \"github.com/qq1060656096/drugox/app\"\n\nvar o = drugoxapp.Options{Modules: []drugoxapp.Module{}}\n"
		got, err := register([]byte(src), []registration{product})
		require.NoError(t, err)
		assert.Contains(t, string(got), "product.Module(),")
	})
}

func TestRegisterErrors(t *testing.T) {
	product := registration{Import: "example.com/demo/internal/module/product", Expr: "product.Module()"}
	tests := []struct {
		name string
		src  string
		want string
	}{
		{name: "syntax error", src: "package main\nfunc {", want: "expected"},
		{name: "app not imported", src: "package main\n\nimport \"os\"\n\nvar _ = os.Args\n", want: "github.com/qq1060656096/drugox/app is not imported by name"},
		{name: "app imported as _", src: "package main\n\nimport _ \"github.com/qq1060656096/drugox/app\"\n", want: "is not imported by name"},
		{name: "no Modules", src: "package main\n\nimport \"github.com/qq1060656096/drugox/app\"\n\nvar o = app.Options{}\n", want: "no Modules: []app.Module{...} in app.Options"},
		{name: "Modules is not a literal", src: "package main\n\nimport \"github.com/qq1060656096/drugox/app\"\n\nvar m []app.Module\nvar o = app.Options{Modules: m}\n", want: "no Modules"},
		{name: "positional options", src: "package main\n\nimport \"github.com/qq1060656096/drugox/app\"\n\nvar o = app.Options{nil}\n", want: "no Modules"},
		{
			name: "two options",
			src:  "package main\n\nimport \"github.com/qq1060656096/drugox/app\"\n\nvar a = app.Options{Modules: []app.Module{}}\nvar b = app.Options{Modules: []app.Module{}}\n",
			want: "2 app.Options with Modules",
		},
		{name: "already imported", src: strings.Replace(mainSrc(""), "\t\"os\"\n", "\t\"os\"\n\t_ \"example.com/demo/internal/module/product\"\n", 1), want: "example.com/demo/internal/module/product is already imported"},
		{
			name: "package name taken",
			src:  "package main\n\nimport (\n\t\"github.com/qq1060656096/drugox/app\"\n\t\"example.com/other/product\"\n)\n\nvar _ = product.X\nvar o = app.Options{Modules: []app.Module{}}\n",
			want: "package name product is already used by the import of example.com/other/product",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := register([]byte(tt.src), []registration{product})
			require.ErrorIs(t, err, errCannotRegister)
			assert.ErrorContains(t, err, tt.want)
		})
	}
}
