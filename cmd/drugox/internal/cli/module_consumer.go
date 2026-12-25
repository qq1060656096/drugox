package cli

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/format"
	"go/token"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v3"

	"github.com/qq1060656096/drugox/internal/clilang"
	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/templates"
)

var (
	// errModuleNotFound 表示项目里没有要改的模块。
	errModuleNotFound = errors.New("module not found")
	// errConsumerExists 表示消费组已经有处理函数，或者要加的名字模块里已经有了。
	errConsumerExists = errors.New("consumer already exists")
	// errConsumerMismatch 表示配置里的消费组或者模块的代码不是这个命令能接着加的样子。
	errConsumerMismatch = errors.New("cannot add the consumer")
)

// consumerAddOptions 是 drugox module consumer add 的参数。
type consumerAddOptions struct {
	Module       string // 模块名，如 book
	Connection   string // --connection：queue 段里的连接，topic 和消费组在它下面
	Topic        string // --topic：要消费的 topic
	Group        string // --group：消费组
	NoSaveConfig bool   // --no-save-config：不改也不检查 config/config.yaml，打印要加的配置
	DryRun       bool   // --dry-run：什么都不改，打印会做的事
}

// moduleConsumerCommand 返回 module consumer 命令，下面挂 add 子命令，version 是 drugox 自己的版本。不带子命令时打印帮助。
func moduleConsumerCommand(ctx context.Context, version string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "consumer",
		Short: mlang.T(ctx, "Manage the message consumers of a module"),
		Args:  clilang.NoArgs(ctx),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}
	cmd.AddCommand(consumerAddCommand(ctx, version))
	return cmd
}

// consumerAddCommand 返回 module consumer add 命令，version 是 drugox 自己的版本。
func consumerAddCommand(ctx context.Context, version string) *cobra.Command {
	var opts consumerAddOptions
	cmd := &cobra.Command{
		Use:   "add " + mlang.T(ctx, "<module>"),
		Short: mlang.T(ctx, "Add the handling of a topic's messages to an existing module"),
		Long: mlang.T(ctx, `Run it in the project root as drugox module consumer add <module> --connection <connection>
--topic <topic> --group <group>; all three are required. The project needs a queue (drugox new --queue, or
later drugox queue add).

It adds to internal/module/<module>:

  entry/consumer.go   a method that decodes a message and calls the service
  service/event.go    the message type and the method that handles it: what to do with a message is yours to
                      write there
  module.go           the consumer group with its handler, in Consumers
  tests for both methods

A file that exists keeps its code and comments: declarations are only added. When a name to add is already
taken in the module, nothing is changed. When module.go does not have the usual form, the lines to add to it
are printed instead.

--connection is a connection in the queue section of config/config.yaml, main in a generated project; it has to
be there already. --group is the consumer group, usually named <module>.<use>, e.g. book.stats. A group that the
connection already has, e.g. one saved with go run ./cmd/app queue consumer create --save-config, keeps its
settings and only gets its handler. A new one is added to the connection with its dead letter topic
<group>.dlq, and so is the topic when the connection does not declare it. This command does not connect to the
queue.

With --no-save-config it leaves config/config.yaml alone and prints the queue settings to add instead. With
--dry-run nothing is changed: it prints what it would do.`),
		Example: `  drugox module consumer add book --connection main --topic order.created --group book.stats
  drugox module consumer add book --connection main --topic order.created --group book.stats --dry-run`,
		Args: clilang.ExactArgs(ctx, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Module = args[0]
			root, err := os.Getwd()
			if err != nil {
				return err
			}
			return runConsumerAdd(cmd.Context(), cmd.OutOrStdout(), root, opts, version)
		},
	}
	f := cmd.Flags()
	f.StringVar(&opts.Connection, "connection", "", mlang.T(ctx, "connection in the queue section that has the topic (required)"))
	f.StringVar(&opts.Topic, "topic", "", mlang.T(ctx, "topic to consume (required)"))
	f.StringVar(&opts.Group, "group", "", mlang.T(ctx, "consumer group that handles the topic (required)"))
	f.BoolVar(&opts.NoSaveConfig, "no-save-config", false, mlang.T(ctx, "do not save the queue settings to config/config.yaml or check it; print the settings to add instead"))
	f.BoolVar(&opts.DryRun, "dry-run", false, mlang.T(ctx, "change nothing: print the files that would be created and changed"))
	return cmd
}

// check 检查参数。必填的参数没写或者是空的（如变量没有值）时，缺的一次报全。
func (o *consumerAddOptions) check(ctx context.Context) error {
	if err := checkModuleName(ctx, o.Module); err != nil {
		return err
	}
	var missing []error
	if o.Connection == "" {
		missing = append(missing, errors.New(mlang.T(ctx, "--connection is required: a connection in the queue section of {{.File}}, e.g. {{.Conn}}",
			map[string]any{"File": templates.ConfigFile, "Conn": templates.QueueConnection})))
	}
	if o.Topic == "" {
		missing = append(missing, errors.New(mlang.T(ctx, "--topic is required: the topic to consume")))
	}
	if o.Group == "" {
		missing = append(missing, errors.New(mlang.T(ctx, "--group is required: the consumer group that handles the topic, e.g. {{.Module}}.stats",
			map[string]any{"Module": o.Module})))
	}
	if len(missing) > 0 {
		return errors.Join(missing...)
	}
	// 和 mqueue 对连接名的限制一致
	if strings.ContainsFunc(o.Connection, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return errors.New(mlang.T(ctx, `invalid --connection "{{.Value}}": it must not contain whitespace or control characters`,
			map[string]any{"Value": o.Connection}))
	}
	for _, f := range []struct{ flag, value string }{{"--topic", o.Topic}, {"--group", o.Group}} {
		if !topicNameRe.MatchString(f.value) || f.value == "." || f.value == ".." {
			return errors.New(mlang.T(ctx, `invalid {{.Flag}} "{{.Value}}": use letters, digits, '.', '_' and '-', at most 249 characters`,
				map[string]any{"Flag": f.flag, "Value": f.value}))
		}
	}
	return nil
}

