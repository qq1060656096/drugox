package cli

import (
	"bytes"
	"go/format"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// consumerAdd 用 drugox 版本 v0.1.0 在项目根目录 dir 里执行 module consumer add，返回输出。
func consumerAdd(t *testing.T, dir string, opts consumerAddOptions) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := runConsumerAdd(t.Context(), &out, dir, opts, "v0.1.0")
	return out.String(), err
}

// changedFiles 返回 before 和 after（见 projectFiles）里不一样的文件名：新建的前面是 +，改过的前面是 ~，删掉的前面是 -。
func changedFiles(before, after map[string]string) []string {
	var diff []string
	for name, text := range after {
		if old, ok := before[name]; !ok {
			diff = append(diff, "+"+name)
		} else if old != text {
			diff = append(diff, "~"+name)
		}
	}
	for name := range before {
		if _, ok := after[name]; !ok {
			diff = append(diff, "-"+name)
		}
	}
	return diff
}

// assertOnlyAdded 检查 after 是在 before 里只加内容得到的：before 的每一行（不看行内空白，gofmt 会重新对齐）按原来的顺序都在。
func assertOnlyAdded(t *testing.T, before, after, name string) {
	t.Helper()
	squeeze := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	lines := strings.Split(after, "\n")
	i := 0
	for _, want := range strings.Split(before, "\n") {
		for i < len(lines) && squeeze(lines[i]) != squeeze(want) {
			i++
		}
		if !assert.Less(t, i, len(lines), "%s: this line is gone: %s", name, want) {
			return
		}
		i++
	}
}

// addGroup 在项目 dir 的配置文件的连接 main 下加上 topic 和订阅 subscribed 的消费组 group，像 queue consumer create --save-config 存的那样。
func addGroup(t *testing.T, dir, group, onExhausted string, subscribed ...string) {
	t.Helper()
	q := queueConfig{"consumers": "- group_id: " + group + "\n  topics: [" + strings.Join(subscribed, ", ") + "]\n  attempts: 5\n  on_exhausted: " + onExhausted + "\n"}
	for _, topic := range subscribed {
		q["topics"] += "- name: " + topic + "\n  partitions: 3\n  retention: 7h\n"
	}
	after, err := addQueueConfig([]byte(readText(t, dir, "config/config.yaml")), "main", q)
	require.NoError(t, err)
	writeText(t, dir, "config/config.yaml", string(after))
}

