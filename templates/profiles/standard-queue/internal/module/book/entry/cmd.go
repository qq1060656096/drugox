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

	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/module/book/biz"
	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/module/book/service"
)

// Command 返回 book 命令：
//
//	book add --isbn <isbn> --title <title> [--copies 1]   登记一本书，打印 JSON；ISBN 已登记时报错，不覆盖原书
//	book get <id>                                         打印一本书
//	book list [--page 1] [--size 20]                      打印一页图书
//
// 分租户时模块在 module.go 里用 idb.Flags 加上 --tenant-id <租户 ID>。svc 在执行命令时调用，那时应用已经 Boot。
// 帮助文字用 lctx 翻译，和应用自带命令的帮助同一种语言；执行时的提示语用 cmd.Context() 翻译，按 lang.default_language。
func Command(lctx context.Context, svc func() *service.BookService) *cobra.Command {
	cmd := &cobra.Command{Use: "book", Short: mlang.T(lctx, "Register and look up books")}

	var req service.RegisterBookRequest
	add := &cobra.Command{
		Use:   "add",
		Short: mlang.T(lctx, "Register a book and print it as JSON"),
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, err := idb.CommandContext(cmd)
			if err != nil {
				return err
			}
			reply, err := svc().RegisterBook(ctx, &req)
			if err != nil {
				return CommandError(ctx, err)
			}
			return PrintJSON(cmd, reply)
		},
	}
	add.Flags().StringVar(&req.ISBN, "isbn", "", mlang.T(lctx, "ISBN-13, spaces and hyphens are ignored"))
	add.Flags().StringVar(&req.Title, "title", "", mlang.T(lctx, "title, at most 200 characters"))
	add.Flags().IntVar(&req.Copies, "copies", 1, mlang.T(lctx, "number of copies, 1 to 1000"))

	get := &cobra.Command{
		Use:   "get <id>",
		Short: mlang.T(lctx, "Print a book as JSON"),
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, err := idb.CommandContext(cmd)
			if err != nil {
				return err
			}
			// 位数取 63：ID 在库里是有符号的 64 位整数，再大的数驱动传不进去
			id, err := strconv.ParseUint(args[0], 10, 63)
			if err != nil || id == 0 {
				return errors.New(mlang.T(ctx, "Invalid ID"))
			}
			reply, err := svc().GetBook(ctx, &service.GetBookRequest{ID: id})
			if err != nil {
				return CommandError(ctx, err)
			}
			return PrintJSON(cmd, reply)
		},
	}

	var listReq service.ListBookRequest
	list := &cobra.Command{
		Use:   "list",
		Short: mlang.T(lctx, "Print a page of books as JSON"),
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, err := idb.CommandContext(cmd)
			if err != nil {
				return err
			}
			reply, err := svc().ListBook(ctx, &listReq)
			if err != nil {
				return CommandError(ctx, err)
			}
			return PrintJSON(cmd, reply)
		},
	}
	list.Flags().IntVar(&listReq.Page, "page", 0, mlang.T(lctx, "page number, 1 to 1000000; 0 or unset means 1"))
	list.Flags().IntVar(&listReq.Size, "size", 0, mlang.T(lctx, "books per page, 1 to 100; 0 or unset means 20"))

	cmd.AddCommand(add, get, list)
	return cmd
}

// CommandError 把 service 返回的错误转成命令行的错误：校验失败时是各字段的提示语，用 "; " 连接，
// 业务错误是翻译后的提示语，其他错误原样返回。借阅、提醒模块的命令也用它。
func CommandError(ctx context.Context, err error) error {
	if ve, ok := errors.AsType[*mvalid.Error](err); ok {
		msgs := make([]string, len(ve.Fields))
		for i, f := range ve.Fields {
			msgs[i] = f.Message
		}
		return errors.New(strings.Join(msgs, "; "))
	}
	if dup, ok := errors.AsType[*biz.DuplicateError](err); ok {
		return errors.New(mlang.T(ctx, "ISBN {{.ISBN}} is already registered as book {{.ID}}", map[string]any{"ISBN": dup.ISBN, "ID": dup.ID}))
	}
	switch {
	case errors.Is(err, biz.ErrNotFound):
		return errors.New(mlang.T(ctx, "Book not found"))
	case errors.Is(err, idb.ErrUnknownTenant):
		return errors.New(idb.TenantMessage(ctx, err))
	}
	return err
}

// PrintJSON 把 v 编码成缩进的 JSON，写到命令的标准输出。
func PrintJSON(cmd *cobra.Command, v any) error {
	enc := json.NewEncoder(cmd.OutOrStdout())
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
