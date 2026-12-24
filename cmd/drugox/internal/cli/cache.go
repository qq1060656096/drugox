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

// errHasCache 表示项目已经有缓存，cache add 只给没有缓存的项目加。
var errHasCache = errors.New("project already has a cache")

// cacheAddOptions 是 drugox cache add 的参数。
type cacheAddOptions struct {
	Kind   string // 要加的缓存：memory 或 redis
	DryRun bool   // --dry-run：什么都不改，打印会做的事
}

// cacheCommand 返回 cache 命令，下面挂 add 子命令，version 是 drugox 自己的版本。不带子命令时打印帮助。
func cacheCommand(ctx context.Context, version string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "cache",
		Short: mlang.T(ctx, "Manage the cache of the current project"),
		Args:  clilang.NoArgs(ctx),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}
	cmd.AddCommand(cacheAddCommand(ctx, version))
	return cmd
}

// cacheAddCommand 返回 cache add 命令，version 是 drugox 自己的版本。
func cacheAddCommand(ctx context.Context, version string) *cobra.Command {
	var opts cacheAddOptions
	cmd := &cobra.Command{
		Use:   "add <memory|redis>",
		Short: mlang.T(ctx, "Add a cache to a project generated without one"),
		Long: mlang.T(ctx, `Run it in the project root as go tool drugox cache add memory (or redis), when the project was generated
without a cache (.drugox.yaml says cache: none) and a module now needs one. memory keeps the entries in the
process; redis shares them between instances.

It makes the project what drugox new would have generated with --cache: the driver of the cache bin default
in config/config.yaml and cache in .drugox.yaml; for redis also the redis section of config/config.yaml, the
Redis variables in .env.example, the Redis service in docker-compose.yml and the up and down targets in the
Makefile; and the notes in AGENTS.md and README.md. No module is changed: the module that needs the cache
uses it in its data package, see AGENTS.md.

Files you have edited keep your edits: a change is made only where the lines around it are still what
drugox generated. A change that cannot be placed is printed for you to make by hand, and running the
command again after that is safe: what is already there is not added twice.

Examples:
  go tool drugox cache add memory
  go tool drugox cache add redis --dry-run`),
		Args: clilang.ExactArgs(ctx, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Kind = args[0]
			root, err := os.Getwd()
			if err != nil {
				return err
			}
			return runCacheAdd(cmd.Context(), cmd.OutOrStdout(), root, opts, version, time.Now())
		},
	}
	cmd.Flags().BoolVar(&opts.DryRun, "dry-run", false, mlang.T(ctx, "change nothing: print the files that would be created and changed"))
	return cmd
}

// runCacheAdd 给项目根目录 root 里没有缓存的项目加上缓存 opts.Kind，做法见 planAdd。有没有缓存看 .drugox.yaml 的
// cache：是 none（或者没写）才加。只补项目的缓存能力（配置、环境变量、开发用的 Redis、说明），不改模块：
// 缓存是模块 data 包自己的事。version 是本命令的版本，和项目依赖的 drugox 不同时拒绝；now 只是传给 planAdd。
// 中途出错不回滚：.drugox.yaml 最后才改，再运行一遍时已经做过的改动不会重做。
func runCacheAdd(ctx context.Context, out io.Writer, root string, opts cacheAddOptions, version string, now time.Time) error {
	kinds := cacheChoices[1:]
	if !slices.Contains(kinds, opts.Kind) {
		return errors.New(mlang.T(ctx, `invalid cache "{{.Value}}", available: {{.Choices}}`,
			map[string]any{"Value": opts.Kind, "Choices": strings.Join(kinds, ", ")}))
	}
	mod, s, err := readProject(ctx, root)
	if err != nil {
		return err
	}
	if !s.hasDB() {
		return clilang.WrapError(mlang.T(ctx, "this project has no database ({{.File}} says db: none), and cache add only works in a project that has one; to use a cache, generate a project with drugox new --profile empty --cache {{.Kind}}",
			map[string]any{"File": projectFile, "Kind": opts.Kind}), errNoDatabase)
	}
	if s.Cache != "none" {
		return clilang.WrapError(mlang.T(ctx, "this project already has a cache ({{.File}} says cache: {{.Cache}}); cache add only adds one to a project that has none",
			map[string]any{"File": projectFile, "Cache": s.Cache}), errHasCache)
	}
	if mod.drugox != "" && !mod.replaced && isRelease(version) && version != mod.drugox {
		return clilang.WrapError(mlang.T(ctx, "this project depends on drugox {{.Project}}, but this command is drugox {{.Version}}; run go tool drugox cache add {{.Kind}} in the project to use the project's version",
			map[string]any{"Project": mod.drugox, "Version": version, "Kind": opts.Kind}), errVersionMismatch)
	}
	pf, err := findProfile(ctx, s.Profile)
	if err != nil {
		return fmt.Errorf("%s: %w", projectFile, err)
	}

	with := s
	with.Cache = opts.Kind
	p, err := planAdd(ctx, root, mod, s, with, pf, now)
	if err != nil {
		return err
	}
	if !opts.DryRun {
		if err := p.apply(root); err != nil {
			return err
		}
	}
	printCacheAdd(ctx, out, p, opts)
	return nil
}

// printCacheAdd 把 cache add 做了什么、哪些要手工做和下一步写到 out；--dry-run 时说成会做的事，不写下一步。
func printCacheAdd(ctx context.Context, out io.Writer, p *addPlan, opts cacheAddOptions) {
	vars := map[string]any{"Kind": opts.Kind, "File": projectFile}
	if opts.DryRun {
		p.print(ctx, out, mlang.T(ctx, "Would add the {{.Kind}} cache to this project", vars),
			mlang.T(ctx, "Would create files:"), mlang.T(ctx, "Would change files:"))
		return
	}
	p.print(ctx, out, mlang.T(ctx, "Added the {{.Kind}} cache to this project ({{.File}} now says cache: {{.Kind}})", vars),
		mlang.T(ctx, "Created files:"), mlang.T(ctx, "Changed files:"))
	p.printNextSteps(ctx, out)
	if opts.Kind == "redis" {
		fmt.Fprintf(out, "  make up        # %s\n", mlang.T(ctx, "start {{.Services}}", map[string]any{"Services": "Redis"}))
	}
	fmt.Fprintf(out, "  %s\n", mlang.T(ctx, `no module was changed: the module that needs the cache takes a.Cache.Bin("default") in its data package, see AGENTS.md`))
}
