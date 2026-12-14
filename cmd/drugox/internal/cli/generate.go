package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"go/format"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"text/template"

	"github.com/qq1060656096/drugox/internal/clilang"
	"github.com/qq1060656096/drugox/mlang"
)

// textExts、textNames 是做文本替换的文件：按扩展名或完整文件名匹配，其他文件原样复制。
var (
	textExts  = map[string]bool{".go": true, ".yaml": true, ".yml": true, ".toml": true, ".md": true, ".sql": true}
	textNames = map[string]bool{"Makefile": true, "Dockerfile": true, ".env.example": true, ".gitignore": true, ".dockerignore": true}
)

// isText 判断文件 name 是否要做文本替换。
func isText(name string) bool {
	base := path.Base(name)
	return textNames[base] || textExts[path.Ext(base)]
}

// copyTree 把 src 的所有文件写到目录 dst 下：rename 把源路径换成目标路径（都是 / 分隔的相对路径，
// 返回空串表示跳过这个文件），文本文件的内容用 r 替换。不覆盖已有文件。
// 返回写入的文件（目标相对路径，按源路径的字典序）。
func copyTree(dst string, src fs.FS, rename func(string) string, r *strings.Replacer) ([]string, error) {
	var written []string
	err := fs.WalkDir(src, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		target := rename(name)
		if target == "" {
			return nil
		}
		data, err := fs.ReadFile(src, name)
		if err != nil {
			return err
		}
		if isText(name) {
			data = []byte(r.Replace(string(data)))
		}
		// 替换模块路径后，导入顺序和代码对齐可能改变，写入前按新内容格式化。
		if path.Ext(target) == ".go" {
			data, err = format.Source(data)
			if err != nil {
				return &fs.PathError{Op: "format", Path: target, Err: err}
			}
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if err := writeFile(filepath.Join(dst, filepath.FromSlash(target)), data, filePerm(info.Mode())); err != nil {
			return err
		}
		written = append(written, target)
		return nil
	})
	return written, err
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

// goModData 是 go.mod.tmpl 的模板数据。
type goModData struct {
	// ModulePath 是新项目的 module 路径。
	ModulePath string
	// DrugoxVersion 是依赖的 drugox 版本。
	DrugoxVersion string
}

// renderGoMod 渲染 go.mod.tmpl；replace 不为空时在末尾加上 replace 指令，把 drugox 换成本地目录 replace。
func renderGoMod(tmpl []byte, data goModData, replace string) ([]byte, error) {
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
