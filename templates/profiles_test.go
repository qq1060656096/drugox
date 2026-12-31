package templates

import (
	"bytes"
	"io/fs"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// allProfiles 是所有 profile，给 different 里“每个 profile 都不一样”的文件用。
var allProfiles = []string{"empty", "hello", "lite", "queue", "saas", "standard", "standard-queue", "tenant-db", "wecom-bot"}

// except 返回 allProfiles 里除 names 以外的 profile，给 only 里“除了某个 profile 都有”的文件用。
func except(names ...string) []string {
	return slices.DeleteFunc(slices.Clone(allProfiles), func(p string) bool { return slices.Contains(names, p) })
}

// different 是故意不一样的文件：路径 → 内容和别处不同的 profile。没列在这里的 profile（和模块样板）里，
// 同一个路径的文件必须一字不差，见 TestProfilesInSync。改公共文件时所有 profile 一起改；
// 要让某个 profile 的文件和别处不同，在这里写上它。
//
// 键以 / 结尾时是目录条目：列出的 profile 里这个目录整个不对照，目录下的文件内容可以不同，也可以比别处多或者少。
// 一个文件同时有几条管着时只看最具体的一条，见 listed。目录条目只给整个另写的目录用（现在只有 saas 的 idb）：
// 整个目录放宽会让目录下本该一样的文件也不再对照，所以 tenant-db 的模块是按文件列的。
var different = map[string][]string{
	// 项目说明：第一行的 profile 名、“示例”一节，tenant-db 还有租户库和“租户”一节
	"README.md.tmpl":    allProfiles,
	"README.en.md.tmpl": allProfiles,
	// 注册的模块；hello 没有迁移，不传 Migrations
	"cmd/app/main.go": allProfiles,
	// 模块的 topic、生产者、消费组和配置段，tenant-db 还有 database.tenant、tenant 段和缓存 bin tenant；
	// saas 有 database.business 和 verification、tenants、oauth 三段；empty 和 lite 没有这些，两份一样。
	// wecom-bot 有 bot 段，日志写到标准错误；hello 只有 app、http、log、lang 四段
	"config/config.yaml.tmpl": {"hello", "queue", "standard", "standard-queue", "tenant-db", "saas", "wecom-bot"},
	// hello 没有数据库、缓存、队列，也不能选自带命令，这几个文件是写死的：没有按数据库、缓存、队列和自带命令
	// 取舍的条件，没有迁移、消费者、module 这些 make 目标，go.mod 里没有 drugox 的 tool 指令，冒烟测试不提连库
	"Dockerfile.tmpl":      {"hello"},
	"Makefile.tmpl":        {"hello"},
	"go.mod.tmpl":          {"hello", "saas"}, // saas 单独固定 ARM64 密码计算依赖
	"cmd/app/main_test.go": {"hello"},
	// tenant-db 的租户库、saas 的业务库：环境变量（saas 还有签名密钥）、开发环境的服务和建库脚本；
	// hello 的环境变量只有 APP_ENV、HTTP_ADDR，给 AI 的说明讲怎么照 hello 模块手写；
	// wecom-bot 的环境变量多了机器人的 BotID、Secret
	".env.example.tmpl":                      {"hello", "tenant-db", "saas", "wecom-bot"},
	"AGENTS.md.tmpl":                         allProfiles, // 各项目的示例和启动步骤不同，共同约定另由 TestAgentRules 检查
	"docker-compose.yml.tmpl":                {"tenant-db", "saas"},
	"docker/sqlserver/01-databases.sql.tmpl": {"tenant-db", "saas"},
	// 两个 profile 的 idb 同名，选库的办法不同，各写各的：tenant-db 按请求里的租户 ID 找库 tenant_<id>，
	// saas 查公共库里租户记的 db_name
	"internal/infra/idb/": {"saas"},
	// 模块以外的界面文字：tenant-db 有 idb 的租户提示语，别处还没有，是空文件
	"translations/zh-CN.toml": {"tenant-db"},
	// 图书示例的模块在 tenant-db 里每个租户一个库（data 包的 Tenancy 是 idb.TenantDBs），下面是因此不同的文件；
	// 没列出的（biz 的业务规则、service 的大部分、book/stock 对外接口、lending/event、翻译等）和别的 profile 一字不差。
	// 入口选库，service 按模块的 Tenancy 开启事务，仓储通过 Tenancy.DB(ctx) 取库，测试用 idb/idbtest 按租户建库
	"internal/module/book/data/stock.go":      {"tenant-db"},
	"internal/module/book/data/book.go":       {"tenant-db"},
	"internal/module/book/data/book_test.go":  {"lite", "queue", "tenant-db"}, // lite、queue 见下面 book/stock 的说明
	"internal/module/book/data/data.go":       {"tenant-db"},
	"internal/module/book/data/doc.go":        {"tenant-db"},
	"internal/module/lending/data/data.go":    {"tenant-db"},
	"internal/module/lending/data/doc.go":     {"tenant-db"},
	"internal/module/lending/data/lending.go": {"tenant-db"},
	"internal/module/notice/data/data.go":     {"tenant-db"},
	"internal/module/notice/data/doc.go":      {"tenant-db"},
	"internal/module/notice/data/notice.go":   {"tenant-db"},
	// 组装：库随 Tenancy，命令加 --tenant-id，notice 的任务 relay 逐个租户库转发发件箱
	"internal/module/book/module.go":    {"lite", "queue", "tenant-db"}, // lite、queue 的包文档不提 stock
	"internal/module/lending/module.go": {"tenant-db"},
	"internal/module/notice/module.go":  {"tenant-db"},
	// 入口：命令从 --tenant-id 取租户，各入口把 idb.ErrUnknownTenant 转成自己的错误（HTTP 400、命令行的提示、消息直接进死信）
	"internal/module/book/entry/cmd.go":             {"tenant-db"},
	"internal/module/book/entry/http.go":            {"tenant-db"},
	"internal/module/lending/entry/cmd.go":          {"tenant-db"},
	"internal/module/lending/entry/http.go":         {"tenant-db"},
	"internal/module/notice/entry/cmd.go":           {"tenant-db"},
	"internal/module/notice/entry/consumer.go":      {"tenant-db"},
	"internal/module/notice/entry/consumer_test.go": {"tenant-db"},
	"internal/module/notice/entry/http.go":          {"tenant-db"},
	// 服务构造函数接收模块的 Tenancy，测试用 idb/idbtest。可借消息的 key 带租户 ID。
	"internal/module/book/service/book.go":            {"tenant-db"},
	"internal/module/book/service/book_test.go":       {"tenant-db"},
	"internal/module/lending/service/lending.go":      {"tenant-db"},
	"internal/module/lending/service/lending_test.go": {"tenant-db"},
	"internal/module/notice/service/event.go":         {"tenant-db"},
	"internal/module/notice/service/notice.go":        {"tenant-db"},
	"internal/module/notice/service/notice_test.go":   {"tenant-db"},
	// 只有注释不同：包文档里 service 会返回的错误多一个 idb.ErrUnknownTenant；借阅规则“每个馆（租户）一份”
	"internal/module/book/service/doc.go":    {"tenant-db"},
	"internal/module/lending/biz/lending.go": {"tenant-db"},
}

// only 是只有部分 profile 才有的文件：路径 → 有它的 profile。模块和迁移以外的文件，没列在这里的每个 profile 都要有。
//
// 键以 / 结尾时是目录条目，如 "docker/"：目录下的所有文件都只有列出的 profile 有，而且它们每个都有。
// 一个文件同时有几条管着时只看最具体的一条，见 listed。
var only = map[string][]string{
	// 开发环境里建租户库的脚本
	"docker/mysql/01-tenants.sql.tmpl":    {"tenant-db"},
	"docker/oracle/01-tenants.sql.tmpl":   {"tenant-db"},
	"docker/postgres/01-tenants.sql.tmpl": {"tenant-db"},
	// 开发环境里建业务库的脚本
	"docker/mysql/01-business.sql.tmpl":    {"saas"},
	"docker/oracle/01-business.sql.tmpl":   {"saas"},
	"docker/postgres/01-business.sql.tmpl": {"saas"},
	// 检查全部接口有没有漏挂登录：别的 profile 没有登录
	"cmd/app/routes_test.go": {"saas"},
	// 公共库和业务库的约束、默认值的测试
	"migrations/schema_test.go": {"saas"},
	// 借阅写操作、密码计算和续期的并发控制
	"internal/infra/ilimit/": {"standard", "standard-queue", "tenant-db", "saas"},
	// 按租户选库的 idb（连同它的测试辅助 idb/idbtest）：别的 profile 和模块样板不分租户，直接用应用的默认库
	"internal/infra/idb/": {"tenant-db", "saas"},
	// 注册、登录用的基础库：密码和 token、整理手机号、发号
	"internal/infra/iauth/":     {"saas"},
	"internal/infra/icontact/":  {"saas"},
	"internal/infra/isequence/": {"saas"},
	// book 模块给借阅模块用的库存操作：没有借阅模块的 lite、queue 不带。它们的 book 因此有两处不同（见 different）：
	// 包文档不提 stock，数据层的测试直接改可借册数来模拟借出、还回
	"internal/module/book/data/stock.go": {"standard", "standard-queue", "tenant-db"},
	"internal/module/book/stock/":        {"standard", "standard-queue", "tenant-db"},
	// wecom-bot 的两个基础库（执行 agent CLI、企业微信长连接的客户端）和给 CLI 看的示例资料
	"internal/infra/iagent/": {"wecom-bot"},
	"internal/infra/iwecom/": {"wecom-bot"},
	"knowledge/":             {"wecom-bot"},
	// hello 没有数据库、缓存、队列，下面这些它都没有：选数据库驱动的文件、开发环境的服务（docker/ 里
	// tenant-db 的建租户库脚本、saas 的建业务库脚本另有上面更具体的条目）、module new 用的说明、测试连库的包、迁移目录。
	// 后两个模块样板里也有一份（样板的名字是 ModuleDir）
	"cmd/app/driver.go":           except("hello"),
	"cmd/app/driver_oracle.go":    except("hello"),
	"cmd/app/driver_postgres.go":  except("hello"),
	"cmd/app/driver_sqlserver.go": except("hello"),
	"docker-compose.yml.tmpl":     except("hello"),
	"docker/":                     except("hello"),
	"docs/agent/":                 except("hello"),
	"internal/infra/idbtest/":     append(except("hello"), ModuleDir),
	"migrations/":                 append(except("hello"), ModuleDir),
}

// listed 返回名单 list（different 或 only）里管着对照路径 key（见 syncKey）的那一条：它的键和列出的 profile。
// 先找 key 本身，再从里到外找包含它的目录条目（键以 / 结尾），找到最具体的一条为止，几条之间不合并；
// 都没有时返回的键是空串。
func listed(list map[string][]string, key string) (string, []string) {
	if names, ok := list[key]; ok {
		return key, names
	}
	for dir := key; ; {
		i := strings.LastIndex(strings.TrimSuffix(dir, "/"), "/")
		if i < 0 {
			return "", nil
		}
		dir = dir[:i+1]
		if names, ok := list[dir]; ok {
			return dir, names
		}
	}
}

// migrationFile 匹配迁移文件的路径：分组和序号各 profile 可以不同（tenant-db 的模块在 tenant 分组，saas 的 goods 在 business 分组），比较时不看。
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
// 只有 different 里列出的可以不同；模块和迁移以外的文件每个 profile 都有，同一个模块在各个 profile 里文件一样多
// （tenant-db 的三个模块和别处的文件一样多；only 里模块的条目只有 book/stock，没有借阅模块的 profile 不带它），
// 只有 only 里列出的和 different 的目录条目里列出的 profile 可以例外。名单里过时的条目也算失败。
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
	sorted := slices.Sorted(maps.Keys(keys))
	// 用来找出过时的条目：different 的目录条目 → 目录下确实有不同的那些 profile；only 的条目 → 有没有 profile 靠它才可以不带文件
	differing := map[string]map[string]bool{}
	excused := map[string]bool{}
	for _, key := range sorted {
		diffKey, differs := listed(different, key)
		onlyKey, owners := listed(only, key)
		u := unit(key)
		has := func(s source) bool {
			_, ok := s.files[key]
			return ok
		}
		// expects 报告别处有这个文件时 s 是不是也该有：模块可以整个不带；迁移跟着模块走，各 profile 不一样
		expects := func(s source) bool {
			return !s.sample && u != MigrationsDir && (u == "" || s.units[u])
		}
		// loose 报告 s 是不是列在管着这个文件的目录条目里：这个目录它整个不对照
		loose := func(s source) bool {
			return strings.HasSuffix(diffKey, "/") && slices.Contains(differs, s.name)
		}
		// 参加对照的各份里，有没有带着这个文件的，有没有该有却没有的
		anchored := slices.ContainsFunc(sources, func(s source) bool { return has(s) && !loose(s) })
		lacking := slices.ContainsFunc(sources, func(s source) bool { return !has(s) && !loose(s) && expects(s) })

		// 该有这个文件的 profile 都有
		for _, s := range sources {
			if has(s) || loose(s) || !expects(s) || !anchored {
				continue
			}
			if onlyKey != "" {
				if assert.NotContains(t, owners, s.name, "%s: only lists %s, but profile %s has no such file", key, s.name, s.name) {
					excused[onlyKey] = true
				}
				continue
			}
			assert.Fail(t, "file missing in a profile", "%s is in other profiles but not in %s; add it there, or list it in only", key, s.name)
		}
		if onlyKey != "" {
			for _, s := range sources {
				if has(s) {
					assert.Contains(t, owners, s.name, "%s: profile %s has it but only does not list it", key, s.name)
				}
			}
		}
		// 没列在 different 里的各份一字不差
		var common []byte
		var first string
		for _, s := range sources {
			if !has(s) || slices.Contains(differs, s.name) {
				continue
			}
			if first == "" {
				common, first = s.files[key], s.name
				continue
			}
			assert.True(t, bytes.Equal(common, s.files[key]), "%s differs between %s and %s; change them together, or list the one meant to differ in different", key, first, s.name)
		}
		// different 里的每一项都真的不同，名单不留过时的条目：文件条目在这里查；
		// 目录条目只要目录下有一个文件不同（内容不同、多一个或少一个）就行，先记下来，最后查
		for _, s := range sources {
			if !slices.Contains(differs, s.name) {
				continue
			}
			if !loose(s) {
				if has(s) && first != "" {
					assert.False(t, bytes.Equal(common, s.files[key]), "%s: different lists %s, but its file is the same as in %s; remove it from the list", key, s.name, first)
				}
				continue
			}
			var differ bool
			switch {
			case has(s) && anchored:
				differ = !bytes.Equal(common, s.files[key])
			case has(s):
				differ = lacking
			default:
				differ = anchored && expects(s)
			}
			if differ {
				if differing[diffKey] == nil {
					differing[diffKey] = map[string]bool{}
				}
				differing[diffKey][s.name] = true
			}
		}
	}

	// exists 报告名单里的键 path 还有没有对应的文件：目录条目看目录下有没有文件。
	exists := func(path string) bool {
		if !strings.HasSuffix(path, "/") {
			return keys[path]
		}
		return slices.ContainsFunc(sorted, func(k string) bool { return strings.HasPrefix(k, path) })
	}
	known := append(slices.Clone(names), ModuleDir)
	for key, listedNames := range different {
		for _, name := range listedNames {
			assert.Contains(t, known, name, "different[%s] names an unknown profile", key)
		}
		if !assert.True(t, exists(key), "different lists %s, which no longer exists", key) || !strings.HasSuffix(key, "/") {
			continue
		}
		for _, name := range listedNames {
			assert.True(t, differing[key][name], "%s: different lists %s, but nothing under this directory differs in it; remove it from the list", key, name)
		}
	}
	for key, owners := range only {
		for _, name := range owners {
			assert.Contains(t, known, name, "only[%s] names an unknown profile", key)
		}
		if !assert.True(t, exists(key), "only lists %s, which no longer exists", key) {
			continue
		}
		assert.True(t, excused[key], "%s: only lists it, but no profile that should have it is without it; remove it from the list", key)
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

// TestMySQLTimesAreUTC 检查 .env.example 里每个 MySQL 连接串都带 loc=UTC：时间列不带时区，按 loc 存。
// 写成 Local 时，时区不同的进程（如默认 UTC 的容器和东八区的本机）共用一个库，读出来的时刻会差几个小时。
func TestMySQLTimesAreUTC(t *testing.T) {
	for _, name := range except("hello") {
		b, err := fs.ReadFile(Profile(name), ".env.example.tmpl")
		require.NoError(t, err)
		var dsns int
		for line := range strings.Lines(string(b)) {
			if strings.Contains(line, "@tcp(") {
				dsns++
				assert.Contains(t, line, "&loc=UTC&", "%s/.env.example.tmpl", name)
			}
		}
		assert.NotZero(t, dsns, "%s/.env.example.tmpl has MySQL DSNs", name)
	}
}

// TestAgentRules 检查每个有数据库的项目单独生成后，仍保留根目录的完整分层约定。
func TestAgentRules(t *testing.T) {
	rules := func(b []byte) string {
		t.Helper()
		_, rest, ok := strings.Cut(string(b), "### 必须遵守的边界\n")
		require.True(t, ok)
		body, defaults, ok := strings.Cut(rest, "\n### 默认写法\n")
		require.True(t, ok)
		defaults, _, ok = strings.Cut(defaults, "\n### ")
		require.True(t, ok)
		return body + defaults
	}
	root, err := os.ReadFile("../AGENTS.md")
	require.NoError(t, err)
	want := rules(root)
	for _, name := range except("hello") {
		t.Run(name, func(t *testing.T) {
			b, err := fs.ReadFile(Profile(name), "AGENTS.md.tmpl")
			require.NoError(t, err)
			assert.Equal(t, want, rules(b))
		})
	}
}
