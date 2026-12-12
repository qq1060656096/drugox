package mlang

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testConfig 是测试用的配置：源语言 en，默认语言 zh-CN。
var testConfig = Config{DefaultLanguage: "zh-CN", Languages: []string{"en", "zh-CN"}}

// newTranslator 用 cfg 创建 Translator，再按顺序加载 fsyss。
func newTranslator(t *testing.T, cfg Config, fsyss ...fs.FS) *Translator {
	t.Helper()
	tr, err := New(cfg)
	require.NoError(t, err)
	for _, fsys := range fsyss {
		require.NoError(t, tr.Load(fsys))
	}
	return tr
}

// translate 用 lang 作为当前语言调用 tr.T。
func translate(tr *Translator, lang, text string, data ...map[string]any) string {
	return tr.T(WithLanguage(context.Background(), lang), text, data...)
}

func TestNewNoPluralRule(t *testing.T) {
	tests := []struct {
		name string
		cfg  Config
	}{
		{name: "source language", cfg: Config{SourceLanguage: "tlh"}},
		{name: "supported language", cfg: Config{Languages: []string{"en", "tlh"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tr, err := New(tt.cfg)
			require.ErrorContains(t, err, `mlang: language "tlh": no plural rule`)
			assert.Nil(t, tr)
		})
	}
}

func TestLanguages(t *testing.T) {
	tests := []struct {
		name string
		cfg  Config
		want []string
	}{
		{name: "default", cfg: Config{}, want: []string{"en"}},
		{name: "config order", cfg: Config{Languages: []string{"zh-CN", "en"}}, want: []string{"zh-CN", "en"}},
		{
			name: "canonical and deduplicated",
			cfg:  Config{DefaultLanguage: "zh_cn", Languages: []string{"en-us", "zh-CN", "zh_CN"}},
			want: []string{"en-US", "zh-CN"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tr := newTranslator(t, tt.cfg)
			got := tr.Languages()
			assert.Equal(t, tt.want, got)
			got[0] = "changed"
			assert.Equal(t, tt.want, tr.Languages(), "Languages must return a copy")
		})
	}
}

func TestLoad(t *testing.T) {
	testdata := os.DirFS("testdata")
	override := os.DirFS("testdata/override")
	tests := []struct {
		name string
		cfg  Config
		fs   []fs.FS
		lang string
		text string
		want string
	}{
		{name: "loaded and subdirectory ignored", fs: []fs.FS{testdata}, lang: "zh-CN", text: "Save", want: "保存"},
		{name: "language not configured ignored", fs: []fs.FS{testdata}, lang: "fr", text: "Save", want: "Save"},
		{
			name: "configured language loaded",
			cfg:  Config{Languages: []string{"en", "zh-CN", "fr"}},
			fs:   []fs.FS{testdata}, lang: "fr", text: "Save", want: "Enregistrer",
		},
		{
			name: "source language loaded even if not in languages",
			cfg:  Config{DefaultLanguage: "zh-CN", Languages: []string{"zh-CN"}},
			fs:   []fs.FS{testdata}, lang: "en", text: "Log in", want: "Sign in",
		},
		{name: "later overrides earlier", fs: []fs.FS{testdata, override}, lang: "zh-CN", text: "Save", want: "存储"},
		{
			name: "earlier kept when not overridden", fs: []fs.FS{testdata, override},
			lang: "zh-CN", text: "Version 2.0 is out. Update now.", want: "2.0 版已发布，请立即更新。",
		},
		{name: "empty does not override", fs: []fs.FS{testdata, override}, lang: "zh-CN", text: "Cancel", want: "取消"},
		{name: "later fills empty", fs: []fs.FS{testdata, override}, lang: "zh-CN", text: "Delete", want: "删除"},
		{name: "order matters", fs: []fs.FS{override, testdata}, lang: "zh-CN", text: "Save", want: "保存"},
		{name: "override alone", fs: []fs.FS{override}, lang: "zh-CN", text: "Cancel", want: "Cancel"},
		{
			name: "only root toml files with language names",
			fs: []fs.FS{fstest.MapFS{
				"zh-CN.toml":     {Data: []byte("[\"Save\"]\nother = \"保存\"\n")},
				"zh-CN.yaml":     {Data: []byte("Save: 存储\n")},
				"README.md":      {Data: []byte("# translations\n")},
				"messages.toml":  {Data: []byte("not toml [[[")},
				"sub/zh-CN.toml": {Data: []byte("[\"Save\"]\nother = \"存储\"\n")},
			}},
			lang: "zh-CN", text: "Save", want: "保存",
		},
		{
			name: "file name is case insensitive",
			fs:   []fs.FS{fstest.MapFS{"zh_cn.toml": {Data: []byte("[\"Save\"]\nother = \"保存\"\n")}}},
			lang: "zh-CN", text: "Save", want: "保存",
		},
		{
			name: "empty file",
			fs:   []fs.FS{fstest.MapFS{"zh-CN.toml": {Data: nil}}},
			lang: "zh-CN", text: "Save", want: "Save",
		},
		{
			name: "dotted bare key is nested table",
			fs:   []fs.FS{fstest.MapFS{"zh-CN.toml": {Data: []byte("[menu.save]\nother = \"保存\"\n")}}},
			lang: "zh-CN", text: "menu.save", want: "保存",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := tt.cfg
			if cfg.Languages == nil {
				cfg = testConfig
			}
			tr := newTranslator(t, cfg, tt.fs...)
			assert.Equal(t, tt.want, translate(tr, tt.lang, tt.text))
		})
	}
}

