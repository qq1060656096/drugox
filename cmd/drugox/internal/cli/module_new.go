package cli

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v3"

	"github.com/qq1060656096/drugox/internal/clilang"
	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mmigrate"
	"github.com/qq1060656096/drugox/templates"
)

// module new 在项目里的工作目录，相对项目根目录；项目的 .gitignore 忽略整个 .drugox/。
const (
	// pendingDir 放未完成记录：每次 module new 在改动项目之前写一个，全部完成后删除。
	pendingDir = ".drugox/pending"
	// stageRoot 放暂存目录：新文件先完整写在这里，再改名或链接到项目里。
	stageRoot = ".drugox/tmp"
)

var (
	// errModuleExists 表示同名模块的目录、迁移或注册已经存在。
	errModuleExists = errors.New("module already exists")
	// errVersionMismatch 表示运行的 drugox 和项目依赖的 drugox 版本不同。
	errVersionMismatch = errors.New("drugox version does not match the project")
	// errMissingConfig 表示项目缺少模块需要的配置或代码。
	errMissingConfig = errors.New("project is missing what modules need")
)

// moduleNewOptions 是 drugox module new 的参数。
type moduleNewOptions struct {
	Name         string // 模块名，如 order_item
	Plural       string // 复数，为空时按 plural 的规则生成
	NoRegister   bool   // 不在 cmd/app/main.go 里注册
	NoSaveConfig bool   // --no-save-config：不改也不检查 config/config.yaml，打印模块要加的配置
	DryRun       bool   // --dry-run：什么都不改，打印会生成的文件和会做的修改
	Queue        bool   // --with-queue：新建后发事件，模块自己的消费组处理
	Job          bool   // --with-job：分批清理停用记录的后台任务
	Consume      string // --consume：要消费的 topic，不为空时只生成消费者，不能和 Plural、上面两个功能一起用
	NoHTTP       bool   // 项目发布的程序没有 serve，不生成 HTTP 接口：不是参数，按 cmd/app/main.go 的 BuiltinCommands
	sender       string // --consume 的 topic 是项目里这个模块发的新建事件，消息的 ID 是数字：不是参数，见 topicSender
}

// usesQueue 判断模块是否用到消息队列，要在配置里加 topic 和消费组。
func (o moduleNewOptions) usesQueue() bool { return o.Queue || o.Consume != "" }

// features 返回参数打开的可选功能，见 templates.Features。
func (o moduleNewOptions) features() featureSet {
	if o.Consume != "" {
		if o.sender != "" {
			return newFeatureSet(templates.FeatureConsume, templates.FeatureUintID)
		}
		return newFeatureSet(templates.FeatureConsume)
	}
	on := []string{templates.FeatureCRUD}
	for _, f := range []struct {
		on   bool
		name string
	}{
		{!o.NoHTTP, templates.FeatureHTTP},
		{o.Queue, templates.FeatureQueue},
		{o.Job, templates.FeatureJob},
	} {
		if f.on {
			on = append(on, f.name)
		}
	}
	return newFeatureSet(on...)
}

// moduleNewCommand 返回 module new 命令，version 是 drugox 自己的版本。
func moduleNewCommand(ctx context.Context, version string) *cobra.Command {
	var opts moduleNewOptions
	cmd := &cobra.Command{
		Use:   "new " + mlang.T(ctx, "<name>"),
		Short: mlang.T(ctx, "Generate a new module in the current project"),
		Long: mlang.T(ctx, `Run it in the project root (the directory with go.mod). drugox has to be the version the project depends on;
when it is not, the command fails and tells you how to run the project's version.

It generates internal/module/<name>: a table with HTTP create, read, update, delete and pagination, command
line create and read, input validation, translations and tests. Flags add features and can be combined:

  --with-queue        after each create, send a created event to the message queue; the module's own
                      consumer group handles it, retries on failure and moves it to a dead letter topic when
                      the attempts run out. The project needs a queue (drugox new --queue, or later
                      drugox queue add); the topics, the producer and the consumer group are added
                      to the queue connection main in config/config.yaml
  --with-job          the job <name>:purge_inactive deletes the records inactive for more than 30 days in
                      batches; run it with go run ./cmd/app job run <name>:purge_inactive

The generated module is not split by tenant: its table is in the default database.

With --consume <topic> it generates only a consumer instead: no table, HTTP interface, command line or
producer, and none of the flags above. Use it to handle messages that another module or another system
writes. The consumer group <name>.consumer decodes and validates each message; what to do with it is yours to
write in the module's service package. Failures are retried and move to the dead letter topic
<name>.consumer.dlq when the attempts run out. The topic, unless the configuration already declares it, the
dead letter topic and the consumer group are added to the queue connection main in config/config.yaml. This
command does not connect to the queue: for a topic that already exists, set partitions and retention there to
what go run ./cmd/app queue topic list <topic> shows.

It follows BuiltinCommands in cmd/app/main.go (drugox new --commands): when the app has no serve command it
generates no HTTP interface; --with-job needs the job command there, --with-queue and --consume the queue
command.

It adds the module's migration after the existing ones in migrations/default/ and registers the module in
cmd/app/main.go. Apart from the queue settings of --with-queue and --consume, it does not change the
configuration; it never changes other modules or existing migrations. With --no-save-config it leaves
config/config.yaml alone and prints the queue settings to add instead, e.g. when the configuration the app
runs with is kept elsewhere. With --dry-run nothing is changed: it prints the files it would generate and
what it would change in cmd/app/main.go and config/config.yaml.

What it needs comes from the project: the module path in go.mod, db and queue in .drugox.yaml, and
config/config.yaml (the database group default; not checked with --no-save-config, and not needed with
--consume).
Files are written to .drugox/tmp first and moved into place at the end. If a run is interrupted, the next run
removes what it left and starts again.

The name may only use lowercase letters, digits and underscores, e.g. order_item. A name that would leave the
project broken is refused: one that Go treats specially (vendor, internal, testdata, main, app_ios, ab_test),
one that clashes with the generated code (data, doc), or one whose table would be a reserved word in the
project's database (order, or group in MySQL); in the last case --plural can name the table differently.`),
		Example: `  drugox module new product
  drugox module new order --with-queue --with-job
  drugox module new receipt --consume mall.order.confirm_due
  drugox module new person --plural people
  drugox module new report --no-register
  drugox module new order --with-queue --no-save-config
  drugox module new order --with-queue --dry-run`,
		Args: clilang.ExactArgs(ctx, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Name = args[0]
			root, err := os.Getwd()
			if err != nil {
				return err
			}
			if cmd.Flags().Changed("consume") && opts.Consume == "" {
				// 写了 --consume 却是空的（如变量没有值）时报错，不能当成没写而生成一张表
				if err := checkConsume(cmd.Context(), opts); err != nil {
					return err
				}
			}
			return runModuleNew(cmd.Context(), cmd.OutOrStdout(), root, opts, version, time.Now())
		},
	}
	f := cmd.Flags()
	f.StringVar(&opts.Plural, "plural", "", mlang.T(ctx, "plural of the name, used in table names and routes (generated by English rules by default, e.g. category → categories)"))
	f.BoolVar(&opts.NoRegister, "no-register", false, mlang.T(ctx, "do not register the module in cmd/app/main.go"))
	f.BoolVar(&opts.NoSaveConfig, "no-save-config", false, mlang.T(ctx, "do not save the module's settings to config/config.yaml or check it; print the settings to add instead"))
	f.BoolVar(&opts.DryRun, "dry-run", false, mlang.T(ctx, "change nothing: print the files that would be generated and the changes to existing files"))
	f.BoolVar(&opts.Queue, "with-queue", false, mlang.T(ctx, "send a created event after each create and handle it in the module's consumer group (the project needs a queue)"))
	f.BoolVar(&opts.Job, "with-job", false, mlang.T(ctx, "add the job <name>:purge_inactive, which deletes inactive records in batches"))
	f.StringVar(&opts.Consume, "consume", "", mlang.T(ctx, "generate only a consumer of this topic, e.g. one that another system writes (the project needs a queue)"))
	return cmd
}

