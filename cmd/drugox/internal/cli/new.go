package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/internal/clilang"
	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/templates"
)

// develVersion 是开发构建加 --replace 时写进 go.mod 的占位版本：replace 指向本地目录，版本号不起作用。
const develVersion = "v0.0.0-00010101000000-000000000000"

var (
	// errNotEmpty 表示 drugox new 的目标目录已存在且不为空。
	errNotEmpty = errors.New("target directory is not empty")
	// errDevelVersion 表示开发构建的 drugox 不知道自己的发布版本，没法写进新项目的 go.mod。
	errDevelVersion = errors.New("drugox is a development build and has no release version; set --drugox-version or --replace")
)

// newOptions 是 drugox new 的参数。
type newOptions struct {
	Dir           string   // 新项目的目录
	ModulePath    string   // module 路径，为空时等于 Dir
	Name          string   // 项目名，为空时是 Dir 的最后一段
	DB            string   // --db，为空时是默认值
	Cache         string   // --cache，为空时按 profile 或默认值
	Queue         string   // --queue，为空时按 profile 或默认值
	Profile       string   // --profile，为空时是 defaultProfile
	Commands      []string // --commands：发布的程序只挂这些自带命令
	CommandsSet   bool     // 命令行写了 --commands
	NoCommands    bool     // --no-commands：发布的程序不挂自带命令
	DrugoxVersion string   // go.mod 里 drugox 的版本，为空时见 resolveVersion
	Replace       string   // 本地 drugox 仓库的路径，不为空时在 go.mod 里加 replace
	NoTidy        bool     // 生成后不执行 go mod tidy
	DryRun        bool     // --dry-run：不建目录，打印会生成的文件
}

// newCommand 返回 new 命令，version 是 drugox 自己的版本。
func newCommand(ctx context.Context, version string) *cobra.Command {
	var opts newOptions
	cmd := &cobra.Command{
		Use:   "new " + mlang.T(ctx, "<dir>"),
		Short: mlang.T(ctx, "Generate a new project from a profile, with the chosen capabilities"),
		Long: mlang.T(ctx, `Generate a new Go project in <dir> from a profile: a complete project to start from, chosen with --profile.
The default profile, empty, has no business modules; add them with drugox module new <name> in the project.
hello is the smallest project: HTTP, configuration, logging and translations, with one example endpoint.
saas is a starter for a SaaS, wecom-bot answers questions in WeCom with an agent CLI, and the other
profiles are the book examples; all are listed below.
drugox only provides these starting points: how the business works is up to the project.
Choose what the project runs on with --db, --cache and --queue; the defaults need no external services
(SQLite, no cache, no queue), and a profile fills in the capabilities it needs. hello has no database,
cache or queue, so it takes none of the three, and module new and migrate new do not work in it.
The data of a project is not split by tenant; for a database per tenant, start from --profile tenant-db.
For many tenants sharing a few business databases, with sign-up and login, start from --profile saas.

By default the app has all the built-in commands (serve, migrate, queue and the others). With --commands
the app you build and ship has only the listed ones, and with --no-commands none: only the modules'
commands. make init and the other development targets build with -tags drugox_app_all_commands, which brings
all of them back; make build-ops builds such a binary for migrations in deployment. Without serve the
project has no HTTP server: no make run, no http config, and module new generates no HTTP interface.

By default the project depends on the same drugox version as this command, so the modules you generate in
it later match the project. It fails if <dir> already exists and is not empty, and never overwrites any
file. With --dry-run nothing is created: it prints the files it would generate.`) + "\n\n" + profileListing(ctx),
		Example: mlang.T(ctx, `  drugox new myshop
  drugox new myshop -m example.com/myshop
  drugox new myshop --db mysql --cache redis --queue kafka
  drugox new lib --profile lite
  drugox new report --commands job,version   # the app has only job and version
  drugox new agent --no-commands             # only the modules' commands
  drugox new ./demo --replace ~/src/drugox   # use a local drugox
  drugox new myshop --queue kafka --dry-run   # list the files without creating them`),
		Args: clilang.ExactArgs(ctx, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Dir = args[0]
			opts.CommandsSet = cmd.Flags().Changed("commands")
			return runNew(cmd.Context(), cmd.OutOrStdout(), cmd.ErrOrStderr(), opts, version, time.Now())
		},
	}
	f := cmd.Flags()
	f.StringVar(&opts.DB, "db", "", mlang.T(ctx, "business database: sqlite, mysql (8.0 or later), postgres, sqlserver or oracle (default sqlite)"))
	f.StringVar(&opts.Cache, "cache", "", mlang.T(ctx, "cache: none, memory or redis (default none)"))
	f.StringVar(&opts.Queue, "queue", "", mlang.T(ctx, "message queue: none, database or kafka (default none)"))
	f.StringVar(&opts.Profile, "profile", "", mlang.T(ctx, "the project to start from (see drugox profile list; default empty); only empty goes with --commands or --no-commands"))
	f.StringSliceVar(&opts.Commands, "commands", nil, mlang.T(ctx, "built-in commands of the app, comma-separated: serve, lang, config, module, route, job, migrate, queue, version, completion (default all)"))
	f.BoolVar(&opts.NoCommands, "no-commands", false, mlang.T(ctx, "the app has no built-in commands, only the modules' commands"))
	f.StringVarP(&opts.ModulePath, "mod-path", "m", "", mlang.T(ctx, "module path of the new project (default: <dir>)"))
	f.StringVar(&opts.Name, "name", "", mlang.T(ctx, "project name: app name, executable name and image name; with hyphens replaced by underscores it is the library name (default: the last element of <dir>)"))
	f.StringVar(&opts.DrugoxVersion, "drugox-version", "", mlang.T(ctx, "drugox version to depend on in go.mod (default: the version of this command)"))
	f.StringVar(&opts.Replace, "replace", "", mlang.T(ctx, "path of a local drugox repository; adds a replace to go.mod (for developing drugox and end-to-end tests)"))
	f.BoolVar(&opts.NoTidy, "no-tidy", false, mlang.T(ctx, "do not run go mod tidy after generation"))
	f.BoolVar(&opts.DryRun, "dry-run", false, mlang.T(ctx, "change nothing: print the files that would be generated"))
	return cmd
}

