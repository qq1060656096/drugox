// Package extract 从 Go 源码里提取可翻译文本，合并写进各模块的 TOML 翻译文件：
// 扫描 mlang 的 T、TC、FormatPlural 调用，取出原文，已有的翻译保留，新文本写空值占位，
// 翻译人员填上即可。本包只是库，命令行由项目自己写，见下面"按模块写文件"的例子。
//
// # 和 Drupal 的对应关系
//
//	Drupal（potx 模块）                            drugox
//	从 t()、formatPlural() 里提取字符串            Scan 提取 T、TC、FormatPlural 里的原文
//	t() 的 context 选项                            TC 的语境，消息 ID 是 语境 + "\x04" + 原文
//	按模块生成 .pot / .po 文件                     GroupByDir 按模块分组，WriteFile 写 <语言>.toml
//	locale 模块导入、合并已有翻译                  WriteFile 保留已有翻译，只追加新文本
//
// # 支持的调用形态
//
// 按方法名和参数位置识别，不做类型检查。只要是选择器调用（包级函数 mlang.T 或方法 tr.T），
// 方法名是 T、TC 或 FormatPlural，参数个数够，对应位置的参数就会被当作原文：
//
//	mlang.T(ctx, "Article not found")                                 // ID: Article not found
//	tr.T(ctx, "Hello, {{.Name}}!", data)                              // ID: Hello, {{.Name}}!
//	mlang.TC(ctx, "verb", "Open")                                     // ID: verb\x04Open
//	mlang.FormatPlural(ctx, n, "{{.Count}} item", "{{.Count}} items") // ID: {{.Count}} items
//	mlang.T(ctx, "Version 2.0 is out. " + "Update now.")              // 字面量拼接
//	mlang.T(ctx, `Say "hi"`)                                          // 反引号字符串
//
// 这些位置的参数必须是字符串字面量（双引号或反引号，可以加括号、用 + 拼接），
// 消息 ID 规则和 mlang 包一致。不加包名的调用（如 mlang 包内部的 T(...)）不识别；
// 参数个数不够的调用（如 testify 的 suite.T()）认为不是 mlang 的调用，直接跳过。
// 同一个 ID 出现在多处时合并成一条消息，Positions 记录所有位置。
//
// Scan 跳过 vendor、testdata 和以 . 或 _ 开头的目录，也跳过 _test.go
// 和以 . 或 _ 开头的文件：测试代码里的文本不会出现在界面上，不需要翻译。
//
// # 警告
//
// 下面的调用无法提取，Scan 不提取它们，而是返回一条 Warning（文件:行:列 和说明）：
//
//	mlang.T(ctx, msg)              // text is not a string literal：原文是变量、常量或函数调用
//	mlang.T(ctx, "Hello, " + name) // 拼接里有非字面量，同上
//	mlang.TC(ctx, verbCtx, "Open") // msgctx is not a string literal
//	mlang.T(ctx, "")               // text is empty：空原文没有意义
//
// 警告不一定是错误：运行时才知道内容的文本（如 http.StatusText 的结果）本来就提取不到，
// 需要手工写进翻译文件；也可能是别的库里同名的方法被误认。
//
// # 翻译文件
//
// 每种语言一个 <语言>.toml，格式和 mlang.Translator.Load 读取的一致。WriteFile 合并时：
//
//   - 已有的条目原样保留，包括 one、other 以外的字段（如 description、few、many）；
//   - 新文本写空值占位：普通文本写 other，复数写 one 和 other，空值在 mlang 里视为没翻译；
//   - 代码里已经不用的条目默认保留，计入 WriteResult.Obsolete，WriteOptions.Prune 为 true 时删除；
//   - 输出按 ID 排序，表名一律加双引号，"\x04" 写成 \u0004，每次结果相同；
//   - 文件整个重写，原有的注释不保留。
//
// 例如：
//
//	["Article not found"]
//	other = "找不到文章"
//
//	["verb\u0004Open"]
//	other = ""
//
//	["{{.Count}} items"]
//	one = ""
//	other = ""
//
// 源语言（如 en）的文件不需要生成。
//
// # 按模块写文件
//
// GroupByDir 按文件路径分组：<moduleRoot>/<模块名>/ 下的文本归到该模块，其他归到 ""（项目级），
// 调用方再把各组写到 <moduleRoot>/<模块名>/translations/<语言>.toml 和 translations/<语言>.toml：
//
//	msgs, warnings, err := extract.Scan(".")
//	if err != nil {
//		return err
//	}
//	for _, w := range warnings {
//		fmt.Fprintln(os.Stderr, w)
//	}
//	for module, ms := range extract.GroupByDir(msgs, "internal/module") {
//		dir := "translations"
//		if module != "" {
//			dir = filepath.Join("internal/module", module, "translations")
//		}
//		if _, err := extract.WriteFile(filepath.Join(dir, "zh-CN.toml"), ms, extract.WriteOptions{}); err != nil {
//			return err
//		}
//	}
package extract
