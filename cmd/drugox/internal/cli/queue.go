package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/internal/clilang"
	"github.com/qq1060656096/drugox/mlang"
)

// errHasQueue 表示项目已经有消息队列，queue add 只给没有队列的项目加。
var errHasQueue = errors.New("project already has a message queue")

// queueAddOptions 是 drugox queue add 的参数。
type queueAddOptions struct {
	Kind   string // 要加的队列：database 或 kafka
	DryRun bool   // --dry-run：什么都不改，打印会做的事
}

// queueCommand 返回 queue 命令，下面挂 add 子命令，version 是 drugox 自己的版本。不带子命令时打印帮助。
// 生成的应用也有 queue 命令（go run ./cmd/app queue），那是管 topic、消费组和死信的，和这个命令无关。
func queueCommand(ctx context.Context, version string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "queue",
		Short: mlang.T(ctx, "Manage the message queue of the current project"),
		Args:  clilang.NoArgs(ctx),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}
	cmd.AddCommand(queueAddCommand(ctx, version))
	return cmd
}

// queueAddCommand 返回 queue add 命令，version 是 drugox 自己的版本。
func queueAddCommand(ctx context.Context, version string) *cobra.Command {
	var opts queueAddOptions
	cmd := &cobra.Command{
		Use:   "add <database|kafka>",
		Short: mlang.T(ctx, "Add a message queue to a project generated without one"),
		Long: mlang.T(ctx, `Run it in the project root as go tool drugox queue add database (or kafka), when the project was generated
without a message queue (.drugox.yaml says queue: none) and now needs one, e.g. for
go tool drugox module new <name> --with-queue.

It makes the project what drugox new would have generated with --queue: the queue settings in
config/config.yaml, the migrations of the database queue in migrations/queue, the init and consumer targets
in the Makefile, the new variables in .env.example, the Kafka service in docker-compose.yml, the notes on
queues in AGENTS.md, README.md and docs/agent, and queue in .drugox.yaml. Modules, their migrations and the
business database are left alone.

Files you have edited keep your edits: a change is made only where the lines around it are still what
drugox generated. A change that cannot be placed is printed for you to make by hand, and running the
command again after that is safe: what is already there is not added twice.

Examples:
  go tool drugox queue add database
  go tool drugox queue add kafka --dry-run`),
		Args: clilang.ExactArgs(ctx, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Kind = args[0]
			root, err := os.Getwd()
			if err != nil {
				return err
			}
			return runQueueAdd(cmd.Context(), cmd.OutOrStdout(), root, opts, version, time.Now())
		},
	}
	cmd.Flags().BoolVar(&opts.DryRun, "dry-run", false, mlang.T(ctx, "change nothing: print the files that would be created and changed"))
	return cmd
}

// runQueueAdd 给项目根目录 root 里没有消息队列的项目加上队列 opts.Kind，做法见 planAdd。
// version 是本命令的版本，和项目依赖的 drugox 不同时拒绝；now 决定迁移文件名里的日期。
// 中途出错不回滚：.drugox.yaml 最后才改，再运行一遍时已经做过的改动不会重做。
func runQueueAdd(ctx context.Context, out io.Writer, root string, opts queueAddOptions, version string, now time.Time) error {
	kinds := queueChoices[1:]
	if !slices.Contains(kinds, opts.Kind) {
		return errors.New(mlang.T(ctx, `invalid queue "{{.Value}}", available: {{.Choices}}`,
			map[string]any{"Value": opts.Kind, "Choices": strings.Join(kinds, ", ")}))
	}
	mod, s, err := readProject(ctx, root)
	if err != nil {
		return err
	}
	if !s.hasDB() {
		return clilang.WrapError(mlang.T(ctx, "this project has no database ({{.File}} says db: none), and queue add only works in a project that has one; to use a message queue, generate a project with drugox new --profile empty --queue {{.Kind}}",
			map[string]any{"File": projectFile, "Kind": opts.Kind}), errNoDatabase)
	}
	if s.Queue != "none" {
		return clilang.WrapError(mlang.T(ctx, "this project already has a message queue ({{.File}} says queue: {{.Queue}}); queue add only adds one to a project that has none",
			map[string]any{"File": projectFile, "Queue": s.Queue}), errHasQueue)
	}
	if mod.drugox != "" && !mod.replaced && isRelease(version) && version != mod.drugox {
		return clilang.WrapError(mlang.T(ctx, "this project depends on drugox {{.Project}}, but this command is drugox {{.Version}}; run go tool drugox queue add {{.Kind}} in the project to use the project's version",
			map[string]any{"Project": mod.drugox, "Version": version, "Kind": opts.Kind}), errVersionMismatch)
	}
	pf, err := findProfile(ctx, s.Profile)
	if err != nil {
		return fmt.Errorf("%s: %w", projectFile, err)
	}

	with := s
	with.Queue = opts.Kind
	p, err := planAdd(ctx, root, mod, s, with, pf, now)
	if err != nil {
		return err
	}
	if !opts.DryRun {
		if err := p.apply(root); err != nil {
			return err
		}
	}
	printQueueAdd(ctx, out, p, opts)
	return nil
}

// printQueueAdd 把 queue add 做了什么、哪些要手工做和下一步写到 out；--dry-run 时说成会做的事，不写下一步。
func printQueueAdd(ctx context.Context, out io.Writer, p *addPlan, opts queueAddOptions) {
	vars := map[string]any{"Kind": opts.Kind, "File": projectFile}
	if opts.DryRun {
		p.print(ctx, out, mlang.T(ctx, "Would add the {{.Kind}} message queue to this project", vars),
			mlang.T(ctx, "Would create files:"), mlang.T(ctx, "Would change files:"))
		return
	}
	p.print(ctx, out, mlang.T(ctx, "Added the {{.Kind}} message queue to this project ({{.File}} now says queue: {{.Kind}})", vars),
		mlang.T(ctx, "Created files:"), mlang.T(ctx, "Changed files:"))
	p.printNextSteps(ctx, out)
	if opts.Kind == "kafka" {
		fmt.Fprintf(out, "  make up        # %s\n", mlang.T(ctx, "start {{.Services}}", map[string]any{"Services": "Kafka"}))
	}
	fmt.Fprintf(out, "  make init      # %s\n", mlang.T(ctx, "apply migrations, create topics and consumer groups; safe to repeat"))
	fmt.Fprintf(out, "  go tool drugox module new <name> --with-queue   # %s\n", mlang.T(ctx, "generate a module that sends an event and handles it"))
	fmt.Fprintf(out, "  make consumer  # %s\n", mlang.T(ctx, "in another terminal: run the consumers; make run does not consume"))
}
