package templates

import (
	"bytes"
	"io/fs"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// allProfiles 是所有 profile，给 different 里“每个 profile 都不一样”的文件用。
var allProfiles = []string{"hello", "lite", "queue", "saas", "standard", "standard-queue"}

// different 是故意不一样的文件：路径 → 内容和别处不同的 profile。没列在这里的 profile（和模块样板）里，
// 同一个路径的文件必须一字不差，见 TestProfilesInSync。改公共文件时所有 profile 一起改；
// 要让某个 profile 的文件和别处不同，在这里写上它。
var different = map[string][]string{
	// 项目说明：第一行的 profile 名、“示例”一节，saas 还有租户库
	"README.md.tmpl":    allProfiles,
	"README.en.md.tmpl": allProfiles,
	// 注册的模块
	"cmd/app/main.go": allProfiles,
	// 模块的 topic、生产者、消费组和配置段，saas 还有 database.tenant；hello 和 lite 没有这些，两份一样
	"config/config.yaml.tmpl": {"queue", "standard", "standard-queue", "saas"},
	// 租户库：环境变量、给 AI 的说明、开发环境的服务和建库脚本
	".env.example.tmpl":                      {"saas"},
	"AGENTS.md.tmpl":                         {"saas"},
	"docker-compose.yml.tmpl":                {"saas"},
	"docker/sqlserver/01-databases.sql.tmpl": {"saas"},
	// 图书示例的模块在 saas 里每个租户一个库（Tenancy 是 idb.TenantDBs）
	"internal/module/book/data/data.go":    {"saas"},
	"internal/module/lending/data/data.go": {"saas"},
	"internal/module/notice/data/data.go":  {"saas"},
}

// only 是只有部分 profile 才有的文件：路径 → 有它的 profile。模块和迁移以外的文件，没列在这里的每个 profile 都要有。
var only = map[string][]string{
	// 开发环境里建租户库的脚本
	"docker/mysql/01-tenants.sql.tmpl":    {"saas"},
	"docker/oracle/01-tenants.sql.tmpl":   {"saas"},
	"docker/postgres/01-tenants.sql.tmpl": {"saas"},
}

// migrationFile 匹配迁移文件的路径：分组和序号各 profile 可以不同（saas 的模块在 tenant 分组），比较时不看。
var migrationFile = regexp.MustCompile(`^migrations/[a-z]+/\d+_(.+\.sql)$`)

// syncKey 返回文件 name 用来和别的目录对照的路径：迁移文件去掉分组和序号，其他文件就是路径本身。
func syncKey(name string) string {
	if m := migrationFile.FindStringSubmatch(name); m != nil {
		return "migrations/" + m[1]
	}
	return name
}

// unit 返回对照路径 key（见 syncKey）属于哪个可以整个不带的部分：模块（internal/module/<名字>）或迁移文件，
// 其他文件返回空串。
func unit(key string) string {
	if rest, ok := strings.CutPrefix(key, ModuleRoot+"/"); ok {
		return ModuleRoot + "/" + strings.SplitN(rest, "/", 2)[0]
	}
	if strings.HasPrefix(key, MigrationsDir+"/") && strings.HasSuffix(key, ".sql") {
		return MigrationsDir
	}
	return ""
}

// source 是一份要对照的目录：一个 profile，或者模块样板。
type source struct {
	name   string            // profile 的名字，模块样板是 ModuleDir
	files  map[string][]byte // syncKey → 内容，导入路径里的目录名已经换成占位词
	units  map[string]bool   // 带了哪些模块
	sample bool              // 是模块样板：只带样板要用的几个文件，不要求文件齐全
}

// readSource 读出目录 fsys 里的全部文件，importPath 是这个目录的导入路径前缀。
func readSource(t *testing.T, name string, fsys fs.FS, importPath string, sample bool) source {
	t.Helper()
	s := source{name: name, files: map[string][]byte{}, units: map[string]bool{}, sample: sample}
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		key := syncKey(p)
		require.NotContains(t, s.files, key, "%s: two files compare as %s", name, key)
		s.files[key] = bytes.ReplaceAll(b, []byte(importPath), []byte("IMPORT_PATH"))
		s.units[unit(key)] = true
		return nil
	})
	require.NoError(t, err)
	return s
}