// runConsumerAdd 给项目根目录 root 里已有的模块加上一个 topic 的消费处理，做了什么和下一步写到 out。
// version 是本命令的版本，和项目依赖的 drugox 不同时拒绝。改动在动文件之前全部算好，中途写失败时撤销已经写的。
func runConsumerAdd(ctx context.Context, out io.Writer, root string, opts consumerAddOptions, version string) error {
	if err := opts.check(ctx); err != nil {
		return err
	}
	mod, s, err := readProject(ctx, root)
	if err != nil {
		return err
	}
	if s.Queue == "none" && !s.hasDB() {
		return clilang.WrapError(mlang.T(ctx, "this project has no message queue, and none can be added because it has no database ({{.File}} says db: none); generate a project with drugox new --profile empty --queue database (or kafka)",
			map[string]any{"File": projectFile}), errNoDatabase)
	}
	if mod.drugox != "" && !mod.replaced && isRelease(version) && version != mod.drugox {
		return clilang.WrapError(mlang.T(ctx, "this project depends on drugox {{.Project}}, but this command is drugox {{.Version}}; run go tool drugox module consumer add {{.Name}} in the project to use the project's version",
			map[string]any{"Project": mod.drugox, "Version": version, "Name": opts.Module}), errVersionMismatch)
	}
	const command = "module consumer add"
	if s.Queue == "none" {
		return clilang.WrapError(mlang.T(ctx, "{{.Flag}} needs a message queue, but {{.Project}} says queue: none; to add one to this project, run drugox queue add database (or kafka)",
			map[string]any{"Flag": command, "Project": projectFile}), errMissingConfig)
	}
	if commands, filtered := projectCommands(root); filtered && !slices.Contains(commands, "queue") {
		return clilang.WrapError(mlang.T(ctx, `{{.Flag}} needs the {{.Command}} command in the app, but BuiltinCommands in {{.File}} does not list it; add "{{.Command}}" there first`,
			map[string]any{"Flag": command, "Command": "queue", "File": templates.MainFile}), errMissingConfig)
	}
	if err := recoverPending(ctx, out, root, opts.DryRun); err != nil {
		return err
	}
	// 只看有没有配置文件：消费者不读写数据，不检查数据库分组
	if err := checkModuleConfig(ctx, root, s, moduleNewOptions{Consume: opts.Topic, NoSaveConfig: opts.NoSaveConfig}); err != nil {
		return err
	}
	p, err := planConsumer(ctx, root, mod.path, s, opts)
	if err != nil {
		return err
	}
	if !opts.DryRun {
		if err := p.files.applyOrUndo(root); err != nil {
			return err
		}
	}
	printConsumerAdd(ctx, out, p, opts)
	return nil
}

// applyOrUndo 同 apply，但中途出错时撤销已经做了的：新建的文件还是写进去的内容时删掉，改过的文件还是修改后的
// 内容时恢复。
func (p *addPlan) applyOrUndo(root string) error {
	err := p.apply(root)
	if err == nil {
		return nil
	}
	errs := []error{err}
	for _, e := range p.edits {
		file := filepath.Join(root, filepath.FromSlash(e.File))
		if cur, rerr := os.ReadFile(file); rerr == nil && string(cur) == e.After {
			errs = append(errs, writeAtomic(file, []byte(e.Before)))
		}
	}
	for _, rel := range p.created {
		file := filepath.Join(root, filepath.FromSlash(rel))
		if cur, rerr := os.ReadFile(file); rerr == nil && bytes.Equal(cur, p.content[rel]) {
			errs = append(errs, os.Remove(file))
		}
	}
	return errors.Join(errs...)
}

// consumerPlan 是一次 module consumer add 要做的全部改动，在改动项目之前算好。
type consumerPlan struct {
	files       addPlan     // 要新建和修改的文件
	dir         string      // 模块目录，相对项目根目录
	service     string      // 处理消息的 service 类型，如 BookService
	moduleFile  string      // 模块的 module.go，相对项目根目录
	driver      string      // 队列连接的驱动，配置里看不出来时是项目的队列
	registered  bool        // files 里有注册消费组
	registerErr error       // 没法自动注册的原因，要手工注册
	register    []string    // 注册时加进 module.go 的代码，没能自动注册时让人照着加
	queue       queueConfig // 要加进配置的 topic 和消费组，都已经有时为空
	queueErr    error       // 没法自动把 queue 加进配置的原因，要手工加
	drop        bool        // 消费组已经在配置里，on_exhausted 是 drop：失败的消息丢弃
	configured  bool        // 消费组已经在配置里
	foreign     bool        // topic 可能是别的系统在 Kafka 上建的，不能用 queue topic create --all
	sender      string      // 发这个 topic 的模块，见 topicSender
}

// eventName 返回 topic 的消息在代码里的名字：order.created → OrderCreated，mall-order.confirm_due → MallOrderConfirmDue。
// 不以字母开头时前面加 Topic。
func eventName(topic string) string {
	name := camel(strings.NewReplacer(".", "_", "-", "_").Replace(topic))
	if name == "" || name[0] < 'A' || name[0] > 'Z' {
		name = "Topic" + name
	}
	return name
}

// queueConnection 是配置文件 queue 段里的一个连接。
type queueConnection struct {
	name   string
	driver string                    // connection.driver，写成 ${VAR} 时是原文
	groups map[string]map[string]any // 消费组 → 它的配置
}

// queueConnections 返回配置 cfg（readYAML 读出的）里 queue 段的各个连接，按配置的顺序。
func queueConnections(cfg map[string]any) []queueConnection {
	var found []queueConnection
	conns, _ := lookup(cfg, "queue").([]any)
	for _, c := range conns {
		qc := queueConnection{groups: map[string]map[string]any{}}
		qc.name, _ = lookup(c, "name").(string)
		qc.driver, _ = lookup(c, "connection", "driver").(string)
		items, _ := lookup(c, "consumers").([]any)
		for _, it := range items {
			if id, _ := lookup(it, "group_id").(string); id != "" {
				qc.groups[id], _ = it.(map[string]any)
			}
		}
		found = append(found, qc)
	}
	return found
}

// connectionSnippet 返回 queue 段里名为 name、驱动是 driver 的连接的配置，可以直接拷贝到项目的配置文件里，地址等要改成实际的值。
func connectionSnippet(driver, name string) string {
	quoted, err := yaml.Marshal(name)
	if err != nil {
		quoted = []byte(strconv.Quote(name))
	}
	value := strings.TrimSpace(string(quoted))
	options := []string{"driver: database", "database_group: queue", "database_connection: default", "poll_interval: 200ms"}
	if driver == "kafka" {
		options = []string{"driver: kafka", "bootstrap_servers: 127.0.0.1:9092", "client_id: " + value, "security_protocol: PLAINTEXT"}
	}
	return "  - name: " + value + "\n    connection:\n      " + strings.Join(options, "\n      ")
}

