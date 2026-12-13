# drugox-lite 开发规范

本项目用 SQLite 文件保存业务数据。`internal/module/article` 是增删改查样板，也是 `drugox module new` 的复制来源。直接访问 SQLite，不要在模块里引入缓存、Redis 或队列。

## 开发与验证

- 从项目根目录运行命令。首次执行 `cp .env.example .env`、`make migrate`，再用 `make run` 启动 HTTP 服务。`make migrate-status` 查看迁移状态。
- SQLite 驱动依赖 cgo 和 C 编译器；Makefile 已启用 cgo。单元测试使用临时库文件，不要读写开发库 `runtime/app.db`。提交前执行 `make check`。
- 项目在单台机器上运行；持久化整个 `runtime/`，不要只复制活跃的 `.db` 文件而丢弃 WAL。生产容器的可写数据卷挂载到 `/app/runtime`。

## 新增业务模块

1. 运行 `drugox module new <名字>`，在 `cmd/app/main.go` 导入新模块并将 `<名字>.Module()` 加入 `Modules`。生成器不会修改入口。
2. 保持 `entry → service → biz ← data` 的依赖方向。`entry` 分别接 HTTP 与 CLI，`service` 统一校验输入，`biz` 定义业务对象与存取接口，`data` 用 GORM 实现接口。模块在 `Boot` 中取得 `a.DB.MustDefault()`，查询与写入都传入调用方的 context。
3. 新模块的建表迁移在 `migrations/default/`。调整尚未执行的新迁移后运行 `make migrate`；已经执行过的迁移不要改，后续变化用 `drugox migrate new <模块> <名字> --driver sqlite` 新增迁移。
4. 保持 HTTP 和 CLI 输入输出与业务错误一致。面向用户的文本用 `mlang.T` 等函数翻译；修改后用 `make lang` 同步译文。代码注释用中文，导出标识符的注释以名字开头；错误信息用英文、小写开头、不带句号。
