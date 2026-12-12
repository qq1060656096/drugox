package extract

import (
	"go/token"
	"path/filepath"
	"strings"
)

// GroupByDir 按文件所在的模块目录给 msgs 分组：位置在 <moduleRoot>/<模块名>/ 下的
// 归到该模块，其他（包括直接位于 moduleRoot 下的文件和没有位置的消息）归到 ""（项目级）。
//
// 一条消息出现在多个分组时，每个分组各有一份，Positions 只含属于该分组的位置。
// 分组内的顺序和 msgs 一致。路径可以是相对路径（相对当前目录）或绝对路径。
func GroupByDir(msgs []Message, moduleRoot string) map[string][]Message {
	root := absPath(moduleRoot)
	groups := make(map[string][]Message)
	for _, m := range msgs {
		if len(m.Positions) == 0 {
			groups[""] = append(groups[""], m)
			continue
		}
		byModule := make(map[string][]token.Position)
		for _, pos := range m.Positions {
			name := moduleOf(root, pos.Filename)
			byModule[name] = append(byModule[name], pos)
		}
		for name, positions := range byModule {
			g := m
			g.Positions = positions
			groups[name] = append(groups[name], g)
		}
	}
	return groups
}

// moduleOf 返回文件 filename 所属的模块名，即它在 root 下的第一级目录名；
// 不在 root 的某个子目录里时返回 ""。
func moduleOf(root, filename string) string {
	rel, err := filepath.Rel(root, absPath(filename))
	if err != nil {
		return ""
	}
	name, _, ok := strings.Cut(filepath.ToSlash(rel), "/")
	if !ok || name == ".." {
		return ""
	}
	return name
}

// absPath 返回 path 的绝对路径，出错时（取不到当前目录）原样返回。
func absPath(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		return abs
	}
	return path
}