// projectData 是 profile 里 .tmpl 文件的模板数据：项目的名字和运行能力。profile 之间的不同直接写在各自的文件里，不靠模板数据。
type projectData struct {
	Name          string   // 项目名：应用名、可执行文件名、镜像名
	Lib           string   // 库名：项目名里的连字符换成下划线
	ModulePath    string   // module 路径
	DrugoxVersion string   // go.mod 里 drugox 的版本
	DB            string   // sqlite、mysql、postgres、sqlserver 或 oracle；没有数据库的 profile（hello）是 none，它的模板不用这几项
	DBName        string   // 数据库给人看的名字，如 PostgreSQL
	TestDSNEnv    string   // 数据层测试连数据库用的环境变量名，SQLite 时为空
	TenantSchemas bool     // 租户库、业务库是 schema（PostgreSQL、Oracle），只有 profile tenant-db、saas 用到
	Cache         string   // none、memory 或 redis
	Queue         string   // none、database 或 kafka
	Commands      []string // 发布的程序挂的自带命令，Filtered 为 false 时为 nil
	Filtered      bool     // 用了 --commands 或 --no-commands：发布的程序只挂 Commands 里的自带命令
	Tags          string   // 开发、运维时 go run、go build 要加的参数：Filtered 时是 " -tags drugox_app_all_commands"，否则为空
	Compose       bool     // 有要用 docker compose 启动的服务
	Services      string   // 要启动的服务，如 "MySQL, Redis"
}

// Has 报告发布的程序有没有自带命令 name：没有只挂部分自带命令时都有。模板里这样用：{{if .Has "serve"}}。
func (d projectData) Has(name string) bool {
	return !d.Filtered || slices.Contains(d.Commands, name)
}

