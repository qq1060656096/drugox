package entry

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/tenants/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/tenants/service"
)

// Command 返回 tenants 命令，运维用它登记业务库、决定哪些库收新租户：
//
//	tenants database add <name> [--accept-new-tenant]   登记配置里的一个业务库，默认不收新租户；登记过时报错，不改原来的
//	tenants database list                               列出登记过的业务库：在不在配置里、收不收新租户、已有几家租户
//	tenants database open <name>                        开始收新租户
//	tenants database close <name>                       不再收新租户，已有的租户不受影响
//
// 都打印 JSON：list 是 {"items": [...]}，其他是改完后的那个库。登记之前要先建库、写进配置、执行迁移，
// 步骤写在 config/config.yaml 的 database.business 上面。
//
// provide 在应用 Boot 后调用，返回带数据库管理器的 ctx 和服务。
// 帮助文字用 lctx 翻译，和应用自带命令的帮助同一种语言；执行时的提示语用 cmd.Context() 翻译，按 lang.default_language。
func Command(lctx context.Context, provide func(context.Context) (context.Context, *service.DatabaseService)) *cobra.Command {
	database := &cobra.Command{
		Use:   "database",
		Short: mlang.T(lctx, "Register business databases and choose which ones accept new tenants"),
	}
	database.AddCommand(
		addCommand(lctx, provide),
		listCommand(lctx, provide),
		acceptCommand("open <name>", mlang.T(lctx, "Start assigning new tenants to a business database"), true, provide),
		acceptCommand("close <name>", mlang.T(lctx, "Stop assigning new tenants to a business database; existing tenants are not affected"), false, provide),
	)

	cmd := &cobra.Command{Use: "tenants", Short: mlang.T(lctx, "Manage the business databases of tenants")}
	cmd.AddCommand(database)
	return cmd
}

// addCommand 返回 database add 子命令：登记配置里的一个业务库，打印登记后的。
func addCommand(lctx context.Context, provide func(context.Context) (context.Context, *service.DatabaseService)) *cobra.Command {
	var in service.AddDatabaseInput
	cmd := &cobra.Command{
		Use:   "add <name>",
		Short: mlang.T(lctx, "Register a business database listed in the configuration"),
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, svc := provide(cmd.Context())
			in.Name = args[0]
			out, err := svc.AddDatabase(ctx, &in)
			if err != nil {
				return cmdError(ctx, err)
			}
			return printJSON(cmd, out)
		},
	}
	cmd.Flags().BoolVar(&in.AcceptNewTenant, "accept-new-tenant", false, mlang.T(lctx, "start assigning new tenants to it right away"))
	return cmd
}

// listCommand 返回 database list 子命令：打印登记过的全部业务库。
func listCommand(lctx context.Context, provide func(context.Context) (context.Context, *service.DatabaseService)) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: mlang.T(lctx, "Print the registered business databases as JSON"),
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, svc := provide(cmd.Context())
			out, err := svc.ListDatabase(ctx)
			if err != nil {
				return cmdError(ctx, err)
			}
			return printJSON(cmd, out)
		},
	}
}

// acceptCommand 返回 database open、close 子命令：把一个登记过的业务库改成收（accept 为 true）或不收新租户，
// 打印修改后的。use 是命令的用法，short 是翻译好的说明。
func acceptCommand(use, short string, accept bool, provide func(context.Context) (context.Context, *service.DatabaseService)) *cobra.Command {
	return &cobra.Command{
		Use:   use,
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, svc := provide(cmd.Context())
			out, err := svc.SetAcceptNewTenant(ctx, &service.SetAcceptNewTenantInput{Name: args[0], AcceptNewTenant: accept})
			if err != nil {
				return cmdError(ctx, err)
			}
			return printJSON(cmd, out)
		},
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
	if nc, ok := errors.AsType[*biz.DatabaseNotConfiguredError](err); ok {
		return errors.New(mlang.T(ctx, "Business database {{.Name}} is not in the configuration, database.business has: {{.Configured}}",
			map[string]any{"Name": nc.Name, "Configured": strings.Join(nc.Configured, ", ")}))
	}
	switch {
	case errors.Is(err, biz.ErrDatabaseExists):
		return errors.New(mlang.T(ctx, "The business database is already registered, use open or close to change whether it accepts new tenants"))
	case errors.Is(err, biz.ErrDatabaseNotFound):
		return errors.New(mlang.T(ctx, "The business database is not registered, use add to register it"))
	}
	return err
}

// printJSON 把 v 编码成缩进的 JSON，写到命令的标准输出。
func printJSON(cmd *cobra.Command, v any) error {
	enc := json.NewEncoder(cmd.OutOrStdout())
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
