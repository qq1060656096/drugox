package cli

import (
	"cmp"
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"golang.org/x/text/language"

	"github.com/qq1060656096/drugox/mlang"
)

// sourceLanguage 是代码里原文的语言，没有设置、也识别不出别的语言时使用。
const sourceLanguage = "en"

// supportedLanguages 是 drugox 命令行支持的语言，源语言以外的每种语言都有一个 translations/<语言>.toml。
var supportedLanguages = []string{sourceLanguage, "zh-CN"}

// langEnvVar 是设置命令行语言的环境变量。
const langEnvVar = "DRUGOX_LANG"

// translationFiles 是命令行的翻译文件，每种语言一个 translations/<语言>.toml。
// 先把 profile.yaml 的说明生成带字面量的 mlang.T 调用，再统一提取翻译。
//
//go:generate go run ./internal/profilegen
//go:generate go run ./internal/langupdate
//go:embed translations
var translationFiles embed.FS

// langMatcher 把偏好的语言和 supportedLanguages 匹配。
var langMatcher = func() language.Matcher {
	tags := make([]language.Tag, len(supportedLanguages))
	for i, l := range supportedLanguages {
		tags[i] = language.MustParse(l)
	}
	return language.NewMatcher(tags)
}()

// langSource 表示当前语言的来源。
type langSource int

const (
	sourceDefault langSource = iota // 没有设置也没有识别出来：源语言
	sourceSystem                    // 系统语言
	sourceSaved                     // 用 drugox lang set 保存的默认语言
	sourceEnv                       // DRUGOX_LANG 环境变量
	sourceFlag                      // --lang 参数
)

// langEnv 是选择语言时从进程外读取的东西，测试里会替换掉。
type langEnv struct {
	getenv      func(string) string    // 读取环境变量
	configPath  func() (string, error) // 返回用户配置文件的路径
	osLanguages func() []string        // 返回系统设置里的语言，优先的在前
}

// defaultLangEnv 返回当前进程的 langEnv。
func defaultLangEnv() langEnv {
	return langEnv{getenv: os.Getenv, configPath: userConfigPath, osLanguages: osLanguages}
}

// langSelection 是 selectLanguage 的结果。
type langSelection struct {
	Lang       string     // 当前使用的语言，是 supportedLanguages 之一
	Source     langSource // Lang 的来源
	Saved      string     // 用 drugox lang set 保存的默认语言，没有时为空
	ConfigPath string     // 用户配置文件的路径，确定不了时为空

	// 选择过程中发现的问题。等语言确定后再报告，报告本身也能翻译。
	BadFlag   string // 不支持的 --lang 值
	BadEnv    string // 不支持的 DRUGOX_LANG 值
	BadSaved  string // 不支持的已保存默认语言
	ConfigErr error  // 读用户配置文件的错误
}

// selectLanguage 决定命令行的语言，取第一个设置了的：
//
//  1. args 里的 --lang 参数；
//  2. DRUGOX_LANG 环境变量；
//  3. 用 drugox lang set 保存的默认语言；
//  4. 系统语言：先看 locale 环境变量（见 localeLanguages），macOS 和 Windows 上再看系统的语言设置；
//  5. 源语言，即英语。
//
// 1 到 3 设置的值不是支持的语言时，记在结果里并跳过。系统语言要和支持的语言匹配得足够好才算数。
func selectLanguage(args []string, e langEnv) langSelection {
	var s langSelection
	if path, err := e.configPath(); err == nil {
		s.ConfigPath = path
		cfg, err := readUserConfig(path)
		s.Saved, s.ConfigErr = cfg.Lang, err
	}

	if v, ok := langFlag(args); ok {
		if lang, ok := matchLanguage(v); ok {
			s.Lang, s.Source = lang, sourceFlag
			return s
		}
		s.BadFlag = v
	}
	if v := e.getenv(langEnvVar); v != "" {
		if lang, ok := matchLanguage(v); ok {
			s.Lang, s.Source = lang, sourceEnv
			return s
		}
		s.BadEnv = v
	}
	if s.Saved != "" {
		if lang, ok := matchLanguage(s.Saved); ok {
			s.Lang, s.Source = lang, sourceSaved
			return s
		}
		s.BadSaved = s.Saved
	}
	if lang, ok := matchLanguage(localeLanguages(e.getenv)...); ok {
		s.Lang, s.Source = lang, sourceSystem
		return s
	}
	if lang, ok := matchLanguage(e.osLanguages()...); ok {
		s.Lang, s.Source = lang, sourceSystem
		return s
	}
	s.Lang, s.Source = sourceLanguage, sourceDefault
	return s
}

