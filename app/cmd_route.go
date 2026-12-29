package app

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"slices"
	"text/tabwriter"

	"github.com/go-chi/chi/v5"
	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/internal/clilang"
	"github.com/qq1060656096/drugox/mlang"
)

// chiMethods 是 chi 支持的所有请求方法。Handle、Mount 注册的路由匹配所有方法，
// chi.Walk 会按方法把它们逐个列出，route list 把这样的路径合并成一行 "*"。
var chiMethods = []string{
	http.MethodConnect, http.MethodDelete, http.MethodGet, http.MethodHead, http.MethodOptions,
	http.MethodPatch, http.MethodPost, http.MethodPut, "QUERY", http.MethodTrace,
}

// routeKey 是 chi.Walk 列出的一条路由：方法和完整路径。
type routeKey struct{ method, path string }

// routeCommand 返回 route 命令及其子命令。
func routeCommand(lctx context.Context, opts *Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "route",
		Short: mlang.T(lctx, "Inspect the registered routes"),
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: mlang.T(lctx, "List the registered routes and their modules"),
		Long: mlang.T(lctx, "Boot the application without starting HTTP and list its routes sorted by path,\n"+
			"including the built-in /healthz and /readyz, with the module that registered each one.\n"+
			"A route that matches every method (Handle, Mount) is printed once with method *."),
		Args: clilang.NoArgs(lctx),
		RunE: func(cmd *cobra.Command, _ []string) error {
			a := new(App)
			// Boot 每次回调时，比上次多出来的路由就是 owner 注册的；被覆盖的路由仍算先注册的模块
			owners := make(map[routeKey]string)
			a.onRoutes = func(owner string) {
				walkRoutes(a.mux, func(k routeKey) {
					if _, ok := owners[k]; !ok {
						owners[k] = owner
					}
				})
			}
			return withApp(cmd, a, *opts, initOptions{}, func() error {
				return writeRoutes(cmd.OutOrStdout(), a.mux, owners)
			})
		},
	})
	return cmd
}

// walkRoutes 用 chi.Walk 遍历 r，对每个方法和路径调用 fn。
func walkRoutes(r chi.Routes, fn func(routeKey)) {
	// walkFn 不返回错误，chi.Walk 也就不会出错
	_ = chi.Walk(r, func(method, path string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		fn(routeKey{method, path})
		return nil
	})
}

// writeRoutes 列出 r 的路由，按路径、方法排序后写成对齐的表格，模块取自 owners，内置路由写 "-"。
// 一个路径有 chi 支持的所有方法时，这些方法合并成一行 "*"。
func writeRoutes(w io.Writer, r chi.Routes, owners map[routeKey]string) error {
	var paths []string
	methods := make(map[string][]string) // 路径 → 方法
	walkRoutes(r, func(k routeKey) {
		if _, ok := methods[k.path]; !ok {
			paths = append(paths, k.path)
		}
		methods[k.path] = append(methods[k.path], k.method)
	})
	slices.Sort(paths)

	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "METHOD\tPATH\tMODULE")
	for _, p := range paths {
		ms := methods[p]
		slices.Sort(ms)
		allMethods := !slices.ContainsFunc(chiMethods, func(m string) bool { return !slices.Contains(ms, m) })
		if allMethods {
			ms = slices.DeleteFunc(ms, func(m string) bool { return slices.Contains(chiMethods, m) })
			ms = slices.Insert(ms, 0, "*")
		}
		for _, m := range ms {
			k := routeKey{m, p}
			if m == "*" {
				k.method = http.MethodGet // 合并的方法一般是同一次 Handle、Mount 注册的，取 GET 的模块
			}
			owner := owners[k]
			if owner == "" {
				owner = "-"
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\n", m, p, owner)
		}
	}
	return tw.Flush()
}
