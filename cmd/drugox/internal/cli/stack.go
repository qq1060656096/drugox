package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/viper"

	"github.com/qq1060656096/drugox/internal/clilang"
	"github.com/qq1060656096/drugox/mlang"
)

// projectFile 是 drugox new 写在新项目根目录的文件，记录项目的运行能力，
// drugox module new 按它选迁移文件、检查配置。随项目一起提交。
const projectFile = ".drugox.yaml"

// 运行能力的取值，第一个是默认值。
var (
	dbChoices    = []string{"sqlite", "mysql", "postgres", "sqlserver", "oracle"}
	cacheChoices = []string{"none", "memory", "redis"}
	queueChoices = []string{"none", "database", "kafka"}
)

// noDB 是没有数据库的项目在 .drugox.yaml 里 db 的值，只有不带数据库的 profile（hello、wecom-bot）会写它；--db 不能选它。
const noDB = "none"

var (
	// errNoProjectFile 表示项目根目录没有 .drugox.yaml。
	errNoProjectFile = errors.New("project file not found")
	// errNoDatabase 表示项目没有数据库（.drugox.yaml 里 db: none），不能生成模块和迁移。
	errNoDatabase = errors.New("project has no database")
)

// stack 是项目的运行能力，drugox new 时确定，写进 .drugox.yaml。
type stack struct {
	// DB 是业务库的数据库：sqlite、mysql、postgres、sqlserver 或 oracle，同 mdb 的驱动名；
	// 没有数据库的项目是 noDB，这时 Cache、Queue 也是 none，见 hasDB。
	DB string `mapstructure:"db"`
	// Cache 是缓存 bin default 的驱动：none（不缓存）、memory 或 redis。
	Cache string `mapstructure:"cache"`
	// Queue 是消息队列：none、database（消息存在数据库里）或 kafka。
	Queue string `mapstructure:"queue"`
	// Profile 是生成时用的 profile 的名字，cache add、queue add 按它把项目再生成一遍，算出要补什么。
	Profile string `mapstructure:"profile"`
}

// hasDB 报告项目有没有数据库：用不带数据库的 profile（hello、wecom-bot）生成的项目没有，
// 它也没有缓存、队列和迁移，module new、migrate new 不能在里面用。
func (s stack) hasDB() bool { return s.DB != noDB }

// validate 检查各项的取值，错误信息说明可选的值。--db 不能是 noDB：没有数据库的项目只能从不带数据库的 profile 生成。
func (s stack) validate(ctx context.Context) error {
	check := func(flag, value string, choices []string) error {
		if slices.Contains(choices, value) {
			return nil
		}
		return errors.New(mlang.T(ctx, `invalid --{{.Flag}} "{{.Value}}", available: {{.Choices}}`,
			map[string]any{"Flag": flag, "Value": value, "Choices": strings.Join(choices, ", ")}))
	}
	return errors.Join(check("db", s.DB, dbChoices), check("cache", s.Cache, cacheChoices), check("queue", s.Queue, queueChoices))
}

// dbTags 是 profile 和模块样板里选数据库的构建标签，每种数据库（SQLite 除外）一个，见 templates 包文档。
var dbTags = map[string]string{
	"mysql":     "drugox_mysql",
	"postgres":  "drugox_postgres",
	"sqlserver": "drugox_sqlserver",
	"oracle":    "drugox_oracle",
}

// dbNames 是各种数据库给人看的名字，也是 docker compose 里服务的说明。
var dbNames = map[string]string{
	"sqlite":    "SQLite",
	"mysql":     "MySQL",
	"postgres":  "PostgreSQL",
	"sqlserver": "SQL Server",
	"oracle":    "Oracle",
}

// tags 返回 profile 和模块样板里 Go 文件的构建标签在这个项目里的取值，见 templates 包文档。
func (s stack) tags() map[string]bool {
	tags := make(map[string]bool, len(dbTags))
	for db, tag := range dbTags {
		tags[tag] = s.DB == db
	}
	return tags
}

// services 返回项目在开发时要启动的服务（docker compose 里的），不需要服务时为空。
func (s stack) services() []string {
	var list []string
	if s.hasDB() && s.DB != "sqlite" {
		list = append(list, dbNames[s.DB])
	}
	if s.Cache == "redis" {
		list = append(list, "Redis")
	}
	if s.Queue == "kafka" {
		list = append(list, "Kafka")
	}
	return list
}

