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
	out, err := consumerAdd(t, dir, consumerAddOptions{Module: "book", Topic: "mall.order-paid"})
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
	_, err = consumerAdd(t, dir, consumerAddOptions{Module: "book", Topic: "mall.refund", Group: "book.refund"})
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
	_, err = consumerAdd(t, got, consumerAddOptions{Module: "receipt", Topic: "receipt", Group: "receipt.consumer"})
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
			out, err := consumerAdd(t, dir, consumerAddOptions{Module: "book", Topic: "topic2", Group: "group3"})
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
	_, err := consumerAdd(t, dir, consumerAddOptions{Module: "bookimport", Topic: "order.created"})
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
	out, err := consumerAdd(t, dir, consumerAddOptions{Module: "bookimport", Topic: "order.created"})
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
		{"tenants", "TenantsService", "Module has 2 service variables", true},
	} {
		t.Run(tt.module, func(t *testing.T) {
			module := "internal/module/" + tt.module
			before := readText(t, dir, module+"/module.go")
			out, err := consumerAdd(t, dir, consumerAddOptions{Module: tt.module, Topic: "order.created"})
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

// TestConsumerAddTopicOfAnotherModule 检查 topic 是本项目别的模块发的新建事件时，消息的 ID 按数字解码。
func TestConsumerAddTopicOfAnotherModule(t *testing.T) {
	dir := newProject(t, "--queue", "kafka")
	for _, opts := range []moduleNewOptions{{Name: "order", Queue: true}, {Name: "points"}} {
		_, err := moduleNew(t, dir, opts, "v0.1.0")
		require.NoError(t, err)
	}
	out, err := consumerAdd(t, dir, consumerAddOptions{Module: "points", Topic: "order.created"})
	require.NoError(t, err)
	assert.Contains(t, readText(t, dir, "internal/module/points/service/event.go"), "\tID uint64 `json:\"id\" validate:\"required\"`\n")
	assert.Contains(t, out, "  + topics: points.order.created.dlq\n  + consumers: points.order.created\n", "the topic is declared already")
	assert.Contains(t, out, "its id is a number, as internal/module/order sends it")
	assert.Contains(t, out, "  make init ")

	// 配置里没有的 Kafka topic 可能是别的系统的，不能让 make init 建出来
	out, err = consumerAdd(t, dir, consumerAddOptions{Module: "points", Topic: "mall.paid"})
	require.NoError(t, err)
	assert.Contains(t, out, "  go run ./cmd/app queue topic list mall.paid ")
	assert.Contains(t, out, "  go run ./cmd/app queue topic create points.mall.paid.dlq ")
	assert.Contains(t, out, "  go run ./cmd/app queue consumer create points.mall.paid ")
	assert.NotContains(t, out, "  make init ")
}

// TestConsumerAddOptions 检查 --dry-run 什么都不改，--no-save-config 只打印配置，写法特殊的配置打印出来手工加。
func TestConsumerAddOptions(t *testing.T) {
	project := func(t *testing.T) (dir string, before map[string]string) {
		dir = newProject(t, "--queue", "database")
		_, err := moduleNew(t, dir, moduleNewOptions{Name: "order"}, "v0.1.0")
		require.NoError(t, err)
		return dir, projectFiles(t, dir)
	}
	opts := consumerAddOptions{Module: "order", Topic: "paid"}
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
		{name: "no topic", opts: consumerAddOptions{Module: "book"}, wantErr: "--topic is required"},
		{name: "invalid topic", opts: consumerAddOptions{Module: "book", Topic: "a b"}, wantErr: `invalid --topic "a b"`},
		{name: "invalid group", opts: consumerAddOptions{Module: "book", Topic: "a", Group: "a/b"}, wantErr: `invalid --group "a/b"`},
		{name: "invalid module", opts: consumerAddOptions{Module: "../book", Topic: "a"}, wantErr: `invalid name "../book"`},
		{name: "unknown module", opts: consumerAddOptions{Module: "boook", Topic: "a"}, target: errModuleNotFound,
			wantErr: "module boook not found: internal/module/boook/module.go does not exist; the modules of this project are book, bookimport"},
		{name: "no modules", args: []string{"--queue", "database"}, opts: consumerAddOptions{Module: "book", Topic: "a"}, target: errModuleNotFound,
			wantErr: "generate it with go tool drugox module new book"},
		{name: "no queue", args: []string{"--profile", "lite"}, opts: consumerAddOptions{Module: "book", Topic: "a"}, target: errMissingConfig,
			wantErr: "module consumer add needs a message queue, but .drugox.yaml says queue: none; to add one to this project, run go tool drugox queue add database (or kafka)"},
		{name: "no database", args: []string{"--profile", "hello"}, opts: consumerAddOptions{Module: "hello", Topic: "a"}, target: errNoDatabase,
			wantErr: "this project has no message queue, and none can be added because it has no database"},
		{name: "no queue command", opts: consumerAddOptions{Module: "book", Topic: "a"}, target: errMissingConfig,
			setup:   func(t *testing.T, dir string) { withCommands(t, dir, "serve") },
			wantErr: "module consumer add needs the queue command in the app"},
		{name: "other drugox version", opts: consumerAddOptions{Module: "book", Topic: "a"}, target: errVersionMismatch,
			setup: func(t *testing.T, dir string) {
				writeText(t, dir, "go.mod", strings.ReplaceAll(readText(t, dir, "go.mod"), "v0.1.0", "v0.2.0"))
			}, wantErr: "run go tool drugox module consumer add book in the project"},
		{name: "no config file", opts: consumerAddOptions{Module: "book", Topic: "a"}, target: errMissingConfig,
			setup: func(t *testing.T, dir string) {
				require.NoError(t, os.Remove(filepath.Join(dir, "config/config.yaml")))
			},
			wantErr: "config/config.yaml not found"},
		{name: "group has a handler", opts: consumerAddOptions{Module: "book", Topic: "book.import", Group: "book.importer"}, target: errConsumerExists,
			wantErr: "consumer group book.importer already has a handler in internal/module/bookimport/module.go"},
		{name: "group of another topic", opts: consumerAddOptions{Module: "book", Topic: "a", Group: "group3"}, target: errConsumerMismatch,
			setup:   func(t *testing.T, dir string) { addGroup(t, dir, "group3", "drop", "topic2") },
			wantErr: "consumer group group3 in config/config.yaml subscribes to topic2, not to a"},
		{name: "group of several topics", opts: consumerAddOptions{Module: "book", Topic: "topic2", Group: "group3"}, target: errConsumerMismatch,
			setup:   func(t *testing.T, dir string) { addGroup(t, dir, "group3", "drop", "topic2", "topic3") },
			wantErr: "subscribes to several topics (topic2, topic3)"},
		{name: "group of another connection", opts: consumerAddOptions{Module: "book", Topic: "topic2", Group: "group3"}, target: errConsumerMismatch,
			setup: func(t *testing.T, dir string) {
				addGroup(t, dir, "group3", "drop", "topic2")
				writeText(t, dir, "config/config.yaml", strings.Replace(readText(t, dir, "config/config.yaml"), "  - name: main", "  - name: test", 1))
			}, wantErr: "consumer group group3 is under the queue connection test"},
		{name: "name taken", opts: consumerAddOptions{Module: "book", Topic: "paid"}, target: errConsumerExists,
			setup: func(t *testing.T, dir string) {
				writeText(t, dir, module+"service/paid.go", "package service\n\n// PaidEvent 已经有了。\ntype PaidEvent struct{}\n")
			}, wantErr: module + "service/paid.go already has PaidEvent"},
		{name: "own Consumer", opts: consumerAddOptions{Module: "book", Topic: "paid"}, target: errConsumerMismatch,
			setup: func(t *testing.T, dir string) {
				writeText(t, dir, module+"entry/own.go", "package entry\n\n// Consumer 是自己写的。\ntype Consumer struct{ n int }\n")
			}, wantErr: "Consumer in " + module + "entry/own.go has no field svc func() *service.XxxService"},
		{name: "import name taken", opts: consumerAddOptions{Module: "book", Topic: "paid"}, target: errConsumerMismatch,
			setup: func(t *testing.T, dir string) {
				writeText(t, dir, module+"service/event.go", "package service\n\nimport (\n\t\"example.com/errors\"\n)\n\nvar _ = errors.X\n")
			}, wantErr: "package name errors is already used by the import of example.com/errors"},
		{name: "syntax error", opts: consumerAddOptions{Module: "book", Topic: "paid"},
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
	out, err := run(t, "v0.1.0", "module", "consumer", "add", "book", "--topic", "topic2", "--group", "group3")
	require.NoError(t, err)
	assert.Contains(t, out, "Added the handling of topic topic2 to module book, consumer group group3")
	_, err = run(t, "v0.1.0", "module", "consumer", "add", "book", "--topic", "topic4", "--group", "")
	require.ErrorContains(t, err, "--group is empty")
	_, err = run(t, "v0.1.0", "module", "consumer", "add", "--topic", "topic4")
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
