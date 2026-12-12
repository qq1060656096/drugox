package app

import (
	"cmp"
	"fmt"
	"maps"
	"path/filepath"
	"slices"

	"github.com/spf13/cobra"
	"golang.org/x/text/language"

	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mlang/extract"
)

// defaultSourceLanguage 是 lang.source_language 的默认值，和 mlang 包一致（mlang 包没有导出它）。
const defaultSourceLanguage = "en"

// defaultModuleRoot 是模块目录的默认位置，lang extract 用它定位模块。
const defaultModuleRoot = "internal/module"

// langCommand 返回 lang 命令及其子命令。
func langCommand(opts *Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "lang",
		Short: "Manage interface translations",
	}
	cmd.AddCommand(langExtractCommand(opts))
	return cmd
}

// langExtractCommand 返回 lang extract：扫描源码里的 T、TC、FormatPlural，按模块分组写进
// <module-root>/<模块>/translations/<语言>.toml，模块外的写进 translations/<语言>.toml。
// 不需要连接数据库；没传 --lang 时才读取配置，取配置里除源语言外的所有语言。
func langExtractCommand(opts *Options) *cobra.Command {
	var (
		src, moduleRoot string
		langs           []string
		prune           bool
	)
	cmd := &cobra.Command{
		Use:   "extract",
		Short: "Extract translatable texts from source code into TOML translation files",
		Long: "Extract translatable texts (T, TC, FormatPlural) from source code and merge them into\n" +
			"<module-root>/<module>/translations/<lang>.toml, texts outside modules go to translations/<lang>.toml.\n" +
			"Existing translations are kept, new texts get empty placeholders. Comments in the files are not kept.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			targets, err := extractLanguages(*opts, langs)
			if err != nil {
				return err
			}
			if len(targets) == 0 {
				fmt.Fprintln(cmd.ErrOrStderr(), "no target languages: add languages to lang.languages or use --lang")
				return nil
			}

			msgs, warnings, err := extract.Scan(src)
			if err != nil {
				return err
			}
			for _, w := range warnings {
				fmt.Fprintln(cmd.ErrOrStderr(), "warning:", w)
			}
			groups := extract.GroupByDir(msgs, moduleRoot)
			for _, module := range slices.Sorted(maps.Keys(groups)) {
				dir := translationsDir
				if module != "" {
					dir = filepath.Join(moduleRoot, module, "translations")
				}
				for _, lang := range targets {
					path := filepath.Join(dir, lang+".toml")
					res, err := extract.WriteFile(path, groups[module], extract.WriteOptions{Prune: prune})
					if err != nil {
						return err
					}
					fmt.Fprintf(cmd.OutOrStdout(), "%s: %d added, %d kept, %d obsolete, %d pruned\n",
						path, res.Added, res.Kept, res.Obsolete, res.Pruned)
				}
			}
			return nil
		},
	}
	fl := cmd.Flags()
	fl.StringVar(&src, "src", ".", "directory to scan")
	fl.StringVar(&moduleRoot, "module-root", defaultModuleRoot, "directory that contains the modules")
	fl.StringSliceVar(&langs, "lang", nil, "target languages (default: lang.languages without the source language)")
	fl.BoolVar(&prune, "prune", false, "remove entries no longer used in code")
	return cmd
}

// extractLanguages 返回要生成翻译文件的语言（规范化的 BCP 47 标签）：传了 langs 就用 langs，
// 否则读取配置，取 lang.languages 里除源语言外的所有语言。
func extractLanguages(opts Options, langs []string) ([]string, error) {
	if len(langs) > 0 {
		out := make([]string, 0, len(langs))
		for _, l := range langs {
			tag, err := language.Parse(l)
			if err != nil {
				return nil, fmt.Errorf("app: invalid language %q: %w", l, err)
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
