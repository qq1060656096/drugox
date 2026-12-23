package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/internal/clilang"
	"github.com/qq1060656096/drugox/mlang"
)

// errUnknownProfile 表示 --profile 的 profile 不存在。
var errUnknownProfile = errors.New("unknown profile")

// defaultProfile 是没写 --profile 时用的 profile：没有业务模块的空项目。
const defaultProfile = "hello"

// profile 是 drugox new --profile 能选的一种项目：一个可以直接运行的起点。hello 是空项目，
// 其他的带图书示例的模块，每个讲一个学习主题。drugox 只提供这几种起点，业务怎么做由项目自己决定。
// 模块在骨架的 internal/module/ 下，生成时整个复制，不做改名。
type profile struct {
	// Name 是 --profile 用的名字。
	Name string
	// Modules 是要复制的模块，也是迁移编号和在 main.go 注册的顺序：被依赖的在前。hello 没有模块。
	Modules []string
	// Register 是 main.go 里 Modules 的元素，和 Modules 一一对应。
	Register []string
	// TenantDBs 表示项目有租户库，模块每个租户一个库。只有 saas 的项目有租户库。
	TenantDBs bool
	// NeedsQueue 表示模块要用消息队列，--queue 不能是 none。
	NeedsQueue bool
	// Cache、Queue 是没指定 --cache、--queue 时用的值。
	Cache, Queue string
}

// profiles 是所有 profile：先是空项目，再按学习顺序从基础入门到多租户。
var profiles = []profile{
	{Name: defaultProfile, Cache: "none", Queue: "none"},
	{
		Name: "lite", Modules: []string{"book"}, Register: []string{"book.Module()"},
		Cache: "none", Queue: "none",
	},
	{
		Name: "queue", Modules: []string{"book", "bookimport"},
		Register:   []string{"book.Module()", "bookimport.Module()"},
		NeedsQueue: true, Cache: "none", Queue: "database",
	},
	{
		Name: "standard", Modules: []string{"book", "lending"},
		Register: []string{"book.Module()", "lending.Module()"},
		Cache:    "memory", Queue: "none",
	},
	{
		Name: "standard-queue", Modules: []string{"book", "lending", "notice"},
		Register:   []string{"book.Module()", "lending.Module(notice.ReturnHook)", "notice.Module()"},
		NeedsQueue: true, Cache: "memory", Queue: "database",
	},
	{
		Name: "saas", Modules: []string{"book", "lending", "notice"},
		Register:  []string{"book.Module()", "lending.Module(notice.ReturnHook)", "notice.Module()"},
		TenantDBs: true, NeedsQueue: true, Cache: "memory", Queue: "database",
	},
}

// title 返回 profile 是什么项目：空项目，或者示例的学习主题和业务场景，如 "Basics: book management"，用 ctx 的语言。
func (p profile) title(ctx context.Context) string {
	switch p.Name {
	case defaultProfile:
		return mlang.T(ctx, "An empty project: no business modules")
	case "lite":
		return mlang.T(ctx, "Basics: book management")
	case "queue":
		return mlang.T(ctx, "Asynchronous tasks: book management and batch import")
	case "standard":
		return mlang.T(ctx, "Transactions and concurrency: book management and lending")
	case "standard-queue":
		return mlang.T(ctx, "Reliable events: book management, lending and availability notices")
	case "saas":
		return mlang.T(ctx, "Multi-tenancy: running several libraries")
	}
	return p.Name
}

// covers 返回 profile 演示的核心能力，用 ctx 的语言；空项目是怎么加第一个模块。
func (p profile) covers(ctx context.Context) string {
	switch p.Name {
	case defaultProfile:
		return mlang.T(ctx, "add your modules with go tool drugox module new")
	case "lite":
		return mlang.T(ctx, "HTTP, CLI, CRUD and input validation")
	case "queue":
		return mlang.T(ctx, "asynchronous consumers, idempotency, retries and dead letters")
	case "standard":
		return mlang.T(ctx, "database transactions, concurrency control and cache consistency")
	case "standard-queue":
		return mlang.T(ctx, "transactional outbox, event-driven processing and failure compensation")
	case "saas":
		return mlang.T(ctx, "a database per tenant, tenant resolution and resource isolation")
	}
	return ""
}

