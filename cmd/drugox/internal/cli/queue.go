package cli

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v3"

	"github.com/qq1060656096/drugox/internal/clilang"
	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/templates"
)

// errHasQueue 表示项目已经有消息队列，queue add 只给没有队列的项目加。
var errHasQueue = errors.New("project already has a message queue")

// queueLineRe 是 .drugox.yaml 里记队列的那一行。
var queueLineRe = regexp.MustCompile(`(?m)^queue:.*$`)

// queueAddOptions 是 drugox queue add 的参数。
type queueAddOptions struct {
	Kind   string // 要加的队列：database 或 kafka
	DryRun bool   // --dry-run：什么都不改，打印会做的事
}

// queueCommand 返回 queue 命令，下面挂 add 子命令，version 是 drugox 自己的版本。不带子命令时打印帮助。
// 生成的应用也有 queue 命令（go run ./cmd/app queue），那是管 topic、消费组和死信的，和这个命令无关。
func queueCommand(ctx context.Context, version string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "queue",
		Short: mlang.T(ctx, "Manage the message queue of the current project"),
		Args:  clilang.NoArgs(ctx),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}
	cmd.AddCommand(queueAddCommand(ctx, version))
	return cmd
}

// queueAddCommand 返回 queue add 命令，version 是 drugox 自己的版本。
func queueAddCommand(ctx context.Context, version string) *cobra.Command {
	var opts queueAddOptions
	cmd := &cobra.Command{
		Use:   "add <database|kafka>",
		Short: mlang.T(ctx, "Add a message queue to a project generated without one"),
		Long: mlang.T(ctx, `Run it in the project root as go tool drugox queue add database (or kafka), when the project was generated
without a message queue (.drugox.yaml says queue: none) and now needs one, e.g. for
go tool drugox module new <name> --with-queue.

It makes the project what drugox new would have generated with --queue: the queue settings in
config/config.yaml, the migrations of the database queue in migrations/queue, the init and consumer targets
in the Makefile, the new variables in .env.example, the Kafka service in docker-compose.yml, the notes on
queues in AGENTS.md, README.md and docs/agent, and queue in .drugox.yaml. Modules, their migrations and the
business database are left alone.

Files you have edited keep your edits: a change is made only where the lines around it are still what
drugox generated. A change that cannot be placed is printed for you to make by hand, and running the
command again after that is safe: what is already there is not added twice.

Examples:
  go tool drugox queue add database
  go tool drugox queue add kafka --dry-run`),
		Args: clilang.ExactArgs(ctx, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Kind = args[0]
			root, err := os.Getwd()
			if err != nil {
				return err
			}
			return runQueueAdd(cmd.Context(), cmd.OutOrStdout(), root, opts, version, time.Now())
		},
	}
	cmd.Flags().BoolVar(&opts.DryRun, "dry-run", false, mlang.T(ctx, "change nothing: print the files that would be created and changed"))
	return cmd
}

