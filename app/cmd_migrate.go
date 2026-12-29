package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/internal/clilang"
	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mmigrate"
)

// migrateCommand 返回 migrate 命令及其子命令：status 查看迁移状态，up 执行还没执行的迁移（--dry-run 只打印要执行的）。
// 两个子命令共用 --group、--conn、--database 过滤目标库。
func migrateCommand(lctx context.Context, opts *Options) *cobra.Command {
	var f mmigrate.Filter
	cmd := &cobra.Command{
		Use:   "migrate",
		Short: mlang.T(lctx, "Run and inspect the database migrations"),
		Long: mlang.T(lctx, "Run the SQL migrations in Options.Migrations, the project's migrations directory with one subdirectory\n"+
			"per database group, on every target database of the group (see the mmigrate package).\n"+
			"Narrow the targets with --group, --conn and --database; the migrations of one module cannot be run\n"+
			"on their own: every pending migration of a target database runs in order.\n"+
			"The application is created but not booted: modules' Boot may need the tables the migrations create."),
	}
	pf := cmd.PersistentFlags()
	pf.StringVar(&f.Group, "group", "", mlang.T(lctx, "only the targets of this database group"))
	pf.StringVar(&f.Conn, "conn", "", mlang.T(lctx, "only the targets of this connection"))
	pf.StringVar(&f.Database, "database", "", mlang.T(lctx, "only this database on a shared connection"))
	cmd.AddCommand(&cobra.Command{
		Use:   "status",
		Short: mlang.T(lctx, "Show the migration status of each target database"),
		Long: mlang.T(lctx, "For each target database, show the number of the last applied migration (VERSION),\n"+
			"the largest number in the files (LATEST) and the pending numbers. It only reads the databases.\n"+
			"PENDING is mismatch when an applied migration no longer matches its file, or when the old\n"+
			"record table mmigrate_history has records missing from mmigrate_applied: migrate up refuses\n"+
			"to run on that database, and the reason is printed on stderr."),
		Args: clilang.NoArgs(lctx),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return withMigrator(lctx, cmd, opts, f, func(m *mmigrate.Migrator) error {
				statuses, err := m.Status(cmd.Context(), f)
				if err != nil {
					return err
				}
				if len(statuses) == 0 {
					fmt.Fprintln(cmd.ErrOrStderr(), mlang.T(lctx, "no matching target databases"))
					return nil
				}
				if err := writeMigrations(cmd.OutOrStdout(), statuses); err != nil {
					return err
				}
				for _, s := range statuses {
					if s.Mismatch != nil {
						fmt.Fprintln(cmd.ErrOrStderr(), s.Mismatch)
					}
				}
				return nil
			})
		},
	}, migrateUpCommand(lctx, opts, &f))
	return cmd
}

// migrateUpCommand 返回 migrate up，f 是 migrate 的 --group、--conn、--database。
func migrateUpCommand(lctx context.Context, opts *Options, f *mmigrate.Filter) *cobra.Command {
	var dryRun bool
	cmd := &cobra.Command{
		Use:   "up",
		Short: mlang.T(lctx, "Apply the pending migrations"),
		Long: mlang.T(lctx, "Apply the pending migrations on every target database, in order, and log each one\n"+
			"on the migrate channel. Migrations only go forward; to undo a change, add a new migration.\n"+
			"It stops at the first error; fix it and run again to continue from the failed migration.\n"+
			"Databases are not locked: run it from one place, such as one step of a deployment,\n"+
			"not on every replica at startup. On SIGINT or SIGTERM the running migration is finished and\n"+
			"recorded first; a second signal exits at once.\n"+
			"With --dry-run nothing is changed: the files that would be applied on each target database\n"+
			"are printed in order, and databases ahead of the files are noted on stderr."),
		Example: "  migrate up\n  migrate up --group tenant --database tenant_6\n  migrate up --dry-run",
		Args:    clilang.NoArgs(lctx),
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			context.AfterFunc(ctx, stop) // 等正在执行的迁移时再收到信号，按默认行为直接退出
			cmd.SetContext(ctx)
			return withMigrator(lctx, cmd, opts, *f, func(m *mmigrate.Migrator) error {
				if dryRun {
					return previewMigrations(lctx, cmd, m, *f)
				}
				return m.Up(cmd.Context(), *f)
			})
		},
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, mlang.T(lctx, "change nothing: print the migrations that would be applied on each target database"))
	return cmd
}

