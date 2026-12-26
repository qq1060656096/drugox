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

var (
	// errUnknownProfile 表示 --profile 的 profile 不存在。
	errUnknownProfile = errors.New("unknown profile")
	// errNoStack 表示给没有数据库、缓存和队列的 profile 写了 --db、--cache 或 --queue。
	errNoStack = errors.New("profile has no database, cache or message queue")
)

// defaultProfile 是没写 --profile 时用的 profile：没有业务模块的空项目。
const defaultProfile = "empty"

// profile 是 drugox new --profile 能选的一种项目：一个可以直接运行的起点。empty 是空项目，
// hello 是最小的项目（只有 HTTP、配置、日志、多语言），saas 是 SaaS 项目的起点（注册、登录、员工和角色、应用开通和商品），
// wecom-bot 是企业微信机器人（用本机的 agent CLI 回答），其他的带图书示例的模块，每个讲一个学习主题。
// drugox 只提供这几种起点，业务怎么做由项目自己决定。
// 每个 profile 是 templates 包 profiles/<Name>/ 下的一份完整项目，生成时整个复制；这里只记命令行要用的几项。
type profile struct {
	// Name 是 --profile 用的名字，也是 templates 包里的目录名。
	Name string
	// Modules 是项目带的模块（internal/module/ 下的目录），按注册顺序，给 profile list 显示。empty 没有模块。
	Modules []string
	// NoStack 表示项目没有数据库、缓存和消息队列：--db、--cache、--queue 都不能写，
	// .drugox.yaml 里三项都记成 none，项目里不能用 module new、migrate new。
	NoStack bool
	// NoHTTP 表示模块没有 HTTP 接口，用命令启动：生成后的“下一步”不提示 make run 监听 :8080，而是列出应用的命令。
	NoHTTP bool
	// NeedsQueue 表示模块要用消息队列，--queue 不能是 none。
	NeedsQueue bool
	// Queue 是没指定 --queue 时用的值。示例模块都不用缓存，没指定 --cache 时是 none。
	Queue string
	// NeedsEnv 表示项目有必填的环境变量（如签名密钥、机器人的 Secret），不填好 .env 就用不了：不管选了什么能力，
	// 生成后的“下一步”都提示 cp .env.example .env。
	NeedsEnv bool
}

// profiles 是所有 profile：先是空项目，再是最小的 hello，然后是图书示例，按学习顺序从基础入门到多租户，最后是
// SaaS 项目的起点 saas 和企业微信机器人 wecom-bot。
var profiles = []profile{
	{Name: defaultProfile, Queue: "none"},
	{Name: "hello", Modules: []string{"hello"}, NoStack: true, Queue: "none"},
	{Name: "lite", Modules: []string{"book"}, Queue: "none"},
	{Name: "queue", Modules: []string{"book", "bookimport"}, NeedsQueue: true, Queue: "database"},
	{Name: "standard", Modules: []string{"book", "lending"}, Queue: "none"},
	{Name: "standard-queue", Modules: []string{"book", "lending", "notice"}, NeedsQueue: true, Queue: "database"},
	{Name: "tenant-db", Modules: []string{"book", "lending", "notice"}, NeedsQueue: true, Queue: "database"},
	{Name: "saas", Modules: []string{"verification", "account", "tenants", "oauth", "roles", "employees", "apps", "goods"}, Queue: "none", NeedsEnv: true},
	{Name: "wecom-bot", Modules: []string{"bot"}, NoHTTP: true, NeedsQueue: true, Queue: "database", NeedsEnv: true},
}

// title 返回 profile 是什么项目：空项目、最小的项目、SaaS 项目的起点、企业微信机器人，或者示例的学习主题和业务场景，如 "Basics: book management"，用 ctx 的语言。
func (p profile) title(ctx context.Context) string {
	switch p.Name {
	case defaultProfile:
		return mlang.T(ctx, "An empty project: no business modules")
	case "hello":
		return mlang.T(ctx, "The smallest project: one endpoint that greets in the language of the request")
	case "lite":
		return mlang.T(ctx, "Basics: book management")
	case "queue":
		return mlang.T(ctx, "Asynchronous tasks: book management and batch import")
	case "standard":
		return mlang.T(ctx, "Transactions and concurrency: book management and lending")
	case "standard-queue":
		return mlang.T(ctx, "Reliable events: book management, lending and availability notices")
	case "tenant-db":
		return mlang.T(ctx, "Multi-tenancy: running several libraries")
	case "saas":
		return mlang.T(ctx, "SaaS starter: tenant sign-up, login, employees and roles, apps and goods")
	case "wecom-bot":
		return mlang.T(ctx, "WeCom bot: answers questions with an agent CLI on this machine")
	}
	return p.Name
}