// planConsumer 算出给项目 root（module 路径 modulePath、能力 s）的模块加消费处理要做的改动。代码取自模块样板里
// 只消费的那部分（同 module new --consume），名字换成这个模块、topic 和消费组的，再把模块里还没有的声明抄进去。
func planConsumer(ctx context.Context, root, modulePath string, s stack, opts consumerAddOptions) (*consumerPlan, error) {
	p := &consumerPlan{
		files:  addPlan{content: map[string][]byte{}, perm: map[string]fs.FileMode{}},
		dir:    path.Join(templates.ModuleRoot, opts.Module),
		driver: s.Queue,
	}
	p.moduleFile = path.Join(p.dir, "module.go")
	if err := checkModuleFile(ctx, root, p.moduleFile, opts.Module); err != nil {
		return nil, err
	}
	if err := checkGroupFree(ctx, root, opts.Connection, opts.Group); err != nil {
		return nil, err
	}
	have, err := p.checkConfig(ctx, root, opts)
	if err != nil {
		return nil, err
	}
	if p.sender, err = connectionSender(root, opts); err != nil {
		return nil, err
	}
	p.foreign = p.driver == "kafka" && !p.configured && !slices.Contains(have["topics"], opts.Topic)

	m, err := readConsumerModule(ctx, root, p, modulePath)
	if err != nil {
		return nil, err
	}
	sample, err := renderConsumerSample(s, modulePath, opts, p, m)
	if err != nil {
		return nil, err
	}
	if err := p.planCode(ctx, m, sample, modulePath, opts); err != nil {
		return nil, err
	}
	if p.configured {
		// 死信 topic 是跟着新消费组加的：已有的消费组自己配了死信 topic，或者丢弃失败的消息，用不到它
		have["topics"] = append(have["topics"], opts.Group+".dlq")
	}
	p.queue = sample.queue.without(have)
	if len(p.queue) > 0 && !opts.NoSaveConfig {
		before, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(templates.ConfigFile)))
		if err != nil {
			return nil, err
		}
		if after, err := addQueueConfig(before, opts.Connection, p.queue); err != nil {
			p.queueErr = err
		} else {
			p.files.edits = append(p.files.edits, fileEdit{File: templates.ConfigFile, Before: string(before), After: string(after)})
		}
	}
	return p, nil
}

// checkModuleFile 检查项目 root 里有模块 name 的 module.go（file），没有时返回包装 errModuleNotFound 的错误，列出有哪些模块。
func checkModuleFile(ctx context.Context, root, file, name string) error {
	_, err := os.Stat(filepath.Join(root, filepath.FromSlash(file)))
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	found, _ := filepath.Glob(filepath.Join(root, filepath.FromSlash(templates.ModuleRoot), "*", "module.go"))
	names := make([]string, len(found))
	for i, f := range found {
		names[i] = filepath.Base(filepath.Dir(f))
	}
	vars := map[string]any{"Name": name, "File": file, "Names": strings.Join(names, ", ")}
	if len(names) == 0 {
		return clilang.WrapError(mlang.T(ctx, "module {{.Name}} not found: {{.File}} does not exist; generate it with drugox module new {{.Name}}", vars), errModuleNotFound)
	}
	return clilang.WrapError(mlang.T(ctx, "module {{.Name}} not found: {{.File}} does not exist; the modules of this project are {{.Names}}", vars), errModuleNotFound)
}

// connectionSender 同 topicSender，只算在连接 opts.Connection 上发的模块：模块的常量 connection 是别的连接时，
// 这个连接上同名的 topic 不是它发的，消息的格式不知道。
func connectionSender(root string, opts consumerAddOptions) (string, error) {
	sender := topicSender(root, opts.Topic)
	if sender == "" {
		return "", nil
	}
	files, _, err := readGoDir(root, path.Join(templates.ModuleRoot, sender))
	if err != nil {
		return "", err
	}
	if conn, ok := stringConsts(files)["connection"]; ok && conn != opts.Connection {
		return "", nil
	}
	return sender, nil
}

// checkGroupFree 检查项目 root 的模块里还没有给连接 conn 的消费组 group 注册处理函数：一个消费组只能有一个。
// 看不出注册在哪个连接上时当作同一个。
func checkGroupFree(ctx context.Context, root, conn, group string) error {
	dirs, err := os.ReadDir(filepath.Join(root, filepath.FromSlash(templates.ModuleRoot)))
	if err != nil {
		return err
	}
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		files, _, err := readGoDir(root, path.Join(templates.ModuleRoot, d.Name()))
		if err != nil {
			return err
		}
		consts := stringConsts(files)
		for _, f := range files {
			taken := false
			ast.Inspect(f.ast, func(n ast.Node) bool {
				if lit, ok := n.(*ast.CompositeLit); ok {
					if kv := keyValue(lit, "GroupID"); kv != nil {
						v, ok := stringValue(kv.Value, consts)
						same := true
						if kv := keyValue(lit, "Connection"); kv != nil {
							c, known := stringValue(kv.Value, consts)
							same = !known || c == conn
						}
						taken = taken || ok && v == group && same
					}
				}
				return !taken
			})
			if taken {
				return clilang.WrapError(mlang.T(ctx, "consumer group {{.Group}} already has a handler in {{.File}}", map[string]any{"Group": group, "File": f.name}), errConsumerExists)
			}
		}
	}
	return nil
}

// stringConsts 返回 files 里值是字符串字面量的包级常量：名字 → 值。
func stringConsts(files []*goFile) map[string]string {
	consts := map[string]string{}
	for _, f := range files {
		for _, d := range f.ast.Decls {
			g, ok := d.(*ast.GenDecl)
			if !ok || g.Tok != token.CONST {
				continue
			}
			for _, spec := range g.Specs {
				vs := spec.(*ast.ValueSpec)
				for i, n := range vs.Names {
					if i < len(vs.Values) {
						if v, ok := stringValue(vs.Values[i], nil); ok {
							consts[n.Name] = v
						}
					}
				}
			}
		}
	}
	return consts
}

// stringValue 返回表达式 e 的字符串值：e 是字符串字面量，或者是 consts 里的常量。别的返回 false。
func stringValue(e ast.Expr, consts map[string]string) (string, bool) {
	switch e := e.(type) {
	case *ast.BasicLit:
		if e.Kind == token.STRING {
			v, err := strconv.Unquote(e.Value)
			return v, err == nil
		}
	case *ast.Ident:
		v, ok := consts[e.Name]
		return v, ok
	}
	return "", false
}

// checkConfig 读配置文件，检查有连接 opts.Connection，记下它的驱动，返回它下面已有的名字（种类 → 名字）。
// 消费组已经在这个连接下时检查它只订阅了这个 topic，记下它怎么处理失败的消息：处理函数收到消费组订阅的全部 topic 的消息，
// 按一个 topic 的格式解码会把别的都当成坏消息。--no-save-config 时不看配置文件，返回空的 map。
func (p *consumerPlan) checkConfig(ctx context.Context, root string, opts consumerAddOptions) (map[string][]string, error) {
	if opts.NoSaveConfig {
		return nil, nil
	}
	cfg, err := readYAML(filepath.Join(root, filepath.FromSlash(templates.ConfigFile)))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", templates.ConfigFile, err)
	}
	vars := map[string]any{"Group": opts.Group, "File": templates.ConfigFile, "Topic": opts.Topic, "Conn": opts.Connection}
	conns := queueConnections(cfg)
	i := slices.IndexFunc(conns, func(c queueConnection) bool { return c.name == opts.Connection })
	if i < 0 {
		names := make([]string, len(conns))
		for i, c := range conns {
			names[i] = c.name
		}
		vars["Conns"], vars["Config"] = cmp.Or(strings.Join(names, ", "), "-"), connectionSnippet(p.driver, opts.Connection)
		return nil, clilang.WrapError(mlang.T(ctx, "connection {{.Conn}} is not in the queue section of {{.File}}, the connections are: {{.Conns}}\n"+
			"to use a new connection, copy this to the end of the queue section, change the values and run this again\n"+
			"queue:  # already in the file, copy only the lines below\n"+
			"{{.Config}}", vars), errMissingConfig)
	}
	if d := conns[i].driver; d != "" && !strings.Contains(d, "${") {
		p.driver = d
	}
	have := existingQueueNames(cfg, opts.Connection)
	settings, ok := conns[i].groups[opts.Group]
	if !ok {
		for _, c := range conns {
			if _, ok := c.groups[opts.Group]; ok {
				vars["Other"] = c.name
				return nil, clilang.WrapError(mlang.T(ctx, "consumer group {{.Group}} is under the queue connection {{.Other}} in {{.File}}, not under {{.Conn}}; use --connection {{.Other}}, or another --group", vars), errConsumerMismatch)
			}
		}
		return have, nil
	}
	var topics []string
	items, _ := settings["topics"].([]any)
	for _, it := range items {
		topics = append(topics, fmt.Sprint(it))
	}
	vars["Topics"] = strings.Join(topics, ", ")
	switch {
	case !slices.Contains(topics, opts.Topic):
		return nil, clilang.WrapError(mlang.T(ctx, "consumer group {{.Group}} in {{.File}} subscribes to {{.Topics}}, not to {{.Topic}}; use that topic, or another --group", vars), errConsumerMismatch)
	case len(topics) > 1:
		return nil, clilang.WrapError(mlang.T(ctx, "consumer group {{.Group}} in {{.File}} subscribes to several topics ({{.Topics}}), and its handler gets the messages of all of them; write one by hand that decodes by msg.Topic, or use another --group", vars), errConsumerMismatch)
	}
	p.configured = true
	onExhausted, _ := settings["on_exhausted"].(string)
	p.drop = onExhausted == "drop"
	return have, nil
}

