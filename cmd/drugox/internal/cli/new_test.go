package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/internal/clilang"
	"github.com/qq1060656096/drugox/profiles"
)

// run 用 drugox 版本 version 执行命令行 args，返回标准输出和标准错误合在一起的内容。
func run(t *testing.T, version string, args ...string) (string, error) {
	t.Helper()
	cmd := newRootCommand(t.Context(), version, clilang.Selection{Lang: clilang.SourceLanguage}, testLangEnv(t, nil))
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(args)
	err := cmd.ExecuteContext(t.Context())
	return out.String(), err
}

// fakeProfile 是测试里代替内嵌 profile 的 profile 和它的文件。
type fakeProfile struct {
	profiles.Profile
	files fs.FS
}

// useProfiles 在测试期间把内嵌的 profile 换成 list（按给出的顺序列出），结束时恢复。
// 改的是包级变量，用它的测试不能并行。
func useProfiles(t *testing.T, list ...fakeProfile) {
	t.Helper()
	savedList, savedLookup := listProfiles, lookupProfile
	t.Cleanup(func() { listProfiles, lookupProfile = savedList, savedLookup })
	listProfiles = func() ([]profiles.Profile, error) {
		var ps []profiles.Profile
		for _, f := range list {
			ps = append(ps, f.Profile)
		}
		return ps, nil
	}
	lookupProfile = func(name string) (profiles.Profile, fs.FS, error) {
		for _, f := range list {
			if f.Name == name {
				return f.Profile, f.files, nil
			}
		}
		return profiles.Profile{}, nil, fmt.Errorf("%w: %q", profiles.ErrNotFound, name)
	}
}

// newProject 用 profile 在临时目录里生成 module 为 example.com/demo 的项目（不执行 go mod tidy），返回项目目录。
func newProject(t *testing.T, profile string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "demo")
	_, err := run(t, "v0.1.0", "new", dir, "--profile", profile, "--mod-path", "example.com/demo", "--no-tidy")
	require.NoError(t, err)
	return dir
}

// listFiles 返回目录 dir 下所有文件的相对路径（/ 分隔）。
func listFiles(t *testing.T, dir string) []string {
	t.Helper()
	var files []string
	err := fs.WalkDir(os.DirFS(dir), ".", func(name string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			files = append(files, name)
		}
		return err
	})
	require.NoError(t, err)
	return files
}

// readOnlyDir 返回一个新建的只读空目录，测试结束时恢复权限，以便清理临时目录。
// root 不受权限限制，Windows 上目录的只读权限不阻止新建文件，这两种情况跳过测试。
func readOnlyDir(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("directory permissions are not enforced")
	}
	dir := filepath.Join(t.TempDir(), "readonly")
	require.NoError(t, os.Mkdir(dir, 0o755))
	require.NoError(t, os.Chmod(dir, 0o555))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	return dir
}

// offlineGo 让测试里执行的 go 命令离线运行：不访问模块代理、不切换工具链、不用 go.work，
// 模块缓存和构建缓存放在临时目录里。找不到 go 命令时跳过测试。
func offlineGo(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go command not found")
	}
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOFLAGS", "")
	t.Setenv("GOTOOLCHAIN", "local")
	t.Setenv("GOWORK", "off")
	t.Setenv("GOMODCACHE", t.TempDir())
	t.Setenv("GOCACHE", t.TempDir())
}

func TestVersion(t *testing.T) {
	out, err := run(t, "v1.2.3", "version")
	require.NoError(t, err)
	assert.Regexp(t, `^drugox v1\.2\.3 \(go\S+ \S+/\S+\)\n$`, out)
}

