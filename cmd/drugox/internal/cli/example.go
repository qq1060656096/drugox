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

// example 是 drugox new --example 能带的一个图书示例，对应需求里的一个场景。
// 示例的模块在骨架的 internal/module/ 下，生成时整个复制，不做改名。
type example struct {
	// Name 是 --example 用的名字。
	Name string
	// Scenario 是对应的场景编号，如 S2。
	Scenario string
	// Modules 是要复制的模块，也是迁移编号和在 main.go 注册的顺序：被依赖的在前。
	Modules []string
	// Register 是 main.go 里 Modules 的元素，和 Modules 一一对应。
	Register []string
	// Tenant 是示例要求的租户方式：true 时项目每个租户一个库，false 时是单库。
	Tenant bool
	// NeedsQueue 表示示例要用消息队列，--queue 不能是 none。
	NeedsQueue bool
	// Cache、Queue 是没指定 --cache、--queue 时用的值。
	Cache, Queue string
}

// examples 是所有示例，按场景编号排列。
var examples = []example{
	{
		Name: "catalog", Scenario: "S1", Modules: []string{"book"}, Register: []string{"book.Module()"},
		Cache: "none", Queue: "none",
	},
	{
		Name: "import", Scenario: "S2", Modules: []string{"book", "bookimport"},
		Register:   []string{"book.Module()", "bookimport.Module()"},
		NeedsQueue: true, Cache: "none", Queue: "database",
	},
	{
		Name: "lending", Scenario: "S3", Modules: []string{"book", "lending"},
		Register: []string{"book.Module()", "lending.Module()"},
		Cache:    "memory", Queue: "none",
	},
	{
		Name: "notify", Scenario: "S4", Modules: []string{"book", "lending", "notice"},
		Register:   []string{"book.Module()", "lending.Module(notice.ReturnHook)", "notice.Module()"},
		NeedsQueue: true, Cache: "memory", Queue: "database",
	},
	{
		Name: "branches", Scenario: "S5", Modules: []string{"book", "lending", "notice"},
		Register: []string{"book.Module()", "lending.Module(notice.ReturnHook)", "notice.Module()"},
		Tenant:   true, NeedsQueue: true, Cache: "memory", Queue: "database",
	},
}

// description 返回示例的一句话说明，用 ctx 的语言。
func (e example) description(ctx context.Context) string {
	switch e.Name {
	case "catalog":
		return mlang.T(ctx, "Single-library catalog: register books from the command line, query, update and delete them over HTTP; ISBNs are normalized and unique")
	case "import":
		return mlang.T(ctx, "Asynchronous import: submit books in a batch, a consumer stores them; invalid ISBNs go to the dead letter queue")
	case "lending":
		return mlang.T(ctx, "Lending: readers borrow and return books; concurrent borrows of the last copy, rollback and a consistent cache")
	case "notify":
		return mlang.T(ctx, "Availability notices: subscribers are notified once when a returned book becomes available, through an outbox and a consumer")
	case "branches":
		return mlang.T(ctx, "Independent branches: lending and notices with a database per branch (tenant), isolated cache, deduplication and replay")
	}
	return e.Name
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
		Long: mlang.T(ctx, `List the book examples that drugox new --example can include. Each example covers one scenario,
runs from an empty directory and picks the capabilities it needs. Running drugox example without a
subcommand is equivalent to drugox example list.`),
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
		fmt.Fprintf(&b, "  %-9s %s %s\n", e.Name, e.Scenario, e.description(ctx))
		fmt.Fprintf(&b, "  %-9s    %s\n", "", e.defaults(ctx))
	}
	return b.String()
}

// defaults 返回示例的模块和默认能力，如 "modules: book, bookimport; --queue database (required)"。
func (e example) defaults(ctx context.Context) string {
	parts := []string{mlang.T(ctx, "modules: {{.Modules}}", map[string]any{"Modules": strings.Join(e.Modules, ", ")})}
	if e.Tenant {
		parts = append(parts, mlang.T(ctx, "--tenant (required)"))
	}
	if e.Cache != cacheChoices[0] {
		parts = append(parts, "--cache "+e.Cache)
	}
	if e.NeedsQueue {
		parts = append(parts, mlang.T(ctx, "--queue {{.Queue}} (a queue is required)", map[string]any{"Queue": e.Queue}))
	}
	return strings.Join(parts, "; ")
}

// resolveStack 决定新项目的运行能力：命令行指定的优先，没指定的按示例 ex（可以为 nil）补齐，
// 再没有的用默认值（sqlite、none、none、单库）。和示例的要求冲突时返回错误。
// tenantSet 表示命令行指定了 --tenant（包括 --tenant=false）。
func resolveStack(ctx context.Context, opts newOptions, tenantSet bool, ex *example) (stack, error) {
	s := stack{DB: opts.DB, Cache: opts.Cache, Queue: opts.Queue, Tenant: opts.Tenant}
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
			s.Tenant = ex.Tenant
		case s.Tenant && !ex.Tenant:
			return stack{}, errors.New(mlang.T(ctx, "example {{.Name}} uses a single business database; remove --tenant, or use --example branches for a database per tenant",
				map[string]any{"Name": ex.Name}))
		case !s.Tenant && ex.Tenant:
			return stack{}, errors.New(mlang.T(ctx, "example {{.Name}} needs a database per tenant; remove --tenant=false",
				map[string]any{"Name": ex.Name}))
		}
		if ex.NeedsQueue && s.Queue == "none" {
			return stack{}, errors.New(mlang.T(ctx, "example {{.Name}} needs a message queue; use --queue database or --queue kafka",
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
