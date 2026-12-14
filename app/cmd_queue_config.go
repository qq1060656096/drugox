package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v3"

	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mqueue"
)

// errNoPlace 表示在配置文件里找不到能自动加 topic 的地方：没有这个连接，或者 topics 的写法不是改得了的那种。
var errNoPlace = errors.New("no place to add the topic")

// itemPrefix 匹配列表项第一行开头的缩进和 "- "。
var itemPrefix = regexp.MustCompile(`^ *- +$`)

// saveTopics 实现 queue topic create 的 --save-config：把 targets 加进配置文件 file 里各自连接的 topics，
// 加完一次写回，每个打印一行结果；file 里已经有的不再加。dryRun 为 true 时不写，把要加的行打到 stderr。
// 加不了的（如 topics 写成了 []）报错，提示手动加的内容，别的照样加。file 为空或 targets 为空时什么都不做。
func saveTopics(lctx context.Context, cmd *cobra.Command, file string, targets []topicTarget, dryRun bool) error {
	if file == "" || len(targets) == 0 {
		return nil
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	var errs []error
	var added []topicTarget
	for _, t := range targets {
		vars := map[string]any{"Name": t.item.Name, "Connection": t.conn.Name(), "File": file}
		out, lines, err := addTopic(data, t.conn.Name(), t.item)
		switch {
		case errors.Is(err, errNoPlace):
			vars["Topic"] = flowTopic(t.item)
			errs = append(errs, errors.New(mlang.T(lctx,
				"app: cannot find where to add topic {{.Name}} in {{.File}}, add it to the topics of connection {{.Connection}} by hand: {{.Topic}}", vars)))
			continue
		case err != nil:
			vars["Error"] = err.Error()
			return errors.Join(append(errs, errors.New(mlang.T(lctx, "app: cannot add topics to {{.File}}: {{.Error}}", vars)))...)
		case len(lines) == 0:
			continue // 文件里已经有了
		}
		data = out
		if dryRun {
			fmt.Fprintln(cmd.ErrOrStderr(), mlang.T(lctx, "would add topic {{.Name}} to connection {{.Connection}} in {{.File}}:", vars))
			for _, l := range lines {
				fmt.Fprintln(cmd.ErrOrStderr(), l)
			}
			continue
		}
		added = append(added, t)
	}
	if len(added) > 0 {
		if err := writeAtomic(file, data); err != nil {
			return errors.Join(append(errs, err)...)
		}
		for _, t := range added {
			fmt.Fprintln(cmd.OutOrStdout(), mlang.T(lctx, "added topic {{.Name}} to connection {{.Connection}} in {{.File}}",
				map[string]any{"Name": t.item.Name, "Connection": t.conn.Name(), "File": file}))
		}
	}
	return errors.Join(errs...)
}

// addTopic 在配置文件的内容 data 里，给 queue 段名为 conn 的连接的 topics 末尾加上 spec，返回改好的内容和加上的行。
// 已经有这个 topic 时原样返回 data，加上的行为空。只在原文里插入几行，照最后一项的缩进和写法（一行的 {...} 或分行）写，
// 注释、空行和别的内容都不动。topics 不是分行写的、至少有一项的列表，或者改完后读出来不对时返回 errNoPlace；
// data 不是合法的 YAML 时返回解析的错误。
func addTopic(data []byte, conn string, spec mqueue.TopicSpec) ([]byte, []string, error) {
	topics, err := topicsNode(data, conn)
	if err != nil {
		return nil, nil, err
	}
	for _, item := range topics.Content {
		if n := mapValue(item, "name"); n != nil && n.Value == spec.Name {
			return data, nil, nil
		}
	}
	if topics.Style&yaml.FlowStyle != 0 || len(topics.Content) == 0 {
		return nil, nil, errNoPlace
	}
	last := topics.Content[len(topics.Content)-1]
	lines := strings.SplitAfter(string(data), "\n")
	if last.Line < 1 || last.Line > len(lines) || last.Column < 1 || last.Column-1 > len(lines[last.Line-1]) {
		return nil, nil, errNoPlace
	}
	prefix := lines[last.Line-1][:last.Column-1]
	if !itemPrefix.MatchString(prefix) {
		return nil, nil, errNoPlace // 如 "-" 单独占一行的项
	}
	var added []string
	if last.Style&yaml.FlowStyle != 0 {
		added = []string{prefix + flowTopic(spec)}
	} else {
		indent := strings.Repeat(" ", len(prefix))
		added = []string{
			prefix + "name: " + yamlString(spec.Name),
			indent + "partitions: " + strconv.Itoa(spec.Partitions),
			indent + "retention: " + shortDuration(spec.Retention),
		}
	}
	eol := "\n"
	if strings.HasSuffix(lines[0], "\r\n") {
		eol = "\r\n"
	}
	end := lastLine(last) // 插在最后一项的最后一行之后
	var b strings.Builder
	for _, l := range lines[:end] {
		b.WriteString(l)
	}
	if !strings.HasSuffix(lines[end-1], "\n") {
		b.WriteString(eol)
	}
	for _, l := range added {
		b.WriteString(l + eol)
	}
	for _, l := range lines[end:] {
		b.WriteString(l)
	}
	out := []byte(b.String())
	if !hasTopic(out, conn, spec) {
		return nil, nil, errNoPlace
	}
	return out, added, nil
}

// topicsNode 返回 data 里 queue 段名为 conn 的连接的 topics。data 不是合法的 YAML 时返回解析的错误；
// 找不到这个连接、它没有 topics 或 topics 不是列表时返回 errNoPlace。
func topicsNode(data []byte, conn string) (*yaml.Node, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	if len(doc.Content) == 0 {
		return nil, errNoPlace
	}
	queue := mapValue(doc.Content[0], "queue")
	if queue == nil || queue.Kind != yaml.SequenceNode {
		return nil, errNoPlace
	}
	for _, c := range queue.Content {
		if n := mapValue(c, "name"); n != nil && n.Value == conn {
			topics := mapValue(c, "topics")
			if topics == nil || topics.Kind != yaml.SequenceNode {
				return nil, errNoPlace
			}
			return topics, nil
		}
	}
	return nil, errNoPlace
}

// hasTopic 检查 data 里连接 conn 的 topics 有名字、分区数、保留时间都和 spec 一样的一项。
func hasTopic(data []byte, conn string, spec mqueue.TopicSpec) bool {
	topics, err := topicsNode(data, conn)
	if err != nil {
		return false
	}
	for _, item := range topics.Content {
		var t struct {
			Name       string `yaml:"name"`
			Partitions int    `yaml:"partitions"`
			Retention  string `yaml:"retention"`
		}
		if item.Decode(&t) != nil || t.Name != spec.Name {
			continue
		}
		d, err := time.ParseDuration(t.Retention)
		return err == nil && t.Partitions == spec.Partitions && d == spec.Retention
	}
	return false
}

// mapValue 返回映射 n 里 key 对应的值，n 不是映射或没有这个 key 时返回 nil。
func mapValue(n *yaml.Node, key string) *yaml.Node {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}

// lastLine 返回 n 和它下面所有节点所在的最大行号。
func lastLine(n *yaml.Node) int {
	end := n.Line
	for _, c := range n.Content {
		end = max(end, lastLine(c))
	}
	return end
}

// flowTopic 把 spec 写成一行：{name: ..., partitions: ..., retention: ...}。
func flowTopic(spec mqueue.TopicSpec) string {
	return fmt.Sprintf("{name: %s, partitions: %d, retention: %s}", yamlString(spec.Name), spec.Partitions, shortDuration(spec.Retention))
}

// yamlString 把 s 写成 YAML 的字符串，读回来还是 s 的才不加引号（如 123、true 要加）。
func yamlString(s string) string {
	b, err := yaml.Marshal(s)
	if err != nil {
		return strconv.Quote(s)
	}
	return strings.TrimSuffix(string(b), "\n")
}

// writeAtomic 把 data 写进 name，保留原来的权限：先在同一目录写临时文件，再 rename 覆盖，中途出错不会留下写了一半的文件。
// name 是符号链接时写到它指向的文件。
func writeAtomic(name string, data []byte) error {
	path, err := filepath.EvalSymlinks(name)
	if err != nil {
		return err
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name()) // rename 成功后临时文件已不存在，删除失败可以忽略
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Chmod(info.Mode().Perm()); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