func TestNew(t *testing.T) {
	list, err := profiles.List()
	require.NoError(t, err)
	for _, p := range list {
		t.Run(p.Name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "demo")
			out, err := run(t, "v0.1.0", "new", dir, "--profile", p.Name, "--mod-path", "example.com/demo", "--no-tidy")
			require.NoError(t, err)
			assert.Contains(t, out, "cd "+dir+"\n", "notes are printed with {{.Dir}} rendered")

			// 文件齐全：profile 的所有文件，去掉 profile.yaml，go.mod.tmpl 换成 go.mod，再加上 .drugox.yaml
			_, src, err := profiles.Get(p.Name)
			require.NoError(t, err)
			want := []string{projectFile}
			require.NoError(t, fs.WalkDir(src, ".", func(name string, d fs.DirEntry, err error) error {
				switch {
				case err != nil || d.IsDir() || name == profiles.InfoFile:
				case name == profiles.GoModTemplate:
					want = append(want, "go.mod")
				default:
					want = append(want, name)
				}
				return err
			}))
			got := listFiles(t, dir)
			assert.ElementsMatch(t, want, got)
			assert.NotContains(t, got, profiles.InfoFile)
			assert.Contains(t, got, ".env.example")
			assert.Contains(t, got, "runtime/.gitkeep")
			info, ok, err := readProjectInfo(t.Context(), dir)
			require.NoError(t, err)
			require.True(t, ok)
			assert.Equal(t, p.Name, info.Profile, "the profile is recorded")

			gomod, err := os.ReadFile(filepath.Join(dir, "go.mod"))
			require.NoError(t, err)
			assert.True(t, strings.HasPrefix(string(gomod), "module example.com/demo\n"), string(gomod))
			assert.Contains(t, string(gomod), "\nrequire github.com/qq1060656096/drugox v0.1.0\n")
			assert.NotContains(t, string(gomod), "{{")
			assert.NotContains(t, string(gomod), "replace")

			// 所有文件里不再有导入前缀和占位词
			for _, name := range got {
				data, err := os.ReadFile(filepath.Join(dir, name))
				require.NoError(t, err)
				for _, s := range []string{"drugox/profiles/", "drugox-" + p.Name, "drugox_" + p.Name} {
					assert.NotContains(t, string(data), s, name)
				}
			}
			main, err := os.ReadFile(filepath.Join(dir, "cmd/app/main.go"))
			require.NoError(t, err)
			assert.Contains(t, string(main), `"example.com/demo/internal/`)

			stat, err := os.Stat(filepath.Join(dir, "Makefile"))
			require.NoError(t, err)
			assert.Equal(t, fs.FileMode(0o644), stat.Mode().Perm())
		})
	}
}

// TestProfileListing 检查 profile 和 new --help 显示同一份列表，但读取失败时只有 profile 命令报错退出。
func TestProfileListing(t *testing.T) {
	t.Run("lists the profiles", func(t *testing.T) {
		useProfiles(t,
			fakeProfile{Profile: profiles.Profile{Name: "alpha", Description: "First profile"}},
			fakeProfile{Profile: profiles.Profile{Name: "beta", Description: "Second profile"}},
		)
		listing, err := run(t, "v0.1.0", "profile", "list")
		require.NoError(t, err)
		assert.Equal(t, "Available profiles:\n  alpha      First profile\n  beta       Second profile\n", listing)

		defaultListing, err := run(t, "v0.1.0", "profile")
		require.NoError(t, err)
		assert.Equal(t, listing, defaultListing, "profile defaults to list")

		out, err := run(t, "v0.1.0", "new", "--help")
		require.NoError(t, err)
		assert.Contains(t, out, listing)
	})
	t.Run("list fails", func(t *testing.T) {
		saved := listProfiles
		t.Cleanup(func() { listProfiles = saved })
		listProfiles = func() ([]profiles.Profile, error) { return nil, errors.New("profiles: broken profile.yaml") }

		for _, args := range [][]string{{"profile"}, {"profile", "list"}} {
			stdout, stderr, code := execCLI(t, testLangEnv(t, nil), args...)
			assert.Equal(t, 1, code)
			assert.Empty(t, stdout)
			assert.Contains(t, stderr, "Error: profiles: broken profile.yaml")
		}

		out, err := run(t, "v0.1.0", "new", "--help")
		require.NoError(t, err, "the help is still printed")
		assert.Contains(t, out, "Available profiles:\n  profiles: broken profile.yaml\n", "the error takes the place of the list")
	})
}

