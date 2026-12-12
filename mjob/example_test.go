package mjob_test

import (
	"context"
	"fmt"
	"log/slog"
	"os"

	"github.com/qq1060656096/drugox/mjob"
)

// 执行一次任务：开始、结束各记一条日志。为了输出固定，例子里去掉了时间和耗时。
func ExampleRun() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
		ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
			if a.Key == slog.TimeKey || a.Key == "duration" {
				return slog.Attr{}
			}
			return a
		},
	}))
	job := mjob.Job{
		Name:        "clean_drafts",
		Description: "Delete drafts not updated for 30 days",
		Run: func(context.Context) error {
			fmt.Println("deleted 3 drafts")
			return nil
		},
	}
	if err := mjob.Run(context.Background(), logger, job); err != nil {
		fmt.Println(err)
	}
	// Output:
	// level=INFO msg="job started"
	// deleted 3 drafts
	// level=INFO msg="job finished"
}
