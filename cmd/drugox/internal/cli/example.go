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

// errUnknownExample 表示 --example 的示例不存在。
var errUnknownExample = errors.New("unknown example")

// example 是 drugox new --example 能带的一个图书示例，每个示例讲一个学习主题。
// 示例的模块在骨架的 internal/module/ 下，生成时整个复制，不做改名。
type example struct {
	// Name 是 --example 用的名字。
	Name string
	// Modules 是要复制的模块，也是迁移编号和在 main.go 注册的顺序：被依赖的在前。
	Modules []string
	// Register 是 main.go 里 Modules 的元素，和 Modules 一一对应。
	Register []string
	// TenantDBs 表示示例要求项目有租户库：true 时示例的模块每个租户一个库，false 时项目不能有租户库。
	TenantDBs bool
	// NeedsQueue 表示示例要用消息队列，--queue 不能是 none。
	NeedsQueue bool
	// NeedsKafka 表示示例消费已有的 Kafka，--queue 只能是 kafka。
	NeedsKafka bool
	// Cache、Queue 是没指定 --cache、--queue 时用的值。
	Cache, Queue string
}

// examples 是所有示例，按学习顺序排列：从基础入门到多租户，最后是接入老系统。
var examples = []example{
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
		Name: "plus", Modules: []string{"book", "lending", "notice"},
		Register:   []string{"book.Module()", "lending.Module(notice.ReturnHook)", "notice.Module()"},
		NeedsQueue: true, Cache: "memory", Queue: "database",
	},
	{
		Name: "saas", Modules: []string{"book", "lending", "notice"},
		Register:  []string{"book.Module()", "lending.Module(notice.ReturnHook)", "notice.Module()"},
		TenantDBs: true, NeedsQueue: true, Cache: "memory", Queue: "database",
	},
	{
		Name: "legacy", Modules: []string{"legacy", "loanpoints"},
		Register:   []string{"legacy.Module()", "loanpoints.Module()"},
		NeedsQueue: true, NeedsKafka: true, Cache: "none", Queue: "kafka",
	},
}

// title 返回示例的学习主题和业务场景，如 "Basics: book management"，用 ctx 的语言。
func (e example) title(ctx context.Context) string {
	switch e.Name {
	case "lite":
		return mlang.T(ctx, "Basics: book management")
	case "queue":
		return mlang.T(ctx, "Asynchronous tasks: book management and batch import")
	case "standard":
		return mlang.T(ctx, "Transactions and concurrency: book management and lending")
	case "plus":
		return mlang.T(ctx, "Reliable events: book management, lending and availability notices")
	case "saas":
		return mlang.T(ctx, "Multi-tenancy: running several libraries")
	case "legacy":
		return mlang.T(ctx, "Legacy systems: reward points for returned loans")
	}
	return e.Name
}

// covers 返回示例演示的核心能力，用 ctx 的语言。
func (e example) covers(ctx context.Context) string {
	switch e.Name {
	case "lite":
		return mlang.T(ctx, "HTTP, CLI, CRUD and input validation")
	case "queue":
		return mlang.T(ctx, "asynchronous consumers, idempotency, retries and dead letters")
	case "standard":
		return mlang.T(ctx, "database transactions, concurrency control and cache consistency")
	case "plus":
		return mlang.T(ctx, "transactional outbox, event-driven processing and failure compensation")
	case "saas":
		return mlang.T(ctx, "a database per tenant, tenant resolution and resource isolation")
	case "legacy":
		return mlang.T(ctx, "consuming an existing Kafka topic, calling an internal HTTP API, retries and replaying dead letters")
	}
	return ""
}

// findExample 返回名为 name 的示例；没有时的错误里列出所有示例。
func findExample(ctx context.Context, name string) (example, error) {
	names := make([]string, len(examples))
	for i, e := range examples {
		if e.Name == name {
			return e, nil
		}
		names[i] = e.Name
	}
	return example{}, clilang.WrapError(mlang.T(ctx, `unknown example "{{.Name}}", available: {{.Available}}`,
		map[string]any{"Name": name, "Available": strings.Join(names, ", ")}), errUnknownExample)
}

