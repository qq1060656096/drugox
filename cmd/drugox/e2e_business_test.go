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

// TestE2EBusiness 是“开始自己的项目”：用空项目 empty（不写 --profile）生成项目，先加 product、改它，再加 order_item，
// 两个模块都要能注册、迁移、编译、测试和运行，且不影响已有的手写代码、配置和迁移。
// 生成的模块不分租户，空项目也不识别租户；分租户的两个子测试在 tenant-db 的项目里做（只有它有 internal/infra/idb），
// 照它的 idb 包文档“把模块改成分租户”的步骤手工改，见 tenantRowsByHand、tenantDBsByHand。
func TestE2EBusiness(t *testing.T) {
	t.Run("single database", func(t *testing.T) {
		t.Parallel()
		p := newProject(t)
		assert.Contains(t, p.read(".drugox.yaml"), "profile: empty", "the default profile")
		assert.NotContains(t, p.read("README.md"), "## 示例")
		assert.Empty(t, p.files("internal/module"), "the empty profile has no modules")
		assert.Empty(t, p.files("migrations/default"), "no module migrations")
		// 不分租户：没有按租户选库的 idb 包，配置里没有 tenant 段
		assert.Empty(t, p.files("internal/infra/idb"), "only the tenant-db profile has the idb package")
		assert.NotContains(t, p.read("config/config.yaml"), "\ntenant:")
		p.addProductAndOrderItem()
		p.check()
		p.init()
		p.init() // 可以重复执行
		p.build()

		created := decode[product](t, p.app("product", "create", "--name", "Desk"))
		assert.Equal(t, product{ID: 1, Name: "Desk", Status: "active"}, created)
		assert.Equal(t, "Desk", decode[product](t, p.app("product", "get", "1")).Name)
		p.appFails("product", "create")
		p.appFails("product", "get", "1", "--tenant-id", "a") // 没有这个参数

		// 请求带了 x-tenant-id 也一样：项目不识别租户
		s := p.serve()
		p.crud(s.url)
		assert.Equal(t, "Desk", decode[product](t, expect(t, http.StatusOK, http.MethodGet, s.url+"/products/1", nil, "x-tenant-id", "a")).Name)
		expect(t, http.StatusNotFound, http.MethodGet, s.url+"/books", nil)

		p.init() // 不清空数据
		assert.Equal(t, "Desk", decode[product](t, p.app("product", "get", "1")).Name)
	})

	t.Run("tenants in one database by hand", func(t *testing.T) {
		t.Parallel()
		p := newProject(t, "--profile", "tenant-db")
		config := p.read("config/config.yaml")
		tenant := p.files("migrations/tenant")
		p.addProductAndOrderItem("--with-job")
		assert.Equal(t, config, p.read("config/config.yaml"), "module new adds no producers, consumer groups or topics")
		p.tenantRowsByHand("product")
		assert.Len(t, p.files("migrations/default"), 2, "the table stays in the shared business database")
		assert.Equal(t, tenant, p.files("migrations/tenant"))
		p.check()
		p.init()
		p.build()

		decode[product](t, p.app("product", "create", "--tenant-id", "a", "--name", "Desk"))
		p.appFails("product", "get", "1", "--tenant-id", "b")
		p.appFails("product", "get", "1")
		// order_item 没有改，不分租户、不看租户
		decode[product](t, p.app("order_item", "create", "--name", "Line 0"))

		s := p.serve()
		a, b := []string{"x-tenant-id", "a"}, []string{"x-tenant-id", "b"}
		p.crud(s.url, a...)
		assert.Equal(t, "Desk", decode[product](t, expect(t, http.StatusOK, http.MethodGet, s.url+"/products/1", nil, a...)).Name)
		expect(t, http.StatusNotFound, http.MethodGet, s.url+"/products/1", nil, b...)
		expect(t, http.StatusBadRequest, http.MethodGet, s.url+"/products/1", nil)
		expect(t, http.StatusBadRequest, http.MethodGet, s.url+"/products/1", nil, "x-tenant-id", "bad tenant")
		// 共用一张表、ID 连续：b 读不到 a 的 1 号
		lamp := decode[product](t, expect(t, http.StatusCreated, http.MethodPost, s.url+"/products", map[string]any{"name": "Lamp"}, b...))
		for range 2 {
			assert.Equal(t, "Desk", decode[product](t, expect(t, http.StatusOK, http.MethodGet, s.url+"/products/1", nil, a...)).Name)
			expect(t, http.StatusNotFound, http.MethodGet, s.url+"/products/1", nil, b...)
			assert.Equal(t, "Lamp", decode[product](t, expect(t, http.StatusOK, http.MethodGet, fmt.Sprintf("%s/products/%d", s.url, lamp.ID), nil, b...)).Name)
		}
		expect(t, http.StatusNotFound, http.MethodGet, fmt.Sprintf("%s/products/%d", s.url, lamp.ID), nil, a...)

		// 任务处理所有租户的行，不用 --tenant-id；刚停用的记录不到 30 天，不删
		expect(t, http.StatusOK, http.MethodPut, fmt.Sprintf("%s/products/%d", s.url, lamp.ID), map[string]any{"name": "Lamp", "status": "inactive"}, b...)
		assert.Contains(t, p.app("job", "run", "product:purge_inactive"), "count=0")
		assert.Equal(t, "Lamp", decode[product](t, expect(t, http.StatusOK, http.MethodGet, fmt.Sprintf("%s/products/%d", s.url, lamp.ID), nil, b...)).Name)
	})

	t.Run("tenant databases by hand", func(t *testing.T) {
		t.Parallel()
		p := newProject(t, "--profile", "tenant-db")
		example := p.files("migrations/tenant")
		assert.Empty(t, p.files("migrations/default"), "the modules of the tenant-db profile are all in the tenant databases")
		// product 的迁移是 default 分组的最后一个，移走后这个分组的序号仍然连续
		p.moduleNew("setting")
		p.moduleNew("product", "--with-job")
		assert.Len(t, p.files("migrations/default"), 2, "generated modules are in the shared business database")
		assert.Equal(t, example, p.files("migrations/tenant"))
		p.tenantDBsByHand("product")
		assert.Len(t, p.files("migrations/tenant"), len(example)+1, "product")
		assert.Len(t, p.files("migrations/default"), 1, "setting")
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
		for _, name := range p.files("migrations/default") {
			require.NoError(t, removeAll(p, "migrations/default/"+name))
		}
		p.edit("cmd/app/main.go", "\t\"example.com/demo/internal/module/book\"\n", "")
		p.edit("cmd/app/main.go", "\t\t\tbook.Module(),\n", "")
		p.moduleNew("product")
		p.check()
	})
}

