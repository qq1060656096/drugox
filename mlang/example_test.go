package mlang_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing/fstest"

	"github.com/qq1060656096/drugox/mlang"
)

// zhCN 是示例用的中文翻译文件，实际项目里放在模块的 translations/zh-CN.toml。
const zhCN = `
["Hello, {{.Name}}!"]
other = "你好，{{.Name}}！"

["verb\u0004Open"]
other = "打开"

["adjective\u0004Open"]
other = "开放的"

["{{.Count}} items"]
one = "{{.Count}} item"
other = "{{.Count}} 件商品"

["Not translated yet"]
other = ""
`

// T、TC、FormatPlural：原文就是消息 ID，没有翻译或翻译为空时输出原文。
func Example() {
	tr, err := mlang.New(mlang.Config{
		SourceLanguage:  "en",
		DefaultLanguage: "en",
		Languages:       []string{"en", "zh-CN"},
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	// Load 读取根目录下的 <语言>.toml，可以多次调用，后加载的覆盖先加载的
	if err := tr.Load(fstest.MapFS{"zh-CN.toml": {Data: []byte(zhCN)}}); err != nil {
		fmt.Println(err)
		return
	}

	// 请求链路里由 Translator.Middleware 放进 ctx；这里手动放
	ctx := mlang.WithTranslator(context.Background(), tr)
	zh := mlang.WithLanguage(ctx, "zh-CN")

	fmt.Println(mlang.T(zh, "Hello, {{.Name}}!", map[string]any{"Name": "Gopher"}))
	fmt.Println(mlang.TC(zh, "verb", "Open"), mlang.TC(zh, "adjective", "Open"))
	fmt.Println(mlang.FormatPlural(zh, 3, "{{.Count}} item", "{{.Count}} items"))
	fmt.Println(mlang.T(zh, "Not translated yet")) // 空翻译回落原文

	// 英文：1 用 one，其他用 other
	en := mlang.WithLanguage(ctx, "en")
	fmt.Println(mlang.FormatPlural(en, 1, "{{.Count}} item", "{{.Count}} items"))
	fmt.Println(mlang.FormatPlural(en, 2, "{{.Count}} item", "{{.Count}} items"))

	// ctx 里没有 Translator 时按原文渲染模板
	fmt.Println(mlang.T(context.Background(), "Hello, {{.Name}}!", map[string]any{"Name": "Gopher"}))
	// Output:
	// 你好，Gopher！
	// 打开 开放的
	// 3 件商品
	// Not translated yet
	// 1 item
	// 2 items
	// Hello, Gopher!
}

// 按配置的顺序协商语言：query → cookie → header → accept_language，都没命中用默认语言。
func ExampleTranslator_Negotiate() {
	tr, err := mlang.New(mlang.Config{
		DefaultLanguage: "en",
		Languages:       []string{"en", "zh-CN"},
	})
	if err != nil {
		fmt.Println(err)
		return
	}

	negotiate := func(target string, header map[string]string) {
		r := httptest.NewRequest(http.MethodGet, target, nil)
		for k, v := range header {
			r.Header.Set(k, v)
		}
		fmt.Println(tr.Negotiate(r))
	}
	negotiate("/?lang=zh-CN", nil)
	negotiate("/", map[string]string{"X-Language": "zh_cn"})
	negotiate("/", map[string]string{"Accept-Language": "zh-Hans-CN;q=0.9,en;q=0.8"})
	negotiate("/", map[string]string{"X-Language": "en", "Accept-Language": "zh-CN"}) // header 排在 accept_language 前面
	negotiate("/?lang=fr", map[string]string{"Accept-Language": "fr"})                // an unsupported language does not match
	// Output:
	// zh-CN
	// zh-CN
	// zh-CN
	// en
	// en
}

// Middleware 把协商出的语言和 Translator 放进 ctx，设置 Content-Language，
// 并在 Vary 里列出协商用到的请求头。
func ExampleTranslator_Middleware() {
	tr, err := mlang.New(mlang.Config{DefaultLanguage: "en", Languages: []string{"en", "zh-CN"}})
	if err != nil {
		fmt.Println(err)
		return
	}
	if err := tr.Load(fstest.MapFS{"zh-CN.toml": {Data: []byte(zhCN)}}); err != nil {
		fmt.Println(err)
		return
	}

	h := tr.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 包级 T 从 ctx 取 Translator 和语言
		fmt.Fprint(w, mlang.T(r.Context(), "Hello, {{.Name}}!", map[string]any{"Name": "Gopher"}))
	}))

	req := httptest.NewRequest(http.MethodGet, "/hello", nil)
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	fmt.Println(rec.Header().Get("Content-Language"), rec.Body.String())
	fmt.Println(strings.Join(rec.Header().Values("Vary"), ", "))
	// Output:
	// zh-CN 你好，Gopher！
	// Cookie, X-Language, Accept-Language
}
