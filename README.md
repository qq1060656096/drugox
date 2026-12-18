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

文档的入口是[文档首页](docs/README.md)：

- **[教程](docs/tutorial/README.md)**：跟着图书示例，从运行第一个项目一直做到消息队列、事务、多租户和上线。
- **组件参考**：每个包目录里的 README 讲这个包怎么用：`app` 是应用内核，`m` 开头的是各个组件，[`cmd/drugox`](cmd/drugox/README.md) 是命令行。见[文档首页：组件参考](docs/README.md#组件参考)。
- **运维**：[部署和运维](docs/guides/deploy.md)、[升级 drugox](docs/guides/upgrade.md)、[常见问题](docs/guides/troubleshooting.md)。

## 参与开发

- 代码、注释和文档的约定在 [AGENTS.md](AGENTS.md)：用什么语言，文件怎么组织，各类文档写在哪。
- 改了项目骨架、模块样板或图书示例，照 [templates：修改后检查](templates/README.md#修改后检查) 里的命令检查。
- 提交前在仓库根目录运行 `go test ./...`。

## 求助

- 先查[常见问题](docs/guides/troubleshooting.md)：按遇到的阶段列出了常见的报错和办法。
- 没有找到答案，或者发现了 bug，到 [GitHub Issues](https://github.com/qq1060656096/drugox/issues) 提问，写上 `drugox version` 和 `go version` 的输出，以及能复现问题的步骤。

## 许可证

[Apache License 2.0](LICENSE)
