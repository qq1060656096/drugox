package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v3"

	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mqueue"
)

// errNoPlace 表示在配置文件里找不到能自动加 topic、消费组的地方：没有这个连接，或者列表的写法不是改得了的那种。
var errNoPlace = errors.New("no place to add the item")

// itemPrefix 匹配列表项第一行开头的缩进和 "- "。
var itemPrefix = regexp.MustCompile(`^ *- +$`)

// configField 是要加进配置的列表项里的一项，value 是 string、int 或 []string。
type configField struct {
	key   string
	value any
}

// topicFields 返回 topic 在配置里的各项。
func topicFields(spec mqueue.TopicSpec) []configField {
	return []configField{
		{"name", spec.Name},
		{"partitions", spec.Partitions},
		{"retention", shortDuration(spec.Retention)},
	}
}

// groupFields 返回消费组在配置里的各项。命令行只给出 group_id、topic 和 auto_offset_reset，其余的项配置里都必填，
// 写上和 drugox module new 生成的一样的值；这样建的消费组没有死信消费组，所以次数用完后丢弃。
func groupFields(g mqueue.GroupInfo) []configField {
	return []configField{
		{"group_id", g.GroupID},
		{"topics", g.Topics},
		{"auto_offset_reset", string(g.AutoOffsetReset)},
		{"session_timeout", "45s"},
		{"auto_commit_interval", "1s"},
		{"handle_timeout", "30s"},
		{"attempts", 5},
		{"backoff", "1s"},
		{"on_exhausted", string(mqueue.ExhaustedDrop)},
	}
}

// kafkaConnection 返回 queue 段里名为 name 的 Kafka 连接的配置，可以直接拷贝到 drugox 生成的配置文件里，地址等要改成实际的值。
func kafkaConnection(name string) string {
	return connectionItem(name, []configField{
		{"driver", "kafka"},
		{"bootstrap_servers", "127.0.0.1:9092"},
		{"client_id", name},
		{"security_protocol", "PLAINTEXT"},
	})
}

// databaseConnection 同 kafkaConnection，返回数据库队列的连接，分组和连接写的是 drugox 生成的项目里队列用的库。
func databaseConnection(name string) string {
	return connectionItem(name, []configField{
		{"driver", "database"},
		{"database_group", "queue"},
		{"database_connection", "default"},
		{"poll_interval", "200ms"},
	})
}

// connectionItem 把连接写成 queue 段里的一项，options 是它的 connection 块。要分行写：
// 写成一行的 {...} 时，--save-config 没法往里加 topic 和消费组。
func connectionItem(name string, options []configField) string {
	lines := []string{"  - " + configField{"name", name}.String(), "    connection:"}
	return strings.Join(append(lines, blockItem("      ", options)...), "\n")
}

// saveRules 是 saveItems 怎么加一种项：加在连接的哪个列表里，每一项怎么写，各种情况的文字。文字都已经翻译，
// 参数里有 Name（项的名字）、Connection、File，noPlace 的还有 Item（要手动加的内容）。
type saveRules[T any] struct {
	section  string
	fields   func(T) []configField // 第一项是名字
	noPlace  func(vars map[string]any) string
	wouldAdd func(vars map[string]any) string
	added    func(vars map[string]any) string
}

// saveTopics 实现 queue topic create 的 --save-config，见 saveItems。
func saveTopics(lctx context.Context, cmd *cobra.Command, file string, targets []topicTarget, dryRun bool) error {
	_, err := saveItems(lctx, cmd, file, targets, saveRules[mqueue.TopicSpec]{
		section: "topics",
		fields:  topicFields,
		noPlace: func(vars map[string]any) string {
			return mlang.T(lctx, "app: cannot find where to add topic {{.Name}} in {{.File}}, add it to the topics of connection {{.Connection}} by hand: {{.Item}}", vars)
		},
		wouldAdd: func(vars map[string]any) string {
			return mlang.T(lctx, "would add topic {{.Name}} to connection {{.Connection}} in {{.File}}:", vars)
		},
		added: func(vars map[string]any) string {
			return mlang.T(lctx, "added topic {{.Name}} to connection {{.Connection}} in {{.File}}", vars)
		},
	}, dryRun)
	return err
}

