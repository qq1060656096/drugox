//go:build e2e

package main

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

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

// TestE2EBusiness 是“开始自己的项目”：用空项目 hello 生成项目，先加 product、改它，再加 order_item，
// 两个模块都要能注册、迁移、编译、测试和运行，且不影响已有的手写代码、配置和迁移。
// 生成的模块不分租户；分租户的两个子测试照生成项目 idb 包文档“把模块改成分租户”的步骤手工改。
func TestE2EBusiness(t *testing.T) {
	t.Run("single database", func(t *testing.T) {
		t.Parallel()
		p := newProject(t)
		assert.NotContains(t, p.read("README.md"), "## 示例")
		assert.Empty(t, p.files("internal/module"), "the hello profile has no modules")
		assert.Empty(t, p.files("migrations/business"), "no module migrations")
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

	t.Run("tenants in one database by hand", func(t *testing.T) {
		t.Parallel()
		p := newProject(t, "--cache", "memory", "--queue", "database")
		config := p.read("config/config.yaml")
		p.addProductAndOrderItem()
		assert.Equal(t, config, p.read("config/config.yaml"), "module new adds no producers, consumer groups or topics")
		p.tenantRowsByHand("product")
		p.check()
		p.init()
		p.build()

		decode[product](t, p.app("product", "create", "--tenant-id", "a", "--name", "Desk"))
		p.appFails("product", "get", "1", "--tenant-id", "b")
		p.appFails("product", "get", "1")

		s := p.serve()
		a, b := []string{"x-tenant-id", "a"}, []string{"x-tenant-id", "b"}
		p.crud(s.url, a...)
		assert.Equal(t, "Desk", decode[product](t, expect(t, http.StatusOK, http.MethodGet, s.url+"/products/1", nil, a...)).Name)
		expect(t, http.StatusNotFound, http.MethodGet, s.url+"/products/1", nil, b...)
		expect(t, http.StatusBadRequest, http.MethodGet, s.url+"/products/1", nil)
		expect(t, http.StatusBadRequest, http.MethodGet, s.url+"/products/1", nil, "x-tenant-id", "bad tenant")
		// 共用一张表、ID 连续；缓存按租户隔离：b 读不到 a 的 1 号
		lamp := decode[product](t, expect(t, http.StatusCreated, http.MethodPost, s.url+"/products", map[string]any{"name": "Lamp"}, b...))
		for range 2 {
			assert.Equal(t, "Desk", decode[product](t, expect(t, http.StatusOK, http.MethodGet, s.url+"/products/1", nil, a...)).Name)
			expect(t, http.StatusNotFound, http.MethodGet, s.url+"/products/1", nil, b...)
			assert.Equal(t, "Lamp", decode[product](t, expect(t, http.StatusOK, http.MethodGet, fmt.Sprintf("%s/products/%d", s.url, lamp.ID), nil, b...)).Name)
		}
		expect(t, http.StatusNotFound, http.MethodGet, fmt.Sprintf("%s/products/%d", s.url, lamp.ID), nil, a...)
	})

	t.Run("tenant databases by hand", func(t *testing.T) {
		t.Parallel()
		p := newProject(t, "--profile", "saas")
		example := p.files("migrations/tenant")
		// product 的迁移是 business 分组的最后一个，移走后这个分组的序号仍然连续
		p.moduleNew("setting")
		p.moduleNew("product", "--with-job")
		assert.Len(t, p.files("migrations/business"), 2, "generated modules are in the shared business database")
		assert.Equal(t, example, p.files("migrations/tenant"))
		p.tenantDBsByHand("product")
		assert.Len(t, p.files("migrations/tenant"), len(example)+1, "product")
		assert.Len(t, p.files("migrations/business"), 1, "setting")
		p.check()
		p.init()
		p.build()

		// 多库多租户：每个租户一个库，ID 各自从 1 开始；不认识的租户没有库
		for _, tn := range []string{"a", "b"} {
			created := decode[product](t, p.app("product", "create", "--tenant-id", tn, "--name", "Desk "+tn))
			assert.Equal(t, uint64(1), created.ID)
		}
		p.appFails("product", "get", "1")
		p.appFails("product", "get", "1", "--tenant-id", "zzz")
		// 不分租户的模块在共享业务库，不看租户
		decode[product](t, p.app("setting", "create", "--name", "Theme"))

		s := p.serve()
		for _, tn := range []string{"a", "b"} {
			h := []string{"x-tenant-id", tn}
			assert.Equal(t, "Desk "+tn, decode[product](t, expect(t, http.StatusOK, http.MethodGet, s.url+"/products/1", nil, h...)).Name)
		}
		expect(t, http.StatusBadRequest, http.MethodGet, s.url+"/products/1", nil)
		expect(t, http.StatusBadRequest, http.MethodGet, s.url+"/products/1", nil, "x-tenant-id", "zzz")
		assert.Equal(t, "Theme", decode[product](t, expect(t, http.StatusOK, http.MethodGet, s.url+"/settings/1", nil)).Name)

		// 任务逐个租户库处理，不用 --tenant-id
		assert.Contains(t, p.app("job", "run", "product:purge_inactive"), "inactive records purged")
	})

	t.Run("after removing the example modules", func(t *testing.T) {
		t.Parallel()
		p := newProject(t, "--profile", "lite")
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

// TestE2EQueueAndJob 是“新建后发事件”和“后台清理”：用 --with-queue 生成的模块在配置里加上 topic、生产者和消费组，
// 新建记录后事件进队列，消费者处理它，事件带着发送时 ctx 里的租户；--with-job 的任务分批删除停用的记录。
func TestE2EQueueAndJob(t *testing.T) {
	t.Run("database queue", func(t *testing.T) {
		t.Parallel()
		p := newProject(t, "--queue", "database")
		out := p.moduleNew("order", "--with-queue", "--with-job")
		assert.Contains(t, out, "Added to the queue connection main in config/config.yaml:")
		assert.Contains(t, out, "go run ./cmd/app job run order:purge_inactive")
		config := p.read("config/config.yaml")
		p.moduleNew("product", "--with-job")
		assert.Equal(t, config, p.read("config/config.yaml"), "a module without --with-queue does not change the config")
		p.check()
		p.init()
		p.build()

		// 不运行消费者，事件留在队列里；模块不分租户，请求带了租户时事件照样带上
		decode[product](t, p.app("order", "create", "--name", "Desk"))
		s := p.serve()
		expect(t, http.StatusCreated, http.MethodPost, s.url+"/orders", map[string]any{"name": "Lamp"}, "x-tenant-id", "b")
		assert.Equal(t, 2, tableSum(t, p.app("queue", "consumer", "lag"), "order.audit", "LAG"))

		c := p.consume()
		waitFor(t, time.Minute, func() (bool, string) {
			lag := tableSum(t, p.app("queue", "consumer", "lag"), "order.audit", "LAG")
			return lag == 0, fmt.Sprintf("lag %d\n%s", lag, c.output())
		})
		log := c.output()
		assert.Regexp(t, `msg="order created" channel=order id=1 name=Desk`, log)
		assert.Regexp(t, `msg="order created" channel=order id=2 name=Lamp .*x-tenant-id=b`, log)

		c.stop()
		p.init() // 可以重复执行，不重置消费进度
		assert.Zero(t, tableSum(t, p.app("queue", "consumer", "lag"), "order.audit", "LAG"))

		// 刚停用的记录不到 30 天，任务不删
		expect(t, http.StatusOK, http.MethodPut, s.url+"/orders/1", map[string]any{"name": "Desk", "status": "inactive"})
		assert.Contains(t, p.app("job", "run", "order:purge_inactive"), "count=0")
		decode[product](t, p.app("order", "get", "1"))
		assert.Contains(t, p.app("job", "run", "product:purge_inactive"), "count=0")
	})

	t.Run("tenant databases by hand with database queue", func(t *testing.T) {
		t.Parallel()
		p := newProject(t, "--profile", "saas")
		p.moduleNew("order", "--with-queue", "--with-job")
		p.tenantDBsByHand("order")
		p.check()
		p.init()
		p.build()

		for _, tn := range []string{"a", "b"} {
			decode[product](t, p.app("order", "create", "--tenant-id", tn, "--name", "Desk "+tn))
		}
		c := p.consume()
		waitFor(t, time.Minute, func() (bool, string) {
			lag := tableSum(t, p.app("queue", "consumer", "lag"), "order.audit", "LAG")
			return lag == 0, fmt.Sprintf("lag %d\n%s", lag, c.output())
		})
		log := c.output()
		assert.Regexp(t, `msg="order created" channel=order id=1 name="Desk a" .*x-tenant-id=a`, log)
		assert.Regexp(t, `msg="order created" channel=order id=1 name="Desk b" .*x-tenant-id=b`, log)
		c.stop()
		assert.Contains(t, p.app("job", "run", "order:purge_inactive"), "count=0")
	})

	t.Run("kafka after the queue profile", func(t *testing.T) {
		t.Parallel()
		p := newProject(t, "--profile", "queue", "--queue", "kafka")
		p.moduleNew("order", "--with-queue")
		p.check()
		p.build()
		// 本机不一定有 Kafka：只校验合并后的配置，不连 broker
		p.write(".env", "KAFKA_BOOTSTRAP_SERVERS=127.0.0.1:9092\n")
		out := p.app("config", "check")
		for _, name := range []string{"book.import", "order.created", "order.audit.dlq", "group_id: order.audit", "acks: all"} {
			assert.Contains(t, out, name)
		}
	})
}

// tenantDBsByHand 把刚生成、迁移还没执行的模块 name 手工改成多库多租户：改 data 包的常量 Tenancy，
// 把迁移移到 tenant 分组、序号接在已有迁移的后面；business 分组空了就删掉目录（空的分组目录编译不过）。
// 模块的迁移要是 business 分组的最后一个：每个分组的序号要连续。
func (p *project) tenantDBsByHand(name string) {
	t := p.t
	t.Helper()
	p.edit("internal/module/"+name+"/data/data.go", "const Tenancy = idb.NoTenant", "const Tenancy = idb.TenantDBs")
	var moved int
	for _, file := range p.files("migrations/business") {
		_, rest, _ := strings.Cut(file, "_")
		if !strings.Contains(rest, "."+name+".") {
			continue
		}
		next := fmt.Sprintf("%06d_%s", len(p.files("migrations/tenant"))+1, rest)
		p.write("migrations/tenant/"+next, p.read("migrations/business/"+file))
		require.NoError(t, removeAll(p, "migrations/business/"+file))
		moved++
	}
	require.Equal(t, 1, moved, "the migration of %s", name)
	if len(p.files("migrations/business")) == 0 {
		require.NoError(t, removeAll(p, "migrations/business"))
	}
}

// tenantRowsByHand 把刚生成、迁移还没执行的模块 name（SQLite 的项目，没有 --with-job）手工改成单库多租户：
// 改常量 Tenancy，表加 tenant_id 列和索引，记录加 TenantID 字段、新建时填上，rows 按租户过滤。
func (p *project) tenantRowsByHand(name string) {
	t := p.t
	t.Helper()
	p.edit("internal/module/"+name+"/data/data.go", "const Tenancy = idb.NoTenant", "const Tenancy = idb.TenantRows")

	var migration string
	for _, file := range p.files("migrations/business") {
		if strings.Contains(file, "."+name+".") {
			migration = "migrations/business/" + file
		}
	}
	require.NotEmpty(t, migration, "the migration of %s", name)
	p.edit(migration, "    name        TEXT     NOT NULL,", "    tenant_id   TEXT     NOT NULL,\n    name        TEXT     NOT NULL,")
	p.write(migration, p.read(migration)+"CREATE INDEX idx_"+name+"s_tenant ON "+name+"s (tenant_id, id);\n")

	repo := "internal/module/" + name + "/data/" + name + ".go"
	p.edit(repo, "\tID          uint64    `json:\"id\"`\n", "\tID          uint64    `json:\"id\"`\n\tTenantID    string    `json:\"-\"`\n")
	p.edit(repo, "\tq := tx.Model(&record{})\n\treturn q\n", "\tq := tx.Model(&record{})\n"+
		"\tid, err := idb.TenantID(tx.Statement.Context)\n\tif err != nil {\n\t\t_ = q.AddError(err)\n\t\treturn q\n\t}\n"+
		"\treturn q.Where(\"tenant_id = ?\", id)\n")
	p.edit(repo, "\t\tif err := tx.Create(&rec).Error; err != nil {\n", "\t\tid, err := idb.TenantID(ctx)\n\t\tif err != nil {\n\t\t\treturn err\n\t\t}\n"+
		"\t\trec.TenantID = id\n\t\tif err := tx.Create(&rec).Error; err != nil {\n")
}

// addProductAndOrderItem 用参数 args 生成 product，改它的代码，再生成 order_item，检查改动和迁移都保留。
func (p *project) addProductAndOrderItem(args ...string) {
	t := p.t
	t.Helper()
	out := p.moduleNew("product", args...)
	assert.Contains(t, out, "Registered the module in cmd/app/main.go")
	migrations := p.files("migrations/business")
	require.Len(t, migrations, 1)
	migration := p.read("migrations/business/" + migrations[0])

	// 开发者改了 product
	const mine = "\n// 手写的代码，生成 order_item 后要保留\nvar _ = 1\n"
	p.write("internal/module/product/service/product.go", p.read("internal/module/product/service/product.go")+mine)

	out = p.moduleNew("order_item", args...)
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