// consumerModule 是要改的模块里和消费有关的代码。
type consumerModule struct {
	root      []*goFile // 模块目录下的源码，如 module.go
	entry     []*goFile // entry 包
	entryTest []*goFile
	service   []*goFile // service 包
	svcTest   []*goFile

	consumer   *goFile  // 声明 Consumer 的文件，entry 还没有消费者时为 nil
	hasLog     bool     // Consumer 有字段 log *slog.Logger
	svcType    string   // 处理消息的 service 类型
	newService bool     // svcType 还没有，要新建
	vars       []svcVar // Module 函数里的 service 变量
}

// svcVar 是 Module 函数里的一个 service 变量，如 var svc *service.BookService。
type svcVar struct{ name, typ string }

// holders 返回 Module 函数里类型是 m.svcType 的变量：注册消费组时处理消息的 service 从它取，所以要正好一个。
func (m *consumerModule) holders() []svcVar {
	var found []svcVar
	for _, v := range m.vars {
		if v.typ == m.svcType {
			found = append(found, v)
		}
	}
	return found
}

// readConsumerModule 读出 p 要改的模块，并决定由哪个 service 处理消息，记在 p.service 里：
// 已经有消费者时是它用的那个；否则是 Module 函数里唯一的 service 变量的类型；有几个 service 变量时（如模块加过资源），
// 其中正好一个是和模块同名的 XxxService 就用它；再没有时是 service 包里唯一的或者和模块同名的 XxxService；
// 都没有时新建一个和模块同名的。
func readConsumerModule(ctx context.Context, root string, p *consumerPlan, modulePath string) (*consumerModule, error) {
	m := &consumerModule{}
	var err error
	if m.root, _, err = readGoDir(root, p.dir); err != nil {
		return nil, err
	}
	if m.entry, m.entryTest, err = readGoDir(root, path.Join(p.dir, "entry")); err != nil {
		return nil, err
	}
	if m.service, m.svcTest, err = readGoDir(root, path.Join(p.dir, "service")); err != nil {
		return nil, err
	}
	servicePath := modulePath + "/" + path.Join(p.dir, "service")
	i := slices.IndexFunc(m.root, func(f *goFile) bool { return f.name == p.moduleFile })
	if fn, _ := moduleLiteral(m.root[i]); fn != nil {
		m.vars = serviceVars(m.root[i], fn, servicePath)
	}

	own := camel(path.Base(p.dir)) + "Service"
	var types []string
	for _, f := range m.service {
		for _, d := range f.ast.Decls {
			if g, ok := d.(*ast.GenDecl); ok && g.Tok == token.TYPE {
				for _, n := range declNames(g) {
					if strings.HasSuffix(n, "Service") && ast.IsExported(n) {
						types = append(types, n)
					}
				}
			}
		}
	}
	owned := 0 // Module 函数里类型是 own 的变量的个数
	for _, v := range m.vars {
		if v.typ == own {
			owned++
		}
	}
	f, d := findDecl(m.entry, "Consumer")
	switch {
	case f != nil:
		m.consumer = f
		if m.svcType, m.hasLog = consumerFields(f, d, servicePath); m.svcType == "" {
			return nil, clilang.WrapError(mlang.T(ctx, "Consumer in {{.File}} has no field svc func() *service.XxxService, which the new method needs; add the handling by hand",
				map[string]any{"File": f.name}), errConsumerMismatch)
		}
	case len(m.vars) == 1:
		m.svcType = m.vars[0].typ
	case owned == 1:
		// 几个 service 变量里正好一个是和模块同名的：别的是模块后来加的资源的
		m.svcType = own
	case len(types) == 1:
		m.svcType = types[0]
	default:
		m.svcType, m.newService = own, !slices.Contains(types, own)
	}
	p.service = m.svcType
	return m, nil
}

// moduleLiteral 返回 f 里唯一的 app.Module{...} 和它所在的函数，没有或者有多个时都是 nil。
func moduleLiteral(f *goFile) (*ast.FuncDecl, *ast.CompositeLit) {
	appName := ""
	for name, p := range f.imports() {
		if p == appImport {
			appName = name
		}
	}
	var fn *ast.FuncDecl
	var lit *ast.CompositeLit
	count := 0
	for _, d := range f.ast.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok || fd.Body == nil {
			continue
		}
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			if l, ok := n.(*ast.CompositeLit); ok && isAppSelector(l.Type, appName, "Module") {
				fn, lit = fd, l
				count++
			}
			return true
		})
	}
	if count != 1 {
		return nil, nil
	}
	return fn, lit
}

// serviceVars 返回函数 fn 开头那层里类型是 *service.XxxService 的变量，service 包的路径是 servicePath。
func serviceVars(f *goFile, fn *ast.FuncDecl, servicePath string) []svcVar {
	var vars []svcVar
	for _, st := range fn.Body.List {
		ds, ok := st.(*ast.DeclStmt)
		if !ok {
			continue
		}
		g, ok := ds.Decl.(*ast.GenDecl)
		if !ok || g.Tok != token.VAR {
			continue
		}
		for _, spec := range g.Specs {
			vs := spec.(*ast.ValueSpec)
			if typ := serviceType(f, vs.Type, servicePath); typ != "" {
				for _, n := range vs.Names {
					vars = append(vars, svcVar{n.Name, typ})
				}
			}
		}
	}
	return vars
}