func TestLoadError(t *testing.T) {
	// dangling 目录里的 zh-CN.toml 是指向不存在文件的符号链接：能列出来，但读不了
	dangling := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dangling, "en.toml"), []byte("[\"Save\"]\nother = \"Store\"\n"), 0o644))
	if err := os.Symlink(filepath.Join(dangling, "missing.toml"), filepath.Join(dangling, "zh-CN.toml")); err != nil {
		t.Skipf("skip: cannot create symlink: %v", err)
	}

	tests := []struct {
		name    string
		fs      fs.FS
		wantMsg string
	}{
		{name: "missing directory", fs: os.DirFS("testdata/missing"), wantMsg: "mlang: load: "},
		{
			name: "invalid toml",
			fs: fstest.MapFS{
				"en.toml":    {Data: []byte("[\"Save\"]\nother = \"Store\"\n")},
				"zh-CN.toml": {Data: []byte("[\"Save\"\nother = \"保存\"\n")},
			},
			wantMsg: "mlang: load zh-CN.toml: ",
		},
		{
			name: "reserved and unreserved keys mixed",
			fs: fstest.MapFS{
				"en.toml":    {Data: []byte("[\"Save\"]\nother = \"Store\"\n")},
				"zh-CN.toml": {Data: []byte("[\"Save\"]\nother = \"保存\"\nnote = \"x\"\n")},
			},
			wantMsg: "mlang: load zh-CN.toml: reserved keys",
		},
		{name: "unreadable file", fs: os.DirFS(dangling), wantMsg: "mlang: load zh-CN.toml: "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tr := newTranslator(t, testConfig)
			err := tr.Load(tt.fs)
			require.ErrorContains(t, err, tt.wantMsg)
			// 出错时这次调用不加载任何文件，en.toml 排在前面也没有加载
			assert.Equal(t, "Save", translate(tr, "en", "Save"))
		})
	}
}

func TestConcurrentLoadAndTranslate(t *testing.T) {
	tr := newTranslator(t, testConfig, os.DirFS("testdata"))
	override := os.DirFS("testdata/override")
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 50 {
				assert.Contains(t, []string{"保存", "存储"}, translate(tr, "zh-CN", "Save"))
			}
		})
	}
	wg.Go(func() {
		for range 20 {
			assert.NoError(t, tr.Load(override))
		}
	})
	wg.Wait()
}
