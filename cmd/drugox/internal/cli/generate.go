package cli

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"go/build/constraint"
	"go/format"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"text/template"
	"time"

	"github.com/qq1060656096/drugox/internal/clilang"
	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mmigrate"
	"github.com/qq1060656096/drugox/templates"
)

// textExts、textNames 是做文本替换的文件：按扩展名或完整文件名匹配，其他文件原样复制。
var (
	textExts  = map[string]bool{".go": true, ".yaml": true, ".yml": true, ".toml": true, ".md": true, ".sql": true, ".tmpl": true}
	textNames = map[string]bool{"Makefile": true, "Dockerfile": true, ".env.example": true, ".gitignore": true, ".dockerignore": true}
)

// isText 判断文件 name 是否要做文本替换。
func isText(name string) bool {
	base := path.Base(name)
	return textNames[base] || textExts[path.Ext(base)]
}

// fileMaker 把 profile 或模块样板里的一个文件变成项目里的文件：按功能标记挑选内容，Go 文件按构建标签挑选，模板渲染，文本文件做替换。
type fileMaker struct {
	src      fs.FS             // 一个 profile 或模块样板，见 templates.Profile、templates.Module
	r        *strings.Replacer // 文本文件的替换：导入路径、占位词、模块名的词形
	tags     map[string]bool   // 构建标签的取值，见 stack.tags
	features featureSet        // 打开的可选功能，按它处理功能标记（见 applyFeatures）；nil 时不处理
	data     any               // 模板数据，只有生成项目时有
}

// make 读出 src 里的文件 name，返回它在项目里的路径（相对路径，/ 分隔，已按 r 替换）和内容。
// skip 为 true 表示这个文件在项目里不要：drugox:file 或构建约束为假，或者模板渲染结果只有空白。
func (m fileMaker) make(name string) (target string, data []byte, skip bool, err error) {
	data, err = m.read(name)
	if data == nil || err != nil {
		return "", nil, true, err
	}
	target = m.r.Replace(name)
	switch {
	case path.Ext(name) == ".go":
		var keep bool
		if data, keep, err = applyBuildConstraint(data, m.tags); err != nil || !keep {
			return "", nil, true, err
		}
	case strings.HasSuffix(name, templates.Ext):
		var buf bytes.Buffer
		if err := render(&buf, name, string(data), m.data); err != nil {
			return "", nil, false, err
		}
		if len(bytes.TrimSpace(buf.Bytes())) == 0 {
			return "", nil, true, nil
		}
		data, target = buf.Bytes(), strings.TrimSuffix(target, templates.Ext)
	}
	if isText(name) {
		data = []byte(m.r.Replace(string(data)))
	}
	// 替换模块路径后，导入顺序和代码对齐可能改变，写入前按新内容格式化
	if path.Ext(target) == ".go" {
		if data, err = format.Source(data); err != nil {
			return "", nil, false, &fs.PathError{Op: "format", Path: target, Err: err}
		}
	}
	return target, data, false, nil
}

// read 读出 src 里的文件 name，按 m.features 处理功能标记；drugox:file 的条件为假时返回 nil。
func (m fileMaker) read(name string) ([]byte, error) {
	data, err := fs.ReadFile(m.src, name)
	if err != nil || m.features == nil {
		return data, err
	}
	data, keep, err := applyFeatures(name, data, m.features)
	if err != nil || !keep {
		return nil, err
	}
	return data, nil
}

// migration 返回 src 里的迁移文件 name 在项目里的内容：处理功能标记，做文本替换。
func (m fileMaker) migration(name string) ([]byte, error) {
	data, err := m.read(name)
	if err != nil {
		return nil, err
	}
	return []byte(m.r.Replace(string(data))), nil
}

// applyBuildConstraint 按 tags 处理 Go 源码 data 开头的 //go:build：约束只用到 tags 里的标签时求值，
// 为假返回 keep 为 false，为真时去掉这一行（和紧跟的空行）后返回；没有约束，或者约束用到别的标签时原样返回。
func applyBuildConstraint(data []byte, tags map[string]bool) (out []byte, keep bool, err error) {
	sc := bufio.NewScanner(bytes.NewReader(data))
	offset := 0
	for sc.Scan() {
		line := sc.Text()
		next := offset + len(line) + 1
		trimmed := strings.TrimSpace(line)
		switch {
		case constraint.IsGoBuild(trimmed):
			expr, err := constraint.Parse(trimmed)
			if err != nil {
				return nil, false, err
			}
			known := true
			ok := expr.Eval(func(tag string) bool {
				v, found := tags[tag]
				known = known && found
				return v
			})
			if !known {
				return data, true, nil
			}
			if !ok {
				return nil, false, nil
			}
			end := min(next, len(data))
			if end < len(data) && data[end] == '\n' {
				end++ // 去掉约束后面的空行
			}
			return append(slices.Clip(data[:offset]), data[end:]...), true, nil
		case trimmed == "" || strings.HasPrefix(trimmed, "//"):
			// //go:build 只能出现在 package 前面的注释和空行里
		default:
			return data, true, nil
		}
		offset = next
	}
	return data, true, nil
}