// serviceType 返回类型表达式 *service.XxxService 里的 XxxService，service 包的路径是 servicePath；e 不是这样时返回空串。
func serviceType(f *goFile, e ast.Expr, servicePath string) string {
	star, ok := e.(*ast.StarExpr)
	if !ok {
		return ""
	}
	sel, ok := star.X.(*ast.SelectorExpr)
	if !ok || !strings.HasSuffix(sel.Sel.Name, "Service") {
		return ""
	}
	if x, ok := sel.X.(*ast.Ident); !ok || f.imports()[x.Name] != servicePath {
		return ""
	}
	return sel.Sel.Name
}

// consumerFields 看声明 d 里的结构体 Consumer：字段 svc 是 func() *service.XxxService 时返回 XxxService，否则返回空串；
// hasLog 表示有字段 log *slog.Logger。
func consumerFields(f *goFile, d ast.Decl, servicePath string) (svcType string, hasLog bool) {
	g, ok := d.(*ast.GenDecl)
	if !ok {
		return "", false
	}
	for _, spec := range g.Specs {
		ts, ok := spec.(*ast.TypeSpec)
		if !ok || ts.Name.Name != "Consumer" {
			continue
		}
		st, ok := ts.Type.(*ast.StructType)
		if !ok {
			return "", false
		}
		for _, field := range st.Fields.List {
			for _, n := range field.Names {
				switch n.Name {
				case "log":
					hasLog = f.text(field.Type.Pos(), field.Type.End()) == "*slog.Logger"
				case "svc":
					if ft, ok := field.Type.(*ast.FuncType); ok && len(ft.Params.List) == 0 && ft.Results != nil && len(ft.Results.List) == 1 {
						svcType = serviceType(f, ft.Results.List[0].Type, servicePath)
					}
				}
			}
		}
	}
	return svcType, hasLog
}

// consumerSample 是渲染好的样板：样板里的文件（entry/consumer.go 等）→ 内容，和要加进配置的 topic、消费组。
type consumerSample struct {
	files map[string]*goFile
	queue queueConfig
}

// 样板 product 里换了名字之后要接着改的几处。样板改了写法时 replaceOnce 会报错。
const (
	// sampleLogLine 是处理函数成功后写日志的那一行，Consumer 没有 log 字段时去掉。
	sampleLogLine = "\tc.log.InfoContext(ctx, \"product message handled\") // ctx 里带着 topic、分区和位置，日志里都有\n"
	// sampleLogDoc 是处理函数的注释里说写日志的那句，和 sampleLogLine 一起去掉。
	sampleLogDoc = "，成功后写一行日志。"
	// sampleNewConsumer、sampleNewConsumerEnd 是测试里创建消费者的开头和结尾，模块已经有 Consumer 时换成结构体字面量：
	// 它的 NewConsumer 不一定是样板的参数。
	sampleNewConsumer    = "NewConsumer(slog.New(slog.DiscardHandler), func() *service.ProductService {"
	sampleNewConsumerEnd = "\t\treturn nil\n\t})\n"
	// sampleNewService 是测试里创建 service 的写法，模块已有的 service 换成零值：它的构造函数要什么参数不知道。
	sampleNewService = "svc := NewProductService()\n"
	// sampleConnection 是 module.go 里连接的常量，sampleConnectionUse 是注册消费组时用到它的地方。
	sampleConnection    = `connection    = "main"`
	sampleConnectionUse = "{Connection: connection,"
)

// replaceOnce 把 text 里唯一的 old 换成 new，没有或者有多个时返回错误。
func replaceOnce(text, old, new string) (string, error) {
	if n := strings.Count(text, old); n != 1 {
		return "", fmt.Errorf("sample module %s has %d of %q, want 1", templates.SampleModule, n, old)
	}
	return strings.Replace(text, old, new, 1), nil
}

// renderConsumerSample 按只消费的功能渲染样板的消费者，名字换成 opts 的模块、topic、消费组和 m 的 service。
func renderConsumerSample(s stack, modulePath string, opts consumerAddOptions, p *consumerPlan, m *consumerModule) (*consumerSample, error) {
	event := eventName(opts.Topic)
	sample := templates.SampleModule
	name := camel(sample) // Product
	pairs := []string{
		templates.ModuleImportPath, modulePath,
		templates.SampleTopic, opts.Topic,
		sample + ".consumer", opts.Group,
		"groupConsumer", "group" + event,
		"TestConsumerUnreadable", "TestConsumer" + event + "Unreadable",
		name + "Service", m.svcType,
		name, event,
		sample, opts.Module,
	}
	if p.drop {
		// 消费组配置的是丢弃，注释里不能说进死信
		pairs = append(pairs,
			"次数用完后进死信", "次数用完后丢弃",
			"转成直接进死信", "转成不再重试的错误",
			"直接放进死信", "写一条错误日志后丢弃",
			"直接进死信", "写一条错误日志后丢弃",
			"死信里能看到原因", "日志里能看到原因",
			"goes to the dead letter queue", "is not retried",
		)
	}
	on := []string{templates.FeatureConsume}
	if p.sender != "" {
		on = append(on, templates.FeatureUintID)
	}
	src, features, r := templates.Module(), newFeatureSet(on...), strings.NewReplacer(pairs...)
	mk := fileMaker{src: src, r: strings.NewReplacer(), tags: s.tags(), features: features}
	out := &consumerSample{files: map[string]*goFile{}}
	for _, file := range []string{
		"module.go", "entry/doc.go", "entry/consumer.go", "entry/consumer_test.go",
		"service/doc.go", "service/event.go", "service/event_test.go", "service/" + sample + ".go",
	} {
		_, data, skip, err := mk.make(path.Join(templates.ModuleRoot, sample, file))
		if err != nil {
			return nil, err
		}
		if skip {
			return nil, fmt.Errorf("sample module %s has no %s for a consumer", sample, file)
		}
		text := string(data)
		switch {
		case file == "entry/consumer.go" && m.consumer != nil && !m.hasLog:
			if text, err = replaceOnce(text, sampleLogLine, ""); err == nil {
				text, err = replaceOnce(text, sampleLogDoc, "。")
			}
		case file == "entry/consumer_test.go" && m.consumer != nil:
			if text, err = replaceOnce(text, sampleNewConsumer, "&Consumer{svc: func() *service."+name+"Service {"); err == nil {
				text, err = replaceOnce(text, sampleNewConsumerEnd, "\t\treturn nil\n\t}}\n")
			}
		case file == "service/event_test.go" && !m.newService:
			text, err = replaceOnce(text, sampleNewService, "svc := &"+name+"Service{} // 现在只检查消息，用不到它的字段；处理里用到时换成创建它的函数\n")
		}
		if err != nil {
			return nil, err
		}
		target := path.Join(p.dir, file)
		if file == "service/"+sample+".go" {
			target = path.Join(p.dir, "service", opts.Module+".go")
		}
		// 换了名字之后导入的顺序和对齐可能变，重新格式化
		text = r.Replace(text)
		if file == "module.go" {
			// 名字都换好之后再写上连接：连接名里可能有样板的名字，如 product
			conn, _ := connectionConst(m, opts.Connection)
			if text, err = replaceOnce(text, sampleConnection, conn+" = "+strconv.Quote(opts.Connection)); err == nil {
				text, err = replaceOnce(text, sampleConnectionUse, "{Connection: "+conn+",")
			}
			if err != nil {
				return nil, err
			}
		}
		renamed, err := format.Source([]byte(text))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", target, err)
		}
		if out.files[file], err = parseGoFile(target, renamed); err != nil {
			return nil, err
		}
	}
	var err error
	out.queue, err = loadQueueConfig(src, sample, sampleQueue{stack: s}, features, r)
	return out, err
}