// runQueueAdd 给项目根目录 root 里没有消息队列的项目加上队列 opts.Kind：把项目的 profile 按没有队列和有队列
// 各生成一遍，两份的差别就是要加的东西，新文件直接建，已有的文件用 patchLines 改，改不了的打印出来。
// version 是本命令的版本，和项目依赖的 drugox 不同时拒绝；now 决定迁移文件名里的日期。
// 中途出错不回滚：.drugox.yaml 最后才改，再运行一遍时已经做过的改动不会重做。
func runQueueAdd(ctx context.Context, out io.Writer, root string, opts queueAddOptions, version string, now time.Time) error {
	kinds := queueChoices[1:]
	if !slices.Contains(kinds, opts.Kind) {
		return errors.New(mlang.T(ctx, `invalid queue "{{.Value}}", available: {{.Choices}}`,
			map[string]any{"Value": opts.Kind, "Choices": strings.Join(kinds, ", ")}))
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
	s, err := readStack(ctx, root)
	if err != nil {
		return err
	}
	if !s.hasDB() {
		return clilang.WrapError(mlang.T(ctx, "this project has no database ({{.File}} says db: none), and queue add only works in a project that has one; to use a message queue, generate a project with drugox new --profile empty --queue {{.Kind}}",
			map[string]any{"File": projectFile, "Kind": opts.Kind}), errNoDatabase)
	}
	if s.Queue != "none" {
		return clilang.WrapError(mlang.T(ctx, "this project already has a message queue ({{.File}} says queue: {{.Queue}}); queue add only adds one to a project that has none",
			map[string]any{"File": projectFile, "Queue": s.Queue}), errHasQueue)
	}
	if mod.drugox != "" && !mod.replaced && isRelease(version) && version != mod.drugox {
		return clilang.WrapError(mlang.T(ctx, "this project depends on drugox {{.Project}}, but this command is drugox {{.Version}}; run go tool drugox queue add {{.Kind}} in the project to use the project's version",
			map[string]any{"Project": mod.drugox, "Version": version, "Kind": opts.Kind}), errVersionMismatch)
	}
	pf, err := findProfile(ctx, s.Profile)
	if err != nil {
		return fmt.Errorf("%s: %w", projectFile, err)
	}

	p, err := planQueueAdd(ctx, root, mod, s, pf, opts.Kind, now)
	if err != nil {
		return err
	}
	if !opts.DryRun {
		if err := p.apply(root); err != nil {
			return err
		}
	}
	printQueueAdd(ctx, out, p, opts)
	return nil
}

// queuePlan 是一次 queue add 要做的全部改动，在改动项目之前算好。
type queuePlan struct {
	kind    string                 // 要加的队列
	created []string               // 要新建的文件，相对项目根目录，/ 分隔
	content map[string][]byte      // created 里每个文件的内容
	edits   []fileEdit             // 对已有文件的修改，.drugox.yaml 在最后
	manual  []manualChange         // 没法自动做、要手工做的改动
	notes   []string               // 没动的地方和原因，已经翻译好
	perm    map[string]fs.FileMode // created 里每个文件的权限
}

// manualChange 是 queue add 没法自动做的改动：文件被改过，改动的位置定不下来。
type manualChange struct {
	file  string   // 文件，相对项目根目录
	base  []string // 没有队列时新生成的项目里这个文件的行，hunks 的位置是它里面的
	hunks []hunk   // 没做的改动
	whole []string // 不为空时表示文件本来不该有、项目里却有一份不一样的：这是新生成的项目里整个文件
}

// planQueueAdd 算出给项目加队列 kind 要做的改动：在两个临时目录里把 profile pf 按现在的能力 s 和加了队列之后的
// 能力各生成一遍，比较这两份和项目里的文件。项目名取自配置的 app.name，取不到时用目录名；自带命令取自 main.go。
func planQueueAdd(ctx context.Context, root string, mod goModInfo, s stack, pf profile, kind string, now time.Time) (*queuePlan, error) {
	name := filepath.Base(root)
	if cfg, err := readYAML(filepath.Join(root, templates.ConfigFile)); err == nil {
		if n, _ := lookup(cfg, "app", "name").(string); checkProjectName(ctx, n) == nil {
			name = n
		}
	}
	commands, filtered := projectCommands(root)
	with := s
	with.Queue = kind
	render := func(s stack) (string, error) {
		dir, err := os.MkdirTemp("", "drugox-queue-")
		if err != nil {
			return "", err
		}
		data := projectData{
			Name: name, Lib: strings.ReplaceAll(name, "-", "_"), ModulePath: mod.path, DrugoxVersion: cmp.Or(mod.drugox, develVersion),
			DB: s.DB, DBName: dbNames[s.DB], TestDSNEnv: s.testDSNEnv(), TenantSchemas: s.tenantSchemas(),
			Cache: s.Cache, Queue: s.Queue,
			Compose: len(s.services()) > 0, Services: strings.Join(s.services(), ", "),
		}
		if filtered {
			data.Commands, data.Filtered, data.Tags = commands, true, " -tags "+allCommandsTag
		}
		return dir, generateProject(dir, templates.Profile(pf.Name), data, s, pf, nil, now)
	}
	before, err := render(s)
	defer os.RemoveAll(before)
	if err != nil {
		return nil, err
	}
	after, err := render(with)
	defer os.RemoveAll(after)
	if err != nil {
		return nil, err
	}

	p := &queuePlan{kind: kind, content: map[string][]byte{}, perm: map[string]fs.FileMode{}}
	kept := map[string]bool{} // 已经说过原样留着的迁移分组
	err = filepath.WalkDir(after, func(file string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel := relSlash(after, file)
		if rel == "go.mod" || rel == projectFile {
			return nil // go.mod 和队列无关，.drugox.yaml 在最后另外改
		}
		theirs, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		base, err := os.ReadFile(filepath.Join(before, filepath.FromSlash(rel)))
		isNew := errors.Is(err, fs.ErrNotExist)
		if err != nil && !isNew {
			return err
		}
		if !isNew && bytes.Equal(base, theirs) {
			return nil
		}
		ours, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		missing := errors.Is(err, fs.ErrNotExist)
		if err != nil && !missing {
			return err
		}
		switch {
		case isNew && path.Dir(path.Dir(rel)) == templates.MigrationsDir:
			// 迁移文件名里有日期，不能按名字比：分组里已经有迁移就整个不动
			group := path.Dir(rel)
			last, err := lastMigration(filepath.Join(root, filepath.FromSlash(group)))
			if err != nil {
				return err
			}
			if last == 0 {
				p.create(rel, theirs, d)
			} else if !kept[group] {
				kept[group] = true
				p.notes = append(p.notes, mlang.T(ctx, "{{.Dir}} already has migrations; left as it is", map[string]any{"Dir": group}))
			}
		case isNew && missing:
			p.create(rel, theirs, d)
		case isNew && sameText(ours, theirs):
		case isNew:
			p.manual = append(p.manual, manualChange{file: rel, whole: splitLines(string(theirs))})
		case missing:
			p.notes = append(p.notes, mlang.T(ctx, "{{.File}} is not in the project; skipped", map[string]any{"File": rel}))
		default:
			p.patch(rel, string(base), string(theirs), string(ours))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	// .drugox.yaml 只换 queue 那一行，没有这一行时加在末尾；放在最后改，前面出错时再运行一遍还是从没有队列开始
	cur, err := os.ReadFile(filepath.Join(root, projectFile))
	if err != nil {
		return nil, err
	}
	next := "queue: " + kind
	text := string(cur)
	if queueLineRe.MatchString(text) {
		text = queueLineRe.ReplaceAllLiteralString(text, next)
	} else {
		text = strings.TrimSuffix(text, "\n") + "\n" + next + "\n"
	}
	p.edits = append(p.edits, fileEdit{File: projectFile, Before: string(cur), After: text})
	return p, nil
}

// create 记下要新建的文件 rel，内容是 data，权限照 d。
func (p *queuePlan) create(rel string, data []byte, d fs.DirEntry) {
	p.created = append(p.created, rel)
	p.content[rel] = data
	p.perm[rel] = 0o644
	if info, err := d.Info(); err == nil {
		p.perm[rel] = filePerm(info.Mode())
	}
}

// patch 把文件 rel 从 base 到 theirs 的改动做到项目里的内容 ours 上，记下修改和没法做的改动。
// ours 用 CRLF 换行时按 LF 比较，改完再换回去；YAML 文件改完解析不了（如顶层段重复了）时整个文件不动，
// 全部改动都算没法做。
func (p *queuePlan) patch(rel, base, theirs, ours string) {
	crlf := strings.Contains(ours, "\r\n")
	lf := strings.ReplaceAll(ours, "\r\n", "\n")
	baseLines, theirLines := splitLines(base), splitLines(theirs)
	merged, missed := patchLines(baseLines, theirLines, splitLines(lf))
	text := strings.Join(merged, "")
	if ext := path.Ext(rel); ext == ".yaml" || ext == ".yml" {
		var v any
		if yaml.Unmarshal([]byte(text), &v) != nil {
			text, missed = lf, diffLines(baseLines, theirLines)
		}
	}
	if len(missed) > 0 {
		p.manual = append(p.manual, manualChange{file: rel, base: baseLines, hunks: missed})
	}
	if text == lf {
		return
	}
	if crlf {
		text = strings.ReplaceAll(text, "\n", "\r\n")
	}
	p.edits = append(p.edits, fileEdit{File: rel, Before: ours, After: text})
}

// sameText 报告 a 和 b 除了换行符（CRLF、LF）之外是不是一样。
func sameText(a, b []byte) bool {
	return bytes.Equal(bytes.ReplaceAll(a, []byte("\r\n"), []byte("\n")), bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n")))
}

// apply 把 p 写进项目根目录 root：先建新文件（已存在时失败，不覆盖），再改已有的文件，.drugox.yaml 在最后。
// 文件在算好改动之后又变了时返回错误，不覆盖。
func (p *queuePlan) apply(root string) error {
	for _, rel := range p.created {
		if err := writeFile(filepath.Join(root, filepath.FromSlash(rel)), p.content[rel], p.perm[rel]); err != nil {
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
			return fmt.Errorf("%s changed while adding the queue", e.File)
		}
		if err := writeAtomic(file, []byte(e.After)); err != nil {
			return err
		}
	}
	return nil
}

// printQueueAdd 把 queue add 做了什么、哪些要手工做和下一步写到 out；--dry-run 时说成会做的事，不写下一步。
func printQueueAdd(ctx context.Context, out io.Writer, p *queuePlan, opts queueAddOptions) {
	vars := map[string]any{"Kind": p.kind, "File": projectFile}
	list := func(title string, files []string) {
		if len(files) == 0 {
			return
		}
		fmt.Fprintln(out, title)
		for _, f := range files {
			fmt.Fprintf(out, "  %s\n", f)
		}
	}
	edited := make([]string, len(p.edits))
	for i, e := range p.edits {
		edited[i] = e.File
	}
	if opts.DryRun {
		fmt.Fprintln(out, mlang.T(ctx, "Would add the {{.Kind}} message queue to this project", vars))
		list(mlang.T(ctx, "Would create files:"), p.created)
		list(mlang.T(ctx, "Would change files:"), edited)
	} else {
		fmt.Fprintln(out, mlang.T(ctx, "Added the {{.Kind}} message queue to this project ({{.File}} now says queue: {{.Kind}})", vars))
		list(mlang.T(ctx, "Created files:"), p.created)
		list(mlang.T(ctx, "Changed files:"), edited)
	}
	for _, n := range p.notes {
		fmt.Fprintln(out, n)
	}
	for _, m := range p.manual {
		printManual(ctx, out, m)
	}
	if opts.DryRun {
		return
	}

	touched := func(file string) bool {
		return slices.Contains(edited, file) || slices.Contains(p.created, file) ||
			slices.ContainsFunc(p.manual, func(m manualChange) bool { return m.file == file })
	}
	fmt.Fprintf(out, "\n%s\n", mlang.T(ctx, "Next steps:"))
	if len(p.manual) > 0 {
		fmt.Fprintf(out, "  %s\n", mlang.T(ctx, "make the changes listed above by hand"))
	}
	if touched(".env.example") {
		fmt.Fprintf(out, "  %s\n", mlang.T(ctx, "copy the lines added to .env.example into .env"))
	}
	if p.kind == "kafka" {
		fmt.Fprintf(out, "  make up        # %s\n", mlang.T(ctx, "start {{.Services}}", map[string]any{"Services": "Kafka"}))
	}
	fmt.Fprintf(out, "  make init      # %s\n", mlang.T(ctx, "apply migrations, create topics and consumer groups; safe to repeat"))
	fmt.Fprintf(out, "  go tool drugox module new <name> --with-queue   # %s\n", mlang.T(ctx, "generate a module that sends an event and handles it"))
	fmt.Fprintf(out, "  make consumer  # %s\n", mlang.T(ctx, "in another terminal: run the consumers; make run does not consume"))
}

// printManual 把一个文件里要手工做的改动 m 写到 out。说明文档（.md）只说有几处没改，不列内容：
// 它们不影响运行，改过的文档也没法照着补。别的文件列出每处改动：加在哪一行后面，- 是要删的行，+ 是要加的行。
func printManual(ctx context.Context, out io.Writer, m manualChange) {
	vars := map[string]any{"File": m.file, "Count": len(m.hunks)}
	doc := path.Ext(m.file) == ".md"
	switch {
	case m.whole != nil && doc:
		fmt.Fprintln(out, mlang.T(ctx, "{{.File}} already exists with other content; left as it is", vars))
		return
	case m.whole != nil:
		fmt.Fprintln(out, mlang.T(ctx, "{{.File}} already exists with other content; add to it by hand what it lacks of the file a new project gets:", vars))
		printLines(out, "+", m.whole)
		return
	case doc:
		fmt.Fprintln(out, mlang.FormatPlural(ctx, len(m.hunks),
			"{{.File}}: {{.Count}} change not made, the text around it has been edited",
			"{{.File}}: {{.Count}} changes not made, the text around them has been edited", vars))
		return
	}
	fmt.Fprintln(out, mlang.FormatPlural(ctx, len(m.hunks),
		"{{.File}}: {{.Count}} change could not be placed, the lines around it have been edited; make it by hand:",
		"{{.File}}: {{.Count}} changes could not be placed, the lines around them have been edited; make them by hand:", vars))
	for _, h := range m.hunks {
		// 位置用改动前面最近的一行有内容的行来说
		at := h.start - 1
		for at >= 0 && strings.TrimSpace(m.base[at]) == "" {
			at--
		}
		if at < 0 {
			fmt.Fprintf(out, "  %s\n", mlang.T(ctx, "at the beginning of the file:"))
		} else {
			fmt.Fprintf(out, "  %s\n", mlang.T(ctx, "after this line:"))
			printLines(out, " ", m.base[at:at+1])
		}
		printLines(out, "-", m.base[h.start:h.end])
		printLines(out, "+", h.lines)
	}
}

// printLines 把 lines 一行行写到 out，每行前面加上标记 mark。
func printLines(out io.Writer, mark string, lines []string) {
	for _, l := range lines {
		fmt.Fprintf(out, "  %s %s\n", mark, strings.TrimRight(l, "\r\n"))
	}
}
