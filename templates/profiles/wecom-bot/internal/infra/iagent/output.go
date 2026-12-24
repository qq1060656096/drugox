package iagent

import (
	"bytes"
	"strings"
)

const (
	// maxStdout 是标准输出最多收多少字节。
	maxStdout = 1 << 20
	// maxStderr 是标准错误留最后多少字节。
	maxStderr = 2 << 10
)

// head 收标准输出，只留最前面的 maxStdout 字节，多出来的丢掉。
//
// Write 总是报告全部写完：返回错误的话 os/exec 就不再读管道，CLI 会因为写不进去而出错。
type head struct {
	buf   bytes.Buffer
	total int // 一共写了多少字节，包括丢掉的
}

// Write 实现 io.Writer。
func (h *head) Write(p []byte) (int, error) {
	h.total += len(p)
	h.buf.Write(p[:min(len(p), maxStdout-h.buf.Len())])
	return len(p), nil
}

// String 返回留下的内容。丢掉过内容时，末尾可能是半个字符，去掉它。
func (h *head) String() string {
	if h.total > h.buf.Len() {
		return strings.ToValidUTF8(h.buf.String(), "")
	}
	return h.buf.String()
}

// tail 收标准错误，只留最后的 maxStderr 字节。
type tail struct {
	buf []byte
}

// Write 实现 io.Writer，和 head 一样总是报告全部写完。
func (t *tail) Write(p []byte) (int, error) {
	t.buf = append(t.buf, p...)
	if extra := len(t.buf) - maxStderr; extra > 0 {
		t.buf = append(t.buf[:0], t.buf[extra:]...)
	}
	return len(p), nil
}

// String 返回留下的内容，去掉首尾的空白和开头可能有的半个字符。
func (t *tail) String() string {
	return strings.TrimSpace(strings.ToValidUTF8(string(t.buf), ""))
}
