# drugox 命令行

简体中文 | [English](README.en.md)

`drugox` 从内嵌模板生成 Go 项目，也能在已有项目中添加业务模块、创建 SQL 迁移文件。它不启动服务，也不执行迁移；这些操作由生成项目的 `cmd/app` 负责。

## 安装

从含根目录 `go.mod` 和 `profiles/` 的 `0.3.x` 源码安装。要生成本地文档检索和带引用的问答项目，见 [rag 模板指南](../../profiles/rag/README.md)。

在完整源码的根目录运行以下命令，并确保 Go 的二进制安装目录在 `PATH` 中：

```bash
go install ./cmd/drugox
```

```bash
drugox version
```

## 创建项目

仍在完整源码的根目录，运行：

```bash
drugox new ../myshop --profile standard --mod-path example.com/myshop --replace "$PWD"
```

这会在相邻的 `myshop` 目录生成项目。目标目录必须不存在或为空。`--mod-path` 指定新项目的 Go 模块路径；`--replace` 让它依赖当前这份本地 drugox 源码。若使用没有发布版本号的开发构建，需传 `--replace`，或用 `--drugox-version` 指定依赖版本。

默认模板是 `lite`。可用模板及说明见 `drugox new --help`。生成后默认运行 `go mod tidy`；如需稍后手动整理依赖，可加 `--no-tidy`。

## 添加模块和迁移

以下命令在**生成项目的根目录**运行，即包含项目 `go.mod` 的目录：

```bash
cd ../myshop
drugox module new order_item
```

`module new` 从 `.drugox.yaml` 读取模板名，默认写入 `internal/module/order_item/`。如果旧项目没有 `.drugox.yaml`，用 `--profile` 指定原项目的模板。生成器不会修改 `cmd/app/main.go`；请按输出提示注册新模块。

```bash
drugox migrate new order_item add_status
```

这只会在 `migrations/default/` 创建空 SQL 文件，不会连接数据库。默认文件名以 `.order_item._.sql` 结尾，适用于所有驱动。用 `--group` 改数据库分组；需要为不同驱动分别写 SQL 时，可重复传 `--driver`，如 `--driver mysql --driver postgres`。填好 SQL 后，在已配置数据库和迁移的项目中运行 `go run ./cmd/app migrate up`。

## 界面语言

支持 `en` 和 `zh-CN`。`drugox lang` 显示当前语言及来源；`drugox lang set zh-CN` 保存默认语言，`drugox lang unset` 清除该设置。只想临时切换一次，可运行 `drugox --lang en new --help`。

优先级从高到低：`--lang` → `DRUGOX_LANG` → 已保存的默认语言 → 系统语言 → 英语。