// TestConsumerAdd 检查给没有消费者的模块加消费处理：新建的文件、注册和配置都齐，已有的内容只加不改。
func TestConsumerAdd(t *testing.T) {
	dir := newProject(t, "--profile", "lite")
	_, err := queueAdd(t, dir, queueAddOptions{Kind: "database"})
	require.NoError(t, err)
	before := projectFiles(t, dir)
	out, err := consumerAdd(t, dir, consumerAddOptions{Module: "book", Connection: "main", Topic: "mall.order-paid", Group: "book.mall.order-paid"})
	require.NoError(t, err)

	const module = "internal/module/book/"
	after := projectFiles(t, dir)
	assert.ElementsMatch(t, []string{
		"+" + module + "entry/consumer.go", "+" + module + "entry/consumer_test.go",
		"+" + module + "service/event.go", "+" + module + "service/event_test.go",
		"~" + module + "module.go", "~config/config.yaml",
	}, changedFiles(before, after))
	for name, text := range after {
		if before[name] == text {
			continue
		}
		assertOnlyAdded(t, before[name], text, name)
		for _, s := range []string{"product", "Product", "shop.", "drugox/templates", "drugox:"} {
			assert.NotContains(t, text, s, name)
		}
		if filepath.Ext(name) == ".go" {
			formatted, err := format.Source([]byte(text))
			require.NoError(t, err, name)
			assert.Equal(t, string(formatted), text, "%s is formatted", name)
		}
	}

	mod := after[module+"module.go"]
	assert.Contains(t, mod, "const (\n\tconnection         = \"main\"                 // queue 段里的连接\n\tgroupMallOrderPaid = \"book.mall.order-paid\" // 处理 mall.order-paid 的消费组\n)\n")
	assert.Contains(t, mod, "\t\tConsumers: func(a *app.App) []app.Consumer {\n"+
		"\t\t\tc := entry.NewConsumer(a.Log.Channel(\"book\"), func() *service.BookService { return svc })\n"+
		"\t\t\treturn []app.Consumer{\n\t\t\t\t{Connection: connection, GroupID: groupMallOrderPaid, Handler: c.MallOrderPaid},\n\t\t\t}\n\t\t},\n")
	assert.Contains(t, after[module+"service/event.go"], "func (s *BookService) HandleMallOrderPaid(ctx context.Context, ev *MallOrderPaidEvent) error {")
	assert.Contains(t, after[module+"service/event_test.go"], "svc := &BookService{}", "the test does not need the arguments of NewBookService")

	cfg, err := readYAML(filepath.Join(dir, "config/config.yaml"))
	require.NoError(t, err)
	assert.Equal(t, map[string][]string{
		"topics": {"mall.order-paid", "book.mall.order-paid.dlq"}, "consumers": {"book.mall.order-paid"},
	}, existingQueueNames(cfg, "main"))

	assert.Contains(t, out, "Added the handling of topic mall.order-paid to module book, consumer group book.mall.order-paid\n")
	assert.Contains(t, out, "Added to the queue connection main in config/config.yaml:\n  + topics: mall.order-paid, book.mall.order-paid.dlq\n  + consumers: book.mall.order-paid\n")
	assert.Contains(t, out, "  make init      # create the topics and the consumer group\n")
	assert.Contains(t, out, "in internal/module/book/service/event.go; id is decoded as a string")
	assert.NotContains(t, out, "by hand")

	// 第二个 topic：接在已有的后面，共用的 Consumer、consumeError、ErrRejected 不重复
	_, err = consumerAdd(t, dir, consumerAddOptions{Module: "book", Connection: "main", Topic: "mall.refund", Group: "book.refund"})
	require.NoError(t, err)
	second := projectFiles(t, dir)
	assert.ElementsMatch(t, []string{
		"~" + module + "entry/consumer.go", "~" + module + "entry/consumer_test.go",
		"~" + module + "service/event.go", "~" + module + "service/event_test.go",
		"~" + module + "module.go", "~config/config.yaml",
	}, changedFiles(after, second))
	for name, text := range second {
		assertOnlyAdded(t, after[name], text, name)
	}
	consumer := second[module+"entry/consumer.go"]
	for _, s := range []string{"type Consumer struct", "func NewConsumer(", "func consumeError(", "service.ErrRejected"} {
		assert.Equal(t, 1, strings.Count(consumer, s), s)
	}
	assert.Less(t, strings.Index(consumer, ") MallRefund("), strings.Index(consumer, "// consumeError "), "the methods stay together")
	assert.Contains(t, consumer, `c.log.InfoContext(ctx, "book message handled")`)
	assert.Equal(t, 1, strings.Count(second[module+"service/event.go"], "ErrRejected = errors.New"))
	assert.Equal(t, 1, strings.Count(second[module+"entry/consumer_test.go"], "func TestConsumeError("))
	mod = second[module+"module.go"]
	assert.Equal(t, 1, strings.Count(mod, "const ("))
	assert.Contains(t, mod, "GroupID: groupMallOrderPaid, Handler: c.MallOrderPaid},\n\t\t\t\t{Connection: connection, GroupID: groupMallRefund, Handler: c.MallRefund},\n")
}

// TestConsumerAddMatchesModuleNew 检查加给已有模块的代码和 module new --consume 生成的一样：两边来自同一份样板。
func TestConsumerAddMatchesModuleNew(t *testing.T) {
	want := newProject(t, "--queue", "database")
	_, err := moduleNew(t, want, moduleNewOptions{Name: "receipt", Consume: "receipt"}, "v0.1.0")
	require.NoError(t, err)
	got := newProject(t, "--queue", "database")
	_, err = moduleNew(t, got, moduleNewOptions{Name: "receipt"}, "v0.1.0")
	require.NoError(t, err)
	_, err = consumerAdd(t, got, consumerAddOptions{Module: "receipt", Connection: "main", Topic: "receipt", Group: "receipt.consumer"})
	require.NoError(t, err)
	for _, name := range []string{"internal/module/receipt/entry/consumer.go", "internal/module/receipt/service/event.go", "config/config.yaml"} {
		assert.Equal(t, readText(t, want, name), readText(t, got, name), name)
	}
}