// TestNewReservedFiles 检查 profile 里已有 go.mod 或 .drugox.yaml（由 drugox new 写的文件）时生成失败，
// 不覆盖，删掉生成了一半的项目。
func TestNewReservedFiles(t *testing.T) {
	const gomod = "module {{.ModulePath}}\n"
	for _, name := range []string{"go.mod/keep", projectFile} {
		t.Run(name, func(t *testing.T) {
			files := fstest.MapFS{profiles.GoModTemplate: {Data: []byte(gomod)}, name: {Data: []byte("x\n")}}
			useProfiles(t, fakeProfile{Profile: profiles.Profile{Name: "reserved", ModuleTemplate: "internal/module/hello"}, files: files})
			dir := filepath.Join(t.TempDir(), "demo")
			_, err := run(t, "v0.1.0", "new", dir, "--profile", "reserved", "--mod-path", "example.com/demo", "--no-tidy")
			require.ErrorIs(t, err, fs.ErrExist)
			assert.NoDirExists(t, dir, "the half-generated project is removed")
		})
	}
}

// TestNewBrokenProfile 用有问题的 profile 生成项目：go.mod.tmpl 缺失或渲染失败时什么都不生成，
// notes 渲染失败时项目已经生成，保留下来。
func TestNewBrokenProfile(t *testing.T) {
	// files 返回 profile broken 的文件，go.mod.tmpl 的内容是 gomod，为空时没有 go.mod.tmpl
	files := func(gomod string) fstest.MapFS {
		fsys := fstest.MapFS{"README.md": {Data: []byte("broken\n")}}
		if gomod != "" {
			fsys[profiles.GoModTemplate] = &fstest.MapFile{Data: []byte(gomod)}
		}
		return fsys
	}
	const (
		gomod = "module {{.ModulePath}}\n\nrequire github.com/qq1060656096/drugox {{.DrugoxVersion}}\n"
		notes = "cd {{.Dir}}\n"
	)
	tests := []struct {
		name      string
		files     fstest.MapFS
		notes     string
		wantErr   string
		generated bool // 出错时项目已经生成
	}{
		{name: "no go.mod template", files: files(""), notes: notes, wantErr: "profile broken: open go.mod.tmpl: file does not exist"},
		{name: "invalid go.mod template", files: files("module {{.Path}}\n"), notes: notes, wantErr: "profile broken: render template go.mod: "},
		{name: "invalid notes", files: files(gomod), notes: "cd {{.Path}}\n", wantErr: "render template profile.yaml notes: ", generated: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			useProfiles(t, fakeProfile{Profile: profiles.Profile{Name: "broken", ModuleTemplate: "internal/module/hello", Notes: tt.notes}, files: tt.files})
			dir := filepath.Join(t.TempDir(), "demo")
			out, err := run(t, "v0.1.0", "new", dir, "--profile", "broken", "--mod-path", "example.com/demo", "--no-tidy")
			require.ErrorContains(t, err, tt.wantErr)
			if !tt.generated {
				assert.Empty(t, out)
				assert.NoDirExists(t, dir, "nothing is generated")
				return
			}
			assert.Contains(t, out, "Generated project demo from profile broken")
			assert.NotContains(t, out, "Next steps:")
			assert.Equal(t, []string{projectFile, "README.md", "go.mod"}, listFiles(t, dir), "the generated project is kept")
		})
	}
}

func TestNewModulePath(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string // go.mod 的 module 行
	}{
		{name: "default from directory", want: "module my-shop\n"},
		{name: "long flag", args: []string{"--mod-path", "example.com/shop"}, want: "module example.com/shop\n"},
		{name: "short flag", args: []string{"-m", "example.com/shop"}, want: "module example.com/shop\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir()) // 目录用相对路径，默认的 module 路径才是 my-shop
			args := append([]string{"new", "my-shop", "--profile", "hello", "--no-tidy"}, tt.args...)
			_, err := run(t, "v0.1.0", args...)
			require.NoError(t, err)

			gomod, err := os.ReadFile(filepath.Join("my-shop", "go.mod"))
			require.NoError(t, err)
			assert.True(t, strings.HasPrefix(string(gomod), tt.want), "go.mod starts with %q: %s", tt.want, gomod)
		})
	}
}

