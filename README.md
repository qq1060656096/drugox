# drugox 0.3.x

简体中文 | [English](README.en.md)

drugox 是用于构建模块化 Go 后端服务的应用框架和脚手架。生成项目时按需选择业务库、缓存、消息队列和是否每个租户一个库；默认组合不依赖任何外部服务。业务代码放在模块里，由项目入口显式注册；应用内核负责加载配置、启动模块和在退出时释放资源。

## 安装

需要 Go 1.27 或更高版本，以及 C 编译器（SQLite 驱动用 cgo）：

```bash
go install github.com/qq1060656096/drugox/cmd/drugox@latest
```

装好后从[教程第 1 章](docs/tutorial/01-run.md)开始：生成图书示例项目，用命令行和 HTTP 跑起来。

## 文档

全部文档从[文档首页](docs/README.md)进入：

- [教程](docs/tutorial/README.md)：跟着图书示例，从运行第一个项目一直做到上线。
- [组件参考](docs/README.md#组件参考)：每个包怎么用。
- [运维](docs/README.md#运维)：部署、升级、常见问题。
- [原理](docs/README.md#原理)：各部分怎么配合，各组件有意不做的事。
- [参与开发](docs/README.md#参与开发)、[求助](docs/README.md#求助)

## 许可证

[Apache License 2.0](LICENSE)
