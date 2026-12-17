package extract

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/pelletier/go-toml/v2"
)

// WriteOptions 是 WriteFile 的选项。
type WriteOptions struct {
	// Prune 为 true 时删除代码里已经不用的条目。
	Prune bool
	// Keep 不为 nil 时，代码里没有用到、但 Keep 返回 true 的条目照样保留，算进 Kept，不算已经不用，
	// Prune 也不删除。用来留下覆盖别处（如框架自带）译文的条目：这些原文不在扫描的代码里。
	Keep func(id string) bool
}

// WriteResult 是 WriteFile 的统计结果。
type WriteResult struct {
	// Added 是新增的条目数，新条目写空值占位。
	Added int
	// Kept 是文件里已经有、代码里仍在用（或者 WriteOptions.Keep 要保留）的条目数，它们的翻译原样保留。
	Kept int
	// Obsolete 是文件里有、代码里已经不用的条目数，不论是否删除。
	Obsolete int
	// Pruned 是 Obsolete 中被删除的条目数，只有 Prune 为 true 时才不为 0。
	Pruned int
}

// pluralForms 是 CLDR 复数形式，写文件时按这个顺序排在其他字段之后。
var pluralForms = []string{"zero", "one", "two", "few", "many", "other"}

// WriteFile 把 msgs 合并进翻译文件 path（文件和所在目录不存在就创建）：
// 已有的条目原样保留（包括 one、other 以外的字段，如 description），只补上缺少的占位字段；
// 新 ID 写空值占位，普通文本写 other，复数写 one 和 other。
// 输出按 ID 排序，字段顺序固定，保证每次结果稳定；文件里的注释不保留。
//
// 先写临时文件再 rename，内容没有变化时不写文件。
func WriteFile(path string, msgs []Message, opts WriteOptions) (WriteResult, error) {
	old, err := os.ReadFile(path)
	exists := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return WriteResult{}, fmt.Errorf("extract: %w", err)
	}
	entries, err := parseEntries(old)
	if err != nil {
		return WriteResult{}, fmt.Errorf("extract: parse %s: %w", path, err)
	}

	var res WriteResult
	used := make(map[string]bool, len(msgs))
	for _, m := range msgs {
		if !used[m.ID] {
			used[m.ID] = true
			if _, ok := entries[m.ID]; ok {
				res.Kept++
			} else {
				res.Added++
				entries[m.ID] = make(map[string]string, 2)
			}
		}
		placeholder(entries[m.ID], "other")
		if m.One != "" {
			placeholder(entries[m.ID], "one")
		}
	}
	for id := range entries {
		if used[id] {
			continue
		}
		if opts.Keep != nil && opts.Keep(id) {
			res.Kept++
			continue
		}
		res.Obsolete++
		if opts.Prune {
			delete(entries, id)
			res.Pruned++
		}
	}

	out := encodeEntries(entries)
	if exists && bytes.Equal(old, out) {
		return res, nil
	}
	if err := writeAtomic(path, out); err != nil {
		return WriteResult{}, fmt.Errorf("extract: %w", err)
	}
	return res, nil
}

// placeholder 在 fields 里没有 key 时写入空值占位。
func placeholder(fields map[string]string, key string) {
	if _, ok := fields[key]; !ok {
		fields[key] = ""
	}
}

// parseEntries 解析翻译文件，返回消息 ID 到字段的映射。
// 每条消息必须是字段值都为字符串的表，或者 go-i18n 支持的简写 "ID" = "翻译"（视为 other）。
func parseEntries(data []byte) (map[string]map[string]string, error) {
	var raw map[string]any
	if err := toml.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	entries := make(map[string]map[string]string, len(raw))
	for id, v := range raw {
		switch v := v.(type) {
		case string:
			entries[id] = map[string]string{"other": v}
		case map[string]any:
			fields := make(map[string]string, len(v))
			for k, fv := range v {
				s, ok := fv.(string)
				if !ok {
					return nil, fmt.Errorf("message %q: field %q is not a string", id, k)
				}
				fields[k] = s
			}
			entries[id] = fields
		default:
			return nil, fmt.Errorf("message %q is not a table", id)
		}
	}
	return entries, nil
}

// encodeEntries 把 entries 编码成 TOML：每条消息一个表，表名是加双引号的 ID，表之间空一行；
// 表内先按字母顺序写非复数形式的字段，再按 CLDR 顺序写复数形式。
func encodeEntries(entries map[string]map[string]string) []byte {
	var b []byte
	for i, id := range slices.Sorted(maps.Keys(entries)) {
		if i > 0 {
			b = append(b, '\n')
		}
		b = append(b, '[')
		b = appendQuoted(b, id)
		b = append(b, "]\n"...)
		fields := entries[id]
		keys := slices.Sorted(maps.Keys(fields))
		slices.SortStableFunc(keys, func(x, y string) int {
			return cmp.Compare(slices.Index(pluralForms, x), slices.Index(pluralForms, y))
		})
		for _, k := range keys {
			b = appendKey(b, k)
			b = append(b, " = "...)
			b = appendQuoted(b, fields[k])
			b = append(b, '\n')
		}
	}
	return b
}

// appendKey 写入字段名：只含 ASCII 字母、数字、- 和 _ 时直接写，否则加双引号。
func appendKey(b []byte, k string) []byte {
	if k == "" || strings.ContainsFunc(k, notBare) {
		return appendQuoted(b, k)
	}
	return append(b, k...)
}

// notBare 报告 r 是否不能出现在不加引号的 TOML 键里。
func notBare(r rune) bool {
	return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '-' && r != '_'
}

// appendQuoted 把 s 写成 TOML 的基本字符串（双引号），控制字符用转义，如 "\x04" 写成 \u0004。
// 不合法的 UTF-8 字节写成 U+FFFD。
func appendQuoted(b []byte, s string) []byte {
	b = append(b, '"')
	for _, r := range s {
		switch r {
		case '"':
			b = append(b, `\"`...)
		case '\\':
			b = append(b, `\\`...)
		case '\b':
			b = append(b, `\b`...)
		case '\t':
			b = append(b, `\t`...)
		case '\n':
			b = append(b, `\n`...)
		case '\f':
			b = append(b, `\f`...)
		case '\r':
			b = append(b, `\r`...)
		default:
			if r < 0x20 || r == 0x7f {
				b = fmt.Appendf(b, `\u%04X`, r)
			} else {
				b = utf8.AppendRune(b, r)
			}
		}
	}
	return append(b, '"')
}

// tempFile 是 writeAtomic 写入的临时文件，*os.File 实现了它。
type tempFile interface {
	Name() string
	Write(b []byte) (int, error)
	Chmod(mode fs.FileMode) error
	Close() error
}

// createTemp 同 os.CreateTemp，测试换成写入、改权限或关闭时出错的实现。
var createTemp = func(dir, pattern string) (tempFile, error) {
	return os.CreateTemp(dir, pattern)
}

// writeAtomic 把 data 写进 path：先在同一目录写临时文件，再 rename 覆盖，
// 中途出错不会留下写了一半的文件。目录不存在时创建。
func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	// 临时文件以 . 开头且不以 .toml 结尾，Translator.Load 不会读到它
	f, err := createTemp(dir, "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name()) // rename 成功后临时文件已不存在，删除失败可以忽略
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Chmod(0o644); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