// without 返回去掉 have（种类 → 名字）里已经有的项之后的配置，没有剩下的种类不在里面。
func (q queueConfig) without(have map[string][]string) queueConfig {
	left := queueConfig{}
	for sec, text := range q {
		var items []string // 每一项的文字
		for _, line := range splitLines(text) {
			if len(items) == 0 || strings.HasPrefix(strings.TrimLeft(line, " "), "- ") {
				items = append(items, "")
			}
			items[len(items)-1] += line
		}
		var kept strings.Builder
		for _, it := range items {
			names, err := queueConfig{sec: it}.names(sec)
			if err != nil || !slices.Contains(have[sec], names[0]) {
				kept.WriteString(it)
			}
		}
		if kept.Len() > 0 {
			left[sec] = kept.String()
		}
	}
	return left
}

// planCode 把样板 sample 里模块 m 还没有的声明加进模块的文件，记在 p.files 里。要加的名字已经有时返回包装
// errConsumerExists 的错误。
func (p *consumerPlan) planCode(ctx context.Context, m *consumerModule, sample *consumerSample, modulePath string, opts consumerAddOptions) error {
	event := eventName(opts.Topic)
	editors := map[string]*goEditor{}
	var order []string // editors 的键，按加进来的顺序
	edit := func(f *goFile) *goEditor {
		if editors[f.name] == nil {
			editors[f.name] = newGoEditor(f)
			order = append(order, f.name)
		}
		return editors[f.name]
	}
	// file 返回 files 里名为 name 的文件，没有时是只有 package 声明的新文件
	file := func(files []*goFile, name, pkg string) (*goFile, error) {
		if i := slices.IndexFunc(files, func(f *goFile) bool { return f.name == name }); i >= 0 {
			return files[i], nil
		}
		if e := editors[name]; e != nil {
			return e.file, nil
		}
		f, err := parseGoFile(name, []byte("package "+pkg+"\n"))
		if err == nil {
			f.orig = ""
		}
		return f, err
	}

	for _, n := range []struct {
		files []*goFile
		name  string
	}{
		{m.entry, "Consumer." + event}, {m.service, event + "Event"}, {m.service, m.svcType + ".Handle" + event},
		{m.entryTest, "TestConsumer" + event + "Unreadable"}, {m.svcTest, "TestHandle" + event},
	} {
		if f, _ := findDecl(n.files, n.name); f != nil {
			return clilang.WrapError(mlang.T(ctx, "{{.File}} already has {{.Name}}: the module already handles this topic, or uses the name for something else; add another handler by hand",
				map[string]any{"File": f.name, "Name": n.name}), errConsumerExists)
		}
	}

	// service：消息的类型和处理它的方法
	if m.newService {
		f, err := file(m.service, path.Join(p.dir, "service", opts.Module+".go"), "service")
		if err != nil {
			return err
		}
		edit(f).addDecls(sample.files["service/"+templates.SampleModule+".go"], []string{m.svcType, "New" + m.svcType}, nil)
	}
	f, err := file(m.service, path.Join(p.dir, "service/event.go"), "service")
	if err != nil {
		return err
	}
	names := []string{event + "Event", m.svcType + ".Handle" + event}
	if g, _ := findDecl(m.service, "ErrRejected"); g == nil {
		names = append(names, "ErrRejected")
	}
	edit(f).addDecls(sample.files["service/event.go"], names, nil)

	// entry：解码消息、调用 service 的方法，和它用的 Consumer、consumeError
	if f = m.consumer; f == nil {
		if f, err = file(m.entry, path.Join(p.dir, "entry/consumer.go"), "entry"); err != nil {
			return err
		}
	}
	names = []string{"Consumer." + event}
	if m.consumer == nil {
		names = append(names, "Consumer", "NewConsumer")
	}
	errFile, errDecl := findDecl(m.entry, "consumeError")
	var before ast.Decl // 放在 consumeError 前面，和样板的顺序一样
	if errDecl == nil {
		names = append(names, "consumeError")
	} else {
		if errFile == f {
			before = errDecl
		}
		if at, text := rejectedCase(errDecl); text != "" {
			edit(errFile).insert(at, text, "errors", drugoxPath+"/mqueue", modulePath+"/"+path.Join(p.dir, "service"))
		} else if !mentions(errDecl, "ErrRejected") {
			p.files.notes = append(p.files.notes, mlang.T(ctx, "consumeError in {{.File}} is left as it is: make it return mqueue.Permanent for service.ErrRejected, or the messages rejected with it are retried",
				map[string]any{"File": errFile.name}))
		}
	}
	edit(f).addDecls(sample.files["entry/consumer.go"], names, before)

	// 测试
	for _, t := range []struct {
		files []*goFile
		file  string
		pkg   string
		names []string
	}{
		{m.svcTest, "service/event_test.go", "service", []string{"TestHandle" + event}},
		{m.entryTest, "entry/consumer_test.go", "entry", []string{"TestConsumer" + event + "Unreadable", "TestConsumeError"}},
	} {
		if g, _ := findDecl(m.entryTest, "TestConsumeError"); errDecl != nil || g != nil {
			t.names = t.names[:1] // 模块自己的 consumeError 有自己的测试
		}
		f, err := file(t.files, path.Join(p.dir, t.file), t.pkg)
		if err != nil {
			return err
		}
		if f.ast.Name.Name != t.pkg {
			p.files.notes = append(p.files.notes, mlang.T(ctx, "{{.File}} is in package {{.Package}}; no test is added to it", map[string]any{"File": f.name, "Package": f.ast.Name.Name}))
			continue
		}
		edit(f).addDecls(sample.files[t.file], t.names, nil)
	}

	// module.go：注册消费组
	i := slices.IndexFunc(m.root, func(f *goFile) bool { return f.name == p.moduleFile })
	reg := newConsumerRegistration(m, m.root[i], sample.files["module.go"], opts.Connection, event)
	p.register = reg.lines()
	e := newGoEditor(m.root[i])
	if p.registerErr = reg.add(e, modulePath, p.dir); p.registerErr == nil {
		if _, err := e.result(modulePath); err != nil {
			p.registerErr = err
		} else {
			p.registered = true
			editors[e.file.name] = e
			order = append(order, e.file.name)
		}
	}

	// 目录还没有时（如照 hello 那样不分层的模块）把包文档一起加上
	for _, d := range []struct {
		files []*goFile
		file  string
	}{{m.entry, "entry/doc.go"}, {m.service, "service/doc.go"}} {
		if len(d.files) == 0 {
			doc := sample.files[d.file]
			p.addFile(doc.name, doc.src)
		}
	}
	for _, name := range order {
		e := editors[name]
		data, err := e.result(modulePath)
		if err != nil {
			return clilang.WrapError(mlang.T(ctx, "cannot add to {{.File}}: {{.Err}}; add the handling by hand", map[string]any{"File": name, "Err": err}), errConsumerMismatch)
		}
		if e.file.orig == "" {
			p.addFile(name, data)
		} else {
			p.files.edits = append(p.files.edits, fileEdit{File: name, Before: e.file.orig, After: string(data)})
		}
	}
	return nil
}

