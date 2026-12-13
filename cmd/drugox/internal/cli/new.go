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
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/profiles"
)

// develVersion 是开发构建加 --replace 时写进 go.mod 的占位版本：replace 指向本地目录，版本号不起作用。
const develVersion = "v0.0.0-00010101000000-000000000000"

// listProfiles、lookupProfile 查询内嵌的 profile，测试里换成假的 profile，覆盖 profile 本身有问题时的分支。
var (
	listProfiles  = profiles.List
	lookupProfile = profiles.Get
)

var (
	// errNotEmpty 表示 drugox new 的目标目录已存在且不为空。
	errNotEmpty = errors.New("target directory is not empty")
	// errDevelVersion 表示开发构建的 drugox 不知道自己的发布版本，没法写进新项目的 go.mod。
	errDevelVersion = errors.New("drugox is a development build and has no release version; set --drugox-version or --replace")
)

// newOptions 是 drugox new 的参数。
type newOptions struct {
	Dir           string // 新项目的目录
	Profile       string // profile 名
	ModulePath    string // module 路径，为空时等于 Dir
	Name          string // 项目名，为空时是 Dir 的最后一段
	DrugoxVersion string // go.mod 里 drugox 的版本，为空时见 resolveVersion
	Replace       string // 本地 drugox 仓库的路径，不为空时在 go.mod 里加 replace
	NoTidy        bool   // 生成后不执行 go mod tidy
}

// newCommand 返回 new 命令，version 是 drugox 自己的版本。
func newCommand(ctx context.Context, version string) *cobra.Command {
	var opts newOptions
	cmd := &cobra.Command{
		Use:   "new " + mlang.T(ctx, "<dir>"),
		Short: mlang.T(ctx, "Generate a new project from a profile"),
		Long: mlang.T(ctx, `Generate a new project in <dir> from an embedded profile (project template): copy the
profile's files, replace import paths with --mod-path, replace the app name and library name with
--name, render go.mod, then run go mod tidy.
It fails if <dir> already exists and is not empty, and never overwrites any file.

Available profiles:`) + "\n" + profileHelp(),
		Example: mlang.T(ctx, `  drugox new myshop
  drugox new myapp --profile hello --mod-path github.com/acme/myapp
  drugox new ./demo -m example.com/demo --replace ~/src/drugox   # use a local drugox`),
		Args: exactArgs(ctx, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Dir = args[0]
			return runNew(cmd.Context(), cmd.OutOrStdout(), cmd.ErrOrStderr(), opts, version)
		},
	}
	f := cmd.Flags()
	f.StringVar(&opts.Profile, "profile", "hello", mlang.T(ctx, "profile to use"))
	f.StringVarP(&opts.ModulePath, "mod-path", "m", "", mlang.T(ctx, "module path of the new project (default: <dir>)"))
	f.StringVar(&opts.Name, "name", "", mlang.T(ctx, "project name: app name, executable name and image name; with hyphens replaced by underscores it is the library name (default: the last element of <dir>)"))
	f.StringVar(&opts.DrugoxVersion, "drugox-version", "", mlang.T(ctx, "drugox version to depend on in go.mod (default: the version of this command)"))
	f.StringVar(&opts.Replace, "replace", "", mlang.T(ctx, "path of a local drugox repository; adds a replace to go.mod (for developing drugox and end-to-end tests)"))
	f.BoolVar(&opts.NoTidy, "no-tidy", false, mlang.T(ctx, "do not run go mod tidy after generation"))
	return cmd
}

// profileHelp 返回可用 profile 的列表，每行“名字  说明”，用在 new 命令的帮助里。
func profileHelp() string {
	list, err := listProfiles()
	if err != nil {
		return "  " + err.Error() + "\n"
	}
	var b strings.Builder
	for _, p := range list {
		fmt.Fprintf(&b, "  %-10s %s\n", p.Name, p.Description)
	}
	return b.String()
}

