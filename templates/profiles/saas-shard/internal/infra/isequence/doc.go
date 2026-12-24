// Package isequence 发号：在调用方的事务里从公共库的表 sequence 领下一个编号，如租户编号 GS000001、账号编号 00000001。
// 同时来领不会重号，事务回滚时号也退回去。
//
// 包名里的 i 表示 infra：项目自己的基础库都放在 internal/infra/，包名以 i 开头。
//
// 现在只有架子，还没有代码。
package isequence