// runNew 执行 drugox new：检查参数，生成项目，执行 go mod tidy，打印下一步。
// out、errOut 是标准输出和标准错误，version 是 drugox 自己的版本，now 决定迁移文件名里的日期。
func runNew(ctx context.Context, out, errOut io.Writer, opts newOptions, version string, now time.Time) error {
	pf, err := findProfile(ctx, opts.Profile)
	if err != nil {
		return err
	}
	commands, err := resolveCommands(ctx, opts.Commands, opts.CommandsSet, opts.NoCommands, pf)
	if err != nil {
		return err
	}
	s, err := resolveStack(ctx, opts, pf)
	if err != nil {
		return err
	}
	// 项目名和 module 路径默认都取自目录，目录名不合法时两个一起报，用户一次改好 --name 和 --mod-path
	name := cmp.Or(opts.Name, filepath.Base(filepath.Clean(opts.Dir)))
	modulePath := cmp.Or(opts.ModulePath, filepath.ToSlash(filepath.Clean(opts.Dir)))
	if err := errors.Join(checkProjectName(ctx, name), checkModulePath(ctx, modulePath)); err != nil {
		return err
	}
	drugoxVersion, err := resolveVersion(ctx, opts.DrugoxVersion, version, opts.Replace)
	if err != nil {
		return err
	}
	replace, err := replacePath(ctx, opts.Replace)
	if err != nil {
		return err
	}
	data := projectData{
		Name: name, Lib: strings.ReplaceAll(name, "-", "_"), ModulePath: modulePath, DrugoxVersion: drugoxVersion,
		DB: s.DB, DBName: dbNames[s.DB], TestDSNEnv: s.testDSNEnv(), TenantSchemas: s.tenantSchemas(),
		Cache: s.Cache, Queue: s.Queue,
		Compose: len(s.services()) > 0, Services: strings.Join(s.services(), ", "),
	}
	if commands != nil {
		data.Commands, data.Filtered, data.Tags = commands, true, " -tags "+allCommandsTag
	}
	src := templates.Profile(pf.Name)
	tmpl, err := fs.ReadFile(src, templates.GoMod)
	if err != nil {
		return err
	}
	gomod, err := renderGoMod(tmpl, data, replace)
	if err != nil {
		return err
	}
	exists, err := checkEmptyDir(ctx, opts.Dir)
	if err != nil {
		return err
	}
	if opts.DryRun {
		return previewProject(ctx, out, opts, src, data, s, pf, gomod, now)
	}

	if err := generateProject(opts.Dir, src, data, s, pf, gomod, now); err != nil {
		if !exists {
			_ = os.RemoveAll(opts.Dir) // 目录是本命令建的，删掉生成了一半的项目
		}
		return err
	}
	fmt.Fprintln(out, mlang.T(ctx, "Generated project {{.Name}} from profile {{.Profile}}: {{.Dir}} (module {{.Module}}, drugox {{.Version}})",
		map[string]any{"Name": name, "Profile": pf.Name, "Dir": opts.Dir, "Module": modulePath, "Version": drugoxVersion}))
	printCapabilities(ctx, out, s)
	printCommands(ctx, out, data)

	if opts.NoTidy {
		fmt.Fprintln(out, mlang.T(ctx, "Skipped go mod tidy; run it manually in {{.Dir}} later", map[string]any{"Dir": opts.Dir}))
	} else if err := tidy(ctx, out, errOut, opts.Dir); err != nil {
		return clilang.WrapError(mlang.T(ctx, "project generated in {{.Dir}}, but {{.Err}}; fix it and run go mod tidy there",
			map[string]any{"Dir": opts.Dir, "Err": err}), err)
	}

	fmt.Fprintf(out, "\n%s\n", mlang.T(ctx, "Next steps:"))
	fmt.Fprintf(out, "  cd %s\n", shellQuote(opts.Dir))
	if s.DB != "sqlite" || data.Compose || pf.NeedsEnv {
		fmt.Fprintln(out, "  cp .env.example .env")
	}
	if data.Compose {
		fmt.Fprintf(out, "  make up      # %s\n", mlang.T(ctx, "start {{.Services}}", map[string]any{"Services": data.Services}))
	}
	switch {
	case !s.hasDB(): // 没有数据库就没有迁移，不用 make init
	case s.Queue == "none":
		fmt.Fprintf(out, "  make init    # %s\n", mlang.T(ctx, "apply migrations; safe to repeat"))
	default:
		fmt.Fprintf(out, "  make init    # %s\n", mlang.T(ctx, "apply migrations, create topics and consumer groups; safe to repeat"))
	}
	if data.Has("serve") && !pf.NoHTTP {
		fmt.Fprintf(out, "  make run     # %s\n", mlang.T(ctx, "start the HTTP server on :8080"))
	} else {
		fmt.Fprintf(out, "  go run ./cmd/app --help   # %s\n", mlang.T(ctx, "list the commands of the app"))
	}
	if len(pf.Modules) == 0 {
		fmt.Fprintf(out, "  make module name=product   # %s\n", mlang.T(ctx, "add your first module"))
	}
	// 英文原文指向 README.en.md，中文译文指向 README.md
	fmt.Fprintf(out, "  %s\n", mlang.T(ctx, "README.en.md describes the project and what to try next"))
	if lang, _ := mlang.LanguageFromContext(ctx); lang != "zh-CN" {
		// 生成的应用默认用中文回复（config/config.yaml 的 lang.default_language），和 drugox 命令行的语言无关
		fmt.Fprintf(out, "  %s\n", mlang.T(ctx, "the app answers in Chinese when a request or command names no language; for English, set lang.default_language to en in config/config.yaml"))
	}
	return nil
}