// langFlag 返回 args 里最后一个 --lang 参数的值，扫到 "--" 为止。
// 构建命令时就要翻译帮助文字，语言必须在那之前确定，所以在 cobra 解析 args 之前先在这里读这个参数。
func langFlag(args []string) (value string, ok bool) {
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--":
			return value, ok
		case a == "--lang" && i+1 < len(args):
			value, ok = args[i+1], true
			i++
		case strings.HasPrefix(a, "--lang="):
			value, ok = strings.TrimPrefix(a, "--lang="), true
		}
	}
	return value, ok
}

// matchLanguage 返回和 prefs（偏好的语言，优先的在前）最匹配的支持语言。
// 匹配置信度至少为 High 才返回 true：zh-Hans-CN 和 zh 匹配 zh-CN，en-GB 匹配 en，
// zh-TW（繁体中文）什么都不匹配。每项可以是 BCP 47 标签（zh-CN）或 POSIX locale（zh_CN.UTF-8），见 parseLocale。
func matchLanguage(prefs ...string) (string, bool) {
	var tags []language.Tag
	for _, p := range prefs {
		if tag, ok := parseLocale(p); ok {
			tags = append(tags, tag)
		}
	}
	if len(tags) == 0 {
		return "", false
	}
	_, i, conf := langMatcher.Match(tags...)
	if conf < language.High {
		return "", false
	}
	return supportedLanguages[i], true
}

// parseLocale 解析 zh-CN 这样的 BCP 47 标签，或 zh_CN.UTF-8、de_DE@euro 这样的 POSIX locale。
// 空值、C 和 POSIX locale、解析不了的值返回 false。
func parseLocale(s string) (language.Tag, bool) {
	s, _, _ = strings.Cut(s, ".")
	s, _, _ = strings.Cut(s, "@")
	s = strings.ReplaceAll(strings.TrimSpace(s), "_", "-")
	if s == "" || s == "C" || s == "POSIX" {
		return language.Und, false
	}
	tag, err := language.Parse(s)
	return tag, err == nil
}

// localeLanguages 返回 locale 环境变量设置的语言，优先的在前：先是 LANGUAGE 里冒号分隔的列表（GNU gettext），
// 再是 LC_ALL、LC_MESSAGES、LANG 里第一个设置了的。和 gettext 一样，这个 locale 没设置或是 C、POSIX 时什么都不返回。
func localeLanguages(getenv func(string) string) []string {
	locale := cmp.Or(getenv("LC_ALL"), getenv("LC_MESSAGES"), getenv("LANG"))
	if _, ok := parseLocale(locale); !ok {
		return nil
	}
	var langs []string
	if v := getenv("LANGUAGE"); v != "" {
		langs = strings.Split(v, ":")
	}
	return append(langs, locale)
}

// newLangContext 返回一个 context，mlang.T 等函数在其中用内嵌的翻译翻成 lang。
func newLangContext(lang string) (context.Context, error) {
	tr, err := mlang.New(mlang.Config{SourceLanguage: sourceLanguage, Languages: supportedLanguages})
	if err != nil {
		return nil, err
	}
	// 路径是合法的常量，embed.FS 也没有自己的 Sub 方法，fs.Sub 不会出错
	files, _ := fs.Sub(translationFiles, "translations")
	if err := tr.Load(files); err != nil {
		return nil, err
	}
	return mlang.WithLanguage(mlang.WithTranslator(context.Background(), tr), lang), nil
}

// userConfig 是 drugox 命令行的用户配置文件：用户配置目录（os.UserConfigDir）下的 drugox/config.toml，
// 如 Linux 上的 ~/.config/drugox/config.toml、macOS 上的 ~/Library/Application Support/drugox/config.toml、
// Windows 上的 %AppData%\drugox\config.toml。
type userConfig struct {
	// Lang 是用 drugox lang set 保存的默认语言。
	Lang string `toml:"lang,omitempty"`
}

// userConfigPath 返回用户配置文件的路径。
func userConfigPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "drugox", "config.toml"), nil
}

// readUserConfig 读取 path 上的用户配置文件，文件不存在时返回零值 userConfig。
func readUserConfig(path string) (userConfig, error) {
	var cfg userConfig
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	if err := toml.Unmarshal(data, &cfg); err != nil {
		return userConfig{}, fmt.Errorf("%s: %w", path, err)
	}
	return cfg, nil
}

// writeUserConfig 把 cfg 写到 path 上的用户配置文件，按需创建目录；cfg 是零值时改为删除文件。
func writeUserConfig(path string, cfg userConfig) error {
	if cfg == (userConfig{}) {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	data, _ := toml.Marshal(cfg) // userConfig 只有 string 字段，go-toml 编码 string 不会出错
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}
