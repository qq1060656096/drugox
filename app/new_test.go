package app

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// invalidTOML 是语法错误的翻译文件内容：表名缺少右括号、值为空。
const invalidTOML = "[\"Not Found\"\nother = \n"

func TestNewErrors(t *testing.T) {
	base := baseConfig(t)

	tests := []struct {
		name    string
		content string             // 配置文件内容，为空时用基础配置
		setup   func(t *testing.T) // 在临时的项目根目录里准备文件
		modules []Module
		want    []string // 错误文本里都要出现
	}{
		{
			name:    "log output cannot be created",
			content: "app: {name: x}\nlog:\n  outputs:\n    - {driver: file, path: logs/app.log}\n",
			setup: func(t *testing.T) {
				writeFile(t, "logs", "not a directory") // 日志目录的位置是个文件
			},
			want: []string{"mlog: outputs[0] (file)", "logs"},
		},
		{
			name:    "database cannot be opened",
			content: base + fmt.Sprintf("database:\n  local:\n    default: {driver: sqlite, dsn: %q}\n", filepath.Join("missing", "app.db")),
			want:    []string{"mdb: open local.default"},
		},
		{
			name:    "configured language without plural rules",
			content: tlhConfig,
			want:    []string{`mlang: language "tlh": no plural rule`},
		},
		{
			name:    "invalid module translations",
			modules: []Module{{Name: "demo", Translations: fstest.MapFS{"zh-CN.toml": {Data: []byte(invalidTOML)}}}},
			want:    []string{"app: load translations of module demo", "zh-CN.toml"},
		},
		{
			name: "invalid project translations",
			setup: func(t *testing.T) {
				writeFile(t, "translations/zh-CN.toml", invalidTOML)
			},
			want: []string{"app: load project translations", "zh-CN.toml"},
		},
		{
			name: "project translations cannot be read",
			setup: func(t *testing.T) {
				// 指向自己的符号链接：Stat 返回的错误不是 ErrNotExist
				require.NoError(t, os.Symlink("translations", "translations"))
			},
			want: []string{"app: stat translations"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir()) // 项目 translations/ 和配置里的相对路径都相对于当前目录
			if tt.setup != nil {
				tt.setup(t)
			}
			cfg, env := writeConfig(t, cmp.Or(tt.content, base))
			a, err := New(t.Context(), Options{ConfigFile: cfg, EnvFile: env, LookupEnv: noEnv, Modules: tt.modules})
			require.Error(t, err)
			assert.Nil(t, a)
			for _, w := range tt.want {
				assert.ErrorContains(t, err, w)
			}
		})
	}
}

// TestNewBuiltinTranslationsErrors 把自带的 mhttpx、mvalid、app 翻译依次换成坏掉的文件，
// 检查 New 失败并在错误里说明是谁的翻译。测试替换了包级变量，不能并行。
func TestNewBuiltinTranslationsErrors(t *testing.T) {
	base := baseConfig(t)
	broken := fstest.MapFS{"zh-CN.toml": {Data: []byte(invalidTOML)}}
	for i, b := range builtinTranslations {
		t.Run("broken "+b.name+" translations", func(t *testing.T) {
			orig := builtinTranslations
			t.Cleanup(func() { builtinTranslations = orig })
			builtinTranslations = slices.Clone(orig)
			builtinTranslations[i].fsys = broken

			t.Chdir(t.TempDir()) // 不受当前目录下项目 translations/ 的影响
			cfg, env := writeConfig(t, base)
			a, err := New(t.Context(), Options{ConfigFile: cfg, EnvFile: env, LookupEnv: noEnv})
			require.Error(t, err)
			assert.Nil(t, a)
			assert.ErrorContains(t, err, "app: load "+b.name+" translations")
			assert.ErrorContains(t, err, "zh-CN.toml")
		})
	}
}