// TestConsumerAddConfiguredGroup 检查消费组已经在配置里时配置不动，只补处理函数；丢弃失败消息的消费组，注释和提示里不说死信。
func TestConsumerAddConfiguredGroup(t *testing.T) {
	for _, tt := range []struct {
		onExhausted string
		drop        bool
	}{{"drop", true}, {"dead_letter", false}} {
		t.Run(tt.onExhausted, func(t *testing.T) {
			dir := newProject(t, "--profile", "lite")
			_, err := queueAdd(t, dir, queueAddOptions{Kind: "kafka"})
			require.NoError(t, err)
			addGroup(t, dir, "group3", tt.onExhausted, "topic2")
			config := readText(t, dir, "config/config.yaml")
			out, err := consumerAdd(t, dir, consumerAddOptions{Module: "book", Connection: "main", Topic: "topic2", Group: "group3"})
			require.NoError(t, err)
			assert.Equal(t, config, readText(t, dir, "config/config.yaml"))
			assert.Contains(t, readText(t, dir, "internal/module/book/module.go"), `groupTopic2 = "group3" // `)
			assert.Contains(t, out, "Consumer group group3 was already in config/config.yaml; its settings are left as they are\n")
			assert.NotContains(t, out, "Added to the queue connection")
			assert.Contains(t, out, "  make init ", "the topic is declared in the project, so it is its own")
			assert.Equal(t, tt.drop, strings.Contains(out, "Its on_exhausted is drop"))
			assert.Equal(t, tt.drop, strings.Contains(out, "or they all fail to decode and are dropped"))
			for _, name := range []string{"entry/consumer.go", "entry/consumer_test.go", "service/event.go", "service/event_test.go"} {
				text := readText(t, dir, "internal/module/book/"+name)
				if tt.drop {
					assert.NotContains(t, text, "死信", name)
					assert.NotContains(t, text, "dead letter", name)
				} else {
					assert.Contains(t, text, "死信", name)
				}
			}
		})
	}
}

// TestConsumerAddKeepsConsumer 检查模块自己写的消费者照它的样子接着加：没有 log 字段时不写日志，它的 consumeError 加上 ErrRejected。
func TestConsumerAddKeepsConsumer(t *testing.T) {
	dir := newProject(t, "--profile", "queue")
	before := projectFiles(t, dir)
	_, err := consumerAdd(t, dir, consumerAddOptions{Module: "bookimport", Connection: "main", Topic: "order.created", Group: "bookimport.order.created"})
	require.NoError(t, err)
	const module = "internal/module/bookimport/"
	after := projectFiles(t, dir)
	for name, text := range after {
		assertOnlyAdded(t, before[name], text, name)
	}
	consumer := after[module+"entry/consumer.go"]
	assert.Contains(t, consumer, "func (c *Consumer) OrderCreated(")
	assert.NotContains(t, consumer, "c.log")
	assert.NotContains(t, consumer, "写一行日志")
	assert.Contains(t, consumer, "\tif errors.Is(err, service.ErrRejected) {\n\t\treturn mqueue.Permanent(err)\n\t}\n\treturn err\n}\n")
	test := after[module+"entry/consumer_test.go"]
	assert.Contains(t, test, "c := &Consumer{svc: func() *service.BookImportService {")
	assert.Equal(t, 1, strings.Count(test, "func TestConsumeError("), "the module tests its own consumeError")
	assert.Contains(t, after[module+"module.go"], "Handler: c.BookImport},\n\t\t\t\t{Connection: connection, GroupID: groupOrderCreated, Handler: c.OrderCreated},\n")

	// consumeError 的结尾不是 return err 时不改它，说明要手工加什么
	dir = newProject(t, "--profile", "queue")
	file := module + "entry/consumer.go"
	writeText(t, dir, file, strings.Replace(readText(t, dir, file), "\treturn err\n}\n", "\treturn fmt.Errorf(\"import: %w\", err)\n}\n", 1))
	out, err := consumerAdd(t, dir, consumerAddOptions{Module: "bookimport", Connection: "main", Topic: "order.created", Group: "bookimport.order.created"})
	require.NoError(t, err)
	assert.NotContains(t, readText(t, dir, file), "ErrRejected")
	assert.Contains(t, out, "consumeError in "+file+" is left as it is: make it return mqueue.Permanent for service.ErrRejected")
}

// TestConsumerAddManualRegistration 检查定不了谁处理消息的模块：代码照样生成，要加进 module.go 的内容打印出来，module.go 不动。
func TestConsumerAddManualRegistration(t *testing.T) {
	dir := newProject(t, "--profile", "saas", "--queue", "database")
	for _, tt := range []struct {
		module, service, reason string
		newService              bool
	}{
		{"goods", "GoodsService", "no variable in Module holds the GoodsService", false},
		{"account", "AccountService", "no variable in Module holds the AccountService", true},
		// 两个 service 变量都不是和模块同名的 TenantsService
		{"tenants", "TenantsService", "no variable in Module holds the TenantsService", true},
	} {
		t.Run(tt.module, func(t *testing.T) {
			module := "internal/module/" + tt.module
			before := readText(t, dir, module+"/module.go")
			out, err := consumerAdd(t, dir, consumerAddOptions{Module: tt.module, Connection: "main", Topic: "order.created", Group: tt.module + ".order.created"})
			require.NoError(t, err)
			assert.Equal(t, before, readText(t, dir, module+"/module.go"))
			assert.Contains(t, readText(t, dir, module+"/service/event.go"), "func (s *"+tt.service+") HandleOrderCreated(")
			if tt.newService {
				assert.Contains(t, readText(t, dir, module+"/service/"+tt.module+".go"), "func New"+tt.service+"() *"+tt.service)
			}
			assert.Contains(t, out, "Could not register the consumer group in "+module+"/module.go ("+tt.reason+")")
			assert.Contains(t, out, "\n  \tgroupOrderCreated = \""+tt.module+".order.created\" // ")
			assert.Contains(t, out, "\n  Consumers: func(a *app.App) []app.Consumer {\n  \tc := entry.NewConsumer(")
			assert.Contains(t, out, "\n  make the changes listed above by hand\n")
		})
	}
}

