//go:build drugox_oracle

package main

// Oracle 驱动要单独导入（MySQL 驱动 app 已经导入）。它依赖 cgo，编译要有 C 编译器，Makefile 已经打开 cgo；
// 运行的机器上还要装 Oracle Instant Client，见 README。
import _ "github.com/qq1060656096/drugox/mdb/oracle"
