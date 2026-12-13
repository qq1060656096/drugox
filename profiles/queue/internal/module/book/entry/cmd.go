// Package entry 把 HTTP、命令行和队列消息转换成图书服务的输入，并分别处理输出与错误。
package entry

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/mhttpx"
	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/profiles/queue/internal/module/book/biz"
	"github.com/qq1060656096/drugox/profiles/queue/internal/module/book/service"
)

// Command 注册批量导入和查询命令，执行时再取 Boot 创建的服务。
func Command(svc func() *service.BookService) *cobra.Command {
	cmd := &cobra.Command{Use: "book", Short: "Import and query books"}
	cmd.AddCommand(&cobra.Command{
		Use: "import [file]", Short: "Queue a JSON array of books from a file or stdin", Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			r := cmd.InOrStdin()
			if len(args) == 1 && args[0] != "-" {
				f, err := os.Open(args[0])
				if err != nil {
					return err
				}
				defer func() { _ = f.Close() }()
				r = f
			}
			// 与 HTTP 一样，限制输入大小并拒绝未知字段和多余的 JSON 值。
			data, err := io.ReadAll(io.LimitReader(r, mhttpx.MaxBodyBytes+1))
			if err != nil {
				return err
			}
			if len(data) > mhttpx.MaxBodyBytes {
				return errors.New(mlang.T(cmd.Context(), "Import file too large"))
			}
			var in []service.ImportInput
			dec := json.NewDecoder(bytes.NewReader(data))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&in); err != nil {
				return err
			}
			if _, err := dec.Token(); !errors.Is(err, io.EOF) {
				return errors.New(mlang.T(cmd.Context(), "Unexpected data after JSON array"))
			}
			out, err := svc().Import(cmd.Context(), in)
			return result(cmd, out, err)
		},
	}, &cobra.Command{
		Use: "get <id>", Short: "Print a book as JSON", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := strconv.ParseUint(args[0], 10, 64)
			if err != nil || id == 0 {
				return errors.New(mlang.T(cmd.Context(), "Invalid ID"))
			}
			out, err := svc().Get(cmd.Context(), id)
			return result(cmd, out, err)
		},
	})
	var q service.ListQuery
	list := &cobra.Command{
		Use: "list", Short: "List imported books as JSON", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			out, err := svc().List(cmd.Context(), q)
			return result(cmd, out, err)
		},
	}
	list.Flags().IntVar(&q.Page, "page", 1, "page number")
	list.Flags().IntVar(&q.Size, "size", 20, "books per page (1-100)")
	cmd.AddCommand(list)
	return cmd
}

// result 打印命令结果，校验失败时显示各字段的本地化提示。
func result(cmd *cobra.Command, out any, err error) error {
	if err == nil {
		return json.NewEncoder(cmd.OutOrStdout()).Encode(out)
	}
	if errors.Is(err, biz.ErrNotFound) {
		return errors.New(mlang.T(cmd.Context(), "Record not found"))
	}
	if ve, ok := errors.AsType[*mvalid.Error](err); ok {
		messages := make([]string, len(ve.Fields))
		for i, field := range ve.Fields {
			messages[i] = field.Message
		}
		return errors.New(strings.Join(messages, "; "))
	}
	return err
}
