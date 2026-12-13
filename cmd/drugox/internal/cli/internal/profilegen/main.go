// Command profilegen 从内嵌模板生成 mlang.T 调用，让翻译工具能提取 profile.yaml 里的英文说明。
package main

import (
	"bytes"
	"fmt"
	"go/format"
	"os"

	"github.com/qq1060656096/drugox/profiles"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "profilegen:", err)
		os.Exit(1)
	}
}

func run() error {
	list, err := profiles.List()
	if err != nil {
		return err
	}
	src, err := generate(list)
	if err != nil {
		return err
	}
	return os.WriteFile("profile_descriptions_gen.go", src, 0o644)
}

// generate 按原文去重，多个模板可以共用同一条译文。
func generate(list []profiles.Profile) ([]byte, error) {
	var b bytes.Buffer
	b.WriteString(`// 由 go generate ./cmd/drugox/internal/cli 从 profile.yaml 生成，请勿手动修改。
package cli

import (
	"context"

	"github.com/qq1060656096/drugox/mlang"
)

// profileDescription 翻译模板说明，尚未生成翻译入口的新说明仍显示原文。
func profileDescription(ctx context.Context, description string) string {
	switch description {
`)
	seen := make(map[string]bool)
	for _, p := range list {
		if p.Description == "" || seen[p.Description] {
			continue
		}
		seen[p.Description] = true
		fmt.Fprintf(&b, "case %[1]q:\nreturn mlang.T(ctx, %[1]q)\n", p.Description)
	}
	b.WriteString("}\nreturn description\n}\n")
	return format.Source(b.Bytes())
}
