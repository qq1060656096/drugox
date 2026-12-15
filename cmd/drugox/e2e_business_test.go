//go:build e2e

package main

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// product 是 product、order_item 模块的一条记录。
type product struct {
	ID          uint64 `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Status      string `json:"status"`
}

// TestE2EBusiness 是“开始自己的项目”：不带示例生成项目，先加 product、改它，再加 order_item，
// 两个模块都要能注册、迁移、编译、测试和运行，且不影响已有的手写代码、配置和迁移。
func TestE2EBusiness(t *testing.T) {
	t.Run("single database", func(t *testing.T) {
		t.Parallel()
		p := newProject(t)
		assert.NotContains(t, p.read("README.md"), "## 示例")
		assert.Empty(t, p.files("internal/module"), "no example modules")
		assert.Empty(t, p.files("migrations/business"), "no example migrations")
		p.addProductAndOrderItem()
		p.check()
		p.init()
		p.init() // 可以重复执行
		p.build()

		created := decode[product](t, p.app("product", "create", "--name", "Desk"))
		assert.Equal(t, product{ID: 1, Name: "Desk", Status: "active"}, created)
		assert.Equal(t, "Desk", decode[product](t, p.app("product", "get", "1")).Name)
		p.appFails("product", "create")

		s := p.serve()
		p.crud(s.url)
		expect(t, http.StatusNotFound, http.MethodGet, s.url+"/books", nil)

		p.init() // 不清空数据
		assert.Equal(t, "Desk", decode[product](t, p.app("product", "get", "1")).Name)
	})

	t.Run("tenant with cache and queue", func(t *testing.T) {
		t.Parallel()
		p := newProject(t, "--tenant", "--cache", "memory", "--queue", "database")
		config := p.read("config/config.yaml")
		p.addProductAndOrderItem()
		assert.Equal(t, config, p.read("config/config.yaml"), "module new adds no producers, consumer groups or topics")
		p.check()
		p.init()
		p.build()

		decode[product](t, p.app("product", "create", "--tenant", "a", "--name", "Desk"))
		p.appFails("product", "get", "1", "--tenant", "b")
		p.appFails("product", "get", "1")
		p.appFails("product", "get", "1", "--tenant", "zzz")

		s := p.serve()
		a, b := []string{"x-tenant-id", "a"}, []string{"x-tenant-id", "b"}
		p.crud(s.url, a...)
		assert.Equal(t, "Desk", decode[product](t, expect(t, http.StatusOK, http.MethodGet, s.url+"/products/1", nil, a...)).Name)
		expect(t, http.StatusNotFound, http.MethodGet, s.url+"/products/1", nil, b...)
		expect(t, http.StatusBadRequest, http.MethodGet, s.url+"/products/1", nil)
		expect(t, http.StatusBadRequest, http.MethodGet, s.url+"/products/1", nil, "x-tenant-id", "zzz")
		// 缓存按租户隔离：b 的 1 号是另一条记录
		expect(t, http.StatusCreated, http.MethodPost, s.url+"/products", map[string]any{"name": "Lamp"}, b...)
		for range 2 {
			assert.Equal(t, "Desk", decode[product](t, expect(t, http.StatusOK, http.MethodGet, s.url+"/products/1", nil, a...)).Name)
			assert.Equal(t, "Lamp", decode[product](t, expect(t, http.StatusOK, http.MethodGet, s.url+"/products/1", nil, b...)).Name)
		}
	})

	t.Run("after removing the example", func(t *testing.T) {
		t.Parallel()
		p := newProject(t, "--example", "catalog")
		require.NoError(t, removeAll(p, "internal/module/book"))
		for _, name := range p.files("migrations/business") {
			require.NoError(t, removeAll(p, "migrations/business/"+name))
		}
		p.edit("cmd/app/main.go", "\t\"example.com/demo/internal/module/book\"\n", "")
		p.edit("cmd/app/main.go", "\t\t\tbook.Module(),\n", "")
		p.moduleNew("product")
		p.check()
	})
}

// addProductAndOrderItem 生成 product，改它的代码，再生成 order_item，检查改动和迁移都保留。
func (p *project) addProductAndOrderItem() {
	t := p.t
	t.Helper()
	out := p.moduleNew("product")
	assert.Contains(t, out, "Registered the module in cmd/app/main.go")
	migrations := p.files("migrations/business")
	require.Len(t, migrations, 1)
	migration := p.read("migrations/business/" + migrations[0])

	// 开发者改了 product
	const mine = "\n// 手写的代码，生成 order_item 后要保留\nvar _ = 1\n"
	p.write("internal/module/product/service/product.go", p.read("internal/module/product/service/product.go")+mine)

	out = p.moduleNew("order_item")
	assert.Contains(t, out, "Registered the module in cmd/app/main.go")
	assert.True(t, strings.HasSuffix(p.read("internal/module/product/service/product.go"), mine))
	assert.Equal(t, migration, p.read("migrations/business/"+migrations[0]))
	assert.Len(t, p.files("migrations/business"), 2)
	main := p.read("cmd/app/main.go")
	assert.Contains(t, main, "\t\t\tproduct.Module(),\n\t\t\torder_item.Module(),\n")

	// 重名不覆盖
	_, _, err := runIn(p.dir, "go", "tool", "drugox", "module", "new", "product")
	require.Error(t, err)
	assert.Equal(t, main, p.read("cmd/app/main.go"))
	assert.True(t, strings.HasSuffix(p.read("internal/module/product/service/product.go"), mine))
}

// crud 用 HTTP 走一遍 product 和 order_item 的增删改查和分页，header 是要带的请求头（租户）。
// 调用前 product 里已经有一条 1 号记录 Desk。
func (p *project) crud(url string, header ...string) {
	t := p.t
	t.Helper()
	body := expect(t, http.StatusUnprocessableEntity, http.MethodPost, url+"/products", map[string]any{"name": " "}, header...)
	assert.Contains(t, body, "name")
	chair := decode[product](t, expect(t, http.StatusCreated, http.MethodPost, url+"/products", map[string]any{"name": "Chair"}, header...))
	assert.Equal(t, uint64(2), chair.ID)

	page := decode[list[product]](t, expect(t, http.StatusOK, http.MethodGet, url+"/products?page=2&size=1", nil, header...))
	assert.Equal(t, int64(2), page.Total)
	require.Len(t, page.Items, 1)

	// 改完立即读到新值：缓存不返回旧值
	assert.Equal(t, "Chair", decode[product](t, expect(t, http.StatusOK, http.MethodGet, url+"/products/2", nil, header...)).Name)
	expect(t, http.StatusOK, http.MethodPut, url+"/products/2", map[string]any{"name": "Chair 2", "status": "inactive"}, header...)
	got := decode[product](t, expect(t, http.StatusOK, http.MethodGet, url+"/products/2", nil, header...))
	assert.Equal(t, product{ID: 2, Name: "Chair 2", Status: "inactive"}, got)
	expect(t, http.StatusNoContent, http.MethodDelete, url+"/products/2", nil, header...)
	expect(t, http.StatusNotFound, http.MethodGet, url+"/products/2", nil, header...)

	item := decode[product](t, expect(t, http.StatusCreated, http.MethodPost, url+"/order_items", map[string]any{"name": "Line 1"}, header...))
	assert.Equal(t, "Line 1", decode[product](t, expect(t, http.StatusOK, http.MethodGet, url+"/order_items/"+itoa(item.ID), nil, header...)).Name)
}
