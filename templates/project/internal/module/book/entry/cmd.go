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
	"github.com/qq1060656096/drugox/templates/project/internal/module/book/biz"
	"github.com/qq1060656096/drugox/templates/project/internal/module/book/service"
)

// Command 返回 book 命令：
//
//	book add --isbn <isbn> --title <title> [--copies 1]   登记一本书，打印 JSON；ISBN 已登记时报错，不覆盖原书
//	book get <id>                                         打印一本书
//	book list [--page 1] [--size 20]                      打印一页图书
//
// 多租户项目还要加 --tenant <租户 ID>。svc 在执行命令时调用，那时应用已经 Boot。
func Command(svc func() *service.BookService) *cobra.Command {
	cmd := &cobra.Command{Use: "book", Short: "Register and look up books"}
	bizdb.Flags(cmd)

	var in service.RegisterInput
	add := &cobra.Command{
		Use:   "add",
		Short: "Register a book and print it as JSON",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, err := bizdb.CommandContext(cmd)
			if err != nil {
				return err
			}
			out, err := svc().Register(ctx, in)
			if err != nil {
				return CommandError(ctx, err)
			}
			return PrintJSON(cmd, out)
		},
	}
	add.Flags().StringVar(&in.ISBN, "isbn", "", "ISBN-13, spaces and hyphens are ignored")
	add.Flags().StringVar(&in.Title, "title", "", "title, at most 200 characters")
	add.Flags().IntVar(&in.Copies, "copies", 1, "number of copies, 1 to 1000")

	get := &cobra.Command{
		Use:   "get <id>",
		Short: "Print a book as JSON",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, err := bizdb.CommandContext(cmd)
			if err != nil {
				return err
			}
			id, err := strconv.ParseUint(args[0], 10, 64)
			if err != nil || id == 0 {
				return errors.New(mlang.T(ctx, "Invalid ID"))
			}
			out, err := svc().Get(ctx, id)
			if err != nil {
				return CommandError(ctx, err)
			}
			return PrintJSON(cmd, out)
		},
	}

	var q service.ListQuery
	list := &cobra.Command{
		Use:   "list",
		Short: "Print a page of books as JSON",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, err := bizdb.CommandContext(cmd)
			if err != nil {
				return err
			}
			out, err := svc().List(ctx, q)
			if err != nil {
				return CommandError(ctx, err)
			}
			return PrintJSON(cmd, out)
		},
	}
	list.Flags().IntVar(&q.Page, "page", 0, "page number, starting at 1 (default 1)")
	list.Flags().IntVar(&q.Size, "size", 0, "books per page, 1 to 100 (default 20)")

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
	case errors.Is(err, bizdb.ErrUnknownTenant):
		return errors.New(mlang.T(ctx, "Unknown tenant"))
	}
	return err
}

// PrintJSON 把 v 编码成缩进的 JSON，写到命令的标准输出。
func PrintJSON(cmd *cobra.Command, v any) error {
	enc := json.NewEncoder(cmd.OutOrStdout())
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
