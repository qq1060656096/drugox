package entry

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/apps/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/apps/service"
)

// Command 返回 apps 命令，平台用它管应用、给租户开通：
//
//	apps create <code> --name <name> [--paid] ...   新建一个草稿状态的应用
//	apps update <code> [--name ...] ...             改名字、简介、介绍、图标、顺序、收费类型，只改给了的项
//	apps list                                       列出全部应用
//	apps publish <code>                             上架
//	apps unpublish <code>                           停售：不再新开通，开通了的照常使用
//	apps disable <code>                             停用：开通了的也不能用
//	apps dependency add <code> <depends-on>         让草稿状态的应用依赖另一个
//	apps dependency remove <code> <depends-on>      去掉依赖
//	apps grant <tenant-code> <code> [--expires-at]  给租户开通应用，或者改到期时间
//
// 都打印 JSON：list 是 {"items": [...]}，grant 是开通记录，其他是改完后的应用。
//
// apps、subscriptions 在应用 Boot 后调用，返回带数据库管理器的 ctx 和服务。
// 帮助文字用 lctx 翻译，和应用自带命令的帮助同一种语言；执行时的提示语用 cmd.Context() 翻译，按 lang.default_language。
func Command(lctx context.Context, apps func(context.Context) (context.Context, *service.AppService), subscriptions func(context.Context) (context.Context, *service.SubscriptionService)) *cobra.Command {
	cmd := &cobra.Command{Use: "apps", Short: mlang.T(lctx, "Manage apps and grant them to tenants")}
	cmd.AddCommand(
		createCommand(lctx, apps),
		updateCommand(lctx, apps),
		listCommand(lctx, apps),
		statusCommand("publish <code>", mlang.T(lctx, "Put an app on sale"), biz.StatusOnSale, apps),
		statusCommand("unpublish <code>", mlang.T(lctx, "Stop selling an app; tenants that have it keep using it"), biz.StatusOffSale, apps),
		statusCommand("disable <code>", mlang.T(lctx, "Disable an app; tenants that have it can no longer use it"), biz.StatusDisabled, apps),
		dependencyCommand(lctx, apps),
		grantCommand(lctx, subscriptions),
	)
	return cmd
}

// appFlags 是 create、update 共用的几个参数。
type appFlags struct {
	name, summary, detail, icon string
	sort                        int
	paid                        bool
}

// register 在 cmd 上注册 f 里的参数。
func (f *appFlags) register(lctx context.Context, cmd *cobra.Command) {
	cmd.Flags().StringVar(&f.name, "name", "", mlang.T(lctx, "name of the app"))
	cmd.Flags().StringVar(&f.summary, "summary", "", mlang.T(lctx, "one-line summary shown in the store"))
	cmd.Flags().StringVar(&f.detail, "detail", "", mlang.T(lctx, "description shown on the detail page of the store"))
	cmd.Flags().StringVar(&f.icon, "icon", "", mlang.T(lctx, "address of the icon"))
	cmd.Flags().IntVar(&f.sort, "sort", 0, mlang.T(lctx, "position in the store, smaller first"))
	cmd.Flags().BoolVar(&f.paid, "paid", false, mlang.T(lctx, "a paid app, only the platform can grant it"))
}

// chargeType 返回 f.paid 对应的收费类型。
func (f *appFlags) chargeType() int8 {
	if f.paid {
		return biz.ChargePaid
	}
	return biz.ChargeFree
}

// createCommand 返回 create 子命令。
func createCommand(lctx context.Context, provide func(context.Context) (context.Context, *service.AppService)) *cobra.Command {
	var f appFlags
	cmd := &cobra.Command{
		Use:   "create <code>",
		Short: mlang.T(lctx, "Create an app as a draft"),
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, svc := provide(cmd.Context())
			out, err := svc.CreateApp(ctx, &service.CreateAppInput{
				Code: args[0], Name: f.name, Summary: f.summary, Detail: f.detail, Icon: f.icon, Sort: f.sort,
				ChargeType: f.chargeType(),
			})
			if err != nil {
				return cmdError(ctx, err)
			}
			return printJSON(cmd, out)
		},
	}
	f.register(lctx, cmd)
	return cmd
}

// updateCommand 返回 update 子命令：只改命令行上给了的参数。
func updateCommand(lctx context.Context, provide func(context.Context) (context.Context, *service.AppService)) *cobra.Command {
	var f appFlags
	cmd := &cobra.Command{
		Use:   "update <code>",
		Short: mlang.T(lctx, "Change the name, descriptions, position or charge type of an app"),
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, svc := provide(cmd.Context())
			in := service.UpdateAppInput{Code: args[0]}
			given := cmd.Flags().Changed
			if given("name") {
				in.Name = &f.name
			}
			if given("summary") {
				in.Summary = &f.summary
			}
			if given("detail") {
				in.Detail = &f.detail
			}
			if given("icon") {
				in.Icon = &f.icon
			}
			if given("sort") {
				in.Sort = &f.sort
			}
			if given("paid") {
				chargeType := f.chargeType()
				in.ChargeType = &chargeType
			}
			out, err := svc.UpdateApp(ctx, &in)
			if err != nil {
				return cmdError(ctx, err)
			}
			return printJSON(cmd, out)
		},
	}
	f.register(lctx, cmd)
	return cmd
}