// shellQuote 返回可以原样粘贴到 shell 里的 s：只有字母、数字、非 ASCII 字符和 _ . / - + = : , @ % 时原样返回，
// 否则（如目录名里有空格）用单引号括起来，里面的单引号转义成 \' 并在前后断开引号。
func shellQuote(s string) string {
	safe := func(r rune) bool {
		return r >= utf8.RuneSelf || 'a' <= r && r <= 'z' || 'A' <= r && r <= 'Z' || '0' <= r && r <= '9' ||
			strings.ContainsRune("_./-+=:,@%", r)
	}
	if s != "" && strings.IndexFunc(s, func(r rune) bool { return !safe(r) }) < 0 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// previewProject 实现 drugox new --dry-run：在临时目录里生成项目，把会生成的文件写到 out，再删掉临时目录。
// 参数同 runNew 里调用 generateProject 时的参数。
func previewProject(ctx context.Context, out io.Writer, opts newOptions, src fs.FS, data projectData, s stack, pf profile, gomod []byte, now time.Time) error {
	tmp, err := os.MkdirTemp("", "drugox-new-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err := generateProject(tmp, src, data, s, pf, gomod, now); err != nil {
		return err
	}
	var files []string
	err = filepath.WalkDir(tmp, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			files = append(files, relSlash(tmp, p))
		}
		return err
	})
	if err != nil {
		return err
	}
	vars := map[string]any{"Name": data.Name, "Profile": pf.Name, "Dir": opts.Dir, "Module": data.ModulePath, "Version": data.DrugoxVersion, "Count": len(files)}
	fmt.Fprintln(out, mlang.T(ctx, "Would generate project {{.Name}} from profile {{.Profile}}: {{.Dir}} (module {{.Module}}, drugox {{.Version}})", vars))
	printCapabilities(ctx, out, s)
	printCommands(ctx, out, data)
	fmt.Fprintln(out, mlang.FormatPlural(ctx, len(files), "Would create {{.Count}} file:", "Would create {{.Count}} files:", vars))
	for _, f := range files {
		fmt.Fprintf(out, "  %s\n", f)
	}
	if !opts.NoTidy {
		fmt.Fprintln(out, mlang.T(ctx, "Would run go mod tidy in {{.Dir}}", vars))
	}
	return nil
}

// printCapabilities 打印项目的运行能力 s；没有数据库的项目没有可选的能力，打印它没有数据库、缓存和队列。
func printCapabilities(ctx context.Context, out io.Writer, s stack) {
	if !s.hasDB() {
		fmt.Fprintln(out, "  "+mlang.T(ctx, "capabilities: no database, cache or message queue"))
		return
	}
	fmt.Fprintln(out, "  "+mlang.T(ctx, "capabilities: --db {{.DB}} --cache {{.Cache}} --queue {{.Queue}}",
		map[string]any{"DB": s.DB, "Cache": s.Cache, "Queue": s.Queue}))
}

// printCommands 在只挂部分自带命令的项目里打印发布的程序有哪些自带命令；全部挂上时什么都不打印。
func printCommands(ctx context.Context, out io.Writer, data projectData) {
	if data.Filtered {
		fmt.Fprintln(out, "  "+mlang.T(ctx, "built-in commands: {{.Commands}} (make init and the other development targets build with -tags {{.Tag}} to get all of them)",
			map[string]any{"Commands": commandList(data.Commands), "Tag": allCommandsTag}))
	}
}