// withMigrator 用 opts.Migrations 创建 Migrator 后调用 fn。App 只创建（见 newWithoutHandlers）不 Boot，结束后用 http.shutdown_timeout 调用 Shutdown。
// 没有迁移时只提示，不读配置。提示和自己的错误信息用 lctx 翻译。
func withMigrator(lctx context.Context, cmd *cobra.Command, opts *Options, filter mmigrate.Filter, fn func(*mmigrate.Migrator) error) (err error) {
	if opts.Migrations == nil {
		fmt.Fprintln(cmd.ErrOrStderr(), mlang.T(lctx, "no migrations registered"))
		return nil
	}
	a, err := newWithoutHandlers(cmd.Context(), *opts)
	if err != nil {
		return err
	}
	defer func() {
		sctx, cancel := context.WithTimeout(context.WithoutCancel(cmd.Context()), a.http.ShutdownTimeout)
		defer cancel()
		err = errors.Join(err, a.Shutdown(sctx))
	}()
	if a.DB == nil {
		return errors.New(mlang.T(lctx, "app: migrate: the database section is not configured"))
	}
	if opts.PrepareMigrations != nil {
		if err := opts.PrepareMigrations(cmd.Context(), a, filter); err != nil {
			return err
		}
	}
	options := append([]mmigrate.Option{mmigrate.WithLogger(a.Log.Channel("migrate"))}, opts.MigrationOptions...)
	return fn(mmigrate.New(a.DB, opts.Migrations, options...))
}

// previewMigrations 实现 migrate up 的 --dry-run：用只读的 Status 算出 f 选中的每个目标库待执行的迁移，
// 按执行顺序在 stdout 打印每个目标库要执行的文件，什么都不执行，也不建记录表。没有待执行的迁移时和真的执行一样什么都不打印；
// 数据库比代码新的目标库真的执行时会跳过，在 stderr 提示；s.Mismatch 不为 nil 时和真的执行一样停下报错。
func previewMigrations(lctx context.Context, cmd *cobra.Command, m *mmigrate.Migrator, f mmigrate.Filter) error {
	statuses, err := m.Status(cmd.Context(), f)
	if err != nil {
		return err
	}
	for _, s := range statuses {
		if s.Mismatch != nil {
			return s.Mismatch
		}
		target := migrationTarget(s.Target)
		if s.Version > s.Latest {
			fmt.Fprintln(cmd.ErrOrStderr(), mlang.T(lctx, "would skip {{.Target}}: the database is ahead of the files (version {{.Version}}, latest {{.Latest}})",
				map[string]any{"Target": target, "Version": migrationNumber(s.Version), "Latest": migrationNumber(s.Latest)}))
			continue
		}
		if len(s.Pending) == 0 {
			continue
		}
		fmt.Fprintln(cmd.OutOrStdout(), mlang.FormatPlural(lctx, len(s.PendingFiles),
			"would apply {{.Count}} migration on {{.Target}}:",
			"would apply {{.Count}} migrations on {{.Target}}:", map[string]any{"Target": target}))
		for _, file := range s.PendingFiles {
			fmt.Fprintln(cmd.OutOrStdout(), "  "+file)
		}
	}
	return nil
}

// writeMigrations 把迁移状态按执行顺序写成对齐的表格：目标库 <分组>.<连接>[.<库>]、驱动、
// 执行到的序号、最大序号和待执行的序号。还没执行过的序号写 "-"，数据库比代码新时待执行一栏写 ahead of files，
// 执行过的迁移和文件对不上、早先的记录表里有没搬过来的记录时写 mismatch。
func writeMigrations(w io.Writer, statuses []mmigrate.Status) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "TARGET\tDRIVER\tVERSION\tLATEST\tPENDING")
	for _, s := range statuses {
		pending := make([]string, len(s.Pending))
		for i, v := range s.Pending {
			pending[i] = migrationNumber(v)
		}
		p := joinOrDash(pending)
		switch {
		case s.Mismatch != nil:
			p = "mismatch"
		case s.Version > s.Latest:
			p = "ahead of files"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", migrationTarget(s.Target), s.Driver, migrationNumber(s.Version), migrationNumber(s.Latest), p)
	}
	return tw.Flush()
}

// migrationTarget 把目标库写成 <分组>.<连接>[.<库>]。
func migrationTarget(t mmigrate.Target) string {
	s := t.Group + "." + t.Conn
	if t.Database != "" {
		s += "." + t.Database
	}
	return s
}

// migrationNumber 把迁移序号写成文件名里的 6 位数字，0（还没有）写 "-"。
func migrationNumber(v int) string {
	if v == 0 {
		return "-"
	}
	return fmt.Sprintf("%06d", v)
}
