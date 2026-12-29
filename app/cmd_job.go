package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"syscall"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/internal/clilang"
	"github.com/qq1060656096/drugox/mjob"
	"github.com/qq1060656096/drugox/mlang"
)

// jobNameSep 是完整任务名里模块名和任务名之间的分隔符：<模块名>:<任务名>。
const jobNameSep = ":"

// moduleJobs 按注册顺序收集各模块的任务，把任务名换成完整的任务名 <模块名>:<任务名>。
// a 是任务的 Run 里用的 App，执行时才初始化。模块名不重复，所以任务名只要在模块里不重复，完整的任务名就不会重复。
// 任务名不合法、Run 为 nil 或者在模块里重名时 panic，和模块命令重名一样。
func moduleJobs(modules []Module, a *App) []mjob.Job {
	var jobs []mjob.Job
	for _, m := range modules {
		if m.Jobs == nil {
			continue
		}
		seen := make(map[string]bool)
		for _, j := range m.Jobs(a) {
			if err := j.Validate(); err != nil {
				panic(fmt.Sprintf("app: module %s: %v", m.Name, err))
			}
			if seen[j.Name] {
				panic(fmt.Sprintf("app: module %s: duplicate job name %q", m.Name, j.Name))
			}
			seen[j.Name] = true
			j.Name = m.Name + jobNameSep + j.Name
			jobs = append(jobs, j)
		}
	}
	return jobs
}

// jobCommand 返回 job 命令及其子命令：list 列出任务，run 执行一次任务。jobs 的 Name 是完整的任务名。
func jobCommand(lctx context.Context, opts *Options, a *App, jobs []mjob.Job) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "job",
		Short: mlang.T(lctx, "List and run the modules' jobs"),
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: mlang.T(lctx, "List the jobs of all modules"),
		Long: mlang.T(lctx, "List the jobs that modules return from Jobs, in module registration order:\n"+
			"the full job name <module>:<job> and the description. It does not read the configuration."),
		Args: clilang.NoArgs(lctx),
		RunE: func(cmd *cobra.Command, _ []string) error {
			if len(jobs) == 0 {
				fmt.Fprintln(cmd.ErrOrStderr(), mlang.T(lctx, "no jobs registered"))
				return nil
			}
			return writeJobs(cmd.OutOrStdout(), jobs)
		},
	}, &cobra.Command{
		Use:   "run <module>:<job>",
		Short: mlang.T(lctx, "Run a job once"),
		Long: mlang.T(lctx, "Boot the application without starting HTTP, run the job once and shut down.\n"+
			"The job is named by its full name <module>:<job>, as job list shows it.\n"+
			"Use it from crontab or a Kubernetes CronJob. The exit code is non-zero if the job fails.\n"+
			"SIGINT and SIGTERM cancel the job's context; the job should return soon after."),
		Example: "  0 3 * * * cd /srv/shop && ./shop job run article:clean_drafts",
		Args:    clilang.ExactArgs(lctx, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			i := slices.IndexFunc(jobs, func(j mjob.Job) bool { return j.Name == args[0] })
			if i < 0 {
				return errors.New(mlang.T(lctx, `app: unknown job "{{.Name}}", the job name is <module>:<job>, run job list to see the jobs`,
					map[string]any{"Name": args[0]}))
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			cmd.SetContext(ctx)
			return withApp(cmd, a, *opts, initOptions{}, func() error {
				return mjob.Run(cmd.Context(), a.Log.Channel("job"), jobs[i])
			})
		},
	})
	return cmd
}

// writeJobs 把任务按注册顺序写成对齐的表格：完整的任务名和说明，没有说明时写 "-"。
func writeJobs(w io.Writer, jobs []mjob.Job) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tDESCRIPTION")
	for _, j := range jobs {
		desc := j.Description
		if desc == "" {
			desc = "-"
		}
		fmt.Fprintf(tw, "%s\t%s\n", j.Name, desc)
	}
	return tw.Flush()
}