// generateProject 把 profile pf 的目录 src 写进目录 dir：整个目录按 fileMaker 的规则挑选和渲染，
// 迁移只留项目数据库的那份，再写上 go.mod 和 .drugox.yaml。没有数据库的 profile 没有迁移目录，这一步跳过。
func generateProject(dir string, src fs.FS, data projectData, s stack, pf profile, gomod []byte, now time.Time) error {
	m := fileMaker{
		src:  src,
		r:    strings.NewReplacer(templates.ProfileImportPath(pf.Name), data.ModulePath, templates.AppPlaceholder, data.Name, templates.LibPlaceholder, data.Lib),
		tags: s.tags(),
		data: data,
	}
	// 迁移另外挑，go.mod 已经渲染好
	err := fs.WalkDir(src, ".", func(name string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.IsDir() && path.Dir(name) == templates.MigrationsDir:
			return fs.SkipDir
		case d.IsDir() || name == templates.GoMod:
			return nil
		}
		target, content, skip, err := m.make(name)
		if err != nil || skip {
			return err
		}
		if target == templates.MainFile && data.Filtered {
			if content, err = setBuiltinCommands(content, data.Commands); err != nil {
				return err
			}
		}
		info, err := fs.Stat(src, name)
		if err != nil {
			return err
		}
		return writeFile(filepath.Join(dir, filepath.FromSlash(target)), content, filePerm(info.Mode()))
	})
	if err != nil {
		return err
	}

	// 迁移：每个分组照 profile 里的序号，只留项目数据库的文件，日期换成当天。queue 分组只有数据库队列的项目要，
	// 文件名不变：几个项目共用一个队列库时，后执行的要认得出先执行的那份
	groups, err := fs.ReadDir(src, templates.MigrationsDir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for _, g := range groups {
		if !g.IsDir() || g.Name() == templates.QueueGroup && s.Queue != "database" {
			continue
		}
		list, err := groupMigrations(src, g.Name(), s.DB)
		if err != nil {
			return err
		}
		for _, tm := range list {
			content, err := m.migration(tm.file)
			if err != nil {
				return err
			}
			name := migrationName(tm.version, now, tm.name, tm.module, tm.driver)
			if g.Name() == templates.QueueGroup {
				name = path.Base(tm.file)
			}
			if err := writeFile(filepath.Join(dir, templates.MigrationsDir, g.Name(), name), content, 0o644); err != nil {
				return err
			}
		}
	}
	if err := writeFile(filepath.Join(dir, "go.mod"), gomod, 0o644); err != nil {
		return err
	}
	return writeFile(filepath.Join(dir, projectFile), s.marshal(), 0o644)
}

// resolveVersion 决定新项目 go.mod 里 drugox 的版本：--drugox-version（flag）优先，其次是 drugox 自己的发布版本 build；
// 开发构建（(devel)，或带 +dirty 等构建后缀的伪版本）时，有 --replace 用占位版本，没有就返回 errDevelVersion。
func resolveVersion(ctx context.Context, flag, build, replace string) (string, error) {
	switch {
	case flag != "":
		if !strings.HasPrefix(flag, "v") || strings.ContainsAny(flag, " \t\r\n") {
			return "", errors.New(mlang.T(ctx, `invalid --drugox-version "{{.Value}}": want a module version like v0.1.0`,
				map[string]any{"Value": flag}))
		}
		return flag, nil
	case isRelease(build):
		return build, nil
	case replace != "":
		return develVersion, nil
	}
	return "", clilang.WrapError(mlang.T(ctx, "drugox is a development build and has no release version; set --drugox-version or --replace"), errDevelVersion)
}

// isRelease 报告 drugox 自己的版本 v 是不是能写进 go.mod 的发布版本（不是 (devel)，也没有 +dirty 等构建后缀）。
func isRelease(v string) bool {
	return strings.HasPrefix(v, "v") && !strings.Contains(v, "+")
}

// replacePath 返回 --replace 的绝对路径（相对路径以当前目录为准），检查它是一个 module 的根目录。为空时返回空串。
func replacePath(ctx context.Context, dir string) (string, error) {
	if dir == "" {
		return "", nil
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(filepath.Join(abs, "go.mod")); err != nil {
		return "", errors.New(mlang.T(ctx, `invalid --replace "{{.Dir}}": no go.mod in it`, map[string]any{"Dir": dir}))
	}
	return abs, nil
}

// tidy 在 dir 里执行 go mod tidy，输出写到 out、errOut；找不到 go 命令时只打印提示。
func tidy(ctx context.Context, out, errOut io.Writer, dir string) error {
	goBin, err := exec.LookPath("go")
	if err != nil {
		fmt.Fprintln(out, mlang.T(ctx, "go command not found; install Go and run go mod tidy in {{.Dir}}", map[string]any{"Dir": dir}))
		return nil
	}
	fmt.Fprintln(out, mlang.T(ctx, "Running go mod tidy (dependencies are downloaded the first time)..."))
	cmd := exec.CommandContext(ctx, goBin, "mod", "tidy")
	cmd.Dir = dir
	cmd.Stdout, cmd.Stderr = out, errOut
	if err := cmd.Run(); err != nil {
		return clilang.WrapError(mlang.T(ctx, "go mod tidy failed: {{.Err}}", map[string]any{"Err": err}), err)
	}
	return nil
}
