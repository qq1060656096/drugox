package cli

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// patch 用 patchLines 把 base 到 theirs 的改动做到 ours 上，返回改好的内容和没做的改动要加的行（每处一个字符串）。
func patch(base, theirs, ours string) (out string, missed []string) {
	lines, hunks := patchLines(splitLines(base), splitLines(theirs), splitLines(ours))
	for _, h := range hunks {
		missed = append(missed, strings.Join(h.lines, ""))
	}
	return strings.Join(lines, ""), missed
}

func TestSplitLines(t *testing.T) {
	assert.Nil(t, splitLines(""))
	assert.Equal(t, []string{"a\n", "b\n"}, splitLines("a\nb\n"))
	assert.Equal(t, []string{"a\n", "\n", "b"}, splitLines("a\n\nb"), "a last line without a newline is kept as it is")
}

func TestDiffLines(t *testing.T) {
	tests := []struct {
		name string
		a, b string
		want []hunk
	}{
		{name: "same", a: "a\nb\n", b: "a\nb\n"},
		{name: "insert in the middle", a: "a\nc\n", b: "a\nb\nc\n", want: []hunk{{start: 1, end: 1, lines: []string{"b\n"}}}},
		{name: "append", a: "a\n", b: "a\nb\nc\n", want: []hunk{{start: 1, end: 1, lines: []string{"b\n", "c\n"}}}},
		{name: "replace", a: "a\nb\nc\n", b: "a\nx\nc\n", want: []hunk{{start: 1, end: 2, lines: []string{"x\n"}}}},
		{name: "delete", a: "a\nb\nc\n", b: "a\nc\n", want: []hunk{{start: 1, end: 2, lines: []string{}}}},
		{name: "two changes", a: "a\nb\nc\nd\n", b: "x\na\nb\nc\ny\n", want: []hunk{
			{start: 0, end: 0, lines: []string{"x\n"}}, {start: 3, end: 4, lines: []string{"y\n"}}}},
		{name: "from nothing", b: "a\n", want: []hunk{{start: 0, end: 0, lines: []string{"a\n"}}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := diffLines(splitLines(tt.a), splitLines(tt.b))
			assert.Len(t, got, len(tt.want))
			for i := range min(len(got), len(tt.want)) {
				assert.Equal(t, tt.want[i].start, got[i].start)
				assert.Equal(t, tt.want[i].end, got[i].end)
				assert.Equal(t, strings.Join(tt.want[i].lines, ""), strings.Join(got[i].lines, ""))
			}
		})
	}
}

func TestPatchLines(t *testing.T) {
	// 一个配置文件的样子：一个嵌套的段、一个顶层段；改动是在嵌套的段里加一组、在末尾加一个顶层段
	const base = "db:\n  default:\n    driver: sqlite\n    conns: 1\n\ncache:\n  driver: none\n"
	const theirs = "db:\n  default:\n    driver: sqlite\n    conns: 1\n  queue:\n    driver: sqlite\n\ncache:\n  driver: none\n\nqueue:\n  - name: main\n"
	const nested, top = "  queue:\n    driver: sqlite\n", "\nqueue:\n  - name: main\n"

	tests := []struct {
		name       string
		ours       string
		want       string
		wantMissed []string
	}{
		{name: "untouched file becomes the new one", ours: base, want: theirs},
		{name: "edit away from the changes", ours: strings.Replace(base, "driver: sqlite", "driver: sqlite  # mine", 1),
			want: strings.Replace(theirs, "driver: sqlite", "driver: sqlite  # mine", 1)},
		{name: "line before a nested change edited",
			ours:       strings.Replace(base, "conns: 1", "conns: 9", 1),
			want:       strings.Replace(base, "conns: 1", "conns: 9", 1) + top,
			wantMissed: []string{nested}},
		{name: "lines added after a nested change",
			ours:       strings.Replace(base, "conns: 1\n", "conns: 1\n  other:\n    driver: sqlite\n", 1),
			want:       strings.Replace(base, "conns: 1\n", "conns: 1\n  other:\n    driver: sqlite\n", 1) + top,
			wantMissed: []string{nested}},
		{name: "top-level text goes to the end when the end has changed",
			ours: base + "\nmine:\n  a: 1\n",
			want: strings.Replace(theirs, top, "", 1) + "\nmine:\n  a: 1\n" + top},
		{name: "end without a newline", ours: base + "mine: 1",
			want: strings.Replace(theirs, top, "", 1) + "mine: 1\n" + top},
		{name: "already made by hand", ours: theirs, want: theirs},
		{name: "partly made by hand",
			ours: strings.Replace(base, "conns: 1\n", "conns: 1\n"+nested, 1) + "\nmine: 1\n",
			want: strings.Replace(base, "conns: 1\n", "conns: 1\n"+nested, 1) + "\nmine: 1\n" + top},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, missed := patch(base, theirs, tt.ours)
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.wantMissed, missed)
			again, _ := patch(base, theirs, got)
			assert.Equal(t, got, again, "patching twice changes nothing more")
		})
	}
}

func TestPatchLinesPlacement(t *testing.T) {
	t.Run("nested text is not appended when the end has changed", func(t *testing.T) {
		got, missed := patch("a:\n  b: 1\n", "a:\n  b: 1\n  c: 2\n", "a:\n  b: 1\nmine: 1\n")
		assert.Equal(t, "a:\n  b: 1\nmine: 1\n", got, "it would land in another section")
		assert.Equal(t, []string{"  c: 2\n"}, missed)
	})
	t.Run("replaced line found by itself", func(t *testing.T) {
		got, missed := patch("x\nold\ny\n", "x\nnew\ny\n", "mine\nold\nmore\n")
		assert.Equal(t, "mine\nnew\nmore\n", got)
		assert.Empty(t, missed)
	})
	t.Run("replaced line edited", func(t *testing.T) {
		got, missed := patch("x\nold\ny\n", "x\nnew\ny\n", "x\nold mine\ny\n")
		assert.Equal(t, "x\nold mine\ny\n", got)
		assert.Equal(t, []string{"new\n"}, missed)
	})
	t.Run("more context tells two places apart", func(t *testing.T) {
		// 两处的前后一行都是 run 和空行，往前多看一行才分得开
		const base = "a:\n\trun\n\nb:\n\trun\n\n"
		const theirs = "a:\n\trun\n\nb:\n\trun\n\textra\n\n"
		got, missed := patch(base, theirs, "# mine\n"+base)
		assert.Equal(t, "# mine\n"+theirs, got)
		assert.Empty(t, missed)
	})
	t.Run("two places that cannot be told apart", func(t *testing.T) {
		const block = "x:\n\trun\n\n"
		// 末尾多了一行，哪一处都不在文件末尾，往外多看几行也分不开
		const ours = "b\n" + block + block + block + "end\n"
		got, missed := patch("a\n"+block, "a\n"+strings.Replace(block, "\trun\n", "\trun\n\textra\n", 1), ours)
		assert.Equal(t, ours, got)
		assert.Equal(t, []string{"\textra\n"}, missed)
	})
	t.Run("several changes keep their order", func(t *testing.T) {
		got, missed := patch("a\nb\nc\n", "a\n1\nb\n2\nc\n\n3\n\n4\n", "a\nb\nc\nmine\n")
		assert.Equal(t, "a\n1\nb\n2\nc\nmine\n\n3\n\n4\n", got)
		assert.Empty(t, missed)
	})
}