// covers 返回 profile 演示的核心能力，用 ctx 的语言；空项目是怎么加第一个模块。
func (p profile) covers(ctx context.Context) string {
	switch p.Name {
	case defaultProfile:
		return mlang.T(ctx, "add your modules with drugox module new")
	case "hello":
		return mlang.T(ctx, "HTTP, configuration, logging and translations, without a database")
	case "lite":
		return mlang.T(ctx, "HTTP, CLI, CRUD and input validation")
	case "queue":
		return mlang.T(ctx, "asynchronous consumers, idempotency, retries and dead letters")
	case "standard":
		return mlang.T(ctx, "database transactions and concurrency control")
	case "standard-queue":
		return mlang.T(ctx, "transactional outbox, event-driven processing and failure compensation")
	case "tenant-db":
		return mlang.T(ctx, "a database per tenant, tenant resolution and resource isolation")
	case "saas":
		return mlang.T(ctx, "a shared database plus several business databases, sign-up, tokens and tenant isolation")
	case "wecom-bot":
		return mlang.T(ctx, "a WebSocket connection to WeCom, and queue consumers that run a CLI and send its answer back")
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
that runs from an empty directory: empty has no business modules, hello is the smallest project, with no
database, cache or message queue, saas is a starter for a SaaS, with tenant sign-up, login, employees and roles,
apps and goods, wecom-bot answers questions in WeCom with an agent CLI, and each of the others is a book example on one
topic, from the basics to multi-tenancy. Each profile picks the capabilities it needs.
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

// defaults 返回 profile 的模块和默认能力，如 "modules: book, bookimport; --queue database (a queue is required)"；
// 没有数据库、缓存和队列的 profile 写明不能选能力。
func (p profile) defaults(ctx context.Context) string {
	parts := []string{mlang.T(ctx, "no modules")}
	if len(p.Modules) > 0 {
		parts[0] = mlang.T(ctx, "modules: {{.Modules}}", map[string]any{"Modules": strings.Join(p.Modules, ", ")})
	}
	if p.NoStack {
		return strings.Join(append(parts, mlang.T(ctx, "takes no --db, --cache or --queue")), "; ")
	}
	if p.NeedsQueue {
		parts = append(parts, mlang.T(ctx, "--queue {{.Queue}} (a queue is required)", map[string]any{"Queue": p.Queue}))
	}
	return strings.Join(parts, "; ")
}

// resolveStack 决定新项目的运行能力：命令行指定的优先，没指定的按 profile p 补齐，
// 再没有的用默认值（sqlite、none、none）。和 profile 的要求冲突时返回错误。
// 没有数据库、缓存和队列的 profile（NoStack）三项都是 none，命令行写了其中一个就返回包装 errNoStack 的错误。
func resolveStack(ctx context.Context, opts newOptions, p profile) (stack, error) {
	if p.NoStack {
		for _, f := range []struct{ flag, value string }{{"db", opts.DB}, {"cache", opts.Cache}, {"queue", opts.Queue}} {
			if f.value != "" {
				return stack{}, clilang.WrapError(mlang.T(ctx, `profile "{{.Name}}" has no database, cache or message queue, so it cannot be used with --{{.Flag}}; to use them, start from --profile {{.Default}}`,
					map[string]any{"Name": p.Name, "Flag": f.flag, "Default": defaultProfile}), errNoStack)
			}
		}
		return stack{DB: noDB, Cache: cacheChoices[0], Queue: queueChoices[0], Profile: p.Name}, nil
	}
	s := stack{DB: opts.DB, Cache: opts.Cache, Queue: opts.Queue, Profile: p.Name}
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