// findProfile 返回名为 name 的 profile，name 为空时是 defaultProfile；没有时的错误里列出所有 profile。
func findProfile(ctx context.Context, name string) (profile, error) {
	if name == "" {
		name = defaultProfile
	}
	names := make([]string, len(profiles))
	for i, p := range profiles {
		if p.Name == name {
			return p, nil
		}
		names[i] = p.Name
	}
	return profile{}, clilang.WrapError(mlang.T(ctx, `unknown profile "{{.Name}}", available: {{.Available}}`,
		map[string]any{"Name": name, "Available": strings.Join(names, ", ")}), errUnknownProfile)
}

// profileCommand 返回 profile 命令，不指定子命令时默认执行 list。
func profileCommand(ctx context.Context) *cobra.Command {
	list := &cobra.Command{
		Use:   "list",
		Short: mlang.T(ctx, "List the profiles drugox new can start a project from"),
		Args:  clilang.NoArgs(ctx),
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, err := io.WriteString(cmd.OutOrStdout(), profileListing(ctx))
			return err
		},
	}
	cmd := &cobra.Command{
		Use:   "profile",
		Short: list.Short,
		Long: mlang.T(ctx, `List the profiles that drugox new --profile can start a project from. A profile is a complete project
that runs from an empty directory: hello has no business modules, and each of the others is a book example
on one topic, from the basics to multi-tenancy, and picks the capabilities it needs.
Running drugox profile without a subcommand is equivalent to drugox profile list.`),
		Args: clilang.NoArgs(ctx),
		RunE: list.RunE,
	}
	cmd.AddCommand(list)
	return cmd
}

// profileListing 返回 profile list 和 new --help 共用的 profile 列表。
func profileListing(ctx context.Context) string {
	var b strings.Builder
	fmt.Fprintln(&b, mlang.T(ctx, "Profiles (drugox new <dir> --profile <name>; the default is {{.Default}}):", map[string]any{"Default": defaultProfile}))
	for _, p := range profiles {
		fmt.Fprintf(&b, "  %-15s %s\n", p.Name, p.title(ctx))
		fmt.Fprintf(&b, "  %-15s %s\n", "", p.covers(ctx))
		fmt.Fprintf(&b, "  %-15s %s\n", "", p.defaults(ctx))
	}
	return b.String()
}

// defaults 返回 profile 的模块和默认能力，如 "modules: book, bookimport; --queue database (a queue is required)"。
func (p profile) defaults(ctx context.Context) string {
	parts := []string{mlang.T(ctx, "no modules")}
	if len(p.Modules) > 0 {
		parts[0] = mlang.T(ctx, "modules: {{.Modules}}", map[string]any{"Modules": strings.Join(p.Modules, ", ")})
	}
	if p.Cache != cacheChoices[0] {
		parts = append(parts, "--cache "+p.Cache)
	}
	if p.NeedsQueue {
		parts = append(parts, mlang.T(ctx, "--queue {{.Queue}} (a queue is required)", map[string]any{"Queue": p.Queue}))
	}
	return strings.Join(parts, "; ")
}

// resolveStack 决定新项目的运行能力：命令行指定的优先，没指定的按 profile p 补齐，
// 再没有的用默认值（sqlite、none、none）。有没有租户库只看 profile。和 profile 的要求冲突时返回错误。
func resolveStack(ctx context.Context, opts newOptions, p profile) (stack, error) {
	s := stack{DB: opts.DB, Cache: opts.Cache, Queue: opts.Queue, Profile: p.Name, TenantDBs: p.TenantDBs}
	if s.Cache == "" {
		s.Cache = p.Cache
	}
	if s.Queue == "" {
		s.Queue = p.Queue
	}
	if p.NeedsQueue && s.Queue == "none" {
		return stack{}, errors.New(mlang.T(ctx, `profile "{{.Name}}" needs a message queue; use --queue database or --queue kafka`,
			map[string]any{"Name": p.Name}))
	}
	if s.DB == "" {
		s.DB = dbChoices[0]
	}
	if s.Cache == "" {
		s.Cache = cacheChoices[0]
	}
	if s.Queue == "" {
		s.Queue = queueChoices[0]
	}
	return s, s.validate(ctx)
}
