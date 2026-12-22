//drugox:file crud

package entry

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/templates/project/internal/infra/bizdb"
	"github.com/qq1060656096/drugox/templates/project/internal/module/product/biz"
	"github.com/qq1060656096/drugox/templates/project/internal/module/product/service"
)

// Command 返回本模块的命令行入口，在模块的 Commands 里注册。命令名是模块名：
//
//	product create --name <name> [--description <text>] [--status active|inactive]   新建，打印新记录（JSON）
//	product get <id>                                                                 打印一条记录（JSON）
//	product list [--page 1] [--size 20]                                              打印一页记录（JSON）
//
// 分租户时模块在 module.go 里用 bizdb.Flags 给它加上 --tenant-id <租户 ID>，各子命令用 bizdb.CommandContext 把租户放进 ctx。
// 构造命令时应用还没有 Boot、ProductService 还没创建，所以传入取 service 的函数 svc，执行命令时再调用。
// 请求走和 HTTP 接口相同的 service 方法，校验规则也相同。出错时返回给 app.Main 打印到标准错误、退出码 1，
// 提示语按 lang.default_language 翻译（app 执行模块命令时把翻译器放进了 cmd.Context()）。
// 帮助文字用 lctx 翻译，和应用自带命令的帮助同一种语言（见 app.Module 的 Commands），lang extract 会提取它们。
func Command(lctx context.Context, svc func() *service.ProductService) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "product",
		Short: mlang.T(lctx, "Create, get and list records of this module"),
	}
	cmd.AddCommand(createCommand(lctx, svc), getCommand(lctx, svc), listCommand(lctx, svc))
	return cmd
}

// createCommand 返回 create 子命令：用 flag 新建记录，打印新记录。--name 必填由 service 校验，
// 不用 cobra 的 MarkFlagRequired，和 HTTP 接口得到同样的提示语。
func createCommand(lctx context.Context, svc func() *service.ProductService) *cobra.Command {
	var req service.CreateProductRequest
	cmd := &cobra.Command{
		Use:   "create",
		Short: mlang.T(lctx, "Create a record and print it as JSON"),
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, err := bizdb.CommandContext(cmd)
			if err != nil {
				return err
			}
			reply, err := svc().CreateProduct(ctx, &req)
			if err != nil {
				return cmdError(ctx, err)
			}
			return printJSON(cmd, reply)
		},
	}
	f := cmd.Flags()
	f.StringVar(&req.Name, "name", "", mlang.T(lctx, "name, required, at most 100 characters"))
	f.StringVar(&req.Description, "description", "", mlang.T(lctx, "description, at most 2000 characters"))
	f.StringVar(&req.Status, "status", "", mlang.T(lctx, "status: active or inactive (default active)"))
	return cmd
}

// getCommand 返回 get 子命令：按 ID 取一条记录，打印成 JSON。
func getCommand(lctx context.Context, svc func() *service.ProductService) *cobra.Command {
	return &cobra.Command{
		Use:   "get <id>",
		Short: mlang.T(lctx, "Print a record as JSON"),
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, err := bizdb.CommandContext(cmd)
			if err != nil {
				return err
			}
			// 位数取 63：ID 在库里是有符号的 64 位整数，再大的数驱动传不进去
			id, err := strconv.ParseUint(args[0], 10, 63)
			if err != nil || id == 0 {
				return errors.New(mlang.T(ctx, "Invalid ID"))
			}
			reply, err := svc().GetProduct(ctx, &service.GetProductRequest{ID: id})
			if err != nil {
				return cmdError(ctx, err)
			}
			return printJSON(cmd, reply)
		},
	}
}

// listCommand 返回 list 子命令：按 ID 倒序打印一页记录。
func listCommand(lctx context.Context, svc func() *service.ProductService) *cobra.Command {
	var req service.ListProductRequest
	cmd := &cobra.Command{
		Use:   "list",
		Short: mlang.T(lctx, "Print a page of records as JSON"),
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, err := bizdb.CommandContext(cmd)
			if err != nil {
				return err
			}
			reply, err := svc().ListProduct(ctx, &req)
			if err != nil {
				return cmdError(ctx, err)
			}
			return printJSON(cmd, reply)
		},
	}
	cmd.Flags().IntVar(&req.Page, "page", 0, mlang.T(lctx, "page number, 1 to 1000000; 0 or unset means 1"))
	cmd.Flags().IntVar(&req.Size, "size", 0, mlang.T(lctx, "records per page, 1 to 100; 0 or unset means 20"))
	return cmd
}

// cmdError 把 service 返回的错误转成命令行的错误：校验失败时是各字段的提示语，用 "; " 连接；
// 记录不存在时是 "Record not found"；租户有问题时是 bizdb.TenantMessage 的提示；其他错误原样返回。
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
	case errors.Is(err, bizdb.ErrUnknownTenant):
		return errors.New(bizdb.TenantMessage(ctx, err))
	}
	return err
}

// printJSON 把 v 编码成缩进的 JSON，写到命令的标准输出。
func printJSON(cmd *cobra.Command, v any) error {
	enc := json.NewEncoder(cmd.OutOrStdout())
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
