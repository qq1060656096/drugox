//go:build !drugox_mysql && !drugox_postgres && !drugox_sqlserver && !drugox_oracle

package main

// SQLite 驱动要单独导入（MySQL 驱动 app 已经导入）。它依赖 cgo，编译要有 C 编译器，Makefile 已经打开 cgo。
import _ "github.com/qq1060656096/drugox/mdb/sqlite"
