// Package biztest 是测试用的替身：内存里的 biz.CodeRepo（Repo）、把收到的验证码记在内存里的 biz.Sender（Sender）、
// 能往前拨的时钟（Clock）。只给单元测试用，不要在正式代码里引用。
package biztest