// saveGroups 实现 queue consumer create 的 --save-config，见 saveItems。加进去的消费组还没有处理函数，应用启动不了，
// 在 stderr 提示要注册什么，以及次数用完的消息会被丢弃。
func saveGroups(lctx context.Context, cmd *cobra.Command, file string, targets []groupTarget, dryRun bool) error {
	added, err := saveItems(lctx, cmd, file, targets, saveRules[mqueue.GroupInfo]{
		section: "consumers",
		fields:  groupFields,
		noPlace: func(vars map[string]any) string {
			return mlang.T(lctx, "app: cannot find where to add consumer group {{.Name}} in {{.File}}, add it to the consumers of connection {{.Connection}} by hand: {{.Item}}", vars)
		},
		wouldAdd: func(vars map[string]any) string {
			return mlang.T(lctx, "would add consumer group {{.Name}} to connection {{.Connection}} in {{.File}}:", vars)
		},
		added: func(vars map[string]any) string {
			return mlang.T(lctx, "added consumer group {{.Name}} to connection {{.Connection}} in {{.File}}", vars)
		},
	}, dryRun)
	for _, t := range added {
		vars := map[string]any{"GroupID": t.item.GroupID, "Connection": t.conn.Name(),
			"Consumer": fmt.Sprintf("{Connection: %q, GroupID: %q, Handler: ...}", t.conn.Name(), t.item.GroupID)}
		fmt.Fprintln(cmd.ErrOrStderr(), mlang.T(lctx,
			"the application does not start until a module registers a handler for consumer group {{.GroupID}}, add this to its Consumers: {{.Consumer}}", vars))
		// module consumer add 的消费组只能有一个 topic
		if len(t.item.Topics) == 1 {
			vars["Topic"] = t.item.Topics[0]
			fmt.Fprintln(cmd.ErrOrStderr(), mlang.T(lctx,
				"or generate the handler and register it with go tool drugox module consumer add <module> --connection {{.Connection}} --topic {{.Topic}} --group {{.GroupID}}", vars))
		}
	}
	if len(added) > 0 {
		fmt.Fprintln(cmd.ErrOrStderr(), mlang.T(lctx,
			"messages are dropped when the attempts are used up; to keep them, change on_exhausted to dead_letter and add a dead letter topic and group"))
	}
	return err
}

// saveItems 把 targets 加进配置文件 file 里各自连接的列表 r.section，加完一次写回，每个打印一行结果，返回加上的；
// file 里已经有的不再加。dryRun 为 true 时不写，把要加的行打到 stderr，不返回加上的。
// 加不了的（如列表写成了 []）报错，提示手动加的内容，别的照样加。file 为空或 targets 为空时什么都不做。
func saveItems[T any](lctx context.Context, cmd *cobra.Command, file string, targets []createTarget[T], r saveRules[T], dryRun bool) ([]createTarget[T], error) {
	if file == "" || len(targets) == 0 {
		return nil, nil
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var errs []error
	var added []createTarget[T]
	varsOf := func(t createTarget[T]) map[string]any {
		return map[string]any{"Name": r.fields(t.item)[0].value, "Connection": t.conn.Name(), "File": file}
	}
	for _, t := range targets {
		fields, vars := r.fields(t.item), varsOf(t)
		out, lines, err := addItem(data, t.conn.Name(), r.section, fields)
		switch {
		case errors.Is(err, errNoPlace):
			vars["Item"] = flowItem(fields)
			errs = append(errs, errors.New(r.noPlace(vars)))
			continue
		case err != nil:
			vars["Error"] = err.Error()
			return nil, errors.Join(append(errs, errors.New(mlang.T(lctx, "app: cannot change {{.File}}: {{.Error}}", vars)))...)
		case len(lines) == 0:
			continue // 文件里已经有了
		}
		data = out
		if dryRun {
			fmt.Fprintln(cmd.ErrOrStderr(), r.wouldAdd(vars))
			for _, l := range lines {
				fmt.Fprintln(cmd.ErrOrStderr(), l)
			}
			continue
		}
		added = append(added, t)
	}
	if len(added) > 0 {
		if err := writeAtomic(file, data); err != nil {
			return nil, errors.Join(append(errs, err)...)
		}
		for _, t := range added {
			fmt.Fprintln(cmd.OutOrStdout(), r.added(varsOf(t)))
		}
	}
	return added, errors.Join(errs...)
}

// addItem 在配置文件的内容 data 里，给 queue 段名为 conn 的连接的列表 section（topics 或 consumers）末尾加上由 fields 组成的一项，
// fields 的第一项是名字，返回改好的内容和加上的行。已经有同名的项时原样返回 data，加上的行为空。
// 只在原文里插入几行，照最后一项的缩进和写法（一行的 {...} 或分行）写，注释、空行和别的内容都不动。
// 连接还没有这个列表时（如 drugox queue add 刚加上的连接）在连接的最后加上它。
// 连接写成一行的 {...}、列表不是分行写的、至少有一项的，或者改完后读出来不对时返回 errNoPlace；
// data 不是合法的 YAML 时返回解析的错误。
func addItem(data []byte, conn, section string, fields []configField) ([]byte, []string, error) {
	c, err := connectionNode(data, conn)
	if err != nil {
		return nil, nil, err
	}
	lines := strings.SplitAfter(string(data), "\n")
	var added []string // 要加的行
	var end int        // 加在第几行（从 1 起）之后
	if list := mapValue(c, section); list == nil {
		// 用 << 合并进来的连接可能在别处写了这个列表，这里再写一个会盖掉它
		if c.Style&yaml.FlowStyle != 0 || mapValue(c, "<<") != nil {
			return nil, nil, errNoPlace
		}
		indent := strings.Repeat(" ", c.Content[0].Column-1)
		added = append([]string{indent + section + ":"}, blockItem(indent+"  - ", fields)...)
		end = lastLine(c)
	} else {
		for _, item := range list.Content {
			if n := mapValue(item, fields[0].key); n != nil && n.Value == fields[0].value {
				return data, nil, nil
			}
		}
		if list.Kind != yaml.SequenceNode || list.Style&yaml.FlowStyle != 0 || len(list.Content) == 0 {
			return nil, nil, errNoPlace
		}
		last := list.Content[len(list.Content)-1]
		if last.Line < 1 || last.Line > len(lines) || last.Column < 1 || last.Column-1 > len(lines[last.Line-1]) {
			return nil, nil, errNoPlace
		}
		prefix := lines[last.Line-1][:last.Column-1]
		if !itemPrefix.MatchString(prefix) {
			return nil, nil, errNoPlace // 如 "-" 单独占一行的项
		}
		if last.Style&yaml.FlowStyle != 0 {
			added = []string{prefix + flowItem(fields)}
		} else {
			added = blockItem(prefix, fields)
		}
		end = lastLine(last)
	}
	eol := "\n"
	if strings.HasSuffix(lines[0], "\r\n") {
		eol = "\r\n"
	}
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
	if !hasItem(out, conn, section, fields) {
		return nil, nil, errNoPlace
	}
	return out, added, nil
}

// connectionNode 返回 data 里 queue 段名为 conn 的连接。data 不是合法的 YAML 时返回解析的错误；
// 找不到这个连接时返回 errNoPlace。
func connectionNode(data []byte, conn string) (*yaml.Node, error) {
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
			return c, nil
		}
	}
	return nil, errNoPlace
}