// TestConsumerAddSeveralServices 检查 Module 函数里有几个 service 变量的模块（如加过资源的）：其中正好一个是和模块同名的
// service 时由它处理消息，消费组照样自动注册；同名的有几个时定不了用哪个变量，要手工注册。
func TestConsumerAddSeveralServices(t *testing.T) {
	const (
		module = "internal/module/order/"
		own    = "\tvar svc *service.OrderService\n"
	)
	// setup 生成模块 order，把 module.go 里声明 svc 的那一行换成 vars，返回项目目录
	setup := func(t *testing.T, vars string) string {
		t.Helper()
		dir := newProject(t, "--queue", "database")
		_, err := moduleNew(t, dir, moduleNewOptions{Name: "order"}, "v0.1.0")
		require.NoError(t, err)
		mod := readText(t, dir, module+"module.go")
		require.Equal(t, 1, strings.Count(mod, own), "module.go declares svc once")
		// 这些测试不编译项目，不用真的有 OrderItemService
		writeText(t, dir, module+"module.go", strings.Replace(mod, own, vars, 1))
		return dir
	}
	opts := consumerAddOptions{Module: "order", Connection: "main", Topic: "mall.paid", Group: "order.mall.paid"}

	t.Run("one variable of the module's own service", func(t *testing.T) {
		dir := setup(t, own+"\tvar orderItemSvc *service.OrderItemService\n")
		before := readText(t, dir, module+"module.go")
		out, err := consumerAdd(t, dir, opts)
		require.NoError(t, err)

		mod := readText(t, dir, module+"module.go")
		assertOnlyAdded(t, before, mod, module+"module.go")
		assert.Contains(t, mod, "\t\tConsumers: func(a *app.App) []app.Consumer {\n"+
			"\t\t\tc := entry.NewConsumer(a.Log.Channel(\"order\"), func() *service.OrderService { return svc })\n"+
			"\t\t\treturn []app.Consumer{\n\t\t\t\t{Connection: connection, GroupID: groupMallPaid, Handler: c.MallPaid},\n\t\t\t}\n\t\t},\n")
		assert.NotContains(t, mod, "return orderItemSvc", "the other service is not the one that handles the messages")
		event := readText(t, dir, module+"service/event.go")
		assert.Contains(t, event, "func (s *OrderService) HandleMallPaid(ctx context.Context, ev *MallPaidEvent) error {")
		assert.NotContains(t, event, "OrderItemService")
		assert.Contains(t, readText(t, dir, module+"entry/consumer.go"), "svc func() *service.OrderService")
		assert.Contains(t, out, "Added the handling of topic mall.paid to module order, consumer group order.mall.paid\n")
		assert.NotContains(t, out, "Could not register")
		assert.NotContains(t, out, "by hand")
	})

	t.Run("two variables of the module's own service", func(t *testing.T) {
		dir := setup(t, "\tvar svc, backup *service.OrderService\n\tvar orderItemSvc *service.OrderItemService\n")
		before := readText(t, dir, module+"module.go")
		out, err := consumerAdd(t, dir, opts)
		require.NoError(t, err)

		assert.Equal(t, before, readText(t, dir, module+"module.go"))
		assert.Contains(t, readText(t, dir, module+"service/event.go"), "func (s *OrderService) HandleMallPaid(")
		assert.Contains(t, out, "Could not register the consumer group in "+module+"module.go (Module has 2 variables that hold the OrderService)")
		assert.Contains(t, out, "func() *service.OrderService { return svc })", "the code to add by hand keeps the sample's variable")
		assert.Contains(t, out, "\n  make the changes listed above by hand\n")
	})
}