// listCommand 返回 list 子命令：打印全部应用。
func listCommand(lctx context.Context, provide func(context.Context) (context.Context, *service.AppService)) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: mlang.T(lctx, "Print all apps as JSON"),
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, svc := provide(cmd.Context())
			out, err := svc.ListApp(ctx)
			if err != nil {
				return cmdError(ctx, err)
			}
			return printJSON(cmd, out)
		},
	}
}

// statusCommand 返回 publish、unpublish、disable 子命令：把应用改成状态 status。use 是命令的用法，short 是翻译好的说明。
func statusCommand(use, short string, status int8, provide func(context.Context) (context.Context, *service.AppService)) *cobra.Command {
	return &cobra.Command{
		Use:   use,
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, svc := provide(cmd.Context())
			out, err := svc.SetAppStatus(ctx, &service.SetAppStatusInput{Code: args[0], Status: status})
			if err != nil {
				return cmdError(ctx, err)
			}
			return printJSON(cmd, out)
		},
	}
}

// dependencyCommand 返回 dependency 子命令组：add、remove。
func dependencyCommand(lctx context.Context, provide func(context.Context) (context.Context, *service.AppService)) *cobra.Command {
	cmd := &cobra.Command{Use: "dependency", Short: mlang.T(lctx, "Change which apps a draft app depends on")}
	cmd.AddCommand(
		&cobra.Command{
			Use:   "add <code> <depends-on>",
			Short: mlang.T(lctx, "Make a draft app depend on another app"),
			Args:  cobra.ExactArgs(2),
			RunE: func(cmd *cobra.Command, args []string) error {
				ctx, svc := provide(cmd.Context())
				out, err := svc.AddDependency(ctx, &service.AddDependencyInput{Code: args[0], DependsOn: args[1]})
				if err != nil {
					return cmdError(ctx, err)
				}
				return printJSON(cmd, out)
			},
		},
		&cobra.Command{
			Use:   "remove <code> <depends-on>",
			Short: mlang.T(lctx, "Remove a dependency of a draft app"),
			Args:  cobra.ExactArgs(2),
			RunE: func(cmd *cobra.Command, args []string) error {
				ctx, svc := provide(cmd.Context())
				out, err := svc.RemoveDependency(ctx, &service.RemoveDependencyInput{Code: args[0], DependsOn: args[1]})
				if err != nil {
					return cmdError(ctx, err)
				}
				return printJSON(cmd, out)
			},
		},
	)
	return cmd
}

// grantCommand 返回 grant 子命令：给租户开通应用，或者改到期时间。
func grantCommand(lctx context.Context, provide func(context.Context) (context.Context, *service.SubscriptionService)) *cobra.Command {
	var expiresAt string
	cmd := &cobra.Command{
		Use:   "grant <tenant-code> <code>",
		Short: mlang.T(lctx, "Grant an app to a tenant, or change when it expires"),
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, svc := provide(cmd.Context())
			in := service.GrantAppInput{TenantCode: args[0], Code: args[1]}
			if expiresAt != "" {
				at, err := time.Parse(time.RFC3339, expiresAt)
				if err != nil {
					return errors.New(mlang.T(ctx, "Invalid --expires-at, use RFC 3339, e.g. 2027-01-01T00:00:00Z"))
				}
				in.ExpiresAt = &at
			}
			out, err := svc.GrantApp(ctx, &in)
			if err != nil {
				return cmdError(ctx, err)
			}
			return printJSON(cmd, out)
		},
	}
	cmd.Flags().StringVar(&expiresAt, "expires-at", "",
		mlang.T(lctx, "when it expires, in RFC 3339 such as 2027-01-01T00:00:00Z; without it, it never expires"))
	return cmd
}

// cmdErrors 是命令行里业务错误的提示语。
func cmdErrors(ctx context.Context) map[error]string {
	return map[error]string{
		biz.ErrNotFound:        mlang.T(ctx, "App not found"),
		biz.ErrCodeTaken:       mlang.T(ctx, "The app code is already taken"),
		biz.ErrDraft:           mlang.T(ctx, "The app is still a draft, publish it first"),
		biz.ErrNotDraft:        mlang.T(ctx, "Only the dependencies of a draft app can be changed"),
		biz.ErrDependencyDraft: mlang.T(ctx, "The app depends on a draft app, publish that one first"),
		biz.ErrDependencyCycle: mlang.T(ctx, "The dependency would form a cycle"),
		biz.ErrNotOnSale:       mlang.T(ctx, "The app is not on sale"),
		biz.ErrTenantNotFound:  mlang.T(ctx, "Tenant not found"),
	}
}

// cmdError 把 service 返回的错误转成命令行的错误：校验失败时是各字段的提示语，用 "; " 连接；
// 业务错误是翻译后的提示语；其他错误原样返回。
func cmdError(ctx context.Context, err error) error {
	if ve, ok := errors.AsType[*mvalid.Error](err); ok {
		msgs := make([]string, len(ve.Fields))
		for i, f := range ve.Fields {
			msgs[i] = f.Message
		}
		return errors.New(strings.Join(msgs, "; "))
	}
	if e, ok := errors.AsType[*biz.MissingDependenciesError](err); ok {
		return errors.New(mlang.T(ctx, "Grant these apps to the tenant first: {{.Apps}}",
			map[string]any{"Apps": appNames(e.Apps)}))
	}
	for target, message := range cmdErrors(ctx) {
		if errors.Is(err, target) {
			return errors.New(message)
		}
	}
	return err
}

// printJSON 把 v 编码成缩进的 JSON，写到命令的标准输出。
func printJSON(cmd *cobra.Command, v any) error {
	enc := json.NewEncoder(cmd.OutOrStdout())
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