// hasItem 检查 data 里连接 conn 的列表 section 有各项都和 fields 一样的一项。
func hasItem(data []byte, conn, section string, fields []configField) bool {
	c, err := connectionNode(data, conn)
	if err != nil {
		return false
	}
	list := mapValue(c, section)
	if list == nil || list.Kind != yaml.SequenceNode {
		return false
	}
	want := make(map[string]any, len(fields))
	for _, f := range fields {
		want[f.key] = f.value
		if names, ok := f.value.([]string); ok {
			values := make([]any, len(names)) // YAML 的列表解码出来是 []any
			for i, n := range names {
				values[i] = n
			}
			want[f.key] = values
		}
	}
	return slices.ContainsFunc(list.Content, func(item *yaml.Node) bool {
		var got map[string]any
		return item.Decode(&got) == nil && reflect.DeepEqual(got, want)
	})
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

// blockItem 把 fields 写成分行的列表项，prefix 是第一行开头的缩进和 "- "。
func blockItem(prefix string, fields []configField) []string {
	lines := make([]string, len(fields))
	for i, f := range fields {
		lines[i] = prefix + f.String()
		prefix = strings.Repeat(" ", len(prefix))
	}
	return lines
}

// flowItem 把 fields 写成一行：{name: ..., partitions: ..., retention: ...}。
func flowItem(fields []configField) string {
	items := make([]string, len(fields))
	for i, f := range fields {
		items[i] = f.String()
	}
	return "{" + strings.Join(items, ", ") + "}"
}

// String 把 f 写成 YAML 的 key: value，列表写成一行的 [a, b]。
func (f configField) String() string {
	switch v := f.value.(type) {
	case string:
		return f.key + ": " + yamlString(v)
	case []string:
		items := make([]string, len(v))
		for i, s := range v {
			items[i] = yamlString(s)
		}
		return f.key + ": [" + strings.Join(items, ", ") + "]"
	default:
		return fmt.Sprintf("%s: %v", f.key, v)
	}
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