// TestConsumerAddTopicOfAnotherModule 检查 topic 是本项目别的模块发的新建事件时，消息的 ID 按数字解码。
func TestConsumerAddTopicOfAnotherModule(t *testing.T) {
	dir := newProject(t, "--queue", "kafka")
	for _, opts := range []moduleNewOptions{{Name: "order", Queue: true}, {Name: "points"}} {
		_, err := moduleNew(t, dir, opts, "v0.1.0")
		require.NoError(t, err)
	}
	out, err := consumerAdd(t, dir, consumerAddOptions{Module: "points", Connection: "main", Topic: "order.created", Group: "points.order.created"})
	require.NoError(t, err)
	assert.Contains(t, readText(t, dir, "internal/module/points/service/event.go"), "\tID uint64 `json:\"id\" validate:\"required\"`\n")
	assert.Contains(t, out, "  + topics: points.order.created.dlq\n  + consumers: points.order.created\n", "the topic is declared already")
	assert.Contains(t, out, "its id is a number, as internal/module/order sends it")
	assert.Contains(t, out, "  make init ")

	// 配置里没有的 Kafka topic 可能是别的系统的，不能让 make init 建出来
	out, err = consumerAdd(t, dir, consumerAddOptions{Module: "points", Connection: "main", Topic: "mall.paid", Group: "points.mall.paid"})
	require.NoError(t, err)
	assert.Contains(t, out, "  go run ./cmd/app queue topic list mall.paid ")
	assert.Contains(t, out, "  go run ./cmd/app queue topic create points.mall.paid.dlq ")
	assert.Contains(t, out, "  go run ./cmd/app queue consumer create points.mall.paid ")
	assert.NotContains(t, out, "  make init ")
}

// TestConsumerAddConnection 检查 topic 和消费组加在 --connection 指明的连接下，模块里每个连接有自己的常量。
func TestConsumerAddConnection(t *testing.T) {
	const conn = "product-events" // 连接名里有样板的名字 product，不能被换掉
	dir := newProject(t, "--queue", "database")
	for _, opts := range []moduleNewOptions{{Name: "order", Queue: true}, {Name: "points"}} {
		_, err := moduleNew(t, dir, opts, "v0.1.0")
		require.NoError(t, err)
	}
	writeText(t, dir, "config/config.yaml", strings.TrimRight(readText(t, dir, "config/config.yaml"), "\n")+"\n"+connectionSnippet("kafka", conn)+"\n")
	before := projectFiles(t, dir)
	names := func(conn string) map[string][]string {
		cfg, err := readYAML(filepath.Join(dir, "config/config.yaml"))
		require.NoError(t, err)
		return existingQueueNames(cfg, conn)
	}
	main := names("main")

	// 模块还没有连接常量
	out, err := consumerAdd(t, dir, consumerAddOptions{Module: "points", Connection: conn, Topic: "order.created", Group: "points.stats"})
	require.NoError(t, err)
	mod := readText(t, dir, "internal/module/points/module.go")
	assert.Contains(t, mod, "\tconnection        = \"product-events\" // queue 段里的连接\n\tgroupOrderCreated = \"points.stats\"   // ")
	assert.Contains(t, mod, "{Connection: connection, GroupID: groupOrderCreated, Handler: c.OrderCreated},")
	assert.Equal(t, main, names("main"), "the other connection is left alone")
	assert.Equal(t, map[string][]string{"topics": {"order.created", "points.stats.dlq"}, "consumers": {"points.stats"}}, names(conn))
	assert.Contains(t, out, "Added to the queue connection product-events in config/config.yaml:\n")
	assert.Contains(t, readText(t, dir, "internal/module/points/service/event.go"), "\tID string ", "module order sends its order.created on another connection")
	assert.Contains(t, out, "  go run ./cmd/app queue topic list order.created --connection product-events ", "the connection is Kafka although the project's queue is not")
	assert.Contains(t, out, "  go run ./cmd/app queue topic create points.stats.dlq --connection product-events ")
	assert.Contains(t, out, "  go run ./cmd/app queue consumer create points.stats --connection product-events ")

	// 模块已经在用另一个连接：另加一个常量，接在同一个常量块里；第二次用同一个连接时不重复加
	for _, topic := range []string{"mall.paid", "mall.refund"} {
		_, err = consumerAdd(t, dir, consumerAddOptions{Module: "order", Connection: conn, Topic: topic, Group: "order." + topic})
		require.NoError(t, err)
	}
	const file = "internal/module/order/module.go"
	mod = readText(t, dir, file)
	assertOnlyAdded(t, before[file], mod, file)
	assert.Equal(t, 1, strings.Count(mod, "const ("))
	assert.Equal(t, 1, strings.Count(mod, `= "product-events"`))
	assert.Regexp(t, `(?m)^\tconnectionProductEvents += "product-events" +// queue 段里的连接$`, mod)
	assert.Contains(t, mod, "\t\t\t\t{Connection: connection, GroupID: groupAudit, Handler: c.OrderCreated},\n"+
		"\t\t\t\t{Connection: connectionProductEvents, GroupID: groupMallPaid, Handler: c.MallPaid},\n"+
		"\t\t\t\t{Connection: connectionProductEvents, GroupID: groupMallRefund, Handler: c.MallRefund},\n")
	formatted, err := format.Source([]byte(mod))
	require.NoError(t, err)
	assert.Equal(t, string(formatted), mod)

	// 两个连接上可以有同名的消费组，各自注册各自的处理函数
	config, err := addQueueConfig([]byte(readText(t, dir, "config/config.yaml")), conn, queueConfig{
		"topics":    "- name: mall.closed\n  partitions: 1\n  retention: 1h\n",
		"consumers": "- group_id: order.audit\n  topics: [mall.closed]\n  on_exhausted: drop\n",
	})
	require.NoError(t, err)
	writeText(t, dir, "config/config.yaml", string(config))
	_, err = consumerAdd(t, dir, consumerAddOptions{Module: "points", Connection: conn, Topic: "mall.closed", Group: "order.audit"})
	require.NoError(t, err)
	assert.Equal(t, string(config), readText(t, dir, "config/config.yaml"))
	_, err = consumerAdd(t, dir, consumerAddOptions{Module: "points", Connection: "main", Topic: "order.created", Group: "order.audit"})
	require.ErrorIs(t, err, errConsumerExists)
}

