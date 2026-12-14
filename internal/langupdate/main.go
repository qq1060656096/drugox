// Command langupdate 更新 drugox 自己的翻译文件：扫描当前目录（包）里 mlang 调用的文字，合并进每个
// translations/<语言>.toml，新文字写空值占位，删掉代码不再使用的文字。用到它的包在 go:generate 里调用：
//
//	go generate ./cmd/drugox/internal/cli   # drugox 命令行
//	go generate ./internal/clilang          # 命令行共用的帮助文字
//	go generate ./app                       # 应用自带的命令
//
// 然后填上空着的译文。
package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/qq1060656096/drugox/mlang/extract"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "langupdate:", err)
		os.Exit(1)
	}
}

func run() error {
	msgs, warnings, err := extract.Scan(".")
	if err != nil {
		return err
	}
	for _, w := range warnings {
		fmt.Fprintln(os.Stderr, "warning:", w)
	}
	// 模式是合法的常量；Glob 只在模式写错时返回错误，读目录出错会被忽略
	files, _ := filepath.Glob(filepath.Join("translations", "*.toml"))
	for _, f := range files {
		res, err := extract.WriteFile(f, msgs, extract.WriteOptions{Prune: true})
		if err != nil {
			return err
		}
		fmt.Printf("%s: %+v\n", f, res)
	}
	return nil
}