// runNew 执行 drugox new：检查参数，生成项目，执行 go mod tidy，打印 profile 的 notes。
// out、errOut 是标准输出和标准错误，version 是 drugox 自己的版本。
func runNew(ctx context.Context, out, errOut io.Writer, opts newOptions, version string) error {
	p, src, err := getProfile(ctx, opts.Profile)
	if err != nil {
		return err
	}
	name := cmp.Or(opts.Name, filepath.Base(filepath.Clean(opts.Dir)))
	if err := checkProjectName(ctx, name); err != nil {
		return err
	}
	modulePath := cmp.Or(opts.ModulePath, filepath.ToSlash(filepath.Clean(opts.Dir)))
	if err := checkModulePath(ctx, modulePath); err != nil {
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
	tmpl, err := fs.ReadFile(src, profiles.GoModTemplate)
	if err != nil {
		return fmt.Errorf("profile %s: %w", p.Name, err)
	}
	gomod, err := renderGoMod(tmpl, goModData{ModulePath: modulePath, DrugoxVersion: drugoxVersion}, replace)
	if err != nil {
		return fmt.Errorf("profile %s: %w", p.Name, err)
	}
	exists, err := checkEmptyDir(ctx, opts.Dir)
	if err != nil {
		return err
	}

	if err := generate(opts.Dir, src, p, modulePath, name, gomod); err != nil {
		if !exists {
			_ = os.RemoveAll(opts.Dir) // 目录是本命令建的，删掉生成了一半的项目
		}
		return err
	}
	fmt.Fprintln(out, mlang.T(ctx, "Generated project {{.Name}} from profile {{.Profile}}: {{.Dir}} (module {{.Module}}, drugox {{.Version}})",
		map[string]any{"Name": name, "Profile": p.Name, "Dir": opts.Dir, "Module": modulePath, "Version": drugoxVersion}))

	if opts.NoTidy {
		fmt.Fprintln(out, mlang.T(ctx, "Skipped go mod tidy; run it manually in {{.Dir}} later", map[string]any{"Dir": opts.Dir}))
	} else if err := tidy(ctx, out, errOut, opts.Dir); err != nil {
		return wrapError(mlang.T(ctx, "project generated in {{.Dir}}, but {{.Err}}; fix it and run go mod tidy there",
			map[string]any{"Dir": opts.Dir, "Err": err}), err)
	}

	var notes bytes.Buffer
	if err := render(&notes, profiles.InfoFile+" notes", p.Notes, struct{ Dir string }{opts.Dir}); err != nil {
		return err
	}
	fmt.Fprintf(out, "\n%s\n%s", mlang.T(ctx, "Next steps:"), indent(notes.String()))
	return nil
}

// generate 把 profile 的文件写进 dir：跳过 profile.yaml，go.mod.tmpl 换成渲染好的 gomod，
// 文本文件做导入前缀和占位词替换（见 projectPairs），再写 .drugox.yaml 记录 profile 名。
func generate(dir string, src fs.FS, p profiles.Profile, modulePath, name string, gomod []byte) error {
	r := strings.NewReplacer(projectPairs(p, modulePath, name)...)
	skip := func(name string) string {
		if name == profiles.InfoFile || name == profiles.GoModTemplate {
			return ""
		}
		return name
	}
	if _, err := copyTree(dir, src, skip, r); err != nil {
		return err
	}
	if err := writeFile(filepath.Join(dir, "go.mod"), gomod, 0o644); err != nil {
		return err
	}
	return writeFile(filepath.Join(dir, projectFile), projectInfo{Profile: p.Name}.marshal(), 0o644)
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
	case strings.HasPrefix(build, "v") && !strings.Contains(build, "+"):
		return build, nil
	case replace != "":
		return develVersion, nil
	}
	return "", wrapError(mlang.T(ctx, "drugox is a development build and has no release version; set --drugox-version or --replace"), errDevelVersion)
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
		return wrapError(mlang.T(ctx, "go mod tidy failed: {{.Err}}", map[string]any{"Err": err}), err)
	}
	return nil
}

// getProfile 返回名为 name 的 profile；没有时的错误里列出可用的 profile。
func getProfile(ctx context.Context, name string) (profiles.Profile, fs.FS, error) {
	p, src, err := lookupProfile(name)
	if errors.Is(err, profiles.ErrNotFound) {
		var names []string
		if list, err := listProfiles(); err == nil {
			for _, p := range list {
				names = append(names, p.Name)
			}
		}
		return p, nil, wrapError(mlang.T(ctx, `unknown profile "{{.Name}}", available: {{.Available}}`,
			map[string]any{"Name": name, "Available": strings.Join(names, ", ")}), err)
	}
	return p, src, err
}

// indent 给 s 的每个非空行加两个空格的缩进，保证以换行结尾。
func indent(s string) string {
	var b strings.Builder
	for line := range strings.Lines(s) {
		if strings.TrimSpace(line) != "" {
			b.WriteString("  ")
		}
		b.WriteString(line)
	}
	if !strings.HasSuffix(s, "\n") {
		b.WriteString("\n")
	}
	return b.String()
}