// addFile 记下要新建的文件 rel，内容是 data。
func (p *consumerPlan) addFile(rel string, data []byte) {
	p.files.created = append(p.files.created, rel)
	p.files.content[rel] = data
	p.files.perm[rel] = 0o644
}

// rejectedCase 返回要在模块已有的函数 consumeError（声明 d）里加的判断：service.ErrRejected 再试也不会成功，包成 Permanent。
// 加在最后的 return err 前面，at 是位置。已经判断了它，或者函数不是样板的写法时 text 为空。
func rejectedCase(d ast.Decl) (at token.Pos, text string) {
	fn, ok := d.(*ast.FuncDecl)
	if !ok || fn.Body == nil || len(fn.Body.List) == 0 || mentions(d, "ErrRejected") {
		return token.NoPos, ""
	}
	if ps := fn.Type.Params.List; len(ps) != 1 || len(ps[0].Names) != 1 || !isIdent(ps[0].Type, "error") {
		return token.NoPos, ""
	}
	name := fn.Type.Params.List[0].Names[0].Name
	ret, ok := fn.Body.List[len(fn.Body.List)-1].(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 1 || !isIdent(ret.Results[0], name) {
		return token.NoPos, ""
	}
	return ret.Pos(), "if errors.Is(" + name + ", service.ErrRejected) {\n\t\treturn mqueue.Permanent(" + name + ")\n\t}\n\t"
}

// mentions 报告声明 d 里有没有用到标识符 name。
func mentions(d ast.Decl, name string) bool {
	found := false
	ast.Inspect(d, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && id.Name == name {
			found = true
		}
		return !found
	})
	return found
}

// consumerRegistration 是在 module.go 里注册消费组要加的代码，取自样板的 module.go。
type consumerRegistration struct {
	m          *consumerModule
	consts     ast.Decl // 样板的常量块：连接和消费组
	constsText string   // consts 连同注释
	connLine   string   // consts 里连接的那一行
	groupLine  string   // consts 里消费组的那一行
	conn       string   // 连接常量的名字
	groupConst string   // 消费组常量的名字
	field      string   // Consumers 字段连同注释
	item       string   // Consumers 返回的列表里的一项
	connConst  bool     // 模块已经有常量 conn，只加 groupLine
	existing   ast.Expr // 模块已有的 Consumers 的值，没有时为 nil
}

// connectionConst 返回模块 m 里表示队列连接 conn 的常量的名字，have 表示模块已经有它。没有时叫 connection；
// 这个名字已经用掉时（如模块已经在消费别的连接）后面加上连接名，如 connectionEvents。
func connectionConst(m *consumerModule, conn string) (name string, have bool) {
	const base = "connection"
	consts := stringConsts(m.root)
	for _, name := range slices.Sorted(maps.Keys(consts)) { // connection 排在 connectionXxx 前面
		if strings.HasPrefix(name, base) && consts[name] == conn {
			return name, true
		}
	}
	if g, _ := findDecl(m.root, base); g == nil {
		return base, false
	}
	words := strings.FieldsFunc(conn, func(r rune) bool { // camel 只认 ASCII
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9')
	})
	return base + camel(strings.Join(words, "_")), false
}

// newConsumerRegistration 从样板 sample 取出给模块 m 的 module.go（文件 f）加的代码，conn 是队列连接，event 是消息在代码里的名字。
func newConsumerRegistration(m *consumerModule, f, sample *goFile, conn, event string) *consumerRegistration {
	r := &consumerRegistration{m: m, groupConst: "group" + event}
	r.conn, r.connConst = connectionConst(m, conn)
	_, r.consts = findDecl([]*goFile{sample}, r.groupConst)
	r.constsText = sample.text(declStart(r.consts), r.consts.End())
	for _, line := range strings.Split(r.constsText, "\n") {
		switch name, _, _ := strings.Cut(strings.TrimSpace(line), " "); name {
		case r.conn:
			r.connLine = strings.TrimSpace(line)
		case r.groupConst:
			r.groupLine = strings.TrimSpace(line)
		}
	}
	_, lit := moduleLiteral(sample)
	kv := keyValue(lit, "Consumers")
	start := kv.Pos()
	for _, c := range sample.ast.Comments {
		if sample.fset.Position(c.End()).Line == sample.fset.Position(kv.Pos()).Line-1 {
			start = c.Pos() // 字段上面的注释
		}
	}
	r.field = sample.text(start, kv.End())
	ast.Inspect(kv, func(n ast.Node) bool {
		if l, ok := n.(*ast.CompositeLit); ok && keyValue(l, "GroupID") != nil {
			r.item = sample.text(l.Pos(), l.End())
		}
		return true
	})
	// 样板里的变量叫 svc，换成模块里放这个 service 的变量；没有或者有几个时 add 会说明，留着 svc 给人照着改
	if held := m.holders(); len(held) == 1 {
		r.field = strings.Replace(r.field, "{ return svc }", "{ return "+held[0].name+" }", 1)
	}
	if _, lit := moduleLiteral(f); lit != nil {
		if kv := keyValue(lit, "Consumers"); kv != nil {
			r.existing = kv.Value
		}
	}
	return r
}

// lines 返回要加进 module.go 的代码，一行一个元素，手工注册时照着加。
func (r *consumerRegistration) lines() []string {
	consts := r.constsText
	if r.connConst {
		consts = "const " + r.groupLine
	}
	code := r.field + ","
	if r.existing != nil {
		code = r.item + ","
	}
	return strings.Split(consts+"\n\n"+strings.ReplaceAll(code, "\n\t\t", "\n"), "\n")
}

