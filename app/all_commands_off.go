//go:build !drugox_app_all_commands

package app

// allCommands 为 false：编译时没带 drugox_app_all_commands 标签，Command 按 Options.BuiltinCommands 挂自带命令，
// 见 all_commands.go。
const allCommands = false