// TestConsumerAddOptions 检查 --dry-run 什么都不改，--no-save-config 只打印配置，写法特殊的配置打印出来手工加。
func TestConsumerAddOptions(t *testing.T) {
	project := func(t *testing.T) (dir string, before map[string]string) {
		dir = newProject(t, "--queue", "database")
		_, err := moduleNew(t, dir, moduleNewOptions{Name: "order"}, "v0.1.0")
		require.NoError(t, err)
		return dir, projectFiles(t, dir)
	}
	opts := consumerAddOptions{Module: "order", Connection: "main", Topic: "paid", Group: "order.paid"}
	t.Run("dry run", func(t *testing.T) {
		dir, before := project(t)
		o := opts
		o.DryRun = true
		out, err := consumerAdd(t, dir, o)
		require.NoError(t, err)
		assert.Equal(t, before, projectFiles(t, dir))
		assert.Contains(t, out, "Would add the handling of topic paid to module order, consumer group order.paid\n")
		assert.Contains(t, out, "Would create files:\n  internal/module/order/service/event.go\n")
		assert.Contains(t, out, "Would change files:\n  internal/module/order/module.go\n  config/config.yaml\n")
		assert.Contains(t, out, "Would add to the queue connection main in config/config.yaml:\n")
		assert.NotContains(t, out, "Next steps")
	})
	t.Run("no save config", func(t *testing.T) {
		dir, before := project(t)
		require.NoError(t, os.Remove(filepath.Join(dir, "config/config.yaml")))
		o := opts
		o.NoSaveConfig = true
		out, err := consumerAdd(t, dir, o)
		require.NoError(t, err)
		assert.NotContains(t, changedFiles(before, projectFiles(t, dir)), "~config/config.yaml")
		assert.Contains(t, out, "Not saved to config/config.yaml (--no-save-config)")
		assert.Contains(t, out, "    topics:\n      - name: paid ")
		assert.Contains(t, out, "    consumers:\n      - group_id: order.paid ")
	})
	t.Run("config that cannot be edited", func(t *testing.T) {
		dir, _ := project(t)
		config := strings.Replace(readText(t, dir, "config/config.yaml"), "  - name: main", "  - name: main\n    topics: [{name: a, partitions: 1, retention: 1h}]", 1)
		writeText(t, dir, "config/config.yaml", config)
		out, err := consumerAdd(t, dir, opts)
		require.NoError(t, err)
		assert.Equal(t, config, readText(t, dir, "config/config.yaml"))
		assert.Contains(t, out, "Could not add the queue settings to config/config.yaml")
		assert.Contains(t, out, "make the changes listed above by hand")
	})
	t.Run("undo", func(t *testing.T) {
		dir, before := project(t)
		p := addPlan{content: map[string][]byte{"new.go": []byte("package a\n")}, perm: map[string]fs.FileMode{"new.go": 0o644}, created: []string{"new.go"}, edits: []fileEdit{
			{File: "go.mod", Before: before["go.mod"], After: "changed"},
			{File: "README.md", Before: "not what the file has", After: "changed"},
		}}
		require.ErrorContains(t, p.applyOrUndo(dir), "README.md changed while the command was running")
		assert.Equal(t, before, projectFiles(t, dir), "what was already written is undone")
	})
}

