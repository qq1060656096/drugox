package cli

import (
	"cmp"
	"slices"
	"strings"
)

// hunk 是把旧内容变成新内容的一处改动，按行算。
type hunk struct {
	start, end int      // 旧内容里被换掉的行 [start, end)，两个相等时是只加不删
	lines      []string // 换成的行，为空时是只删不加
}

// patchContext 是位置有多处对得上时，前后最多各看几行来分辨。
const patchContext = 3

// splitLines 把 text 按行切开，每行带着自己的换行符，接起来就是原文。
func splitLines(text string) []string {
	if text == "" {
		return nil
	}
	lines := strings.SplitAfter(text, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// diffLines 返回把 a 变成 b 的改动，按在 a 里的位置从前到后排列。
func diffLines(a, b []string) []hunk {
	n, m := len(a), len(b)
	// lcs[i][j] 是 a[i:] 和 b[j:] 的最长公共子序列的长度
	lcs := make([][]int, n+1)
	for i := range lcs {
		lcs[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	var hunks []hunk
	i, j := 0, 0
	for i < n || j < m {
		if i < n && j < m && a[i] == b[j] {
			i, j = i+1, j+1
			continue
		}
		start, from := i, j
		for (i < n || j < m) && !(i < n && j < m && a[i] == b[j]) {
			if j == m || i < n && lcs[i+1][j] >= lcs[i][j+1] {
				i++
			} else {
				j++
			}
		}
		hunks = append(hunks, hunk{start: start, end: i, lines: b[from:j]})
	}
	return hunks
}

// patchLines 把 base 到 theirs 的改动做到 ours 上：ours 是 base 被人改过之后的样子。返回改好的内容，
// 和没法做的改动 missed（位置是 base 里的）。一处改动只在位置确定时才做：
//   - 被换掉的行在 ours 里只有一处，或者前后的行和 base 里一样的位置只有一处；
//   - 加在 base 末尾、顶格写的内容（配置的一个顶层段、Makefile 的一个目标），前后的行变了时加在 ours 末尾。
//
// 要加的行 ours 里已经有了的改动算做过了，所以对同一份 ours 做两遍和做一遍结果一样。
func patchLines(base, theirs, ours []string) (out []string, missed []hunk) {
	if slices.Equal(base, ours) {
		return theirs, nil
	}
	// 先在没动过的 ours 上给每处改动定好位置，再从后往前做：前面的改动不会挪动后面的位置，也不会改掉后面要对照的行
	type op struct {
		at, del, seq int
		lines        []string
	}
	var ops []op
	for _, h := range diffLines(base, theirs) {
		old, core := base[h.start:h.end], trimBlankLines(h.lines)
		if len(core) > 0 && indexLines(ours, core, 0) >= 0 || len(core) == 0 && len(old) == 0 {
			continue // 要加的行已经有了；只加空行的改动不做，免得每做一遍多一个空行
		}
		if at := locate(ours, base, h); at >= 0 {
			ops = append(ops, op{at: at, del: len(old), seq: len(ops), lines: h.lines})
			continue
		}
		if len(core) == 0 {
			continue // 要删的行已经不在了
		}
		if len(old) == 0 && h.start == len(base) && topLevel(core) {
			ops = append(ops, op{at: len(ours), seq: len(ops), lines: h.lines})
			continue
		}
		missed = append(missed, h)
	}
	// 位置相同的（都接在末尾）后做的会排到前面，所以同一个位置也从后往前做
	slices.SortFunc(ops, func(a, b op) int { return cmp.Or(cmp.Compare(b.at, a.at), cmp.Compare(b.seq, a.seq)) })
	out = slices.Clone(ours)
	for _, o := range ops {
		if n := len(out); o.at == n && n > 0 && !strings.HasSuffix(out[n-1], "\n") {
			out[n-1] += "\n" // 末尾没有换行时补上，接在后面的内容才另起一行
		}
		out = slices.Replace(out, o.at, o.at+o.del, o.lines...)
	}
	return out, missed
}

// locate 返回改动 h 在 ours 里的位置（被换掉的行的开头，或者要加的行放的地方），定不下来时返回 -1。
func locate(ours, base []string, h hunk) int {
	old := base[h.start:h.end]
	var all []int
	for at := indexLines(ours, old, 0); at >= 0; at = indexLines(ours, old, at+1) {
		all = append(all, at)
	}
	// 被换掉的行里有内容、在 ours 里又只有一处时，不看前后的行
	if len(all) == 1 && len(trimBlankLines(old)) > 0 {
		return all[0]
	}
	for k := 1; k <= patchContext; k++ {
		var match []int
		for _, at := range all {
			if sameContext(ours, base, at, at+len(old), h.start, h.end, k) {
				match = append(match, at)
			}
		}
		if len(match) <= 1 {
			if len(match) == 1 {
				return match[0]
			}
			return -1
		}
		all = match
	}
	return -1
}

// sameContext 报告 ours 的 [p, pe) 和 base 的 [s, e) 前后各 k 行是不是一样；一边先到文件头（尾）、另一边没到时不一样。
func sameContext(ours, base []string, p, pe, s, e, k int) bool {
	for d := 1; d <= k; d++ {
		if (p-d < 0) != (s-d < 0) || p-d >= 0 && ours[p-d] != base[s-d] {
			return false
		}
		if p-d < 0 {
			break
		}
	}
	for d := 0; d < k; d++ {
		oEnd, bEnd := pe+d >= len(ours), e+d >= len(base)
		if oEnd != bEnd || !oEnd && ours[pe+d] != base[e+d] {
			return false
		}
		if oEnd {
			break
		}
	}
	return true
}

// indexLines 返回 lines 里从 from 开始第一处连着出现 sub 的位置，没有时返回 -1；sub 为空时每个位置都算。
func indexLines(lines, sub []string, from int) int {
	for at := from; at+len(sub) <= len(lines); at++ {
		if slices.Equal(lines[at:at+len(sub)], sub) {
			return at
		}
	}
	return -1
}

// trimBlankLines 去掉 lines 开头和结尾的空行。
func trimBlankLines(lines []string) []string {
	blank := func(s string) bool { return strings.TrimSpace(s) == "" }
	for len(lines) > 0 && blank(lines[0]) {
		lines = lines[1:]
	}
	for len(lines) > 0 && blank(lines[len(lines)-1]) {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// topLevel 报告 lines 的第一行是不是顶格写的：这样的内容接在文件末尾不会落进别的段里。
func topLevel(lines []string) bool {
	return len(lines) > 0 && !strings.HasPrefix(lines[0], " ") && !strings.HasPrefix(lines[0], "\t")
}