// templateMigration 是 profile 或模块样板里的一个迁移：同一个序号里给项目数据库用的那个文件。
type templateMigration struct {
	version int    // 文件名里的序号
	name    string // 文件名里的迁移名，如 create_products
	module  string // 文件名里的模块
	driver  string // 文件名里的驱动：项目的数据库，没有专用文件时是 mmigrate.Generic
	file    string // 文件在 src 里的路径
}

// groupMigrations 返回 src 里 migrations/<group>/ 下给数据库 driver 用的迁移，按序号排列：
// 每个序号有 driver 的专用文件就取它，否则取通用文件（_），都没有就跳过。目录不存在时返回 nil。
func groupMigrations(src fs.FS, group, driver string) ([]templateMigration, error) {
	dir := path.Join(templates.MigrationsDir, group)
	entries, err := fs.ReadDir(src, dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	byVersion := map[int]templateMigration{}
	for _, e := range entries {
		f, ok := mmigrate.ParseFile(e.Name())
		if !ok || e.IsDir() || (f.Driver != driver && f.Driver != mmigrate.Generic) {
			continue
		}
		if cur, ok := byVersion[f.Version]; ok && cur.driver == driver {
			continue // 专用文件优先于通用文件
		}
		byVersion[f.Version] = templateMigration{version: f.Version, name: f.Name, module: f.Module, driver: f.Driver, file: path.Join(dir, e.Name())}
	}
	versions := slices.Sorted(maps.Keys(byVersion))
	list := make([]templateMigration, len(versions))
	for i, v := range versions {
		list[i] = byVersion[v]
	}
	return list, nil
}

// moduleMigrations 返回 groupMigrations 里模块 module 的迁移。
func moduleMigrations(src fs.FS, group, module, driver string) ([]templateMigration, error) {
	list, err := groupMigrations(src, group, driver)
	return slices.DeleteFunc(list, func(tm templateMigration) bool { return tm.module != module }), err
}

// migrationName 返回迁移文件名：序号 version、日期是 now 的日期（now 是 time.Now()，就是本地日期）。
func migrationName(version int, now time.Time, name, module, driver string) string {
	return mmigrate.File{Version: version, Date: now.Format("20060102"), Name: name, Module: module, Driver: driver}.String()
}

// lastMigration 返回目录 dir 里迁移的最大序号，目录不存在时是 0。
func lastMigration(dir string) (int, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	last := 0
	for _, e := range entries {
		if f, ok := mmigrate.ParseFile(e.Name()); ok {
			last = max(last, f.Version)
		}
	}
	return last, nil
}

// filePerm 返回新文件的权限：源文件可执行时是 0755，否则是 0644。
// 内嵌文件（embed.FS）的权限都是只读的 0444，不保留磁盘上的原始权限。
func filePerm(mode fs.FileMode) fs.FileMode {
	if mode&0o111 != 0 {
		return 0o755
	}
	return 0o644
}

// writeFile 新建文件 name 并写入 data，上级目录不存在时创建；文件已存在时返回错误，不覆盖。
func writeFile(name string, data []byte, perm fs.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	return errors.Join(err, f.Close())
}

// renderGoMod 用 data 渲染 go.mod.tmpl；replace 不为空时在末尾加上 replace 指令，把 drugox 换成本地目录 replace。
func renderGoMod(tmpl []byte, data any, replace string) ([]byte, error) {
	var buf bytes.Buffer
	if err := render(&buf, "go.mod", string(tmpl), data); err != nil {
		return nil, err
	}
	if replace != "" {
		// 路径加引号，含空格等特殊字符时 go.mod 也能解析；go mod tidy 会去掉不必要的引号
		fmt.Fprintf(&buf, "\nreplace %s => %s\n", drugoxPath, strconv.Quote(replace))
	}
	return buf.Bytes(), nil
}

// render 用 data 渲染 text/template 模板 text，写到 buf。
func render(buf *bytes.Buffer, name, text string, data any) error {
	t, err := template.New(name).Option("missingkey=error").Parse(text)
	if err != nil {
		return fmt.Errorf("parse template %s: %w", name, err)
	}
	if err := t.Execute(buf, data); err != nil {
		return fmt.Errorf("render template %s: %w", name, err)
	}
	return nil
}

// checkEmptyDir 检查 dir 不存在或是空目录，返回它是否已存在。
func checkEmptyDir(ctx context.Context, dir string) (exists bool, err error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if len(entries) > 0 {
		return true, clilang.WrapError(mlang.T(ctx, "target directory is not empty: {{.Dir}}", map[string]any{"Dir": dir}), errNotEmpty)
	}
	return true, nil
}
