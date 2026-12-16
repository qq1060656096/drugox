//go:build drugox_app_all_commands

package app

// allCommands 为 true：编译时带了 drugox_app_all_commands 标签，Command 不管 Options.BuiltinCommands，挂上全部自带命令。
// 只挂部分自带命令的项目用它编译开发、运维用的程序（make init 等），发布的程序不带这个标签。
const allCommands = true
