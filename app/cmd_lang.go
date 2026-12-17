package app

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"github.com/spf13/cobra"
	"golang.org/x/text/language"

	"github.com/qq1060656096/drugox/internal/clilang"
	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mlang/extract"
)

// defaultSourceLanguage 是 lang.source_language 的默认值，和 mlang 包一致（mlang 包没有导出它）。
const defaultSourceLanguage = "en"

// defaultModuleRoot 是模块目录的默认位置，lang extract 用它定位模块。
const defaultModuleRoot = "internal/module"

// langCommand 返回 lang 命令及其子命令。
func langCommand(lctx context.Context, opts *Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "lang",
		Short: mlang.T(lctx, "Manage interface translations"),
	}
	cmd.AddCommand(langExtractCommand(lctx, opts))
	return cmd
}

// langExtractCommand 返回 lang extract：扫描源码里的 T、TC、FormatPlural，按模块分组写进
// <module-root>/<模块>/translations/<语言>.toml，模块外的写进 translations/<语言>.toml。
// 不需要连接数据库；没传 --lang 时才读取配置，取配置里除源语言外的所有语言。--dry-run 时不写文件，见 previewTranslations。
func langExtractCommand(lctx context.Context, opts *Options) *cobra.Command {
	var (
		src, moduleRoot string
		langs           []string
		prune, dryRun   bool
	)
	cmd := &cobra.Command{
		Use:   "extract",
		Short: mlang.T(lctx, "Extract translatable texts from source code into TOML translation files"),
		Long: mlang.T(lctx, "Extract translatable texts (T, TC, FormatPlural) from source code and merge them into\n"+
			"<module-root>/<module>/translations/<lang>.toml, texts outside modules go to translations/<lang>.toml.\n"+
			"Existing translations are kept, new texts get empty placeholders. Comments in the files are not kept.\n"+
			"With --dry-run nothing is changed: for each file it prints whether it would be created,\n"+
			"updated or left unchanged, the entries that would be added, and the entries no longer used\n"+
			"in code (pruned with --prune)."),
		Example: "  lang extract\n  lang extract --lang zh-CN --prune --dry-run",
		Args:    clilang.NoArgs(lctx),
		RunE: func(cmd *cobra.Command, _ []string) error {
			targets, err := extractLanguages(lctx, *opts, langs)
			if err != nil {
				return err
			}
			if len(targets) == 0 {
				fmt.Fprintln(cmd.ErrOrStderr(), mlang.T(lctx, "no target languages: add languages to lang.languages or use --lang"))
				return nil
			}

			msgs, warnings, err := extract.Scan(src)
			if err != nil {
				return err
			}
			for _, w := range warnings {
				fmt.Fprintln(cmd.ErrOrStderr(), mlang.T(lctx, "warning: {{.Msg}}", map[string]any{"Msg": w.String()}))
			}
			builtin, err := builtinMessageIDs()
			if err != nil {
				return err
			}
			wopts := extract.WriteOptions{Prune: prune, Keep: func(id string) bool { return builtin[id] }}
			groups := extract.GroupByDir(msgs, moduleRoot)
			for _, module := range slices.Sorted(maps.Keys(groups)) {
				dir := translationsDir
				if module != "" {
					dir = filepath.Join(moduleRoot, module, "translations")
				}
				for _, lang := range targets {
					path := filepath.Join(dir, lang+".toml")
					if dryRun {
						if err := previewTranslations(lctx, cmd, path, groups[module], wopts); err != nil {
							return err
						}
						continue
					}
					res, err := extract.WriteFile(path, groups[module], wopts)
					if err != nil {
						return err
					}
					fmt.Fprintln(cmd.OutOrStdout(), mlang.T(lctx, "{{.Path}}: {{.Added}} added, {{.Kept}} kept, {{.Obsolete}} obsolete, {{.Pruned}} pruned",
						map[string]any{"Path": path, "Added": res.Added, "Kept": res.Kept, "Obsolete": res.Obsolete, "Pruned": res.Pruned}))
				}
			}
			return nil
		},
	}
	fl := cmd.Flags()
	fl.StringVar(&src, "src", ".", mlang.T(lctx, "directory to scan"))
	fl.StringVar(&moduleRoot, "module-root", defaultModuleRoot, mlang.T(lctx, "directory that contains the modules"))
	fl.StringSliceVar(&langs, "lang", nil, mlang.T(lctx, "target languages (default: lang.languages without the source language)"))
	fl.BoolVar(&prune, "prune", false, mlang.T(lctx, "remove entries no longer used in code"))
	fl.BoolVar(&dryRun, "dry-run", false, mlang.T(lctx, "change nothing: print what would happen to each file and its entries"))
	return cmd
}

