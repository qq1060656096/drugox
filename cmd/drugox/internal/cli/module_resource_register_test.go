package cli

import (
	"go/format"
	"go/parser"
	"go/scanner"
	"go/token"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// resourceModulePath 是 newProject 生成的项目的 module 路径。
const resourceModulePath = "example.com/demo"

// registerResource 把资源 resource 接进模块 module 的 module.go（内容是 src），返回注册和 module.go 的新内容；
// 定不了位置时 err 是原因，新内容为空。
func registerResource(t *testing.T, src, module, resource string, http bool) (*resourceRegistration, string, error) {
	t.Helper()
	dir := "internal/module/" + module
	f, err := parseGoFile(dir+"/module.go", []byte(src))
	require.NoError(t, err)
	names := resourceNames{module: module, forms: forms{singular: resource, plural: plural(resource)}}
	reg := newResourceRegistration(f, names, http)
	e := newGoEditor(f)
	if err := reg.add(e, resourceModulePath, dir); err != nil {
		return reg, "", err
	}
	out, err := e.result(resourceModulePath)
	require.NoError(t, err)
	return reg, string(out), nil
}

// mustRegisterResource 和 registerResource 一样，还检查能接上、结果能解析、是 gofmt 过的、原来的代码和注释都还在。
func mustRegisterResource(t *testing.T, src, module, resource string, http bool) (*resourceRegistration, string) {
	t.Helper()
	reg, out, err := registerResource(t, src, module, resource, http)
	require.NoError(t, err)
	_, err = parser.ParseFile(token.NewFileSet(), "module.go", out, parser.ParseComments)
	require.NoError(t, err, "the result parses")
	formatted, err := format.Source([]byte(out))
	require.NoError(t, err)
	assert.Equal(t, string(formatted), out, "the result is gofmt-ed")
	assertTokensKept(t, src, out, module)
	return reg, out
}

// goSourceTokens 返回 Go 源码 src 的记号，连同注释。
func goSourceTokens(t *testing.T, src string) []string {
	t.Helper()
	fset := token.NewFileSet()
	var s scanner.Scanner
	s.Init(fset.AddFile("", fset.Base(), len(src)), []byte(src), nil, scanner.ScanComments)
	var tokens []string
	for {
		_, tok, lit := s.Scan()
		if tok == token.EOF {
			break
		}
		if lit == "" {
			lit = tok.String()
		}
		tokens = append(tokens, lit)
	}
	require.Zero(t, s.ErrorCount, "the source scans")
	return tokens
}

// assertTokensKept 检查 after 是在 before 里只加内容得到的：before 的每个记号和注释按原来的顺序都在。
// 写在一行里的函数体、列表加了内容会变成多行，所以不按行比（按行比的是 assertOnlyAdded）。
func assertTokensKept(t *testing.T, before, after, name string) {
	t.Helper()
	have := goSourceTokens(t, after)
	i := 0
	for _, want := range goSourceTokens(t, before) {
		for i < len(have) && have[i] != want {
			i++
		}
		if !assert.Less(t, i, len(have), "%s: this token is gone or moved: %s", name, want) {
			return
		}
		i++
	}
}

// replaceModuleField 把 module.go（内容是 src）的 app.Module{...} 里字段 key 的值换成 value。
func replaceModuleField(t *testing.T, src, key, value string) string {
	t.Helper()
	f, err := parseGoFile("module.go", []byte(src))
	require.NoError(t, err)
	_, lit := moduleLiteral(f)
	require.NotNil(t, lit, "module.go has one app.Module{...}")
	kv := keyValue(lit, key)
	require.NotNil(t, kv, "app.Module has %s", key)
	return f.text(f.ast.FileStart, kv.Value.Pos()) + value + f.text(kv.Value.End(), f.ast.FileEnd)
}

// TestResourceRegistration 检查把新资源接进真实的 module.go：module new 生成的、lite 的 book、saas 的 tenants 和 goods
// 都能在四处自动加上，原有的内容不变；定不了位置时返回原因，要手工加的代码照样给得出来。
func TestResourceRegistration(t *testing.T) {
	dir := newProject(t)
	_, err := moduleNew(t, dir, moduleNewOptions{Name: "order"}, "v0.1.0")
	require.NoError(t, err)
	order := readText(t, dir, "internal/module/order/module.go")

	const (
		itemVar     = "var orderItemSvc *service.OrderItemService"
		itemBoot    = "orderItemSvc = service.NewOrderItemService(biz.NewOrderItemUsecase(data.NewOrderItemRepo()))"
		itemRoute   = "entry.NewOrderItemHTTP(orderItemSvc).Routes(r)"
		itemCommand = "entry.OrderItemCommand(lctx, func() *service.OrderItemService { return orderItemSvc }),"
	)

	// 样板改了写法时这一条先失败：回来改 resourceRegistration 找位置的规则
	t.Run("the sample module.go is written as expected", func(t *testing.T) {
		for _, code := range []string{
			"svc = service.NewOrderService(uc)",
			"entry.NewHTTP(svc).Routes(r)",
			"entry.Command(lctx, func() *service.OrderService { return svc })",
		} {
			assert.Contains(t, order, code, "the sample module.go changed, update resourceRegistration to match")
		}
	})

	t.Run("generated module", func(t *testing.T) {
		reg, out := mustRegisterResource(t, order, "order", "order_item", true)
		assert.Contains(t, out, "\tvar svc *service.OrderService\n"+
			"\t"+itemVar+"\n")
		assert.Contains(t, out, "\t\t\tsvc = service.NewOrderService(uc)\n"+
			"\t\t\t"+itemBoot+"\n"+
			"\t\t\treturn nil\n")
		assert.Contains(t, out, "\t\tRoutes: func(r chi.Router, _ *app.App) {\n"+
			"\t\t\tentry.NewHTTP(svc).Routes(r)\n"+
			"\t\t\t"+itemRoute+"\n"+
			"\t\t},\n")
		assert.Contains(t, out, "\t\t\treturn []*cobra.Command{\n"+
			"\t\t\t\tentry.Command(lctx, func() *service.OrderService { return svc }),\n"+
			"\t\t\t\t"+itemCommand+"\n"+
			"\t\t\t}\n")
		imports := order[:strings.Index(order, "\n)\n")]
		assert.True(t, strings.HasPrefix(out, imports), "no import is added")
		assert.Equal(t, []string{
			"in Module, after the service variables:", itemVar,
			"in Boot, before the final return nil:", itemBoot,
			"in Routes:", itemRoute,
			"in the list that Commands returns:", itemCommand,
		}, reg.lines())
	})

	t.Run("second resource", func(t *testing.T) {
		_, first := mustRegisterResource(t, order, "order", "order_item", true)
		_, out := mustRegisterResource(t, first, "order", "order_refund", true)
		assertOnlyAdded(t, first, out, "module.go")
		assert.Contains(t, out, "\tvar svc *service.OrderService\n"+
			"\t"+itemVar+"\n"+
			"\tvar orderRefundSvc *service.OrderRefundService\n")
		assert.Contains(t, out, "\t\t\t"+itemBoot+"\n"+
			"\t\t\torderRefundSvc = service.NewOrderRefundService(biz.NewOrderRefundUsecase(data.NewOrderRefundRepo()))\n"+
			"\t\t\treturn nil\n")
		assert.Contains(t, out, "\t\t\tentry.NewHTTP(svc).Routes(r)\n"+
			"\t\t\t"+itemRoute+"\n"+
			"\t\t\tentry.NewOrderRefundHTTP(orderRefundSvc).Routes(r)\n"+
			"\t\t},\n")
		assert.Contains(t, out, "\t\t\t\tentry.Command(lctx, func() *service.OrderService { return svc }),\n"+
			"\t\t\t\t"+itemCommand+"\n"+
			"\t\t\t\tentry.OrderRefundCommand(lctx, func() *service.OrderRefundService { return orderRefundSvc }),\n"+
			"\t\t\t}\n")

		_, _, err := registerResource(t, out, "order", "order_item", true)
		assert.EqualError(t, err, "orderItemSvc is already used in Module", "the same resource is not added twice")
	})

	t.Run("without http", func(t *testing.T) {
		reg, out := mustRegisterResource(t, order, "order", "order_item", false)
		assert.Contains(t, out, "\t\tRoutes: func(r chi.Router, _ *app.App) { entry.NewHTTP(svc).Routes(r) },\n", "Routes is left as it was")
		assert.NotContains(t, out, "NewOrderItemHTTP")
		assert.Contains(t, out, "\t"+itemVar+"\n")
		assert.Contains(t, out, "\t\t\t"+itemBoot+"\n\t\t\treturn nil\n")
		assert.Contains(t, out, "\t\t\t\t"+itemCommand+"\n\t\t\t}\n")
		assert.Equal(t, []string{
			"in Module, after the service variables:", itemVar,
			"in Boot, before the final return nil:", itemBoot,
			"in the list that Commands returns:", itemCommand,
		}, reg.lines())
	})

	// 已有模块在 NewUsecase 里装配，新增资源直接创建仓储
	t.Run("lite book", func(t *testing.T) {
		dir := newProject(t, "--profile", "lite")
		src := readText(t, dir, "internal/module/book/module.go")
		reg, out := mustRegisterResource(t, src, "book", "book_tag", true)
		const boot = "bookTagSvc = service.NewBookTagService(biz.NewBookTagUsecase(data.NewBookTagRepo()))"
		assert.Contains(t, out, "\tvar svc *service.BookService\n"+
			"\tvar bookTagSvc *service.BookTagService\n")
		assert.Contains(t, out, "\t\t\tsvc = service.NewBookService(uc)\n"+
			"\t\t\t"+boot+"\n"+
			"\t\t\treturn nil\n")
		assert.Contains(t, out, "\t\tRoutes: func(r chi.Router, _ *app.App) {\n"+
			"\t\t\tentry.NewHTTP(svc).Routes(r)\n"+
			"\t\t\tentry.NewBookTagHTTP(bookTagSvc).Routes(r)\n"+
			"\t\t},\n")
		assert.Contains(t, out, "\t\t\treturn []*cobra.Command{\n"+
			"\t\t\t\tentry.Command(lctx, func() *service.BookService { return svc }),\n"+
			"\t\t\t\tentry.BookTagCommand(lctx, func() *service.BookTagService { return bookTagSvc }),\n"+
			"\t\t\t}\n")
		assert.Contains(t, reg.lines(), boot)
	})

	t.Run("saas", func(t *testing.T) {
		dir := newProject(t, "--profile", "saas")

		// 这里只测试接线。两个 service 写在 var 块里，新变量另起一条 var
		t.Run("tenants", func(t *testing.T) {
			src := readText(t, dir, "internal/module/tenants/module.go")
			_, out := mustRegisterResource(t, src, "tenants", "tenant_log", true)
			assert.Contains(t, out, "\t\tregister  *service.RegisterService\n"+
				"\t)\n"+
				"\tvar tenantLogSvc *service.TenantLogService\n"+
				"\treturn app.Module{\n")
			assert.Contains(t, out, "\t\t\ttenantLogSvc = service.NewTenantLogService(biz.NewTenantLogUsecase(data.NewTenantLogRepo()))\n"+
				"\t\t\treturn nil\n", "Boot has no shared data variable in this module")
			assert.Contains(t, out, "\t\tRoutes: func(r chi.Router, a *app.App) {\n"+
				"\t\t\tentry.NewHTTP(register).Routes(r)\n"+
				"\t\t\tentry.NewTenantLogHTTP(tenantLogSvc).Routes(r)\n"+
				"\t\t},\n")
			assert.Contains(t, out, "\t\t\treturn []*cobra.Command{\n"+
				"\t\t\t\tentry.Command(lctx, func() *service.DatabaseService {\n"+
				"\t\t\t\t\treturn databases\n"+
				"\t\t\t\t}),\n"+
				"\t\t\t\tentry.TenantLogCommand(lctx, func() *service.TenantLogService { return tenantLogSvc }),\n"+
				"\t\t\t}\n")
		})

		// 没有 service 变量，也没有 Commands；命令会因为它分租户而拒绝它，这里只测接线
		t.Run("goods", func(t *testing.T) {
			src := readText(t, dir, "internal/module/goods/module.go")
			reg, out := mustRegisterResource(t, src, "goods", "goods_tag", true)
			assertOnlyAdded(t, src, out, "module.go")
			const commands = "Commands: func(lctx context.Context, _ *app.App) []*cobra.Command {"
			assert.Contains(t, out, "\t)\n"+
				"\tvar goodsTagSvc *service.GoodsTagService\n"+
				"\treturn app.Module{\n")
			assert.Contains(t, out, "\t\t\tgoodsTagSvc = service.NewGoodsTagService(biz.NewGoodsTagUsecase(data.NewGoodsTagRepo()))\n"+
				"\t\t\treturn nil\n")
			assert.Contains(t, out, "\t\t\th.Routes(r)\n"+
				"\t\t\tentry.NewGoodsTagHTTP(goodsTagSvc).Routes(r)\n"+
				"\t\t},\n"+
				"\t\t"+commands+"\n"+
				"\t\t\treturn []*cobra.Command{entry.GoodsTagCommand(lctx, func() *service.GoodsTagService { return goodsTagSvc })}\n"+
				"\t\t},\n"+
				"\t}\n"+
				"}\n")
			assert.Contains(t, out, "\t\"github.com/go-chi/chi/v5\"\n\t\"github.com/spf13/cobra\"\n", "the import the new field needs is added")
			assert.Equal(t, []string{
				"in Module, before app.Module{...}:",
				"var goodsTagSvc *service.GoodsTagService",
				"in Boot, before the final return nil:",
				"goodsTagSvc = service.NewGoodsTagService(biz.NewGoodsTagUsecase(data.NewGoodsTagRepo()))",
				"in Routes:",
				"entry.NewGoodsTagHTTP(goodsTagSvc).Routes(r)",
				"in app.Module{...}:",
				commands,
				"\treturn []*cobra.Command{entry.GoodsTagCommand(lctx, func() *service.GoodsTagService { return goodsTagSvc })}",
				"},",
			}, reg.lines())
		})
	})

	// r.Use 写在 Routes 最外层时对后面加的路由也起作用，照常自动加
	t.Run("middleware at the top level of Routes", func(t *testing.T) {
		src := replaceModuleField(t, order, "Routes", "func(r chi.Router, _ *app.App) {\n"+
			"\t\t\tr.Use(mhttpx.RequireAuth)\n"+
			"\t\t\tentry.NewHTTP(svc).Routes(r)\n"+
			"\t\t}")
		_, out := mustRegisterResource(t, src, "order", "order_item", true)
		assert.Contains(t, out, "\t\t\tr.Use(mhttpx.RequireAuth)\n"+
			"\t\t\tentry.NewHTTP(svc).Routes(r)\n"+
			"\t\t\t"+itemRoute+"\n"+
			"\t\t},\n")
	})

	// 原有的路由在子分组里、或者带着自己的中间件：加在最外层的新路由会漏掉这些中间件（如鉴权），所以不自动加
	t.Run("routes with middleware of their own", func(t *testing.T) {
		tests := []struct{ name, body string }{
			{"in a group", "r.Group(func(r chi.Router) {\n\t\t\t\tr.Use(mhttpx.RequireAuth)\n\t\t\t\tentry.NewHTTP(svc).Routes(r)\n\t\t\t})"},
			{"under a path", "r.Route(\"/admin\", func(admin chi.Router) { entry.NewHTTP(svc).Routes(admin) })"},
			{"on another router", "entry.NewHTTP(svc).Routes(r.With(mhttpx.RequireAuth))"},
			{"as a method value", "r.With(mhttpx.RequireAuth).Group(entry.NewHTTP(svc).Routes)"},
			{"some of them", "entry.NewPublicHTTP(svc).Routes(r)\n\t\t\tr.Group(func(r chi.Router) { entry.NewHTTP(svc).Routes(r) })"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				src := replaceModuleField(t, order, "Routes", "func(r chi.Router, _ *app.App) {\n\t\t\t"+tt.body+"\n\t\t}")
				reg, _, err := registerResource(t, src, "order", "order_item", true)
				require.EqualError(t, err, "the existing routes are not registered directly on r at the top level of Routes, "+
					"new routes added there could miss their middleware")
				assert.Equal(t, []string{
					"in Module, after the service variables:", itemVar,
					"in Boot, before the final return nil:", itemBoot,
					"in Routes, with the router that has the middleware the new routes need:", itemRoute,
					"in the list that Commands returns:", itemCommand,
				}, reg.lines())

				_, _, err = registerResource(t, src, "order", "order_item", false)
				assert.NoError(t, err, "Routes does not matter without an HTTP interface")
			})
		}
	})

	t.Run("cannot place", func(t *testing.T) {
		const fallbackBoot = "orderItemSvc = service.NewOrderItemService(biz.NewOrderItemUsecase(data.NewOrderItemRepo()))"
		taken := strings.Replace(order, "var svc *service.OrderService", "var svc, orderItemSvc *service.OrderService", 1)
		require.NotEqual(t, order, taken)
		tests := []struct {
			name   string
			src    string
			reason string
			boot   string // lines 里 Boot 那一行
		}{
			{"Boot is not a function literal", replaceModuleField(t, order, "Boot", "boot"),
				"Boot is not a function literal", fallbackBoot},
			{"the variable name is taken", taken,
				"orderItemSvc is already used in Module", itemBoot},
			{"Commands returns no list literal",
				replaceModuleField(t, order, "Commands", "func(lctx context.Context, _ *app.App) []*cobra.Command { return commands(lctx) }"),
				"Commands does not return a list literal", itemBoot},
			{"Commands has an unnamed parameter",
				replaceModuleField(t, order, "Commands", "func(context.Context, *app.App) []*cobra.Command { return nil }"),
				"the first parameter of Commands has no name", itemBoot},
			{"Routes is not a function literal", replaceModuleField(t, order, "Routes", "routes"),
				"Routes is not a function literal", itemBoot},
			{"Boot ends with something else", replaceModuleField(t, order, "Boot", "func(_ context.Context, a *app.App) error { return boot(a) }"),
				"Boot does not end with return nil", fallbackBoot},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				reg, _, err := registerResource(t, tt.src, "order", "order_item", true)
				require.EqualError(t, err, tt.reason)
				lines := reg.lines()
				for _, code := range []string{itemVar, tt.boot, itemRoute, itemCommand} {
					assert.Contains(t, lines, code, "lines has the code to add by hand")
				}
			})
		}
	})
}
