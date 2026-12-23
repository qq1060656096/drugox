//go:build drugox_sqlserver

package main

// SQL Server 驱动要单独导入（MySQL 驱动 app 已经导入）。
import _ "github.com/qq1060656096/drugox/mdb/sqlserver"