func TestNewName(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		appName string // config.yaml、Makefile 里的应用名
	}{
		{name: "default from directory", appName: "my-shop"},
		{name: "flag", args: []string{"--name", "shop_api"}, appName: "shop_api"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "my-shop")
			args := append([]string{"new", dir, "--profile", "hello", "--mod-path", "example.com/shop", "--no-tidy"}, tt.args...)
			_, err := run(t, "v0.1.0", args...)
			require.NoError(t, err)

			config, err := os.ReadFile(filepath.Join(dir, "config/config.yaml"))
			require.NoError(t, err)
			assert.Contains(t, string(config), "name: "+tt.appName+" ")
			makefile, err := os.ReadFile(filepath.Join(dir, "Makefile"))
			require.NoError(t, err)
			assert.Contains(t, string(makefile), "APP_NAME := "+tt.appName+"\n")
		})
	}
}

func TestNewReplace(t *testing.T) {
	drugox := t.TempDir() // 假的本地 drugox 仓库，只需要有 go.mod
	require.NoError(t, os.WriteFile(filepath.Join(drugox, "go.mod"), []byte("module github.com/qq1060656096/drugox\n"), 0o644))

	tests := []struct {
		name    string
		version string // drugox 自己的版本
		args    []string
		want    string // go.mod 里 drugox 的版本
	}{
		{name: "devel", version: "(devel)", want: develVersion},
		{name: "dirty pseudo-version", version: "v0.0.0-20261210000000-abcdef123456+dirty", want: develVersion},
		{name: "release", version: "v0.1.0", want: "v0.1.0"},
		{name: "flag", version: "(devel)", args: []string{"--drugox-version", "v0.2.0"}, want: "v0.2.0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "demo")
			args := append([]string{"new", dir, "--profile", "hello", "--mod-path", "example.com/demo", "--replace", drugox, "--no-tidy"}, tt.args...)
			_, err := run(t, tt.version, args...)
			require.NoError(t, err)

			gomod, err := os.ReadFile(filepath.Join(dir, "go.mod"))
			require.NoError(t, err)
			assert.Contains(t, string(gomod), "\nrequire github.com/qq1060656096/drugox "+tt.want+"\n")
			assert.Contains(t, string(gomod), "\nreplace github.com/qq1060656096/drugox => \""+drugox+"\"\n")
		})
	}
}

func TestNewErrors(t *testing.T) {
	drugox := t.TempDir() // 没有 go.mod，不能用作 --replace

	tests := []struct {
		name    string
		version string
		args    []string // new <目录> 之后的参数
		wantErr string
		target  error
	}{
		{name: "devel without replace", version: "(devel)", args: []string{"--mod-path", "example.com/demo"}, target: errDevelVersion},
		{name: "invalid drugox version", version: "(devel)", args: []string{"--mod-path", "example.com/demo", "--drugox-version", "0.1.0"}, wantErr: "invalid --drugox-version"},
		{name: "unknown profile", version: "v0.1.0", args: []string{"--profile", "nope"}, wantErr: `unknown profile "nope", available: hello`},
		{name: "invalid name", version: "v0.1.0", args: []string{"--mod-path", "example.com/demo", "--name", "My App"}, wantErr: "invalid project name"},
		{name: "module from absolute directory", version: "v0.1.0", wantErr: "set it with --mod-path"},
		{name: "invalid module", version: "v0.1.0", args: []string{"--mod-path", "example.com//demo"}, wantErr: "invalid module path"},
		{name: "replace without go.mod", version: "v0.1.0", args: []string{"--mod-path", "example.com/demo", "--replace", drugox}, wantErr: "no go.mod"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "demo")
			_, err := run(t, tt.version, append([]string{"new", dir}, tt.args...)...)
			if tt.target != nil {
				require.ErrorIs(t, err, tt.target)
			} else {
				require.ErrorContains(t, err, tt.wantErr)
			}
			assert.NoDirExists(t, dir, "nothing is generated")
		})
	}
}