// add 在 e 里加上注册消费组的代码。module.go 不是样板那样的写法、定不下位置时返回错误，说明原因。
func (r *consumerRegistration) add(e *goEditor, modulePath, dir string) error {
	f := e.file
	fn, lit := moduleLiteral(f)
	if lit == nil {
		return errors.New("there is not exactly one app.Module{...}")
	}
	for _, name := range []string{r.groupConst, r.conn} {
		if g, _ := findDecl(r.m.root, name); g != nil && (name != r.conn || !r.connConst) {
			return fmt.Errorf("%s in %s is already used for something else", name, g.name)
		}
	}
	entryPath, servicePath := modulePath+"/"+path.Join(dir, "entry"), modulePath+"/"+path.Join(dir, "service")

	if r.existing != nil {
		list, consumer, err := consumerList(f, r.existing, entryPath)
		if err != nil {
			return err
		}
		if err := e.appendElement(list, strings.Replace(r.item, "Handler: c.", "Handler: "+consumer+".", 1)); err != nil {
			return err
		}
	} else {
		// 别的 service 变量有几个都不管，只看放 r.m.svcType 的
		switch held := r.m.holders(); {
		case r.m.consumer != nil:
			return errors.New("the module has a Consumer but no Consumers in app.Module")
		case len(held) == 0:
			return fmt.Errorf("no variable in %s holds the %s", fn.Name.Name, r.m.svcType)
		case len(held) > 1:
			return fmt.Errorf("%s has %d variables that hold the %s", fn.Name.Name, len(held), r.m.svcType)
		}
		// 插入的代码用到的包名是样板里的，别名不同时编译不过
		imports := f.imports()
		for name, p := range map[string]string{"app": appImport, "service": servicePath} {
			if imports[name] != p {
				return fmt.Errorf("%s is not imported as %s", p, name)
			}
		}
		if err := e.appendElement(lit, r.field); err != nil {
			return err
		}
		e.paths = append(e.paths, entryPath)
	}

	// 接在模块已有的连接常量所在的常量块里；它不在带括号的块里、或者在别的文件里时另写一个
	lines, beside := []string{r.groupLine}, r.conn
	if !r.connConst {
		lines, beside = []string{r.connLine, r.groupLine}, "connection"
	}
	g, d := findDecl(r.m.root, beside)
	if block, ok := d.(*ast.GenDecl); ok && g == f && block.Tok == token.CONST && block.Rparen.IsValid() {
		text := strings.Join(lines, "\n\t") + "\n"
		if line := f.src[:f.offset(block.Rparen)]; !bytes.HasSuffix(bytes.TrimRight(line, " \t"), []byte("\n")) {
			text = "\n" + text
		}
		e.insert(block.Rparen, "\t"+text)
		return nil
	}
	if r.connConst {
		e.insert(declStart(fn), "const "+r.groupLine+"\n\n")
	} else {
		e.insert(declStart(fn), r.constsText+"\n\n")
	}
	return nil
}

// consumerList 从模块已有的 Consumers 的值 v 里找出返回的 []app.Consumer{...}，和 entry 包（路径 entryPath）的 NewConsumer 创建的消费者的变量名。
func consumerList(f *goFile, v ast.Expr, entryPath string) (list *ast.CompositeLit, consumer string, err error) {
	fn, ok := v.(*ast.FuncLit)
	if !ok {
		return nil, "", errors.New("Consumers is not a function literal")
	}
	for _, st := range fn.Body.List {
		switch st := st.(type) {
		case *ast.AssignStmt:
			if len(st.Lhs) != 1 || len(st.Rhs) != 1 {
				continue
			}
			call, ok := st.Rhs[0].(*ast.CallExpr)
			if !ok {
				continue
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "NewConsumer" {
				continue
			}
			x, ok := sel.X.(*ast.Ident)
			if id, isIdent := st.Lhs[0].(*ast.Ident); ok && isIdent && f.imports()[x.Name] == entryPath {
				consumer = id.Name
			}
		case *ast.ReturnStmt:
			if len(st.Results) == 1 {
				list, _ = st.Results[0].(*ast.CompositeLit)
			}
		}
	}
	switch {
	case list == nil:
		return nil, "", errors.New("Consumers does not return a list literal")
	case consumer == "":
		return nil, "", errors.New("no variable in Consumers holds entry.NewConsumer(...)")
	}
	return list, consumer, nil
}

// appendElement 在字面量 lit 的末尾加一个元素 text，独占一行；原来最后一个元素后面没有逗号时补上。
// lit 的最后一行有行尾注释而没有逗号时放不进去，返回错误。
func (e *goEditor) appendElement(lit *ast.CompositeLit, text string) error {
	f := e.file
	rbrace := f.offset(lit.Rbrace)
	if n := len(lit.Elts); n > 0 {
		between := f.src[f.offset(lit.Elts[n-1].End()):rbrace]
		if !bytes.Contains(between, []byte(",")) {
			if len(bytes.TrimSpace(between)) > 0 {
				return errors.New("the last element of the list has no comma after it")
			}
			text = ",\n" + text
		}
	}
	if !strings.HasPrefix(text, ",") && !bytes.HasSuffix(bytes.TrimRight(f.src[:rbrace], " \t"), []byte("\n")) {
		text = "\n" + text
	}
	e.insert(lit.Rbrace, text+",\n")
	return nil
}

// printConsumerAdd 把 module consumer add 做了什么、哪些要手工做和下一步写到 out；--dry-run 时说成会做的事，不写下一步。
func printConsumerAdd(ctx context.Context, out io.Writer, p *consumerPlan, opts consumerAddOptions) {
	vars := map[string]any{"Name": opts.Module, "Topic": opts.Topic, "Group": opts.Group, "File": p.moduleFile, "Config": templates.ConfigFile, "Service": p.service}
	if opts.DryRun {
		p.files.print(ctx, out, mlang.T(ctx, "Would add the handling of topic {{.Topic}} to module {{.Name}}, consumer group {{.Group}}", vars),
			mlang.T(ctx, "Would create files:"), mlang.T(ctx, "Would change files:"))
	} else {
		p.files.print(ctx, out, mlang.T(ctx, "Added the handling of topic {{.Topic}} to module {{.Name}}, consumer group {{.Group}}", vars),
			mlang.T(ctx, "Created files:"), mlang.T(ctx, "Changed files:"))
	}
	if !p.registered {
		vars["Err"] = p.registerErr
		fmt.Fprintln(out, mlang.T(ctx, "Could not register the consumer group in {{.File}} ({{.Err}}); the app does not start until you add these there, where svc is the {{.Service}} that Boot creates:", vars))
		for _, l := range p.register {
			fmt.Fprintln(out, strings.TrimRight("  "+l, " "))
		}
	}
	if len(p.queue) > 0 {
		printQueueConfig(ctx, out, opts.Connection, p.queue, p.queueErr, opts.NoSaveConfig, opts.DryRun)
	}
	if p.configured {
		fmt.Fprintln(out, mlang.T(ctx, "Consumer group {{.Group}} was already in {{.Config}}; its settings are left as they are", vars))
	}
	if p.drop {
		fmt.Fprintln(out, mlang.T(ctx, "Its on_exhausted is drop: a message that keeps failing is logged and dropped; to keep such messages, change it to dead_letter and set dead_letter_topic and dead_letter_group_id", vars))
	}
	if opts.DryRun {
		return
	}
	fmt.Fprintf(out, "\n%s\n", mlang.T(ctx, "Next steps:"))
	if !p.registered || p.queueErr != nil {
		fmt.Fprintf(out, "  %s\n", mlang.T(ctx, "make the changes listed above by hand"))
	}
	printConsumeSteps(ctx, out, consumeSteps{dir: p.dir, conn: opts.Connection, topic: opts.Topic, group: opts.Group, foreign: p.foreign, sender: p.sender, drop: p.drop})
}