func TestConsumerAddErrors(t *testing.T) {
	const module = "internal/module/book/"
	tests := []struct {
		name    string
		args    []string // drugox new 的参数，为空时是带队列的 queue 项目
		opts    consumerAddOptions
		setup   func(t *testing.T, dir string)
		wantErr string
		target  error
	}{
		{name: "nothing given", opts: consumerAddOptions{Module: "book"},
			wantErr: "--connection is required: a connection in the queue section of config/config.yaml, e.g. main\n" +
				"--topic is required: the topic to consume\n" +
				"--group is required: the consumer group that handles the topic, e.g. book.stats"},
		{name: "no connection", opts: consumerAddOptions{Module: "book", Topic: "a", Group: "book.a"}, wantErr: "--connection is required"},
		{name: "no topic", opts: consumerAddOptions{Module: "book", Connection: "main", Group: "book.a"}, wantErr: "--topic is required"},
		{name: "no group", opts: consumerAddOptions{Module: "book", Connection: "main", Topic: "a"}, wantErr: "--group is required"},
		{name: "invalid connection", opts: consumerAddOptions{Module: "book", Connection: "a b", Topic: "a", Group: "book.a"}, wantErr: `invalid --connection "a b"`},
		{name: "unknown connection", opts: consumerAddOptions{Module: "book", Connection: "events", Topic: "a", Group: "book.a"}, target: errMissingConfig,
			wantErr: "connection events is not in the queue section of config/config.yaml, the connections are: main\n" +
				"to use a new connection, copy this to the end of the queue section, change the values and run this again\n" +
				"queue:  # already in the file, copy only the lines below\n" + connectionSnippet("database", "events")},
		{name: "invalid topic", opts: consumerAddOptions{Module: "book", Connection: "main", Topic: "a b", Group: "book.a"}, wantErr: `invalid --topic "a b"`},
		{name: "invalid group", opts: consumerAddOptions{Module: "book", Connection: "main", Topic: "a", Group: "a/b"}, wantErr: `invalid --group "a/b"`},
		{name: "invalid module", opts: consumerAddOptions{Module: "../book", Connection: "main", Topic: "a", Group: "book.a"}, wantErr: `invalid name "../book"`},
		{name: "unknown module", opts: consumerAddOptions{Module: "boook", Connection: "main", Topic: "a", Group: "boook.a"}, target: errModuleNotFound,
			wantErr: "module boook not found: internal/module/boook/module.go does not exist; the modules of this project are book, bookimport"},
		{name: "no modules", args: []string{"--queue", "database"}, opts: consumerAddOptions{Module: "book", Connection: "main", Topic: "a", Group: "book.a"}, target: errModuleNotFound,
			wantErr: "generate it with drugox module new book"},
		{name: "no queue", args: []string{"--profile", "lite"}, opts: consumerAddOptions{Module: "book", Connection: "main", Topic: "a", Group: "book.a"}, target: errMissingConfig,
			wantErr: "module consumer add needs a message queue, but .drugox.yaml says queue: none; to add one to this project, run drugox queue add database (or kafka)"},
		{name: "no database", args: []string{"--profile", "hello"}, opts: consumerAddOptions{Module: "hello", Connection: "main", Topic: "a", Group: "hello.a"}, target: errNoDatabase,
			wantErr: "this project has no message queue, and none can be added because it has no database"},
		{name: "no queue command", opts: consumerAddOptions{Module: "book", Connection: "main", Topic: "a", Group: "book.a"}, target: errMissingConfig,
			setup:   func(t *testing.T, dir string) { withCommands(t, dir, "serve") },
			wantErr: "module consumer add needs the queue command in the app"},
		{name: "other drugox version", opts: consumerAddOptions{Module: "book", Connection: "main", Topic: "a", Group: "book.a"}, target: errVersionMismatch,
			setup: func(t *testing.T, dir string) {
				writeText(t, dir, "go.mod", strings.ReplaceAll(readText(t, dir, "go.mod"), "v0.1.0", "v0.2.0"))
			}, wantErr: "run go tool drugox module consumer add book in the project"},
		{name: "no config file", opts: consumerAddOptions{Module: "book", Connection: "main", Topic: "a", Group: "book.a"}, target: errMissingConfig,
			setup: func(t *testing.T, dir string) {
				require.NoError(t, os.Remove(filepath.Join(dir, "config/config.yaml")))
			},
			wantErr: "config/config.yaml not found"},
		{name: "group has a handler", opts: consumerAddOptions{Module: "book", Connection: "main", Topic: "book.import", Group: "book.importer"}, target: errConsumerExists,
			wantErr: "consumer group book.importer already has a handler in internal/module/bookimport/module.go"},
		{name: "group of another topic", opts: consumerAddOptions{Module: "book", Connection: "main", Topic: "a", Group: "group3"}, target: errConsumerMismatch,
			setup:   func(t *testing.T, dir string) { addGroup(t, dir, "group3", "drop", "topic2") },
			wantErr: "consumer group group3 in config/config.yaml subscribes to topic2, not to a"},
		{name: "group of several topics", opts: consumerAddOptions{Module: "book", Connection: "main", Topic: "topic2", Group: "group3"}, target: errConsumerMismatch,
			setup:   func(t *testing.T, dir string) { addGroup(t, dir, "group3", "drop", "topic2", "topic3") },
			wantErr: "subscribes to several topics (topic2, topic3)"},
		{name: "group of another connection", opts: consumerAddOptions{Module: "book", Connection: "main", Topic: "topic2", Group: "group3"}, target: errConsumerMismatch,
			setup: func(t *testing.T, dir string) {
				addGroup(t, dir, "group3", "drop", "topic2")
				config := strings.Replace(readText(t, dir, "config/config.yaml"), "  - name: main", "  - name: test", 1)
				writeText(t, dir, "config/config.yaml", strings.TrimRight(config, "\n")+"\n"+connectionSnippet("database", "main")+"\n")
			}, wantErr: "consumer group group3 is under the queue connection test in config/config.yaml, not under main; use --connection test, or another --group"},
		{name: "name taken", opts: consumerAddOptions{Module: "book", Connection: "main", Topic: "paid", Group: "book.paid"}, target: errConsumerExists,
			setup: func(t *testing.T, dir string) {
				writeText(t, dir, module+"service/paid.go", "package service\n\n// PaidEvent 已经有了。\ntype PaidEvent struct{}\n")
			}, wantErr: module + "service/paid.go already has PaidEvent"},
		{name: "own Consumer", opts: consumerAddOptions{Module: "book", Connection: "main", Topic: "paid", Group: "book.paid"}, target: errConsumerMismatch,
			setup: func(t *testing.T, dir string) {
				writeText(t, dir, module+"entry/own.go", "package entry\n\n// Consumer 是自己写的。\ntype Consumer struct{ n int }\n")
			}, wantErr: "Consumer in " + module + "entry/own.go has no field svc func() *service.XxxService"},
		{name: "import name taken", opts: consumerAddOptions{Module: "book", Connection: "main", Topic: "paid", Group: "book.paid"}, target: errConsumerMismatch,
			setup: func(t *testing.T, dir string) {
				writeText(t, dir, module+"service/event.go", "package service\n\nimport (\n\t\"example.com/errors\"\n)\n\nvar _ = errors.X\n")
			}, wantErr: "package name errors is already used by the import of example.com/errors"},
		{name: "syntax error", opts: consumerAddOptions{Module: "book", Connection: "main", Topic: "paid", Group: "book.paid"},
			setup: func(t *testing.T, dir string) {
				writeText(t, dir, module+"service/bad.go", "package service\n\nfunc {\n")
			},
			wantErr: module + "service/bad.go:3:6"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			args := tt.args
			if args == nil {
				args = []string{"--profile", "queue"}
			}
			dir := newProject(t, args...)
			if tt.setup != nil {
				tt.setup(t, dir)
			}
			before := projectFiles(t, dir)
			_, err := consumerAdd(t, dir, tt.opts)
			require.Error(t, err)
			if tt.target != nil {
				require.ErrorIs(t, err, tt.target)
			}
			assert.ErrorContains(t, err, tt.wantErr)
			assert.Equal(t, before, projectFiles(t, dir), "nothing is changed")
		})
	}
}

