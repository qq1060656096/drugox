package entry

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mtenant"
	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/profiles/saas/internal/infra/tenantdb"
	"github.com/qq1060656096/drugox/profiles/saas/internal/module/article/biz"
	"github.com/qq1060656096/drugox/profiles/saas/internal/module/article/service"
)

// Command 返回文章的命令行入口，在模块的 Commands 里注册。命令名是模块名，drugox module new 会一起替换：
//
//	article get <id> --tenant <租户 ID>                                                    打印一篇文章（JSON）
//	article create --tenant <租户 ID> --title <title> [--body <body>] [--status <status>]  新建文章，打印新文章（JSON）
//
// 命令行不经过租户中间件，租户 ID 用 --tenant 指定，放进 ctx 后和 HTTP 请求一样在这个租户的库上执行。
// 构造命令时应用还没有 Boot、ArticleService 还没创建，所以传入取 service 的函数 svc，执行命令时再调用。
// 输入走和 HTTP 接口相同的 service 方法，校验规则也相同。出错时返回给 app.Main 打印到标准错误、退出码 1，
// 提示语按 lang.default_language 翻译（app 执行模块命令时把翻译器放进了 cmd.Context()）。
func Command(svc func() *service.ArticleService) *cobra.Command {
	var tenant string
	cmd := &cobra.Command{
		Use:   "article",
		Short: "Get and create records of this module",
	}
	cmd.PersistentFlags().StringVar(&tenant, "tenant", "", "tenant ID, required")
	cmd.AddCommand(getCommand(svc, &tenant), createCommand(svc, &tenant))
	return cmd
}

// tenantContext 把 --tenant 的租户 ID 放进 ctx；没有指定或不合规时返回提示。
// 不用 PersistentPreRunE：执行到 RunE 时 app 才把翻译器放进 ctx，在这里提示语才能翻译。
func tenantContext(ctx context.Context, id string) (context.Context, error) {
	if !mtenant.ValidID(id) {
		return nil, errors.New(mlang.T(ctx, "Invalid or missing tenant"))
	}
	return mtenant.WithID(ctx, id), nil
}

// getCommand 返回 get 子命令：按 ID 取一篇文章，打印成 JSON。tenant 指向 --tenant 的值。
func getCommand(svc func() *service.ArticleService, tenant *string) *cobra.Command {
	return &cobra.Command{
		Use:   "get <id>",
		Short: "Print a record as JSON",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, err := tenantContext(cmd.Context(), *tenant)
			if err != nil {
				return err
			}
			id, err := strconv.ParseUint(args[0], 10, 64)
			if err != nil || id == 0 {
				return errors.New(mlang.T(ctx, "Invalid ID"))
			}
			out, err := svc().Get(ctx, id)
			if err != nil {
				return cmdError(ctx, err)
			}
			return printJSON(cmd, out)
		},
	}
}

// createCommand 返回 create 子命令：用 flag 新建文章，打印新文章。--title 必填由 service 校验，
// 不用 cobra 的 MarkFlagRequired，和 HTTP 接口得到同样的提示语。tenant 指向 --tenant 的值。
func createCommand(svc func() *service.ArticleService, tenant *string) *cobra.Command {
	var in service.CreateInput
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a record and print it as JSON",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, err := tenantContext(cmd.Context(), *tenant)
			if err != nil {
				return err
			}
			out, err := svc().Create(ctx, in)
			if err != nil {
				return cmdError(ctx, err)
			}
			return printJSON(cmd, out)
		},
	}
	f := cmd.Flags()
	f.StringVar(&in.Title, "title", "", "title, required, at most 200 characters")
	f.StringVar(&in.Body, "body", "", "body, at most 20000 characters")
	f.StringVar(&in.Status, "status", "", "status: draft or published (default draft)")
	return cmd
}

// cmdError 把 service 返回的错误转成命令行的错误：校验失败时是各字段的提示语，用 "; " 连接；
// 文章不存在时是 "Record not found"；租户不存在时是 "Unknown tenant"；其他错误原样返回。
func cmdError(ctx context.Context, err error) error {
	var ve *mvalid.Error
	switch {
	case errors.As(err, &ve):
		msgs := make([]string, len(ve.Fields))
		for i, f := range ve.Fields {
			msgs[i] = f.Message
		}
		return errors.New(strings.Join(msgs, "; "))
	case errors.Is(err, biz.ErrNotFound):
		return errors.New(mlang.T(ctx, "Record not found"))
	case errors.Is(err, tenantdb.ErrUnknownTenant):
		return errors.New(mlang.T(ctx, "Unknown tenant"))
	}
	return err
}

// printJSON 把 v 编码成缩进的 JSON，写到命令的标准输出。
func printJSON(cmd *cobra.Command, v any) error {
	enc := json.NewEncoder(cmd.OutOrStdout())
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
