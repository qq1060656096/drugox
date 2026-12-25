//go:build e2e

package main

import (
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// problem 是出错时的响应体（application/problem+json）里这次错误的说明。
// 响应体里还有请求路径和请求 ID，每次请求都不一样，所以比较两个错误时只比 detail。
type problem struct {
	Detail string `json:"detail"`
}

// TestE2EResourceAdd 是“给已有的模块加一个资源”：drugox module resource add 加进去的代码要能编译、通过项目自己的测试，
// 迁移能执行，新资源和模块原有资源的命令、接口都能用，模块原有的手写代码不动。
// 三种项目：module new 生成的模块（加两个资源，之后 module consumer add 仍然自动注册）、示例模块 book、没有 serve 的应用。
// 分租户的项目不在这里：命令拒绝它们，生成器的单元测试已经覆盖。
func TestE2EResourceAdd(t *testing.T) {
	t.Run("generated module", func(t *testing.T) {
		t.Parallel()
		p := newProject(t, "--queue", "database")
		p.moduleNew("order")
		main := p.read("cmd/app/main.go")
		require.Len(t, p.files("migrations/default"), 1)

		// 开发者改了 order
		const mine = "\n// 手写的代码，加了资源后要保留\nvar _ = 1\n"
		const handwritten = "internal/module/order/service/order.go"
		p.write(handwritten, p.read(handwritten)+mine)

		out := p.resourceAdd("order", "order_item")
		assert.Contains(t, out, "Added resource order_item to module order")
		assert.Contains(t, out, "Changed files:\n  internal/module/order/module.go\n", "the resource is registered in module.go")
		assert.NotContains(t, out, "by hand")
		migrations := p.files("migrations/default")
		require.Len(t, migrations, 2)
		assert.Regexp(t, `^000002_\d{8}_create_order_items\.order\.sqlite\.sql$`, migrations[1], "the migration belongs to module order")
		assert.Equal(t, main, p.read("cmd/app/main.go"), "the resource is not a module of its own")
		assert.True(t, strings.HasSuffix(p.read(handwritten), mine), "handwritten code is kept")

		// 再加一个：模块里这时已经有两个 service
		out = p.resourceAdd("order", "order_refund")
		assert.Contains(t, out, "Added resource order_refund to module order")
		assert.Contains(t, out, "Changed files:\n  internal/module/order/module.go\n", "the resource is registered in module.go")
		assert.NotContains(t, out, "by hand")
		migrations = p.files("migrations/default")
		require.Len(t, migrations, 3)
		assert.Regexp(t, `^000003_\d{8}_create_order_refunds\.order\.sqlite\.sql$`, migrations[2], "the migration belongs to module order")
		assert.Equal(t, main, p.read("cmd/app/main.go"))
		assert.True(t, strings.HasSuffix(p.read(handwritten), mine), "handwritten code is kept")

		// 重名不覆盖：什么都不改
		before := p.snapshot("cmd", "config", "internal", "migrations")
		stdout, stderr, err := runIn(p.dir, "go", "tool", "drugox", "module", "resource", "add", "order", "order_item")
		require.Error(t, err, "adding the same resource again fails:\n%s%s", stdout, stderr)
		assert.Contains(t, stdout+stderr, "already exists")
		assertSameFiles(t, before, p.snapshot("cmd", "config", "internal", "migrations"))

		p.check()
		p.init()
		p.init() // 可以重复执行
		p.build()
		// 三个迁移都在 default 分组，已经执行：目标库、驱动、执行到的序号、最大序号、待执行的序号
		assert.Regexp(t, `(?m)^default\.default\s+sqlite\s+000003\s+000003\s+-\s*$`, p.app("migrate", "status"))

		// 命令并列，各有各的表：ID 都从 1 开始
		for _, c := range []struct{ command, name string }{{"order", "Desk"}, {"order_item", "Line 1"}, {"order_refund", "R1"}} {
			created := decode[product](t, p.app(c.command, "create", "--name", c.name))
			assert.Equal(t, product{ID: 1, Name: c.name, Status: "active"}, created, c.command)
		}
		assert.Equal(t, "Line 1", decode[product](t, p.app("order_item", "get", "1")).Name)
		assert.Equal(t, "Desk", decode[product](t, p.app("order", "get", "1")).Name)
		page := decode[list[product]](t, p.app("order_item", "list"))
		assert.Equal(t, int64(1), page.Total)
		p.appFails("order_item", "create") // --name 必填
		p.appFails("order_item", "get", "2")

		// 路由都注册在模块 order 下，每个资源五条
		routes := p.app("route", "list")
		for _, path := range []string{"/orders", "/order_items", "/order_refunds"} {
			assert.Equal(t, 5, routeCount(routes, path, "order"), "routes of %s registered by module order:\n%s", path, routes)
		}

		s := p.serve()
		for _, path := range []string{"/orders", "/order_items", "/order_refunds"} {
			resourceCRUD(t, s.url+path)
		}
		// 走完后各表还是只有命令行建的那一条
		assert.Equal(t, "Desk", decode[product](t, expect(t, http.StatusOK, http.MethodGet, s.url+"/orders/1", nil)).Name)
		assert.Equal(t, "Line 1", decode[product](t, expect(t, http.StatusOK, http.MethodGet, s.url+"/order_items/1", nil)).Name)
		assert.Equal(t, "R1", decode[product](t, expect(t, http.StatusOK, http.MethodGet, s.url+"/order_refunds/1", nil)).Name)
		s.stop()

		// 模块有三个 service 变量，module consumer add 用和模块同名的那个，仍然自动注册消费组
		out = run(t, p.dir, "go", "tool", "drugox", "module", "consumer", "add", "order", "--connection", "main", "--topic", "mall.paid", "--group", "order.mall-paid")
		assert.Contains(t, out, "Added the handling of topic mall.paid to module order, consumer group order.mall-paid")
		assert.NotContains(t, out, "by hand")
		assert.True(t, strings.HasSuffix(p.read(handwritten), mine), "handwritten code is kept")
		p.check()
	})

	t.Run("example module", func(t *testing.T) {
		t.Parallel()
		p := newProject(t, "--profile", "lite")
		main := p.read("cmd/app/main.go")
		require.Len(t, p.files("migrations/default"), 1)

		// book 的错误、处理错误的函数、翻译文件都是它自己写的，新资源的名字带资源名，不和它们撞
		out := p.resourceAdd("book", "book_tag")
		assert.Contains(t, out, "Added resource book_tag to module book")
		assert.Contains(t, out, "internal/module/book/module.go")
		assert.Contains(t, out, "internal/module/book/translations/zh-CN.toml", "the translations that book lacks are added")
		assert.NotContains(t, out, "by hand")
		migrations := p.files("migrations/default")
		require.Len(t, migrations, 2)
		assert.Regexp(t, `^000002_\d{8}_create_book_tags\.book\.sqlite\.sql$`, migrations[1], "the migration belongs to module book")
		assert.Equal(t, main, p.read("cmd/app/main.go"), "the resource is not a module of its own")

		p.check()
		p.init()
		p.build()

		tag := decode[product](t, p.app("book_tag", "create", "--name", "a"))
		assert.Equal(t, product{ID: 1, Name: "a", Status: "active"}, tag)
		// 命令行按配置的默认语言（zh-CN）报错：补进 book 翻译文件的译文用上了
		assert.Contains(t, p.appFails("book_tag", "get", "999"), "记录不存在")
		b := decode[book](t, p.app("book", "add", "--isbn", "978-0-13-235088-4", "--title", "Clean Code"))
		assert.Equal(t, uint64(1), b.ID)

		// 两个资源“不存在”的提示各是各的
		s := p.serve()
		tagMissing := decode[problem](t, expect(t, http.StatusNotFound, http.MethodGet, s.url+"/book_tags/999", nil))
		bookMissing := decode[problem](t, expect(t, http.StatusNotFound, http.MethodGet, s.url+"/books/999", nil))
		assert.Equal(t, "Record not found", tagMissing.Detail)
		assert.Equal(t, "Book not found", bookMissing.Detail)
		assert.NotEqual(t, bookMissing.Detail, tagMissing.Detail)

		// 原有的资源照常
		books := decode[list[book]](t, expect(t, http.StatusOK, http.MethodGet, s.url+"/books", nil))
		require.Len(t, books.Items, 1)
		assert.Equal(t, "Clean Code", books.Items[0].Title)
		assert.Equal(t, "Clean Code", decode[book](t, expect(t, http.StatusOK, http.MethodGet, s.url+"/books/1", nil)).Title)
		resourceCRUD(t, s.url+"/book_tags")
	})

	t.Run("without serve", func(t *testing.T) {
		t.Parallel()
		// 应用没有 serve：新资源和模块一样不带 HTTP 接口
		p := newProject(t, "--commands", "migrate")
		p.moduleNew("order")
		out := p.resourceAdd("order", "order_item")
		assert.Contains(t, out, "Added resource order_item to module order")
		assert.NotContains(t, out, "by hand")
		assert.NotContains(t, out, "curl")
		entry := p.files("internal/module/order/entry")
		assert.Contains(t, entry, "order_item_cmd.go")
		for _, name := range entry {
			assert.NotContains(t, name, "http", "no HTTP entry in an app without serve")
		}
		p.check()
		p.init()
		p.build()

		help := p.app("--help")
		for _, name := range []string{"migrate", "order", "order_item"} {
			assert.Regexp(t, `(?m)^  `+name+`\s`, help)
		}
		assert.NotRegexp(t, `(?m)^  serve\s`, help)
		assert.Regexp(t, `(?m)^default\.default\s+sqlite\s+000002\s+000002\s+-\s*$`, p.app("migrate", "status"))

		assert.Equal(t, product{ID: 1, Name: "Desk", Status: "active"}, decode[product](t, p.app("order", "create", "--name", "Desk")))
		assert.Equal(t, product{ID: 1, Name: "Line 1", Status: "active"}, decode[product](t, p.app("order_item", "create", "--name", "Line 1")))
		assert.Equal(t, "Line 1", decode[product](t, p.app("order_item", "get", "1")).Name)
		assert.Equal(t, int64(1), decode[list[product]](t, p.app("order_item", "list")).Total)
		p.appFails("order_item", "create") // --name 必填
	})
}

// resourceAdd 用项目固定的 go tool drugox 给模块 module 加资源 resource，要求成功，返回输出。
func (p *project) resourceAdd(module, resource string) string {
	p.t.Helper()
	return run(p.t, p.dir, "go", "tool", "drugox", "module", "resource", "add", module, resource)
}

// snapshot 返回项目目录 dirs（/ 分隔）下所有文件的内容，键是相对项目根目录的路径（/ 分隔）。
func (p *project) snapshot(dirs ...string) map[string]string {
	p.t.Helper()
	files := make(map[string]string)
	for _, dir := range dirs {
		err := filepath.WalkDir(filepath.Join(p.dir, filepath.FromSlash(dir)), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			rel, err := filepath.Rel(p.dir, path)
			if err != nil {
				return err
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			files[filepath.ToSlash(rel)] = string(data)
			return nil
		})
		require.NoError(p.t, err)
	}
	return files
}

// assertSameFiles 检查两次 snapshot 的结果一样：没有多出或少掉文件，每个文件的内容都没变。
func assertSameFiles(t *testing.T, want, got map[string]string) {
	t.Helper()
	assert.Equal(t, slices.Sorted(maps.Keys(want)), slices.Sorted(maps.Keys(got)), "no file is created or removed")
	for name, content := range want {
		if after, ok := got[name]; ok {
			assert.Equal(t, content, after, "%s is unchanged", name)
		}
	}
}

// routeCount 返回 route list 的输出 out 里，模块 module 注册在 path 和 path/... 上的路由数。
func routeCount(out, path, module string) int {
	n := 0
	for line := range strings.Lines(out) {
		f := strings.Fields(line) // 方法、路径、模块
		if len(f) == 3 && f[2] == module && (f[1] == path || strings.HasPrefix(f[1], path+"/")) {
			n++
		}
	}
	return n
}

// resourceCRUD 用 HTTP 把 url（如 http://127.0.0.1:8080/order_items）上的资源走一遍：
// 新建、取一条、修改、分页列出、删除、再取，以及名字是空白时的校验。
// 调用前表里只有一条 1 号记录，走完后也只有它。
func resourceCRUD(t *testing.T, url string) {
	t.Helper()
	body := expect(t, http.StatusUnprocessableEntity, http.MethodPost, url, map[string]any{"name": " "})
	assert.Contains(t, body, "name")

	created := decode[product](t, expect(t, http.StatusCreated, http.MethodPost, url, map[string]any{"name": "Chair"}))
	assert.Equal(t, product{ID: 2, Name: "Chair", Status: "active"}, created, url)
	assert.Equal(t, "Chair", decode[product](t, expect(t, http.StatusOK, http.MethodGet, url+"/2", nil)).Name)

	// 改完立即读到新值
	updated := decode[product](t, expect(t, http.StatusOK, http.MethodPut, url+"/2", map[string]any{"name": "Chair 2", "status": "inactive"}))
	assert.Equal(t, product{ID: 2, Name: "Chair 2", Status: "inactive"}, updated, url)
	assert.Equal(t, updated, decode[product](t, expect(t, http.StatusOK, http.MethodGet, url+"/2", nil)), url)

	// 按 ID 倒序：第 2 页是 1 号
	page := decode[list[product]](t, expect(t, http.StatusOK, http.MethodGet, url+"?page=2&size=1", nil))
	assert.Equal(t, int64(2), page.Total, url)
	require.Len(t, page.Items, 1, url)
	assert.Equal(t, uint64(1), page.Items[0].ID, url)

	expect(t, http.StatusNoContent, http.MethodDelete, url+"/2", nil)
	expect(t, http.StatusNotFound, http.MethodGet, url+"/2", nil)
	expect(t, http.StatusNotFound, http.MethodDelete, url+"/2", nil)
	assert.Equal(t, int64(1), decode[list[product]](t, expect(t, http.StatusOK, http.MethodGet, url, nil)).Total, url)
}