// previewTranslations 实现 lang extract 的 --dry-run：算出把 msgs 合并进翻译文件 path 的结果，path 本身不动。
// 在 stdout 打印一行：文件会新建、会更新还是不变，以及和真的执行时一样的条数；下面每行一个新增的、
// 代码里已经不用的（--prune 时是删除的）条目，ID 写成 Go 的带引号字符串，换行等字符转义，一条一行。
//
// 为了和真的执行时完全一致（包括只是格式、注释不同也会重写文件），在临时目录里对 path 的副本调用 extract.WriteFile，
// 用完删掉；错误信息里的临时文件名换回 path。
func previewTranslations(lctx context.Context, cmd *cobra.Command, path string, msgs []extract.Message, opts extract.WriteOptions) error {
	old, err := os.ReadFile(path)
	exists := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("extract: %w", err) // 和 extract.WriteFile 读不了文件时的错误一样
	}
	dir, err := os.MkdirTemp("", "lang-extract-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	tmp := filepath.Join(dir, filepath.Base(path))
	if exists {
		if err := os.WriteFile(tmp, old, 0o600); err != nil {
			return err
		}
	}
	res, err := extract.WriteFile(tmp, msgs, opts)
	if err != nil {
		return errors.New(strings.ReplaceAll(err.Error(), tmp, path))
	}
	merged, err := os.ReadFile(tmp)
	if err != nil {
		return err
	}
	var entries map[string]any // 文件里已有的条目，WriteFile 已经解析过，不会出错
	if err := toml.Unmarshal(old, &entries); err != nil {
		return err
	}
	var added, obsolete []string
	used := make(map[string]bool, len(msgs))
	for _, m := range msgs {
		if _, ok := entries[m.ID]; !ok && !used[m.ID] {
			added = append(added, m.ID)
		}
		used[m.ID] = true
	}
	for id := range entries {
		if !used[id] && (opts.Keep == nil || !opts.Keep(id)) {
			obsolete = append(obsolete, id)
		}
	}
	slices.Sort(added)
	slices.Sort(obsolete)

	data := map[string]any{"Path": path, "Added": res.Added, "Kept": res.Kept, "Obsolete": res.Obsolete, "Pruned": res.Pruned}
	var line string
	switch {
	case !exists:
		line = mlang.T(lctx, "would create {{.Path}}: {{.Added}} added, {{.Kept}} kept, {{.Obsolete}} obsolete, {{.Pruned}} pruned", data)
	case !bytes.Equal(old, merged):
		line = mlang.T(lctx, "would update {{.Path}}: {{.Added}} added, {{.Kept}} kept, {{.Obsolete}} obsolete, {{.Pruned}} pruned", data)
	default:
		line = mlang.T(lctx, "would leave {{.Path}} unchanged: {{.Added}} added, {{.Kept}} kept, {{.Obsolete}} obsolete, {{.Pruned}} pruned", data)
	}
	out := cmd.OutOrStdout()
	fmt.Fprintln(out, line)
	for _, id := range added {
		fmt.Fprintln(out, "  "+mlang.T(lctx, "added: {{.ID}}", map[string]any{"ID": strconv.Quote(id)}))
	}
	for _, id := range obsolete {
		if opts.Prune {
			fmt.Fprintln(out, "  "+mlang.T(lctx, "pruned: {{.ID}}", map[string]any{"ID": strconv.Quote(id)}))
		} else {
			fmt.Fprintln(out, "  "+mlang.T(lctx, "obsolete: {{.ID}}", map[string]any{"ID": strconv.Quote(id)}))
		}
	}
	return nil
}

// builtinMessageIDs 返回 drugox 自带翻译（mhttpx、mvalid、app）里所有条目的原文。项目、模块的翻译文件里
// 写同样的原文是在覆盖自带的译文，扫描项目的代码找不到这些原文，lang extract 用它保留这些条目，--prune 也不删。
// 这些文件是内嵌的，TestTranslationsComplete 保证能解析，所以出错时的信息不翻译。
func builtinMessageIDs() (map[string]bool, error) {
	ids := make(map[string]bool)
	for _, b := range builtinTranslations {
		files, err := fs.Glob(b.fsys, "*.toml")
		if err != nil {
			return nil, err
		}
		for _, name := range files {
			data, err := fs.ReadFile(b.fsys, name)
			if err != nil {
				return nil, fmt.Errorf("app: read %s translations %s: %w", b.name, name, err)
			}
			var entries map[string]any
			if err := toml.Unmarshal(data, &entries); err != nil {
				return nil, fmt.Errorf("app: parse %s translations %s: %w", b.name, name, err)
			}
			for id := range entries {
				ids[id] = true
			}
		}
	}
	return ids, nil
}

// extractLanguages 返回要生成翻译文件的语言（规范化的 BCP 47 标签）：传了 langs 就用 langs，
// 否则读取配置，取 lang.languages 里除源语言外的所有语言。错误信息用 lctx 翻译。
func extractLanguages(lctx context.Context, opts Options, langs []string) ([]string, error) {
	if len(langs) > 0 {
		out := make([]string, 0, len(langs))
		for _, l := range langs {
			tag, err := language.Parse(l)
			if err != nil {
				return nil, clilang.WrapError(mlang.T(lctx, `app: invalid language "{{.Lang}}": {{.Err}}`, map[string]any{"Lang": l, "Err": err}), err)
			}
			out = append(out, tag.String())
		}
		return out, nil
	}

	_, s, err := loadConfig(opts)
	if err != nil {
		return nil, err
	}
	tr, err := mlang.New(s.lang)
	if err != nil {
		return nil, err
	}
	// 配置已经通过校验，源语言一定能解析
	source := language.MustParse(cmp.Or(s.lang.SourceLanguage, defaultSourceLanguage)).String()
	return slices.DeleteFunc(tr.Languages(), func(l string) bool { return l == source }), nil
}
