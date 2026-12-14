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

// migrateCommand 返回 migrate 命令及其子命令：status 查看迁移状态，up 执行还没执行的迁移。
// 两个子命令共用 --group、--conn、--database 过滤目标库。
func migrateCommand(lctx context.Context, opts *Options) *cobra.Command {
	var f mmigrate.Filter
	cmd := &cobra.Command{
		Use:   "migrate",
		Short: mlang.T(lctx, "Run and inspect the database migrations"),
		Long: mlang.T(lctx, "Run the SQL migrations in Options.Migrations, the project's migrations directory with one subdirectory\n"+
			"per database group, on every target database of the group (see the mmigrate package).\n"+
			"The application is created but not booted: modules' Boot may need the tables the migrations create."),
	}
	pf := cmd.PersistentFlags()
	pf.StringVar(&f.Group, "group", "", mlang.T(lctx, "only the targets of this database group"))
	pf.StringVar(&f.Conn, "conn", "", mlang.T(lctx, "only the targets of this connection"))
	pf.StringVar(&f.Database, "database", "", mlang.T(lctx, "only this database, one of a connection's db_names"))
	cmd.AddCommand(&cobra.Command{
		Use:   "status",
		Short: mlang.T(lctx, "Show the migration status of each target database"),
		Long: mlang.T(lctx, "For each target database, show the number of the last applied migration (VERSION),\n"+
			"the largest number in the files (LATEST) and the pending numbers. It only reads the databases."),
		Args: clilang.NoArgs(lctx),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return withMigrator(lctx, cmd, opts, func(m *mmigrate.Migrator) error {
				statuses, err := m.Status(cmd.Context(), f)
				if err != nil {
					return err
				}
				if len(statuses) == 0 {
					fmt.Fprintln(cmd.ErrOrStderr(), mlang.T(lctx, "no matching target databases"))
					return nil
				}
				return writeMigrations(cmd.OutOrStdout(), statuses)
			})
		},
	}, &cobra.Command{
		Use:   "up",
		Short: mlang.T(lctx, "Apply the pending migrations"),
		Long: mlang.T(lctx, "Apply the pending migrations on every target database, in order, and log each one\n"+
			"on the migrate channel. Migrations only go forward; to undo a change, add a new migration.\n"+
			"It stops at the first error; fix it and run again to continue from the failed migration.\n"+
			"Databases are not locked: run it from one place, such as one step of a deployment,\n"+
			"not on every replica at startup. SIGINT and SIGTERM stop it between migrations."),
		Example: "  migrate up\n  migrate up --group business --database tenant_6",
		Args:    clilang.NoArgs(lctx),
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			cmd.SetContext(ctx)
			return withMigrator(lctx, cmd, opts, func(m *mmigrate.Migrator) error {
				return m.Up(cmd.Context(), f)
			})
		},
	})
	return cmd
}

// withMigrator 用 opts.Migrations 创建 Migrator 后调用 fn。App 只 New 不 Boot，结束后用 http.shutdown_timeout 调用 Shutdown。
// 没有迁移时只提示，不读配置。提示和自己的错误信息用 lctx 翻译。
func withMigrator(lctx context.Context, cmd *cobra.Command, opts *Options, fn func(*mmigrate.Migrator) error) (err error) {
	if opts.Migrations == nil {
		fmt.Fprintln(cmd.ErrOrStderr(), mlang.T(lctx, "no migrations registered"))
		return nil
	}
	a, err := New(*opts)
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
	return fn(mmigrate.New(a.DB, opts.Migrations, mmigrate.WithLogger(a.Log.Channel("migrate"))))
}

// writeMigrations 把迁移状态按执行顺序写成对齐的表格：目标库 <分组>.<连接>[.<库>]、驱动、
// 执行到的序号、最大序号和待执行的序号。还没执行过的序号写 "-"，数据库比代码新时待执行一栏写 ahead of files。
func writeMigrations(w io.Writer, statuses []mmigrate.Status) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "TARGET\tDRIVER\tVERSION\tLATEST\tPENDING")
	for _, s := range statuses {
		target := s.Target.Group + "." + s.Target.Conn
		if s.Target.Database != "" {
			target += "." + s.Target.Database
		}
		pending := make([]string, len(s.Pending))
		for i, v := range s.Pending {
			pending[i] = migrationNumber(v)
		}
		p := joinOrDash(pending)
		if s.Version > s.Latest {
			p = "ahead of files"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", target, s.Driver, migrationNumber(s.Version), migrationNumber(s.Latest), p)
	}
	return tw.Flush()
}

// migrationNumber 把迁移序号写成文件名里的 6 位数字，0（还没有）写 "-"。
func migrationNumber(v int) string {
	if v == 0 {
		return "-"
	}
	return fmt.Sprintf("%06d", v)
}
