# drugox 0.3.x

简体中文 | [English](README.en.md)

drugox 是用于构建模块化 Go 后端服务的应用框架和脚手架。生成项目时按需选择业务库、缓存、消息队列和是否每个租户一个库；默认组合不依赖任何外部服务。业务代码放在模块里，由项目入口显式注册；应用内核负责加载配置、启动模块和在退出时释放资源。

## 快速开始：运行图书示例

需要 Go 1.27 或更高版本（[go.mod](go.mod) 指定工具链 `go1.27.5`）和 C 编译器（SQLite 驱动用 cgo）。可直接从公开的 Go 模块安装最新版脚手架，不用克隆仓库或配置 GitHub 凭据：

```bash
go install github.com/qq1060656096/drugox/cmd/drugox@latest
```

确保 Go 的二进制安装目录在 `PATH` 中，然后在想要存放项目的目录运行：

```bash
drugox new library --example lite --mod-path example.com/library
```

脚手架会创建 `library/`，把自身对应的 drugox 版本写入新项目的 `go.mod`（同时固定为 `go tool drugox`），并运行 `go mod tidy`。目标目录必须不存在或为空。

```bash
cd library
make init                       # 执行迁移；可以重复执行，不清空数据
go run ./cmd/app book add --isbn 978-0-13-235088-4 --title "Clean Code"
go run ./cmd/app serve
```

另开一个终端：

```bash
curl -s -H 'Accept-Language: en' localhost:8080/books/1
```

返回图书 1 的 JSON，`isbn` 已去掉连字符：`"isbn":"9780132350884"`。再登记一次同一本书，命令行会报 ISBN 已经登记过。项目的 `README.md` 有这个示例的完整步骤。项目的默认语言是 zh-CN，命令行的提示是中文；要换成英文，改 `config/config.yaml` 的 `lang.default_language`。

接下来用 `go tool drugox module new <名字>` 加自己的模块，见 [drugox 命令行：添加模块和迁移](cmd/drugox/README.md#添加模块和迁移)。

## 文档

文档的入口是[文档首页](docs/README.md)：

- **教程**：跟着图书示例，从运行第一个项目一直做到消息队列、事务、多租户和上线，见[文档首页：教程](docs/README.md#教程)。
- **组件参考**：每个包目录里的 README 讲这个包怎么用：`app` 是应用内核，`m` 开头的是各个组件，[`cmd/drugox`](cmd/drugox/README.md) 是命令行。见[文档首页：组件参考](docs/README.md#组件参考)。
- **运维**：[部署和运维](docs/guides/deploy.md)、[升级 drugox](docs/guides/upgrade.md)、[常见问题](docs/guides/troubleshooting.md)。

## 许可证

[Apache License 2.0](LICENSE)