func TestConsumerAddCommand(t *testing.T) {
	dir := newProject(t, "--profile", "queue")
	t.Chdir(dir)
	out, err := run(t, "v0.1.0", "module", "consumer", "add", "book", "--connection", "main", "--topic", "topic2", "--group", "group3")
	require.NoError(t, err)
	assert.Contains(t, out, "Added the handling of topic topic2 to module book, consumer group group3")
	_, err = run(t, "v0.1.0", "module", "consumer", "add", "book", "--connection", "main", "--topic", "topic4", "--group", "")
	require.ErrorContains(t, err, "--group is required")
	_, err = run(t, "v0.1.0", "module", "consumer", "add", "book", "--topic", "topic4")
	require.ErrorContains(t, err, "--connection is required")
	require.ErrorContains(t, err, "--group is required", "what is missing is reported at once")
	_, err = run(t, "v0.1.0", "module", "consumer", "add", "--connection", "main", "--topic", "topic4", "--group", "group4")
	require.Error(t, err)
	out, err = run(t, "v0.1.0", "module", "consumer")
	require.NoError(t, err)
	assert.Contains(t, out, "Add the handling of a topic's messages to an existing module", "consumer alone prints the help")
}

func TestEventName(t *testing.T) {
	for topic, want := range map[string]string{
		"topic2": "Topic2", "order.created": "OrderCreated", "mall-order.confirm_due": "MallOrderConfirmDue",
		"OrderPaid": "OrderPaid", "2024.orders": "Topic2024Orders", "_x": "X", "--": "Topic",
	} {
		assert.Equal(t, want, eventName(topic), topic)
	}
}
