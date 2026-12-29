package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"time"

	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/internal/clilang"
	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mmigrate"
	"github.com/qq1060656096/drugox/templates"
)

// 项目里迁移的位置，相对项目根目录，和 profile 的约定一致（见 templates 包文档）。
const (
	// migrationsDir 是项目的迁移目录：每个子目录是 database 配置里的一个分组，见 mmigrate 包。
	migrationsDir = "migrations"
	// migrationsEmbed 是嵌入迁移的 Go 文件，cmd/app/main.go 把它的 FS 传给 app.Options 的 Migrations。
	migrationsEmbed = "migrations/embed.go"
)

// 迁移文件名各部分的格式，和 mmigrate 一致；先在这里检查，错误信息才能翻译。
var (
	// migrationNameRe 是迁移名和分组名：小写字母、数字、下划线。
	migrationNameRe = regexp.MustCompile(`^[a-z0-9_]+$`)
	// migrationModuleRe 是文件名里的模块名：小写字母开头，小写字母、数字、下划线，最长 maxMigrationModule 个字符。
	migrationModuleRe = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	// driverNameRe 是驱动名：小写字母、数字；所有数据库通用的文件写 mmigrate.Generic（_）。
	driverNameRe = regexp.MustCompile(`^[a-z0-9]+$`)
)

// maxMigrationModule 是文件名里模块名的最大长度，和 app 的模块名一致。
const maxMigrationModule = 64

// migrateNewOptions 是 drugox migrate new 的参数。
type migrateNewOptions struct {
	Module  string   // 文件名里的模块名，只是标签
	Name    string   // 迁移名，如 add_articles_slug
	Group   string   // --group：数据库分组，即 migrations 下的子目录
	Drivers []string // --driver：每个驱动一个文件；为空时生成一个所有数据库通用的文件
	DryRun  bool     // --dry-run：不建文件，打印会建的文件名
}

// migrateCommand 返回 migrate 命令，下面挂 new 子命令。不带子命令时打印帮助。
func migrateCommand(ctx context.Context) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "migrate",
		Short: mlang.T(ctx, "Manage the database migrations of the current project"),
		Args:  clilang.NoArgs(ctx),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}
	cmd.AddCommand(migrateNewCommand(ctx))
	return cmd
}

// migrateNewCommand 返回 migrate new 命令。
func migrateNewCommand(ctx context.Context) *cobra.Command {
	var opts migrateNewOptions
	cmd := &cobra.Command{
		Use:   "new " + mlang.T(ctx, "<module> <name>"),
		Short: mlang.T(ctx, "Create migration files in the project's migrations directory"),
		Long: mlang.T(ctx, `Run it in the project root (the directory with go.mod). It creates empty migration files in
migrations/<--group>/ (by default the group that already has the module's migrations, else default), named
<number>_<date>_<name>.<module>.<driver>.sql: the number is the largest
number in the group plus 1, the date is today (local time), and the module only labels the file.

Without --driver it creates one file for every database, with _ as the driver. With --driver it creates
one file per driver sharing the number; add _ to also create a file for the other databases.

Write the SQL in the files, then run make init (or go run ./cmd/app migrate up; when BuiltinCommands in
cmd/app/main.go leaves out migrate, add -tags drugox_app_all_commands, which mounts it). Do not change
migrations that have been applied; to undo a change, create a new migration. With --dry-run nothing is
created: it prints the file names it would create.`),
		Example: `  drugox migrate new product add_products_sku
  drugox migrate new product add_products_fulltext --driver mysql --driver sqlite
  drugox migrate new audit create_audit_logs --group audit
  drugox migrate new product add_products_sku --dry-run`,
		Args: clilang.ExactArgs(ctx, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Module, opts.Name = args[0], args[1]
			root, err := os.Getwd()
			if err != nil {
				return err
			}
			return runMigrateNew(cmd.Context(), cmd.OutOrStdout(), root, opts, time.Now())
		},
	}
	f := cmd.Flags()
	f.StringVar(&opts.Group, "group", "", mlang.T(ctx, "database group of the migration, a group in the database configuration (default: the group with the module's migrations, else default)"))
	f.StringSliceVar(&opts.Drivers, "driver", nil, mlang.T(ctx, "create one file per driver, such as mysql; repeat it or separate with commas (default: one file for every database)"))
	f.BoolVar(&opts.DryRun, "dry-run", false, mlang.T(ctx, "change nothing: print the file names that would be created"))
	return cmd
}