// TestProfilesInSync 检查各个 profile 和模块样板里同一个路径的文件一字不差（导入路径里的目录名除外），
// 只有 different 里列出的可以不同；模块和迁移以外的文件每个 profile 都有，同一个模块在各个 profile 里文件一样多。
// 每个 profile 是一份完整的项目，公共的文件各有一份：改一处时要把别处一起改，漏改的由这个测试指出来。
func TestProfilesInSync(t *testing.T) {
	names := Profiles()
	require.Equal(t, allProfiles, names, "allProfiles lists every directory in profiles/")
	var sources []source
	for _, name := range names {
		sources = append(sources, readSource(t, name, Profile(name), ProfileImportPath(name), false))
	}
	sources = append(sources, readSource(t, ModuleDir, Module(), ModuleImportPath, true))

	keys := map[string]bool{}
	for _, s := range sources {
		for k := range s.files {
			keys[k] = true
		}
	}
	for _, key := range slices.Sorted(maps.Keys(keys)) {
		// 该有这个文件的 profile 都有
		for _, s := range sources {
			if _, has := s.files[key]; has || s.sample {
				continue
			}
			if u := unit(key); u == MigrationsDir || u != "" && !s.units[u] {
				continue // 这个 profile 不带这个模块；迁移跟着模块走，各 profile 不一样
			}
			if owners, ok := only[key]; ok {
				assert.NotContains(t, owners, s.name, "%s: only lists %s, but profile %s has no such file", key, s.name, s.name)
				continue
			}
			assert.Fail(t, "file missing in a profile", "%s is in other profiles but not in %s; add it there, or list it in only", key, s.name)
		}
		if owners, ok := only[key]; ok {
			for _, s := range sources {
				if _, has := s.files[key]; has {
					assert.Contains(t, owners, s.name, "%s: profile %s has it but only does not list it", key, s.name)
				}
			}
		}
		// 没列在 different 里的各份一字不差
		var common []byte
		var first string
		for _, s := range sources {
			b, has := s.files[key]
			if !has || slices.Contains(different[key], s.name) {
				continue
			}
			if first == "" {
				common, first = b, s.name
				continue
			}
			assert.True(t, bytes.Equal(common, b), "%s differs between %s and %s; change them together, or list the one meant to differ in different", key, first, s.name)
		}
		// different 里的每一项都真的不同，名单不留过时的条目
		if first == "" {
			continue
		}
		for _, name := range different[key] {
			for _, s := range sources {
				if b, has := s.files[key]; has && s.name == name {
					assert.False(t, bytes.Equal(common, b), "%s: different lists %s, but its file is the same as in %s; remove it from the list", key, name, first)
				}
			}
		}
	}
	for key, owners := range different {
		assert.Contains(t, keys, key, "different lists a file that no longer exists")
		for _, name := range owners {
			assert.Contains(t, append(slices.Clone(names), ModuleDir), name, "different[%s] names an unknown profile", key)
		}
	}
	for key := range only {
		assert.Contains(t, keys, key, "only lists a file that no longer exists")
	}
}

// TestProfilesHaveNoBusinessConditions 检查 profile 的模板只按运行能力和自带命令取舍内容：
// profile 之间的不同直接写在各自的目录里，不写成模板条件，也不用模块样板的功能标记。
func TestProfilesHaveNoBusinessConditions(t *testing.T) {
	fields := regexp.MustCompile(`\{\{[^}]*\.(Profile|Modules|TenantDBs|Tenants|Guide|GuideEn|QueueTopics|QueueProducers|QueueConsumers|Sections)\b`)
	for _, name := range Profiles() {
		fsys := Profile(name)
		err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			b, err := fs.ReadFile(fsys, p)
			if err != nil {
				return err
			}
			assert.NotRegexp(t, fields, string(b), "%s/%s", name, p)
			assert.NotContains(t, string(b), "drugox:if", "%s/%s: feature markers belong to the module template only", name, p)
			assert.NotContains(t, p, "/"+MetaDir+"/", "%s/%s: the config of a profile's modules is written in config/config.yaml.tmpl", name, p)
			return nil
		})
		require.NoError(t, err)
	}
}
