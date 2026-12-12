package mlog_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"slices"

	"github.com/qq1060656096/drugox/mlog"
)

// 按配置创建 Logger：控制台输出 text，文件输出 json 且只记 warn 及以上。
// 对应的 YAML 见包文档；实际项目里由 app 解码 log 段后创建。
func ExampleNew() {
	l, err := mlog.New(mlog.Config{
		Level: "info",
		Outputs: []mlog.OutputConfig{
			{Driver: "console", Format: "text", Options: map[string]any{"stream": "stdout"}},
			{Driver: "file", Level: "warn", Format: "json", Options: map[string]any{
				"path":     "runtime/logs/app.log",
				"max_size": 100,
			}},
		},
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	defer l.Close()

	l.Channel("order").Info("order created", "id", 42)
}

// 按通道取 logger，用 WithAttrs 把请求字段放进 ctx。
//
// 为了让输出稳定，示例注册了一个写到标准输出、不带时间字段的驱动；
// 实际项目里用内置的 console、file 驱动。
func Example() {
	// 注册驱动通常写在驱动包的 init() 里；名字重复会 panic，这里先检查一下
	if !slices.Contains(mlog.Drivers(), "stdout_notime") {
		mlog.Register("stdout_notime", func(cfg mlog.OutputConfig, opts *slog.HandlerOptions) (slog.Handler, io.Closer, error) {
			o := *opts // opts 里已经设置好这个输出的级别
			o.ReplaceAttr = func(groups []string, a slog.Attr) slog.Attr {
				if len(groups) == 0 && a.Key == slog.TimeKey {
					return slog.Attr{} // 去掉时间字段
				}
				return a
			}
			return slog.NewTextHandler(os.Stdout, &o), nil, nil
		})
	}

	l, err := mlog.New(mlog.Config{
		Level:   "info",
		Outputs: []mlog.OutputConfig{{Driver: "stdout_notime"}},
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	defer l.Close()

	orderLog := l.Channel("order") // 同名通道复用同一个实例
	orderLog.Info("order created", "id", 42)
	orderLog.Debug("not shown") // 低于 info，不输出

	// 请求相关的字段放进 ctx，多次调用是追加；记录时要用 *Context 方法传 ctx
	ctx := mlog.WithAttrs(context.Background(), slog.String("request_id", "req-1"))
	ctx = mlog.WithAttrs(ctx, slog.String("x-tenant-id", "acme"))
	orderLog.InfoContext(ctx, "order paid", "id", 42)

	fmt.Println(l.Channel("order") == orderLog)
	// Output:
	// level=INFO msg="order created" channel=order id=42
	// level=INFO msg="order paid" channel=order id=42 request_id=req-1 x-tenant-id=acme
	// true
}
