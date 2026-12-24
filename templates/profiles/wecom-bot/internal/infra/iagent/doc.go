// Package iagent 执行本机的 agent CLI（如 Codex、Claude Code），给一段提示，拿回它的回答。
//
// 对 CLI 的约定只有一条：提示从标准输入传进去，标准输出就是回答。执行哪个命令、带什么参数写在配置里，
// 这个包不认具体是哪个 CLI。结束 CLI 用到 Unix 的进程组，不支持 Windows。
//
// 包名里的 i 表示 infra：项目自己的基础库都放在 internal/infra/，包名以 i 开头。
package iagent