func TestNewNotEmpty(t *testing.T) {
	dir := t.TempDir()
	keep := filepath.Join(dir, "README.md")
	require.NoError(t, os.WriteFile(keep, []byte("mine"), 0o644))

	_, err := run(t, "v0.1.0", "new", dir, "--mod-path", "example.com/demo", "--no-tidy")
	require.ErrorIs(t, err, errNotEmpty)
	assert.Equal(t, []string{"README.md"}, listFiles(t, dir), "no file is written")
	data, err := os.ReadFile(keep)
	require.NoError(t, err)
	assert.Equal(t, "mine", string(data))
}

func TestNewDefaultModule(t *testing.T) {
	t.Chdir(t.TempDir())
	out, err := run(t, "v0.1.0", "new", "./apps/myshop", "--no-tidy")
	require.NoError(t, err)
	assert.Contains(t, out, "cd ./apps/myshop\n")
	info, ok, err := readProjectInfo(t.Context(), "apps/myshop")
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, "lite", info.Profile, "new projects default to the lite profile")
	assert.FileExists(t, "apps/myshop/internal/module/article/module.go")
	assert.DirExists(t, "apps/myshop/runtime", "SQLite needs its parent directory before the first serve")
	assert.NoFileExists(t, "apps/myshop/runtime/app.db", "new must not ship a database")

	gomod, err := os.ReadFile("apps/myshop/go.mod")
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(string(gomod), "module apps/myshop\n"), "module defaults to the directory: %s", gomod)
	config, err := os.ReadFile("apps/myshop/config/config.yaml")
	require.NoError(t, err)
	assert.Contains(t, string(config), "name: myshop ", "name defaults to the last element of the directory")
}

func TestNewEmptyDir(t *testing.T) {
	dir := t.TempDir() // 已存在的空目录可以用
	_, err := run(t, "v0.1.0", "new", dir, "--profile", "hello", "--mod-path", "example.com/demo", "--name", "demo", "--no-tidy")
	require.NoError(t, err)
	assert.FileExists(t, filepath.Join(dir, "go.mod"))
}

func TestNewTargetIsFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "demo")
	require.NoError(t, os.WriteFile(file, []byte("mine"), 0o644))

	_, err := run(t, "v0.1.0", "new", file, "--mod-path", "example.com/demo", "--no-tidy")
	require.Error(t, err)
	assert.NotErrorIs(t, err, errNotEmpty)
	data, err := os.ReadFile(file)
	require.NoError(t, err)
	assert.Equal(t, "mine", string(data), "the file is not touched")
}

func TestNewTidy(t *testing.T) {
	t.Run("go not found", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "demo")
		t.Setenv("PATH", "")
		out, err := run(t, "v0.1.0", "new", dir, "--mod-path", "example.com/demo")
		require.NoError(t, err, "a missing go command is not an error")
		assert.Contains(t, out, "go command not found; install Go and run go mod tidy in "+dir+"\n")
		assert.Contains(t, out, "Next steps:", "the notes are still printed")
		assert.FileExists(t, filepath.Join(dir, "go.mod"))
	})
	t.Run("tidy fails", func(t *testing.T) {
		// 离线时下载不了依赖，go mod tidy 失败
		offlineGo(t)
		dir := filepath.Join(t.TempDir(), "demo")
		out, err := run(t, "v0.1.0", "new", dir, "--mod-path", "example.com/demo")
		var exitErr *exec.ExitError
		require.ErrorAs(t, err, &exitErr)
		assert.ErrorContains(t, err, "project generated in "+dir+", but go mod tidy failed: ")
		assert.Contains(t, out, "Running go mod tidy")
		assert.NotContains(t, out, "Next steps:")
		assert.FileExists(t, filepath.Join(dir, "go.mod"), "the generated project is kept")
	})
}

