// Command app 是本地知识库的入口，提供文档导入、HTTP 服务与迁移命令。
package main

import (
	"github.com/qq1060656096/drugox/app"
	_ "github.com/qq1060656096/drugox/mdb/postgres"
	"github.com/qq1060656096/drugox/profiles/rag/internal/module/hello"
	"github.com/qq1060656096/drugox/profiles/rag/internal/module/rag"
	"github.com/qq1060656096/drugox/profiles/rag/migrations"
)

func main() { app.Main(options()) }

// options 注册两个独立模块；新增模块仍以 hello 为样板。
func options() app.Options {
	return app.Options{Modules: []app.Module{hello.Module(), rag.Module()}, Migrations: migrations.FS}
}