// exampleCommand 返回 example 命令，不指定子命令时默认执行 list。
func exampleCommand(ctx context.Context) *cobra.Command {
	list := &cobra.Command{
		Use:   "list",
		Short: mlang.T(ctx, "List the book examples drugox new can include"),
		Args:  clilang.NoArgs(ctx),
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, err := io.WriteString(cmd.OutOrStdout(), exampleListing(ctx))
			return err
		},
	}
	cmd := &cobra.Command{
		Use:   "example",
		Short: list.Short,
		Long: mlang.T(ctx, `List the book examples that drugox new --example can include. Each example covers one topic,
from the basics to multi-tenancy and legacy systems, runs from an empty directory and picks the
capabilities it needs.
Running drugox example without a subcommand is equivalent to drugox example list.`),
		Args: clilang.NoArgs(ctx),
		RunE: list.RunE,
	}
	cmd.AddCommand(list)
	return cmd
}

// exampleListing 返回 example list 和 new --help 共用的示例列表。
func exampleListing(ctx context.Context) string {
	var b strings.Builder
	fmt.Fprintln(&b, mlang.T(ctx, "Examples (drugox new <dir> --example <name>):"))
	for _, e := range examples {
		fmt.Fprintf(&b, "  %-9s %s\n", e.Name, e.title(ctx))
		fmt.Fprintf(&b, "  %-9s %s\n", "", e.covers(ctx))
		fmt.Fprintf(&b, "  %-9s %s\n", "", e.defaults(ctx))
	}
	return b.String()
}

// defaults 返回示例的模块和默认能力，如 "modules: book, bookimport; --queue database (required)"。
func (e example) defaults(ctx context.Context) string {
	parts := []string{mlang.T(ctx, "modules: {{.Modules}}", map[string]any{"Modules": strings.Join(e.Modules, ", ")})}
	if e.TenantDBs {
		parts = append(parts, mlang.T(ctx, "--tenant-dbs (required)"))
	}
	if e.Cache != cacheChoices[0] {
		parts = append(parts, "--cache "+e.Cache)
	}
	if e.NeedsKafka {
		parts = append(parts, mlang.T(ctx, "--queue kafka (required)"))
	} else if e.NeedsQueue {
		parts = append(parts, mlang.T(ctx, "--queue {{.Queue}} (a queue is required)", map[string]any{"Queue": e.Queue}))
	}
	return strings.Join(parts, "; ")
}

// resolveStack 决定新项目的运行能力：命令行指定的优先，没指定的按示例 ex（可以为 nil）补齐，
// 再没有的用默认值（sqlite、none、none、没有租户库）。和示例的要求冲突时返回错误。
// tenantSet 表示命令行指定了 --tenant-dbs（包括 --tenant-dbs=false）。
func resolveStack(ctx context.Context, opts newOptions, tenantSet bool, ex *example) (stack, error) {
	s := stack{DB: opts.DB, Cache: opts.Cache, Queue: opts.Queue, TenantDBs: opts.TenantDBs}
	if ex != nil {
		s.Example = ex.Name
		if s.Cache == "" {
			s.Cache = ex.Cache
		}
		if s.Queue == "" {
			s.Queue = ex.Queue
		}
		switch {
		case !tenantSet:
			s.TenantDBs = ex.TenantDBs
		case s.TenantDBs && !ex.TenantDBs:
			return stack{}, errors.New(mlang.T(ctx, `example "{{.Name}}" has no tenant databases; remove --tenant-dbs, or use --example saas for a database per tenant`,
				map[string]any{"Name": ex.Name}))
		case !s.TenantDBs && ex.TenantDBs:
			return stack{}, errors.New(mlang.T(ctx, `example "{{.Name}}" needs a database per tenant; remove --tenant-dbs=false`,
				map[string]any{"Name": ex.Name}))
		}
		if ex.NeedsKafka && s.Queue != "kafka" {
			return stack{}, errors.New(mlang.T(ctx, `example "{{.Name}}" consumes an existing Kafka topic; use --queue kafka`,
				map[string]any{"Name": ex.Name}))
		}
		if ex.NeedsQueue && s.Queue == "none" {
			return stack{}, errors.New(mlang.T(ctx, `example "{{.Name}}" needs a message queue; use --queue database or --queue kafka`,
				map[string]any{"Name": ex.Name}))
		}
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