func TestTidy(t *testing.T) {
	// writeGoMod 新建一个目录，写入内容为 gomod 的 go.mod，返回目录。
	writeGoMod := func(t *testing.T, gomod string) string {
		t.Helper()
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte(gomod), 0o644))
		return dir
	}

	t.Run("go not found", func(t *testing.T) {
		dir := writeGoMod(t, "module example.com/empty\n")
		t.Setenv("PATH", "")
		var out, errOut bytes.Buffer
		require.NoError(t, tidy(t.Context(), &out, &errOut, dir))
		assert.Equal(t, "go command not found; install Go and run go mod tidy in "+dir+"\n", out.String())
	})
	t.Run("ok", func(t *testing.T) {
		offlineGo(t)
		dir := writeGoMod(t, "module example.com/empty\n\ngo 1.21\n")
		var out, errOut bytes.Buffer
		require.NoError(t, tidy(t.Context(), &out, &errOut, dir), errOut.String())
		assert.Contains(t, out.String(), "Running go mod tidy")
	})
	t.Run("fails", func(t *testing.T) {
		offlineGo(t)
		dir := writeGoMod(t, "this is not a go.mod\n")
		var out, errOut bytes.Buffer
		err := tidy(t.Context(), &out, &errOut, dir)
		var exitErr *exec.ExitError
		require.ErrorAs(t, err, &exitErr)
		assert.ErrorContains(t, err, "go mod tidy failed: ")
		assert.Contains(t, errOut.String(), "go.mod", "the output of go goes to errOut")
	})
}

func TestIndent(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "blank lines are not indented", in: "cd demo\n\nmake run\n", want: "  cd demo\n\n  make run\n"},
		{name: "adds the final newline", in: "cd demo\nmake run", want: "  cd demo\n  make run\n"},
		{name: "empty", in: "", want: "\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, indent(tt.in))
		})
	}
}

func TestResolveVersion(t *testing.T) {
	tests := []struct {
		name    string
		flag    string
		build   string
		replace string
		want    string
		wantErr bool
	}{
		{name: "flag wins", flag: "v0.2.0", build: "v0.1.0", want: "v0.2.0"},
		{name: "release build", build: "v0.1.0", want: "v0.1.0"},
		{name: "release build with replace", build: "v0.1.0", replace: "/src/drugox", want: "v0.1.0"},
		{name: "pseudo-version", build: "v0.0.0-20261210000000-abcdef123456", want: "v0.0.0-20261210000000-abcdef123456"},
		{name: "devel with replace", build: "(devel)", replace: "/src/drugox", want: develVersion},
		{name: "dirty with replace", build: "v0.1.1-0.20261210000000-abcdef123456+dirty", replace: "/src/drugox", want: develVersion},
		{name: "devel", build: "(devel)", wantErr: true},
		{name: "dirty", build: "v0.1.1-0.20261210000000-abcdef123456+dirty", wantErr: true},
		{name: "empty", wantErr: true},
		{name: "invalid flag", flag: "latest", build: "v0.1.0", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := resolveVersion(t.Context(), tt.flag, tt.build, tt.replace)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestRenderGoMod(t *testing.T) {
	tmpl := []byte("module {{.ModulePath}}\n\nrequire github.com/qq1060656096/drugox {{.DrugoxVersion}}\n")
	data := goModData{ModulePath: "example.com/demo", DrugoxVersion: "v0.1.0"}
	tests := []struct {
		name    string
		replace string
		want    string
	}{
		{name: "no replace", want: "module example.com/demo\n\nrequire github.com/qq1060656096/drugox v0.1.0\n"},
		{
			name:    "replace",
			replace: "/src/my drugox",
			want:    "module example.com/demo\n\nrequire github.com/qq1060656096/drugox v0.1.0\n\nreplace github.com/qq1060656096/drugox => \"/src/my drugox\"\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := renderGoMod(tmpl, data, tt.replace)
			require.NoError(t, err)
			assert.Equal(t, tt.want, string(got))
		})
	}

	_, err := renderGoMod([]byte("module {{.Path}}\n"), data, "")
	require.Error(t, err, "unknown field")
}

func TestIsText(t *testing.T) {
	tests := []struct {
		name string
		want bool
	}{
		{"cmd/app/main.go", true},
		{"config/config.yaml", true},
		{"docker-compose.yml", true},
		{".air.toml", true},
		{"translations/zh-CN.toml", true},
		{"AGENTS.md", true},
		{"migrations/default/000001_20261210_x.sql", true},
		{"Makefile", true},
		{"Dockerfile", true},
		{".env.example", true},
		{".gitignore", true},
		{".dockerignore", true},
		{"static/logo.png", false},
		{"go.mod.tmpl", false},
		{".env", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, isText(tt.name))
		})
	}
}