// runMigrateNew 在项目根目录 root 的 migrations/<分组>/ 下生成迁移文件，日期是 now 的日期，提示写到 out。
// 项目没有数据库（.drugox.yaml 里 db: none）时返回包装 errNoDatabase 的错误。
func runMigrateNew(ctx context.Context, out io.Writer, root string, opts migrateNewOptions, now time.Time) error {
	if !migrationModuleRe.MatchString(opts.Module) || len(opts.Module) > maxMigrationModule {
		return errors.New(mlang.T(ctx, `invalid module "{{.Module}}": use lowercase letters, digits and underscores, starting with a letter, at most 64 characters`,
			map[string]any{"Module": opts.Module}))
	}
	if !migrationNameRe.MatchString(opts.Name) {
		return errors.New(mlang.T(ctx, `invalid migration name "{{.Name}}": use lowercase letters, digits and underscores, like add_articles_slug`,
			map[string]any{"Name": opts.Name}))
	}
	if opts.Group == "" {
		group, err := moduleGroup(root, opts.Module)
		if err != nil {
			return err
		}
		opts.Group = group
	}
	if !migrationNameRe.MatchString(opts.Group) {
		return errors.New(mlang.T(ctx, `invalid --group "{{.Group}}": use lowercase letters, digits and underscores, like default`,
			map[string]any{"Group": opts.Group}))
	}
	seen := make(map[string]bool, len(opts.Drivers))
	for _, d := range opts.Drivers {
		if d != mmigrate.Generic && !driverNameRe.MatchString(d) {
			return errors.New(mlang.T(ctx, `invalid --driver "{{.Driver}}": use lowercase letters and digits like mysql, or _ for every database`,
				map[string]any{"Driver": d}))
		}
		if seen[d] {
			return errors.New(mlang.T(ctx, `duplicate --driver "{{.Driver}}"`, map[string]any{"Driver": d}))
		}
		seen[d] = true
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); errors.Is(err, fs.ErrNotExist) {
		return clilang.WrapError(mlang.T(ctx, "go.mod not found in the current directory; run this command in the project root"), err)
	} else if err != nil {
		return err
	}
	// migrate new 不要求有 .drugox.yaml，所以只在读得出来、并且写着没有数据库时拒绝
	if s, err := readStack(ctx, root); err == nil && !s.hasDB() {
		return clilang.WrapError(mlang.T(ctx, "this project has no database ({{.File}} says db: none), so it has no migrations; to use a database, generate a project with drugox new --profile empty or another profile that has one",
			map[string]any{"File": projectFile}), errNoDatabase)
	}

	dir := filepath.Join(root, migrationsDir, opts.Group)
	if opts.DryRun {
		paths, err := mmigrate.PlanCreate(dir, opts.Module, opts.Name, now, opts.Drivers...)
		if err != nil {
			return err
		}
		fmt.Fprintln(out, mlang.T(ctx, "Would create migration files:"))
		for _, p := range paths {
			fmt.Fprintf(out, "  %s\n", relSlash(root, p))
		}
		return nil
	}
	paths, err := mmigrate.Create(dir, opts.Module, opts.Name, now, opts.Drivers...)
	if err != nil {
		return err
	}
	fmt.Fprintln(out, mlang.T(ctx, "Created migration files:"))
	for _, p := range paths {
		fmt.Fprintf(out, "  %s\n", relSlash(root, p))
	}
	fmt.Fprintf(out, "\n%s\n", mlang.T(ctx, "Next steps:"))
	fmt.Fprintf(out, "  - %s\n", mlang.T(ctx, "write the SQL in the files, ending every statement with a semicolon"))
	migrationsEmbedHint(ctx, out, root)
	fmt.Fprintf(out, "  - %s\n", mlang.T(ctx, "run make init (or {{.Command}}) to apply the migrations", map[string]any{"Command": migrateUpCommand(root)}))
	return nil
}

// migrateUpCommand 返回在项目根目录 root 执行迁移的命令：发布的程序没有 migrate 时带上挂上全部自带命令的构建标签。
func migrateUpCommand(root string) string {
	if commands, filtered := projectCommands(root); filtered && !slices.Contains(commands, "migrate") {
		return "go run -tags " + allCommandsTag + " ./cmd/app migrate up"
	}
	return "go run ./cmd/app migrate up"
}

// migrationsEmbedHint 在项目根目录 root 下没有 migrations/embed.go 时往 out 写一条下一步提示：
// 迁移要嵌入程序、传给 app.Options 的 Migrations 才会执行。
func migrationsEmbedHint(ctx context.Context, out io.Writer, root string) {
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(migrationsEmbed))); errors.Is(err, fs.ErrNotExist) {
		fmt.Fprintf(out, "  - %s\n", mlang.T(ctx, "add {{.File}} to embed the migrations (//go:embed *) and pass its FS as Migrations in app.Options in cmd/app/main.go",
			map[string]any{"File": migrationsEmbed}))
	}
}

// relSlash 返回 path 相对 root 的路径，用 / 分隔；path 都在 root 下。
func relSlash(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return filepath.ToSlash(path)
	}
	return filepath.ToSlash(rel)
}

// moduleGroup 返回项目根目录 root 里已经有模块 module 的迁移的分组：多库多租户的模块在 tenant，其他在 default。
// 都没有时返回 default；几个分组都有时优先 default，其次按名字排在前面的。
func moduleGroup(root, module string) (string, error) {
	dir := filepath.Join(root, migrationsDir)
	groups, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return templates.DefaultGroup, nil
	}
	if err != nil {
		return "", err
	}
	var found []string
	for _, g := range groups {
		if !g.IsDir() {
			continue
		}
		entries, err := os.ReadDir(filepath.Join(dir, g.Name()))
		if err != nil {
			return "", err
		}
		for _, e := range entries {
			if f, ok := mmigrate.ParseFile(e.Name()); ok && f.Module == module {
				found = append(found, g.Name())
				break
			}
		}
	}
	if len(found) == 0 || slices.Contains(found, templates.DefaultGroup) {
		return templates.DefaultGroup, nil
	}
	return found[0], nil // os.ReadDir 按名字排好序
}