// testDSNEnv 返回项目的数据层测试连数据库用的环境变量名（见项目的 idbtest 包），SQLite 不用、没有数据库时为空。
func (s stack) testDSNEnv() string {
	if s.DB == "sqlite" || !s.hasDB() {
		return ""
	}
	return "IDB_TEST_" + strings.ToUpper(s.DB) + "_DSN"
}

// tenantSchemas 表示租户库是 schema 而不是独立的库：PostgreSQL、Oracle 不能在一个连接上换库，mdb 用 schema 代替。
func (s stack) tenantSchemas() bool {
	return s.DB == "postgres" || s.DB == "oracle"
}

// marshal 返回写进 .drugox.yaml 的内容。
func (s stack) marshal() []byte {
	var b bytes.Buffer
	if s.hasDB() {
		b.WriteString("# drugox new 生成项目时写入，go tool drugox module new 读取，随项目提交。\n")
		b.WriteString("# db 决定新模块的迁移文件：改了 config/config.yaml 里业务库的数据库种类时同步修改。\n")
		b.WriteString("# queue 是 none 时 module new 的 --with-queue、--consume 不能用：要加消息队列时执行 go tool drugox queue add database（或 kafka），它会改这里。\n")
		b.WriteString("# cache 是 none 时要加缓存：执行 go tool drugox cache add memory（或 redis），它会改这里；别的命令不看 cache。\n")
		b.WriteString("# profile 记的是项目从哪个 profile 生成，cache add、queue add 按它补文件，不要改。\n")
	} else {
		b.WriteString("# drugox new 生成项目时写入，随项目提交。\n")
		b.WriteString("# db: none 表示这个项目没有数据库，也没有缓存和队列：drugox module new、drugox migrate new 不能在这里用。\n")
		b.WriteString("# 要加带数据库的业务模块，用 drugox new --profile empty 或别的 profile 生成项目。\n")
	}
	fmt.Fprintf(&b, "db: %s\ncache: %s\nqueue: %s\nprofile: %s\n", s.DB, s.Cache, s.Queue, s.Profile)
	return b.Bytes()
}

// readStack 读项目根目录 root 下的 .drugox.yaml。文件不存在时返回包装 errNoProjectFile 的错误。
// 不认识的字段忽略；cache、queue 没写时按 none 处理，db 必须写。v0.3.0 及更早的项目只记了 profile、没有 db，
// 这时提示去看升级指南，而不只是报 db 不合法。db: none 是没有数据库的项目，照常返回，由调用方按 hasDB 拒绝。
func readStack(ctx context.Context, root string) (stack, error) {
	data, err := os.ReadFile(filepath.Join(root, projectFile))
	if errors.Is(err, fs.ErrNotExist) {
		return stack{}, clilang.WrapError(mlang.T(ctx, "{{.File}} not found in the project root; run this command in the root of a project generated by drugox new, or write {{.File}} with db: sqlite, mysql, postgres, sqlserver or oracle",
			map[string]any{"File": projectFile}), errNoProjectFile)
	}
	if err != nil {
		return stack{}, err
	}
	v := viper.New()
	v.SetConfigType("yaml")
	var s stack
	if err := v.ReadConfig(bytes.NewReader(data)); err != nil {
		return stack{}, fmt.Errorf("%s: %w", projectFile, err)
	}
	if err := v.Unmarshal(&s); err != nil {
		return stack{}, fmt.Errorf("%s: %w", projectFile, err)
	}
	if s.Cache == "" {
		s.Cache = cacheChoices[0]
	}
	if s.Queue == "" {
		s.Queue = queueChoices[0]
	}
	if s.DB == "" && v.IsSet("profile") {
		return stack{}, errors.New(mlang.T(ctx, `{{.File}} has profile: {{.Profile}}, so the project was generated by drugox v0.3.0 or earlier; module new needs db in {{.File}}, and the project layout has changed since then: see docs/guides/upgrade.md in the drugox repository to upgrade the project`,
			map[string]any{"File": projectFile, "Profile": v.GetString("profile")}))
	}
	if s.hasDB() && !slices.Contains(dbChoices, s.DB) {
		return stack{}, errors.New(mlang.T(ctx, `{{.File}}: invalid db "{{.Value}}", available: {{.Choices}}`,
			map[string]any{"File": projectFile, "Value": s.DB, "Choices": strings.Join(dbChoices, ", ")}))
	}
	return s, nil
}
