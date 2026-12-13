package profiles

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"github.com/spf13/viper"
)

const (
	// InfoFile 是 profile 的描述文件，不复制到新项目。
	InfoFile = "profile.yaml"
	// GoModTemplate 是 go.mod 的模板，生成项目时渲染成 go.mod。
	GoModTemplate = "go.mod.tmpl"
)

// importPathPrefix 是各 profile 导入路径的公共前缀，后面接 profile 名。
const importPathPrefix = "github.com/qq1060656096/drugox/profiles/"

// ErrNotFound 表示没有这个名字的 profile。
var ErrNotFound = errors.New("profiles: profile not found")

// SharedFiles 是各 profile 之间逐字节相同的公共文件，修改时要同步修改所有 profile（测试会检查）。
// 个别 profile 必须改动的地方列在 SharedFileVariants 里。
var SharedFiles = []string{".air.toml", ".gitignore", ".dockerignore", "Dockerfile", "CLAUDE.md"}

// SharedFileVariant 是公共文件在某个 profile 里的一处改动：Shared 是公共文件里的原文，Variant 是这个 profile 里的写法。
type SharedFileVariant struct {
	Shared  string
	Variant string
}

// SharedFileVariants 是公共文件在个别 profile 里的改动：profile 名 → 公共文件 → 改动列表。
// 每处 Variant 在文件里恰好出现一次，全部换回 Shared 后，文件和其他 profile 的逐字节相同（测试会检查）；
// 修改公共文件时这些 profile 也要同步修改。
var SharedFileVariants = map[string]map[string][]SharedFileVariant{
	"lite": {
		"Dockerfile": sqliteDockerfileVariants,
		// 保留 SQLite 所需的父目录，但不提交数据库和日志。
		".gitignore": {{Shared: "runtime/\n", Variant: "runtime/*\n!runtime/.gitkeep\n"}},
	},
	"queue": {"Dockerfile": sqliteDockerfileVariants},
}

// sqliteDockerfileVariants 为 SQLite 驱动开启 cgo，并让编译和运行镜像使用同一版本的 glibc。
var sqliteDockerfileVariants = []SharedFileVariant{
	{
		Shared: "# build：编译静态链接的可执行文件\n" +
			"FROM golang:1.27 AS build\n",
		Variant: "# build：开 cgo 编译（SQLite 驱动要 cgo），动态链接 glibc。\n" +
			"# 固定用 Debian 13（trixie）的镜像，和最终镜像的 Debian 版本一致，否则运行时可能报 GLIBC_x.xx not found\n" +
			"FROM golang:1.27-trixie AS build\n",
	},
	{Shared: "RUN CGO_ENABLED=0 go build", Variant: "RUN CGO_ENABLED=1 go build"},
	{
		Shared: "FROM gcr.io/distroless/static-debian12:nonroot\n",
		Variant: "# 用带 glibc 的 distroless/base，Debian 版本和 build 阶段一致\n" +
			"FROM gcr.io/distroless/base-debian13:nonroot\n",
	},
}

// Profile 是 profile.yaml 的内容。
type Profile struct {
	// Name 是 profile 名，必须和目录名相同。
	Name string `mapstructure:"name"`
	// Description 是一句话说明，在 drugox profile 和 drugox new --help 里列出。
	Description string `mapstructure:"description"`
	// ModuleTemplate 是 drugox module new 复制的样板模块目录，相对 profile 根目录，如 internal/module/hello。
	ModuleTemplate string `mapstructure:"module_template"`
	// Notes 是 drugox new 成功后打印的下一步提示，是 text/template 模板，{{.Dir}} 是新项目的目录。
	Notes string `mapstructure:"notes"`
}

// ImportPath 返回 profile 的 Go 导入路径前缀 github.com/qq1060656096/drugox/profiles/<名字>，
// 生成项目时替换成新项目的 module 路径。
func (p Profile) ImportPath() string { return importPathPrefix + p.Name }

// List 列出所有 profile：FS 根目录下每个含 profile.yaml 的子目录，按名字排序。
// 某个 profile.yaml 不符合约定时返回错误。
func List() ([]Profile, error) { return list(FS) }

// list 同 List，profile 从 fsys 里找。FS 是 embed.FS，读目录不会出错，测试用别的文件系统覆盖出错的分支。
func list(fsys fs.FS) ([]Profile, error) {
	entries, err := fs.ReadDir(fsys, ".") // 已按名字排序
	if err != nil {
		return nil, fmt.Errorf("profiles: %w", err)
	}
	var found []Profile
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		p, _, err := get(fsys, e.Name())
		if errors.Is(err, ErrNotFound) {
			continue // 不是 profile 的目录
		}
		if err != nil {
			return nil, err
		}
		found = append(found, p)
	}
	return found, nil
}

// Get 返回名为 name 的 profile 和它的文件，文件系统的根是 profiles/<名字>。
// 没有这个 profile 时返回 ErrNotFound；profile.yaml 不符合约定时返回其他错误。
func Get(name string) (Profile, fs.FS, error) { return get(FS, name) }

// get 同 Get，profile 从 fsys 里找。
func get(fsys fs.FS, name string) (Profile, fs.FS, error) {
	if !fs.ValidPath(name) || strings.Contains(name, "/") {
		return Profile{}, nil, fmt.Errorf("%w: %q", ErrNotFound, name)
	}
	sub, err := fs.Sub(fsys, name)
	if err != nil {
		return Profile{}, nil, fmt.Errorf("profiles: %w", err)
	}
	data, err := fs.ReadFile(sub, InfoFile)
	if errors.Is(err, fs.ErrNotExist) {
		return Profile{}, nil, fmt.Errorf("%w: %q", ErrNotFound, name)
	}
	if err != nil {
		return Profile{}, nil, fmt.Errorf("profiles: %w", err)
	}
	p, err := parse(data)
	if err != nil {
		return Profile{}, nil, fmt.Errorf("profiles: parse %s/%s: %w", name, InfoFile, err)
	}
	if err := p.validate(name, sub); err != nil {
		return Profile{}, nil, fmt.Errorf("profiles: %s/%s: %w", name, InfoFile, err)
	}
	return p, sub, nil
}

// parse 解析 profile.yaml，有 Profile 里没有的字段时报错，避免字段名拼错被忽略。
func parse(data []byte) (Profile, error) {
	v := viper.New()
	v.SetConfigType("yaml")
	if err := v.ReadConfig(bytes.NewReader(data)); err != nil {
		return Profile{}, err
	}
	var p Profile
	if err := v.UnmarshalExact(&p); err != nil {
		return Profile{}, err
	}
	return p, nil
}

// validate 检查 profile.yaml 的内容：name 等于目录名 dir，module_template 是 profile 里的目录。
func (p Profile) validate(dir string, files fs.FS) error {
	if p.Name != dir {
		return fmt.Errorf("name %q does not match directory %q", p.Name, dir)
	}
	if !fs.ValidPath(p.ModuleTemplate) || p.ModuleTemplate == "." {
		return fmt.Errorf("invalid module_template %q", p.ModuleTemplate)
	}
	if info, err := fs.Stat(files, p.ModuleTemplate); err != nil || !info.IsDir() {
		return fmt.Errorf("module_template %q is not a directory", p.ModuleTemplate)
	}
	return nil
}
