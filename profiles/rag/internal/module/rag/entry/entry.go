// Package entry 提供本机文档导入命令和只读问答接口。
package entry

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"

	"github.com/go-chi/chi/v5"
	"github.com/qq1060656096/drugox/mhttpx"
	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/profiles/rag/internal/module/rag/biz"
	"github.com/qq1060656096/drugox/profiles/rag/internal/module/rag/query"
	"github.com/spf13/cobra"
)

// ImportFunc 接收本机已打开的文档，仅在命令执行时调用。
type ImportFunc func(context.Context, string, string, io.Reader) (int, error)

// Command 创建 rag import 命令；不在构建命令树时获取服务。
func Command(get func() ImportFunc) *cobra.Command {
	var source string
	root := &cobra.Command{Use: "rag", Short: "Manage local knowledge"}
	sub := &cobra.Command{Use: "import <file>", Short: "Import or replace one local document", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		info, err := os.Stat(args[0])
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return errors.New("rag: expected a regular file")
		}
		f, err := os.Open(args[0])
		if err != nil {
			return err
		}
		// 输入文件只读，关闭时不覆盖导入结果。
		defer func() { _ = f.Close() }()
		n, err := get()(cmd.Context(), source, filepath.Ext(args[0]), f)
		if err != nil {
			return err
		}
		return json.NewEncoder(cmd.OutOrStdout()).Encode(map[string]any{"chunks": n})
	}}
	sub.Flags().StringVar(&source, "source", "", "stable document key (required)")
	_ = sub.MarkFlagRequired("source")
	root.AddCommand(sub)
	return root
}

// Routes 注册不接收文件路径的检索和问答接口。
func Routes(r chi.Router, svc *query.Service) {
	r.Post("/rag/search", mhttpx.Handle(func(w http.ResponseWriter, r *http.Request) error {
		var in query.Input
		if err := mhttpx.ReadJSON(r, &in); err != nil {
			return err
		}
		hits, err := svc.Search(r.Context(), in)
		if err != nil {
			return err
		}
		return mhttpx.WriteJSON(w, http.StatusOK, struct {
			Hits []biz.Hit `json:"hits"`
		}{hits})
	}))
	r.Post("/rag/ask", mhttpx.Handle(func(w http.ResponseWriter, r *http.Request) error {
		var in query.Input
		if err := mhttpx.ReadJSON(r, &in); err != nil {
			return err
		}
		out, err := svc.Ask(r.Context(), in)
		if err != nil {
			return err
		}
		if !out.Grounded {
			out.Answer = mlang.T(r.Context(), "No supporting evidence found")
		}
		return mhttpx.WriteJSON(w, http.StatusOK, out)
	}))
}
