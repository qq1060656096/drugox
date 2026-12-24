// Package iagent 执行本机的 agent CLI（如 Codex、Claude Code），给一段提示，拿回它的回答。
//
// 对 CLI 的约定只有一条：提示从标准输入传进去，标准输出就是回答。过程、提示这类内容 CLI 应该写到标准错误。
// 执行哪个命令、带什么参数由调用方给，这个包不认具体是哪个 CLI，也不解析各家的事件格式。
//
//	New          按 Config 创建 Runner
//	Runner.Check 检查命令找不找得到，还没执行就能知道 CLI 没装
//	Runner.Run   执行一次，返回回答
//
// 出错时不会把 CLI 的输出当成回答：超过时间返回 ErrTimeout，没有输出返回 ErrEmpty，退出码不是 0 返回 *ExitError。
//
// 这个包只管执行一次命令：怎么拼提示、记几轮历史、同时执行几个，由调用它的模块决定。
//
// 包名里的 i 表示 infra：项目自己的基础库都放在 internal/infra/，包名以 i 开头。
package iagent