// TestE2EQueueAndJob 是“新建后发事件”和“后台清理”：用 --with-queue 生成的模块在配置里加上 topic、生产者和消费组，
// 新建记录后事件进队列，消费者处理它；--with-job 的任务分批删除停用的记录。
// 空项目不识别租户，事件和日志里没有 x-tenant-id；tenant-db 的项目里改成分租户的模块，事件带着发送时 ctx 里的租户。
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
		// 另一个模块订阅 order 的新建事件：事件的 ID 是数字，订阅的模块按同样的类型解码
		p.moduleNew("receipt", "--consume", "order.created")
		p.check()
		p.init()
		p.build()

		// 不运行消费者，事件留在队列里；项目不识别租户（配置里没有 tenant 段），请求带了 x-tenant-id 事件也不带租户
		decode[product](t, p.app("order", "create", "--name", "Desk"))
		s := p.serve()
		expect(t, http.StatusCreated, http.MethodPost, s.url+"/orders", map[string]any{"name": "Lamp"}, "x-tenant-id", "b")
		assert.Equal(t, 2, tableSum(t, p.app("queue", "consumer", "lag"), "order.audit", "LAG"))

		c := p.consume()
		waitFor(t, time.Minute, func() (bool, string) {
			out := p.app("queue", "consumer", "lag")
			lag := tableSum(t, out, "order.audit", "LAG") + tableSum(t, out, "receipt.consumer", "LAG")
			return lag == 0, fmt.Sprintf("lag %d\n%s", lag, c.output())
		})
		log := c.output()
		assert.Regexp(t, `msg="order created" channel=order id=1 name=Desk`, log)
		assert.Regexp(t, `msg="order created" channel=order id=2 name=Lamp`, log)
		assert.NotContains(t, log, "x-tenant-id")
		// 积压清零不等于处理成功：解码失败的消息也会让位置前进，所以还要看死信里没有东西
		assert.Equal(t, 2, strings.Count(log, `msg="receipt message handled"`), log)
		assert.Zero(t, tableSum(t, p.app("queue", "dead-letter", "list"), "receipt.consumer", "PENDING"))

		c.stop()
		p.init() // 可以重复执行，不重置消费进度
		assert.Zero(t, tableSum(t, p.app("queue", "consumer", "lag"), "order.audit", "LAG"))

		// 刚停用的记录不到 30 天，任务不删
		expect(t, http.StatusOK, http.MethodPut, s.url+"/orders/1", map[string]any{"name": "Desk", "status": "inactive"})
		assert.Contains(t, p.app("job", "run", "order:purge_inactive"), "count=0")
		decode[product](t, p.app("order", "get", "1"))
		assert.Contains(t, p.app("job", "run", "product:purge_inactive"), "count=0")

		// 已有的模块后来要处理一个 topic：先用应用的命令建好消费组、存进配置，这时应用还不能启动；
		// module consumer add 补上处理函数，从最早的消息开始处理
		s.stop()
		p.app("queue", "consumer", "create", "product.stats", "--connection", "main", "--topic", "order.created", "--auto-offset-reset", "earliest", "--save-config")
		config = p.read("config/config.yaml")
		assert.Contains(t, p.appFails("queue", "consumer", "run", "--all"), "product.stats")
		run(t, p.dir, "go", "tool", "drugox", "module", "consumer", "add", "product", "--connection", "main", "--topic", "order.created", "--group", "product.stats")
		assert.Equal(t, config, p.read("config/config.yaml"), "the group in the config keeps its settings")
		p.check()
		p.build()
		c = p.consume()
		waitFor(t, time.Minute, func() (bool, string) {
			lag := tableSum(t, p.app("queue", "consumer", "lag"), "product.stats", "LAG")
			return lag == 0, fmt.Sprintf("lag %d\n%s", lag, c.output())
		})
		assert.Equal(t, 2, strings.Count(c.output(), `msg="product message handled"`), c.output())
	})

	t.Run("queue tables in the business database", func(t *testing.T) {
		t.Parallel()
		// 队列库和业务库配成同一个库：两个分组的迁移都从序号 1 开始，各记各的进度，队列的表不会因为业务迁移
		// 执行过同一个序号而被跳过
		p := newProject(t, "--queue", "database")
		p.moduleNew("order", "--with-queue")
		p.edit("config/config.yaml", "runtime/queue.db?", "runtime/app.db?")
		p.init()
		p.init()
		p.build()
		status := p.app("migrate", "status")
		assert.Regexp(t, `(?m)^default\.default\s+sqlite\s+000001\s+000001\s+-$`, status)
		assert.Regexp(t, `(?m)^queue\.default\s+sqlite\s+000001\s+000001\s+-$`, status)

		decode[product](t, p.app("order", "create", "--name", "Desk"))
		c := p.consume()
		waitFor(t, time.Minute, func() (bool, string) {
			lag := tableSum(t, p.app("queue", "consumer", "lag"), "order.audit", "LAG")
			return lag == 0, fmt.Sprintf("lag %d\n%s", lag, c.output())
		})
		assert.Regexp(t, `msg="order created" channel=order id=1 name=Desk`, c.output())
	})

	t.Run("tenant databases by hand with database queue", func(t *testing.T) {
		t.Parallel()
		p := newProject(t, "--profile", "tenant-db")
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

// addProductAndOrderItem 用参数 args 生成 product，改它的代码，再生成 order_item，检查改动和迁移都保留。
func (p *project) addProductAndOrderItem(args ...string) {
	t := p.t
	t.Helper()
	out := p.moduleNew("product", args...)
	assert.Contains(t, out, "Registered the module in cmd/app/main.go")
	migrations := p.files("migrations/default")
	require.Len(t, migrations, 1)
	migration := p.read("migrations/default/" + migrations[0])

	// 开发者改了 product
	const mine = "\n// 手写的代码，生成 order_item 后要保留\nvar _ = 1\n"
	p.write("internal/module/product/service/product.go", p.read("internal/module/product/service/product.go")+mine)

	out = p.moduleNew("order_item", args...)
	assert.Contains(t, out, "Registered the module in cmd/app/main.go")
	assert.True(t, strings.HasSuffix(p.read("internal/module/product/service/product.go"), mine))
	assert.Equal(t, migration, p.read("migrations/default/"+migrations[0]))
	assert.Len(t, p.files("migrations/default"), 2)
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

	// 改完立即读到新值
	assert.Equal(t, "Chair", decode[product](t, expect(t, http.StatusOK, http.MethodGet, url+"/products/2", nil, header...)).Name)
	expect(t, http.StatusOK, http.MethodPut, url+"/products/2", map[string]any{"name": "Chair 2", "status": "inactive"}, header...)
	got := decode[product](t, expect(t, http.StatusOK, http.MethodGet, url+"/products/2", nil, header...))
	assert.Equal(t, product{ID: 2, Name: "Chair 2", Status: "inactive"}, got)
	expect(t, http.StatusNoContent, http.MethodDelete, url+"/products/2", nil, header...)
	expect(t, http.StatusNotFound, http.MethodGet, url+"/products/2", nil, header...)

	item := decode[product](t, expect(t, http.StatusCreated, http.MethodPost, url+"/order_items", map[string]any{"name": "Line 1"}, header...))
	assert.Equal(t, "Line 1", decode[product](t, expect(t, http.StatusOK, http.MethodGet, url+"/order_items/"+itoa(item.ID), nil, header...)).Name)
}
