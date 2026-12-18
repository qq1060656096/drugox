# drugox 0.3.x

简体中文 | [English](README.en.md)

drugox 是用于构建模块化 Go 后端服务的应用框架和脚手架。生成项目时按需选择业务库、缓存、消息队列和是否每个租户一个库；默认组合不依赖任何外部服务。业务代码放在模块里，由项目入口显式注册；应用内核负责加载配置、启动模块和在退出时释放资源。

## 快速开始：运行图书示例

需要 Go 1.27 或更高版本，以及 C 编译器（SQLite 驱动用 cgo）。

```bash
go install github.com/qq1060656096/drugox/cmd/drugox@latest
drugox new library --example lite --mod-path example.com/library
cd library
make init
go run ./cmd/app book add --isbn 978-0-13-235088-4 --title "Clean Code"
go run ./cmd/app serve
```

另开一个终端：

```bash
curl -s localhost:8080/books/1    # 返回图书 1 的 JSON
```

每一步在做什么、出错了怎么办，见[教程第 1 章](docs/tutorial/01-run.md)；接下来写自己的模块，见[第 2 章](docs/tutorial/02-module.md)。

## 文档

文档从[文档首页](docs/README.md)开始；第一次用，从[教程](docs/tutorial/README.md)读起。

## 许可证

[Apache License 2.0](LICENSE)