// topicNameRe 是 topic 名能用的字符，和 Kafka 的限制一致。
var topicNameRe = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,249}$`)

// checkConsume 检查 --consume：topic 名合法，没有一起用给增删改查加功能的参数。
func checkConsume(ctx context.Context, opts moduleNewOptions) error {
	if !topicNameRe.MatchString(opts.Consume) || opts.Consume == "." || opts.Consume == ".." {
		return errors.New(mlang.T(ctx, `invalid topic "{{.Topic}}" in --consume: use letters, digits, '.', '_' and '-', at most 249 characters`,
			map[string]any{"Topic": opts.Consume}))
	}
	var flags []string
	for _, f := range []struct {
		on   bool
		flag string
	}{
		{opts.Queue, "--with-queue"}, {opts.Job, "--with-job"}, {opts.Plural != "", "--plural"},
	} {
		if f.on {
			flags = append(flags, f.flag)
		}
	}
	if len(flags) > 0 {
		return errors.New(mlang.T(ctx, "--consume generates only a consumer, without a table; it cannot be used with {{.Flags}}",
			map[string]any{"Flags": strings.Join(flags, ", ")}))
	}
	return nil
}

// runModuleNew 在项目根目录 root 里生成模块：迁移的序号接在已有迁移后面、日期是 now 的日期，提示写到 out。
// version 是本命令的版本，和项目依赖的 drugox 不同时拒绝生成。项目没有数据库（.drugox.yaml 里 db: none）时
// 返回包装 errNoDatabase 的错误：生成的模块要用数据库。
func runModuleNew(ctx context.Context, out io.Writer, root string, opts moduleNewOptions, version string, now time.Time) error {
	to := forms{singular: opts.Name, plural: cmp.Or(opts.Plural, plural(opts.Name))}
	for _, check := range []func(context.Context, string) error{checkModuleName, checkNewModuleDir, checkGoFileName} {
		if err := check(ctx, to.singular); err != nil {
			return err
		}
	}
	if opts.Consume != "" {
		if err := checkConsume(ctx, opts); err != nil {
			return err
		}
	}
	if !moduleNameRe.MatchString(to.plural) || len(to.plural) > maxModuleName {
		return errors.New(mlang.T(ctx, `invalid --plural "{{.Name}}": use lowercase letters, digits and single underscores, starting with a letter`,
			map[string]any{"Name": to.plural}))
	}
	gomod, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if errors.Is(err, fs.ErrNotExist) {
		return clilang.WrapError(mlang.T(ctx, "go.mod not found in the current directory; run this command in the project root"), err)
	}
	if err != nil {
		return err
	}
	mod := parseGoMod(gomod)
	if mod.path == "" {
		return errors.New(mlang.T(ctx, "module path not found in go.mod"))
	}
	// 没有数据库的项目先拒绝：它的 go.mod 里没有 drugox 的 tool 指令，下面版本不一致时让人改用 go tool drugox 的提示帮不上忙
	s, stackErr := readStack(ctx, root)
	if stackErr == nil && !s.hasDB() {
		return clilang.WrapError(mlang.T(ctx, "this project has no database ({{.File}} says db: none), and the modules that module new generates need one; to add such modules, generate a project with drugox new --profile empty or another profile that has a database",
			map[string]any{"File": projectFile}), errNoDatabase)
	}
	if mod.drugox != "" && !mod.replaced && isRelease(version) && version != mod.drugox {
		return clilang.WrapError(mlang.T(ctx, "this project depends on drugox {{.Project}}, but this command is drugox {{.Version}}; run go tool drugox module new {{.Name}} in the project to use the project's version",
			map[string]any{"Project": mod.drugox, "Version": version, "Name": opts.Name}), errVersionMismatch)
	}
	if stackErr != nil {
		return stackErr
	}
	// --consume 的模块没有表
	if opts.Consume == "" {
		if err := checkTableName(ctx, s.DB, to.plural); err != nil {
			return err
		}
	}
	queueFlag := "--with-queue"
	if opts.Consume != "" {
		queueFlag = "--consume"
	}
	if opts.usesQueue() && s.Queue == "none" {
		return clilang.WrapError(mlang.T(ctx, "{{.Flag}} needs a message queue, but {{.Project}} says queue: none; to add one to this project, run drugox queue add database (or kafka)",
			map[string]any{"Flag": queueFlag, "Project": projectFile}), errMissingConfig)
	}
	commands, filtered := projectCommands(root)
	has := func(name string) bool { return !filtered || slices.Contains(commands, name) }
	for _, need := range []struct {
		on            bool
		flag, command string
	}{{opts.Job, "--with-job", "job"}, {opts.usesQueue(), queueFlag, "queue"}} {
		if need.on && !has(need.command) {
			return clilang.WrapError(mlang.T(ctx, `{{.Flag}} needs the {{.Command}} command in the app, but BuiltinCommands in {{.File}} does not list it; add "{{.Command}}" there first`,
				map[string]any{"Flag": need.flag, "Command": need.command, "File": templates.MainFile}), errMissingConfig)
		}
	}
	opts.NoHTTP = !has("serve")
	if err := recoverPending(ctx, out, root, opts.DryRun); err != nil {
		return err
	}
	if err := checkModuleConfig(ctx, root, s, opts); err != nil {
		return err
	}
	if err := checkModuleExists(ctx, root, mod.path, opts.Name); err != nil {
		return err
	}

	opts.sender = topicSender(root, opts.Consume)
	declared, err := topicDeclared(root, opts)
	if err != nil {
		return err
	}
	p, err := planModule(ctx, root, mod.path, s, opts, to, now, declared)
	if err != nil {
		return err
	}
	if opts.usesQueue() && !opts.NoSaveConfig {
		if err := planQueueConfig(ctx, root, p); err != nil {
			return err
		}
	}
	if !opts.NoRegister {
		before, err := os.ReadFile(filepath.Join(root, templates.MainFile))
		var after []byte
		if err == nil {
			after, err = register(before, []registration{{Import: p.importPath, Expr: opts.Name + ".Module()"}})
		}
		if err != nil {
			p.registerErr = err
		} else {
			p.registered = true
			p.edits = append(p.edits, fileEdit{File: templates.MainFile, Before: string(before), After: string(after)})
		}
	}
	if opts.DryRun {
		printModule(ctx, out, p, opts)
		return nil
	}
	if err := p.apply(root); err != nil {
		return err
	}
	printModule(ctx, out, p, opts)
	return nil
}

// topicDeclared 判断 --consume 的 topic 是不是已经写在 config/config.yaml 的队列连接 main 下，如同一个项目里
// 别的模块发送的 topic。--no-save-config 时不看配置文件，返回 false。
func topicDeclared(root string, opts moduleNewOptions) (bool, error) {
	if opts.Consume == "" || opts.NoSaveConfig {
		return false, nil
	}
	cfg, err := readYAML(filepath.Join(root, filepath.FromSlash(templates.ConfigFile)))
	if err != nil {
		return false, fmt.Errorf("%s: %w", templates.ConfigFile, err)
	}
	return slices.Contains(existingQueueNames(cfg, templates.QueueConnection)["topics"], opts.Consume), nil
}

// planQueueConfig 算出要加进 config/config.yaml 的 topic、生产者和消费组，记在 p 里。和配置里已有的重名时
// 返回包装 errModuleExists 的错误；配置的格式没法自动加时不报错，记下原因，生成后提示手工加。
func planQueueConfig(ctx context.Context, root string, p *modulePlan) error {
	file := filepath.Join(root, filepath.FromSlash(templates.ConfigFile))
	before, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	cfg, err := readYAML(file)
	if err != nil {
		return fmt.Errorf("%s: %w", templates.ConfigFile, err)
	}
	have := existingQueueNames(cfg, templates.QueueConnection)
	for _, sec := range queueSections {
		names, err := p.queue.names(sec)
		if err != nil {
			return err
		}
		for _, name := range names {
			if slices.Contains(have[sec], name) {
				return clilang.WrapError(mlang.T(ctx, "{{.File}} already has {{.Name}} in {{.Section}} of the queue connection {{.Conn}}; choose another module name",
					map[string]any{"File": templates.ConfigFile, "Name": name, "Section": sec, "Conn": templates.QueueConnection}), errModuleExists)
			}
		}
	}
	after, err := addQueueConfig(before, templates.QueueConnection, p.queue)
	if err != nil {
		p.queueErr = err
		return nil
	}
	p.edits = append(p.edits, fileEdit{File: templates.ConfigFile, Before: string(before), After: string(after)})
	return nil
}

// goModInfo 是从 go.mod 读出的、module new 要用的信息。
type goModInfo struct {
	path     string // module 路径
	drugox   string // require 的 drugox 版本，没有时为空
	replaced bool   // 有 drugox 的 replace（开发 drugox 时）
}

// parseGoMod 从 go.mod 的内容里读出 module 路径和 drugox 的依赖。
func parseGoMod(gomod []byte) goModInfo {
	var info goModInfo
	block := "" // 当前所在的 require ( 或 replace ( 块
	unquote := func(s string) string {
		if u, err := strconv.Unquote(s); err == nil {
			return u
		}
		return s
	}
	for line := range strings.Lines(string(gomod)) {
		if i := strings.Index(line, "//"); i >= 0 {
			line = line[:i]
		}
		fields := strings.Fields(line)
		switch {
		case len(fields) == 0:
			continue
		case fields[0] == ")":
			block = ""
			continue
		case len(fields) == 2 && fields[1] == "(":
			block = fields[0]
			continue
		}
		verb := block
		if verb == "" {
			verb, fields = fields[0], fields[1:]
		}
		switch {
		case verb == "module" && len(fields) >= 1:
			info.path = unquote(fields[0])
		case verb == "require" && len(fields) >= 2 && unquote(fields[0]) == drugoxPath:
			info.drugox = fields[1]
		case verb == "replace" && len(fields) >= 1 && unquote(fields[0]) == drugoxPath:
			info.replaced = true
		}
	}
	return info
}

// checkModuleConfig 检查项目的 config/config.yaml 里有模块 opts 需要的配置：默认库所在的分组 default
// （驱动和 .drugox.yaml 的 db 一致）。
// 只读配置文件本身，不展开 ${VAR}。缺了哪一项就在错误里说明怎么补。--no-save-config 时应用的配置可能不在
// config/config.yaml，不检查。--consume 的模块不读写数据，只要求有配置文件。
func checkModuleConfig(ctx context.Context, root string, s stack, opts moduleNewOptions) error {
	missing := func(msg string) error { return clilang.WrapError(msg, errMissingConfig) }
	if opts.NoSaveConfig {
		return nil
	}
	file := templates.ConfigFile
	cfg, err := readYAML(filepath.Join(root, filepath.FromSlash(file)))
	if errors.Is(err, fs.ErrNotExist) {
		return missing(mlang.T(ctx, "{{.File}} not found", map[string]any{"File": file}))
	}
	if err != nil {
		return fmt.Errorf("%s: %w", file, err)
	}
	if opts.Consume != "" {
		return nil
	}
	group := templates.DefaultGroup
	conns, _ := lookup(cfg, "database", group).(map[string]any)
	if len(conns) == 0 {
		return missing(mlang.T(ctx, "{{.File}} has no connections in database.{{.Group}}; the module keeps its data in this database group",
			map[string]any{"File": file, "Group": group}))
	}
	for name, c := range conns {
		driver, _ := lookup(c, "driver").(string)
		if driver != "" && !strings.Contains(driver, "${") && driver != s.DB {
			return missing(mlang.T(ctx, "{{.File}}: database.{{.Group}}.{{.Conn}} uses driver {{.Driver}}, but {{.Project}} says db: {{.DB}}; make them match, the migration of the new module is written for {{.DB}}",
				map[string]any{"File": file, "Group": group, "Conn": name, "Driver": driver, "Project": projectFile, "DB": s.DB}))
		}
	}
	return nil
}

// checkModuleExists 检查项目里还没有模块 name：没有它的目录、没有文件名里模块是它的迁移、main.go 没有导入它。
func checkModuleExists(ctx context.Context, root, modulePath, name string) error {
	exists := func(msg string) error { return clilang.WrapError(msg, errModuleExists) }
	dir := path.Join(templates.ModuleRoot, name)
	if _, err := os.Lstat(filepath.Join(root, filepath.FromSlash(dir))); err == nil {
		return exists(mlang.T(ctx, "module directory already exists: {{.Dir}}", map[string]any{"Dir": dir}))
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	groups, err := os.ReadDir(filepath.Join(root, templates.MigrationsDir))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	var found []string
	for _, g := range groups {
		if !g.IsDir() {
			continue
		}
		entries, err := os.ReadDir(filepath.Join(root, templates.MigrationsDir, g.Name()))
		if err != nil {
			return err
		}
		for _, e := range entries {
			if f, ok := mmigrate.ParseFile(e.Name()); ok && f.Module == name {
				found = append(found, path.Join(templates.MigrationsDir, g.Name(), e.Name()))
			}
		}
	}
	if len(found) > 0 {
		return exists(mlang.T(ctx, "migrations of module {{.Name}} already exist: {{.Files}}; choose another name, or remove them if they were never applied",
			map[string]any{"Name": name, "Files": strings.Join(found, ", ")}))
	}
	main, err := os.ReadFile(filepath.Join(root, templates.MainFile))
	if err == nil && bytes.Contains(main, []byte(strconv.Quote(modulePath+"/"+dir))) {
		return exists(mlang.T(ctx, "{{.File}} already imports module {{.Name}}", map[string]any{"File": templates.MainFile, "Name": name}))
	}
	return nil
}

// modulePlan 是一次 module new 要写的全部内容，在改动项目之前算好。
type modulePlan struct {
	name        string            // 模块名
	dir         string            // 模块目录，相对项目根目录
	importPath  string            // 模块包的导入路径
	files       map[string][]byte // 模块的文件：相对模块目录的路径 → 内容
	migrations  []string          // 迁移文件，相对项目根目录
	migData     [][]byte          // 迁移文件的内容，和 migrations 对应
	edits       []fileEdit        // 对项目里已有文件的修改：注册时的 main.go，用到队列时的配置文件
	registered  bool              // edits 里有注册模块
	registerErr error             // 没法自动注册的原因，要手工注册
	queue       queueConfig       // 用到队列时要加进配置的 topic、生产者和消费组，否则为空
	queueErr    error             // 没法自动把 queue 加进配置的原因，要手工加
	foreign     bool              // --consume 的 topic 可能是别的系统在 Kafka 上建的，不能用 queue topic create --all
}

// fileEdit 是 module new 对项目里一个已有文件的修改，写进未完成记录，中断后按它恢复。
type fileEdit struct {
	File   string `json:"file"`   // 文件，相对项目根目录，只能是 editableFiles 里的
	Before string `json:"before"` // 修改前的内容
	After  string `json:"after"`  // 修改后的内容
}

// editableFiles 是 module new 会修改的已有文件：注册模块改 main.go，--with-queue、--consume 改配置文件。
var editableFiles = []string{templates.MainFile, templates.ConfigFile}

// planModule 从 templates 包的样板模块算出模块 to 的文件和迁移：按 opts 打开的功能处理功能标记，导入路径、
// 样板名的各个词形都换成新模块的，Go 文件按项目的构建标签挑选；迁移取项目数据库的那份，
// 序号接在模块所在分组（opts.group）已有的迁移后面。--with-queue、--consume 时还渲染样板的 _templates/ 里
// 要加进配置的 topic、生产者和消费组。--consume 时没有迁移，样板里的 topic 换成 opts.Consume。
// topicDeclared 为 true 时 opts.Consume 已经在配置里，不再加。
func planModule(ctx context.Context, root, modulePath string, s stack, opts moduleNewOptions, to forms, now time.Time, topicDeclared bool) (*modulePlan, error) {
	src := templates.Module()
	sample := templates.SampleModule
	pairs := append([]string{templates.ModuleImportPath, modulePath, templates.SampleTopic, opts.Consume}, forms{singular: sample, plural: plural(sample)}.pairs(to)...)
	r := strings.NewReplacer(pairs...)
	m := fileMaker{src: src, r: r, tags: s.tags(), features: opts.features()}
	p := &modulePlan{
		name:       to.singular,
		dir:        path.Join(templates.ModuleRoot, to.singular),
		importPath: modulePath + "/" + path.Join(templates.ModuleRoot, to.singular),
		files:      map[string][]byte{},
		foreign:    opts.Consume != "" && s.Queue == "kafka" && !topicDeclared,
	}
	err := fs.WalkDir(src, path.Join(templates.ModuleRoot, sample), func(name string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.IsDir() && d.Name() == templates.MetaDir:
			return fs.SkipDir
		case d.IsDir():
			return nil
		}
		target, data, skip, err := m.make(name)
		if err != nil || skip {
			return err
		}
		rel, ok := strings.CutPrefix(target, p.dir+"/")
		if !ok {
			return fmt.Errorf("template file %s maps outside the module: %s", name, target)
		}
		// 样板里以样板名命名的文件换成模块名后，可能和固定名字的文件（data.go、doc.go、event.go 等）撞上
		if _, dup := p.files[rel]; dup {
			return errDuplicateFile(ctx, to.singular, path.Join(p.dir, rel))
		}
		p.files[rel] = data
		return nil
	})
	if err != nil {
		return nil, err
	}
	// 样板里有些包级名字不带样板名（如 StatusActive、PurgeBatch），模块名换进去后可能和它们一样
	if err := checkDuplicateDecls(ctx, to.singular, p.files); err != nil {
		return nil, err
	}
	if opts.usesQueue() {
		if p.queue, err = loadQueueConfig(src, sample, sampleQueue{stack: s, TopicDeclared: topicDeclared}, m.features, r); err != nil {
			return nil, err
		}
	}
	if opts.Consume != "" {
		return p, nil
	}
	// 样板的迁移和生成的模块的迁移都在默认库的分组
	group := templates.DefaultGroup
	list, err := moduleMigrations(src, group, sample, s.DB)
	if err != nil {
		return nil, err
	}
	last, err := lastMigration(filepath.Join(root, templates.MigrationsDir, group))
	if err != nil {
		return nil, err
	}
	for i, tm := range list {
		data, err := m.migration(tm.file)
		if err != nil {
			return nil, err
		}
		name := migrationName(last+i+1, now, r.Replace(tm.name), to.singular, tm.driver)
		p.migrations = append(p.migrations, path.Join(templates.MigrationsDir, group, name))
		p.migData = append(p.migData, data)
	}
	return p, nil
}

// errDuplicateFile 返回名字 name 让生成的代码里有两个文件都叫 file 时的错误。
func errDuplicateFile(ctx context.Context, name, file string) error {
	return errors.New(mlang.T(ctx, `invalid name "{{.Name}}": two of the generated files would be {{.File}}; choose another name`,
		map[string]any{"Name": name, "File": file}))
}

// checkDuplicateDecls 检查生成的 Go 文件 files（相对模块目录的路径 → 内容）里没有同一个包声明两次的名字，
// name 是模块名，写进错误里。
func checkDuplicateDecls(ctx context.Context, name string, files map[string][]byte) error {
	seen := map[string]bool{} // 目录、包名、声明的名字
	for _, rel := range slices.Sorted(maps.Keys(files)) {
		if path.Ext(rel) != ".go" {
			continue
		}
		f, err := parseGoFile(rel, files[rel])
		if err != nil {
			return err
		}
		for _, d := range f.ast.Decls {
			for _, decl := range declNames(d) {
				if decl == "_" || decl == "init" {
					continue
				}
				key := path.Dir(rel) + " " + f.ast.Name.Name + " " + decl
				if seen[key] {
					return errors.New(mlang.T(ctx, `invalid name "{{.Name}}": the generated code would declare {{.Decl}} twice; choose another name`,
						map[string]any{"Name": name, "Decl": decl}))
				}
				seen[key] = true
			}
		}
	}
	return nil
}

// pending 是未完成记录 .drugox/pending/module-<name>.json 的内容：一次 module new 会在项目里留下的东西。
// 中断后再运行 module new 时按它回滚，见 rollback。
type pending struct {
	Module     string     `json:"module"`         // 模块名
	Dir        string     `json:"dir"`            // 模块目录，相对项目根目录
	Migrations []string   `json:"migrations"`     // 迁移文件，相对项目根目录
	Stage      string     `json:"stage"`          // 暂存目录，相对项目根目录
	Edits      []fileEdit `json:"edits,omitzero"` // 对已有文件的修改：main.go、配置文件
}

// apply 把 p 写进项目根目录 root：先写未完成记录，在暂存目录写好所有文件，再把模块目录改名过去、
// 把迁移文件链接过去（不覆盖已有文件），最后修改 main.go 和配置文件，删掉暂存目录和记录。
// 中途出错时按记录回滚；回滚也失败时记录留着，下次运行时再回滚。
func (p *modulePlan) apply(root string) (err error) {
	stageParent := filepath.Join(root, filepath.FromSlash(stageRoot))
	if err := os.MkdirAll(stageParent, 0o755); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(stageParent, "module-"+p.name+"-")
	if err != nil {
		return err
	}
	j := pending{Module: p.name, Dir: p.dir, Migrations: p.migrations, Stage: relSlash(root, stage), Edits: p.edits}
	journal := filepath.Join(root, filepath.FromSlash(pendingDir), "module-"+p.name+".json")
	if err := writeJSONAtomic(journal, j); err != nil {
		return errors.Join(err, os.RemoveAll(stage))
	}
	defer func() {
		if err != nil {
			if rerr := rollback(root, j); rerr != nil {
				err = fmt.Errorf("%w; rolling back also failed, run module new again to roll back: %w", err, rerr)
			} else {
				err = errors.Join(err, os.Remove(journal))
			}
		}
	}()

	for rel, data := range p.files {
		if err := writeFile(filepath.Join(stage, "module", filepath.FromSlash(rel)), data, 0o644); err != nil {
			return err
		}
	}
	for i, m := range p.migrations {
		if err := writeFile(filepath.Join(stage, "migrations", path.Base(m)), p.migData[i], 0o644); err != nil {
			return err
		}
	}
	target := filepath.Join(root, filepath.FromSlash(p.dir))
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	if _, err := os.Lstat(target); err == nil {
		return fmt.Errorf("%s: %w", p.dir, fs.ErrExist)
	}
	if err := os.Rename(filepath.Join(stage, "module"), target); err != nil {
		return err
	}
	for _, m := range p.migrations {
		dst := filepath.Join(root, filepath.FromSlash(m))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		if err := placeFile(filepath.Join(stage, "migrations", path.Base(m)), dst); err != nil {
			return err
		}
	}
	for _, e := range p.edits {
		file := filepath.Join(root, filepath.FromSlash(e.File))
		cur, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		if string(cur) != e.Before {
			return fmt.Errorf("%s changed while generating the module", e.File)
		}
		if err := writeAtomic(file, []byte(e.After)); err != nil {
			return err
		}
	}
	if err := os.RemoveAll(stage); err != nil {
		return err
	}
	return os.Remove(journal)
}

// placeFile 把写好的文件 src 放到 dst：用硬链接，dst 已存在时失败，不覆盖；文件系统不支持硬链接时
// 确认 dst 不存在后改名过去。放过去的文件总是完整的，不会出现写了一半的迁移。
func placeFile(src, dst string) error {
	err := os.Link(src, dst)
	if err == nil || errors.Is(err, fs.ErrExist) {
		return err
	}
	if _, serr := os.Lstat(dst); serr == nil {
		return &fs.PathError{Op: "link", Path: dst, Err: fs.ErrExist}
	}
	return os.Rename(src, dst)
}

// rollback 撤销记录 j 对项目根目录 root 的改动：删掉模块目录、迁移文件和暂存目录；main.go、配置文件还是
// 修改后的内容时恢复成修改前的。只删记录里在 module new 允许的目录下的路径，只恢复 editableFiles。不删记录本身。
func rollback(root string, j pending) error {
	inside := func(rel, dir string) (string, bool) {
		clean := path.Clean(rel)
		if !filepath.IsLocal(filepath.FromSlash(clean)) || !strings.HasPrefix(clean, dir+"/") {
			return "", false
		}
		return filepath.Join(root, filepath.FromSlash(clean)), true
	}
	var errs []error
	if p, ok := inside(j.Dir, templates.ModuleRoot); ok && path.Base(j.Dir) == j.Module {
		errs = append(errs, os.RemoveAll(p))
	}
	for _, m := range j.Migrations {
		if p, ok := inside(m, templates.MigrationsDir); ok {
			if f, ok := mmigrate.ParseFile(path.Base(m)); ok && f.Module == j.Module {
				if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
					errs = append(errs, err)
				}
			}
		}
	}
	for _, e := range j.Edits {
		if !slices.Contains(editableFiles, e.File) {
			continue
		}
		file := filepath.Join(root, filepath.FromSlash(e.File))
		cur, err := os.ReadFile(file)
		if err == nil && string(cur) == e.After {
			errs = append(errs, writeAtomic(file, []byte(e.Before)))
		} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	if p, ok := inside(j.Stage, stageRoot); ok {
		errs = append(errs, os.RemoveAll(p))
	}
	return errors.Join(errs...)
}

// recoverPending 回滚项目根目录 root 里上次没做完的 module new（未完成记录），把撤销了什么写到 out。
// dryRun 为 true 时不回滚，只说明会回滚什么。
func recoverPending(ctx context.Context, out io.Writer, root string, dryRun bool) error {
	dir := filepath.Join(root, filepath.FromSlash(pendingDir))
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		file := filepath.Join(dir, e.Name())
		data, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		var j pending
		if err := json.Unmarshal(data, &j); err != nil {
			return fmt.Errorf("%s: %w", relSlash(root, file), err)
		}
		if dryRun {
			fmt.Fprintln(out, mlang.T(ctx, "Would roll back the interrupted module new {{.Name}}: remove {{.Dir}} and its migrations {{.Files}}",
				map[string]any{"Name": j.Module, "Dir": j.Dir, "Files": strings.Join(j.Migrations, ", ")}))
			continue
		}
		if err := rollback(root, j); err != nil {
			return clilang.WrapError(mlang.T(ctx, "rolling back the interrupted module new {{.Name}} failed: {{.Err}}; fix it and run again, the record is {{.File}}",
				map[string]any{"Name": j.Module, "Err": err, "File": relSlash(root, file)}), err)
		}
		if err := os.Remove(file); err != nil {
			return err
		}
		fmt.Fprintln(out, mlang.T(ctx, "Rolled back the interrupted module new {{.Name}}: removed {{.Dir}} and its migrations {{.Files}}",
			map[string]any{"Name": j.Module, "Dir": j.Dir, "Files": strings.Join(j.Migrations, ", ")}))
	}
	return nil
}

// printModule 把生成结果和下一步写到 out。没能自动注册、没能自动加队列配置时说明原因和手工的做法。
// --dry-run 时说成会做的事、列出每个文件，不写下一步。
func printModule(ctx context.Context, out io.Writer, p *modulePlan, opts moduleNewOptions) {
	vars := map[string]any{"Name": p.name, "Dir": p.dir, "Count": len(p.files)}
	if opts.DryRun {
		fmt.Fprintln(out, mlang.T(ctx, "Would generate module {{.Name}} in {{.Dir}} ({{.Count}} files):", vars))
		for _, f := range slices.Sorted(maps.Keys(p.files)) {
			fmt.Fprintf(out, "  %s\n", path.Join(p.dir, f))
		}
	} else {
		fmt.Fprintln(out, mlang.T(ctx, "Generated module {{.Name}} in {{.Dir}} ({{.Count}} files)", vars))
	}
	if len(p.migrations) > 0 {
		if opts.DryRun {
			fmt.Fprintln(out, mlang.T(ctx, "Would create migration files:"))
		} else {
			fmt.Fprintln(out, mlang.T(ctx, "Created migration files:"))
		}
		for _, m := range p.migrations {
			fmt.Fprintf(out, "  %s\n", m)
		}
	}
	manual := fmt.Sprintf("import %s; %s.Module()", strconv.Quote(p.importPath), p.name)
	switch {
	case p.registered && opts.DryRun:
		fmt.Fprintln(out, mlang.T(ctx, "Would register the module in {{.File}}:", map[string]any{"File": templates.MainFile}))
		fmt.Fprintf(out, "  + import %s\n  + %s.Module(),\n", strconv.Quote(p.importPath), p.name)
	case p.registered:
		fmt.Fprintln(out, mlang.T(ctx, "Registered the module in {{.File}}:", map[string]any{"File": templates.MainFile}))
		fmt.Fprintf(out, "  + import %s\n  + %s.Module(),\n", strconv.Quote(p.importPath), p.name)
	case opts.NoRegister:
		fmt.Fprintln(out, mlang.T(ctx, "Not registered (--no-register); to register it, add to {{.File}}: {{.Code}}",
			map[string]any{"File": templates.MainFile, "Code": manual}))
	default:
		fmt.Fprintln(out, mlang.T(ctx, "Could not register the module in {{.File}} ({{.Err}}); add it manually: {{.Code}}",
			map[string]any{"File": templates.MainFile, "Err": p.registerErr, "Code": manual}))
	}
	if opts.usesQueue() {
		printQueueConfig(ctx, out, templates.QueueConnection, p.queue, p.queueErr, opts.NoSaveConfig, opts.DryRun)
	}
	if opts.DryRun {
		return // 什么都没生成，没有下一步
	}
	fmt.Fprintf(out, "\n%s\n", mlang.T(ctx, "Next steps:"))
	if opts.Consume != "" {
		// 消费组名和样板 product 的一致
		printConsumeSteps(ctx, out, consumeSteps{dir: p.dir, topic: opts.Consume, group: p.name + ".consumer", foreign: p.foreign, sender: opts.sender})
		return
	}
	if opts.Queue {
		fmt.Fprintf(out, "  %s\n", mlang.T(ctx, "if other apps or environments use the same Kafka or queue database, first prefix the topic and consumer group names with the app name, in {{.File}} and {{.Dir}}/module.go",
			map[string]any{"File": templates.ConfigFile, "Dir": p.dir}))
		fmt.Fprintf(out, "  make init      # %s\n", mlang.T(ctx, "apply the new migration, create the topics and the consumer group"))
	} else {
		fmt.Fprintf(out, "  make init      # %s\n", mlang.T(ctx, "apply the new migration"))
	}
	fmt.Fprintf(out, "  go test ./%s/...\n", p.dir)
	fmt.Fprintf(out, "  go run ./cmd/app %s create --name test\n", p.name)
	if !opts.NoHTTP {
		// 列表按 page、size 分页，默认值和上限同样板 biz 包的 defaultSize 和 ListXxxParams 的校验
		fmt.Fprintf(out, "  curl 'localhost:8080/%s?page=1&size=20'   # %s\n", cmp.Or(opts.Plural, plural(p.name)),
			mlang.T(ctx, "with make run in another terminal; the list pages with page (from 1) and size (default 20, at most 100)"))
	}
	if opts.Queue {
		fmt.Fprintf(out, "  make consumer  # %s\n", mlang.T(ctx, "in another terminal: handle the created events"))
	}
	if opts.Job {
		fmt.Fprintf(out, "  go run ./cmd/app job run %s:purge_inactive   # %s\n", p.name,
			mlang.T(ctx, "delete the records inactive for more than 30 days"))
	}
	if opts.Plural != "" && !opts.NoHTTP {
		fmt.Fprintf(out, "  %s\n", mlang.T(ctx, "the routes use the plural: /{{.Plural}}", map[string]any{"Plural": opts.Plural}))
	}
	fmt.Fprintf(out, "  %s\n", mlang.T(ctx, "then change the fields in biz, data, service and the migration; once the migration is applied, add new ones with drugox migrate new {{.Name}} <name>",
		map[string]any{"Name": p.name}))
}

// consumeSteps 是加了一个消费者之后写下一步要用的信息。
type consumeSteps struct {
	dir     string // 模块目录，相对项目根目录
	conn    string // 队列连接，写在按名字执行的命令里；为空时不写
	topic   string // 消费的 topic
	group   string // 消费组
	sender  string // 项目里发这个 topic 的模块，消息的 ID 是数字，见 topicSender
	foreign bool   // topic 可能是别的系统在 Kafka 上建的
	drop    bool   // 消费组丢弃失败的消息，没有死信 topic
}

// printConsumeSteps 把 module new --consume、module consumer add 的下一步写到 out。topic 可能是别的系统在 Kafka 上
// 建的时候，不用 make init：它会把名字写错的 topic 也建出来，要先对照 topic list，再按名字建死信 topic 和消费组。
func printConsumeSteps(ctx context.Context, out io.Writer, s consumeSteps) {
	vars := map[string]any{"Topic": s.topic, "File": templates.ConfigFile, "Dir": s.dir}
	if s.foreign {
		var on string
		if s.conn != "" {
			on = " --connection " + s.conn
		}
		fmt.Fprintf(out, "  go run ./cmd/app queue topic list %s%s   # %s\n", s.topic, on,
			mlang.T(ctx, "set its partitions and retention in {{.File}} to the actual ones; missing means that the name is wrong", vars))
		fmt.Fprintf(out, "  go run ./cmd/app queue topic create %s.dlq%s   # %s\n", s.group, on,
			mlang.T(ctx, "only the dead letter topic; --all, which make init uses, would also create {{.Topic}} if the name is wrong", vars))
		fmt.Fprintf(out, "  go run ./cmd/app queue consumer create %s%s   # %s\n", s.group, on,
			mlang.T(ctx, "messages written from now on are handled"))
	} else {
		fmt.Fprintf(out, "  make init      # %s\n", mlang.T(ctx, "create the topics and the consumer group"))
	}
	fmt.Fprintf(out, "  go test ./%s/...\n", s.dir)
	fmt.Fprintf(out, "  make consumer  # %s\n", mlang.T(ctx, "in another terminal: handle the messages; until you write the handling, they are only validated and logged"))
	switch {
	case s.sender != "":
		vars["Sender"] = path.Join(templates.ModuleRoot, s.sender)
		fmt.Fprintf(out, "  %s\n", mlang.T(ctx, `then write what to do with a message in {{.Dir}}/service/event.go; its id is a number, as {{.Sender}} sends it ({"id":1}): add the other fields you need from {{.Sender}}/service/event.go`, vars))
	case s.drop:
		fmt.Fprintf(out, "  %s\n", mlang.T(ctx, `then write the fields of the message and what to do with it in {{.Dir}}/service/event.go; id is decoded as a string ({"id":"1"}): if the messages have a number there ({"id":1}), change the field to uint64 (and ID: "7" in event_test.go to ID: 7), or they all fail to decode and are dropped`, vars))
	default:
		fmt.Fprintf(out, "  %s\n", mlang.T(ctx, `then write the fields of the message and what to do with it in {{.Dir}}/service/event.go; id is decoded as a string ({"id":"1"}): if the messages have a number there ({"id":1}), change the field to uint64 (and ID: "7" in event_test.go to ID: 7), or they all fail to decode and go to the dead letter topic`, vars))
	}
}

// topicSender 返回项目 root 里发 topic 的模块：topic 是 <模块>.created，模块的 service/event.go 里
// 新建事件（以 CreatedEvent 结尾的结构体）的 ID 是 uint64，也就是 module new --with-queue 生成的样子。
// 不是这样时返回空串：消息可能是别的系统写的，或者模块的事件被改成了别的类型。
func topicSender(root, topic string) string {
	name, ok := strings.CutSuffix(topic, ".created")
	if !ok || !moduleNameRe.MatchString(name) {
		return ""
	}
	file, err := parser.ParseFile(token.NewFileSet(), filepath.Join(root, filepath.FromSlash(templates.ModuleRoot), name, "service", "event.go"), nil, parser.SkipObjectResolution)
	if err != nil {
		return ""
	}
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.TYPE {
			continue
		}
		for _, spec := range gen.Specs {
			ts := spec.(*ast.TypeSpec)
			st, ok := ts.Type.(*ast.StructType)
			if !ok || !strings.HasSuffix(ts.Name.Name, "CreatedEvent") {
				continue
			}
			for _, f := range st.Fields.List {
				if len(f.Names) == 1 && f.Names[0].Name == "ID" && isIdent(f.Type, "uint64") {
					return name
				}
			}
		}
	}
	return ""
}

// printQueueConfig 把加进配置文件的队列连接 conn 的 topic、生产者和消费组 q 写到 out；--no-save-config（noSave）或没能自动加
// （queueErr 是原因）时写出要手工加的内容，没能自动加时还说明原因。--dry-run（dryRun）时说成会做的事。
func printQueueConfig(ctx context.Context, out io.Writer, conn string, q queueConfig, queueErr error, noSave, dryRun bool) {
	if noSave {
		fmt.Fprintln(out, mlang.T(ctx, "Not saved to {{.File}} (--no-save-config); the app does not start until its configuration has these under the queue connection {{.Conn}}:",
			map[string]any{"File": templates.ConfigFile, "Conn": conn}))
		fmt.Fprint(out, q.snippet())
		return
	}
	if queueErr != nil {
		fmt.Fprintln(out, mlang.T(ctx, "Could not add the queue settings to {{.File}} ({{.Err}}); the app does not start until you add these under the queue connection {{.Conn}}:",
			map[string]any{"File": templates.ConfigFile, "Err": queueErr, "Conn": conn}))
		fmt.Fprint(out, q.snippet())
		return
	}
	vars := map[string]any{"File": templates.ConfigFile, "Conn": conn}
	if dryRun {
		fmt.Fprintln(out, mlang.T(ctx, "Would add to the queue connection {{.Conn}} in {{.File}}:", vars))
	} else {
		fmt.Fprintln(out, mlang.T(ctx, "Added to the queue connection {{.Conn}} in {{.File}}:", vars))
	}
	for _, sec := range queueSections {
		// addQueueConfig 已经检查过，不会出错
		if names, _ := q.names(sec); len(names) > 0 {
			fmt.Fprintf(out, "  + %s: %s\n", sec, strings.Join(names, ", "))
		}
	}
}

// writeAtomic 把 data 写进同目录的临时文件再改名成 name：读到的 name 要么是旧内容，要么是新内容。
// 临时文件名不以 .go 结尾，中断时留下的临时文件不会被编译。
func writeAtomic(name string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(name), "."+filepath.Base(name)+".drugox-*.tmp")
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err = errors.Join(err, f.Sync(), f.Close()); err == nil {
		mode := fs.FileMode(0o644)
		if info, serr := os.Stat(name); serr == nil {
			mode = info.Mode().Perm()
		}
		err = errors.Join(os.Chmod(f.Name(), mode), os.Rename(f.Name(), name))
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
	return err
}

// writeJSONAtomic 把 v 编码成 JSON，用 writeAtomic 写进 name。
func writeJSONAtomic(name string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(name, append(data, '\n'))
}

// readYAML 读 YAML 文件 name，返回顶层的 map。
func readYAML(name string) (map[string]any, error) {
	data, err := os.ReadFile(name)
	if err != nil {
		return nil, err
	}
	var v map[string]any
	if err := yaml.Unmarshal(data, &v); err != nil {
		return nil, err
	}
	return v, nil
}

// lookup 按 keys 一层层取 YAML 里的值，取不到时返回 nil。
func lookup(v any, keys ...string) any {
	for _, k := range keys {
		m, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		if v, ok = m[k]; !ok {
			return nil
		}
	}
	return v
}
