package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/qq1060656096/drugox/templates"
)

// queueSections 是模块在 queue 段的一个连接下要加的三种配置，按骨架配置文件里的顺序。
var queueSections = []string{"topics", "producers", "consumers"}

// queueNameKeys 是每种配置里一项的名字：topic 和生产者是 name，消费组是 group_id。
var queueNameKeys = map[string]string{"topics": "name", "producers": "name", "consumers": "group_id"}

// queueConfig 是模块要加进 config/config.yaml 的 queue 段的配置：种类（topics、producers、consumers）
// → 渲染好的列表项，和样板的 _templates/<种类>.yaml 一样是 YAML 文本，以换行结尾。没有的种类不在里面。
type queueConfig map[string]string

// sampleQueue 是渲染样板的 _templates/<种类>.yaml 用的数据：项目的能力，加上 --consume 的 topic 是不是已经在配置里。
type sampleQueue struct {
	stack
	TopicDeclared bool // 已经在配置里，不再加，只加死信 topic 和消费组
}

// loadQueueConfig 按打开的功能 on 处理样板 sample 的 _templates/<种类>.yaml 里的功能标记，用 data 渲染，再用 r 把
// 样板名换成新模块的名字，名字变长变短后行尾注释仍然对齐在原来的列。
func loadQueueConfig(src fs.FS, sample string, data sampleQueue, on featureSet, r *strings.Replacer) (queueConfig, error) {
	q := queueConfig{}
	for _, sec := range queueSections {
		name := path.Join(templates.ModuleRoot, sample, templates.MetaDir, sec+".yaml")
		text, err := fs.ReadFile(src, name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if text, _, err = applyFeatures(name, text, on); err != nil {
			return nil, err
		}
		var buf bytes.Buffer
		if err := render(&buf, name, string(text), data); err != nil {
			return nil, err
		}
		if items := strings.Trim(replaceAligned(r, buf.String()), "\n"); strings.TrimSpace(items) != "" {
			q[sec] = items + "\n"
		}
	}
	return q, nil
}

// replaceAligned 用 r 替换 YAML 文本 text 的每一行，行尾注释（# 前面有空格）保持在原来的列；
// 替换后放不下时和内容隔一个空格。
func replaceAligned(r *strings.Replacer, text string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		code, comment, ok := strings.Cut(line, " #")
		if !ok || strings.TrimSpace(code) == "" {
			lines[i] = r.Replace(line)
			continue
		}
		col := len(code) + 1 // # 在原来这一行里的位置
		code = strings.TrimRight(r.Replace(code), " ")
		lines[i] = code + strings.Repeat(" ", max(1, col-len(code))) + "#" + r.Replace(comment)
	}
	return strings.Join(lines, "\n")
}

// names 返回种类 sec 的各项的名字，按配置里的顺序。
func (q queueConfig) names(sec string) ([]string, error) {
	var items []map[string]any
	if err := yaml.Unmarshal([]byte(reindent(q[sec], 0)), &items); err != nil {
		return nil, fmt.Errorf("%s: %w", sec, err)
	}
	var names []string
	for _, it := range items {
		name, _ := it[queueNameKeys[sec]].(string)
		if name == "" {
			return nil, fmt.Errorf("%s: an item has no %s", sec, queueNameKeys[sec])
		}
		names = append(names, name)
	}
	return names, nil
}

// snippet 返回手工加配置时要写在连接下面的内容：各个种类的键和列表项，缩进和骨架的配置文件一样。
func (q queueConfig) snippet() string {
	var b strings.Builder
	for _, sec := range queueSections {
		if q[sec] != "" {
			b.WriteString("    " + sec + ":\n" + reindent(q[sec], 6))
		}
	}
	return b.String()
}

// existingQueueNames 返回配置 cfg（readYAML 读出的）里 queue 段连接 conn 下已有的名字：种类 → 名字。
// 没有这个连接时返回空的 map。
func existingQueueNames(cfg map[string]any, conn string) map[string][]string {
	found := map[string][]string{}
	conns, _ := lookup(cfg, "queue").([]any)
	for _, c := range conns {
		if name, _ := lookup(c, "name").(string); name != conn {
			continue
		}
		for _, sec := range queueSections {
			items, _ := lookup(c, sec).([]any)
			for _, it := range items {
				if name, ok := lookup(it, queueNameKeys[sec]).(string); ok {
					found[sec] = append(found[sec], name)
				}
			}
		}
	}
	return found
}

// addQueueConfig 返回在配置文件 src 的 queue 段连接 conn 下加上 q 之后的内容：已有的列表接在最后一项后面，
// 没有的键加在连接的最后。只插入文字，原有的内容、注释和格式不变。找不到这个连接、连接或列表不是
// 块格式（如写成 [a, b]）、插入后读出来不对时返回错误，说明原因，这时要手工加。
func addQueueConfig(src []byte, conn string, q queueConfig) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(src, &doc); err != nil {
		return nil, err
	}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("the file is not a YAML mapping")
	}
	queue := mappingValue(doc.Content[0], "queue")
	if queue == nil {
		return nil, errors.New("there is no queue section")
	}
	if queue.Kind != yaml.SequenceNode || queue.Style&yaml.FlowStyle != 0 {
		return nil, errors.New("queue is not a block list")
	}
	var item *yaml.Node
	for _, it := range queue.Content {
		if n := mappingValue(it, "name"); n != nil && n.Kind == yaml.ScalarNode && n.Value == conn {
			item = it
		}
	}
	if item == nil {
		return nil, fmt.Errorf("queue has no connection named %s", conn)
	}
	if item.Kind != yaml.MappingNode || item.Style&yaml.FlowStyle != 0 {
		return nil, fmt.Errorf("queue connection %s is not a block mapping", conn)
	}

	// 在第几行（从 1 起）后面插入。同一行后面先放接在已有列表后的项，再放新加的键，
	// 否则新加的键会把后面的项收进自己的列表
	type insert struct{ items, keys string }
	inserts := map[int]*insert{}
	at := func(line int) *insert {
		if inserts[line] == nil {
			inserts[line] = &insert{}
		}
		return inserts[line]
	}
	keyIndent := item.Content[0].Column - 1
	for _, sec := range queueSections {
		if q[sec] == "" {
			continue
		}
		v := mappingValue(item, sec)
		switch {
		case v == nil:
			at(lastLine(item)).keys += strings.Repeat(" ", keyIndent) + sec + ":\n" + reindent(q[sec], keyIndent+2)
		case v.Kind == yaml.SequenceNode && v.Style&yaml.FlowStyle == 0 && len(v.Content) > 0:
			at(lastLine(v)).items += reindent(q[sec], v.Column-1)
		default:
			return nil, fmt.Errorf("%s of queue connection %s is not a block list", sec, conn)
		}
	}

	newline := "\n"
	if bytes.Contains(src, []byte("\r\n")) {
		newline = "\r\n"
	}
	var out strings.Builder
	lines := strings.SplitAfter(string(src), "\n")
	for i, line := range lines {
		out.WriteString(line)
		if in := inserts[i+1]; in != nil {
			if !strings.HasSuffix(line, "\n") {
				out.WriteString(newline)
			}
			out.WriteString(strings.ReplaceAll(in.items+in.keys, "\n", newline))
		}
	}

	// 插入后再读一遍，确认每一项都加到了这个连接下面
	var cfg map[string]any
	if err := yaml.Unmarshal([]byte(out.String()), &cfg); err != nil {
		return nil, fmt.Errorf("the result does not parse: %w", err)
	}
	have := existingQueueNames(cfg, conn)
	for _, sec := range queueSections {
		names, err := q.names(sec)
		if err != nil {
			return nil, err
		}
		for _, name := range names {
			if !slices.Contains(have[sec], name) {
				return nil, fmt.Errorf("%s %s is not under queue connection %s after inserting", sec, name, conn)
			}
		}
	}
	return []byte(out.String()), nil
}

// mappingValue 返回 YAML 映射节点 m 里键 key 的值，m 不是映射或者没有这个键时返回 nil。
func mappingValue(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

// lastLine 返回节点 n 的内容占到的最后一行（从 1 起）：n 和它所有子节点的最后一行里最大的。
// 字面和折叠格式（| 和 >）的多行字符串按内容的行数往后算。
func lastLine(n *yaml.Node) int {
	last := n.Line
	if n.Kind == yaml.ScalarNode && n.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0 {
		last += strings.Count(strings.TrimRight(n.Value, "\n"), "\n") + 1
	}
	for _, c := range n.Content {
		last = max(last, lastLine(c))
	}
	return last
}

// reindent 把文本 text 的每一行整体移到最少缩进为 n 个空格，空行保持为空，结果以换行结尾。
func reindent(text string, n int) string {
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	least := -1
	for _, l := range lines {
		if strings.TrimSpace(l) == "" {
			continue
		}
		if ind := len(l) - len(strings.TrimLeft(l, " ")); least < 0 || ind < least {
			least = ind
		}
	}
	var b strings.Builder
	for _, l := range lines {
		if strings.TrimSpace(l) != "" {
			b.WriteString(strings.Repeat(" ", n) + l[least:])
		}
		b.WriteString("\n")
	}
	return b.String()
}
