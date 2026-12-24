package app

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mqueue"
)

func TestAddItemTopic(t *testing.T) {
	refunded := mqueue.TopicSpec{Name: "order.refunded", Partitions: 6, Retention: 168 * time.Hour}
	// block 是分行写的配置：注释、空行、后面的连接都要原样留着
	const block = `# 消息队列
queue:
  - name: main
    connection:
      driver: database
    # 这个连接上的 topic
    topics:
      - name: order.created     # 下单
        partitions: 3
        retention: 168h

      - name: order.dlq
        partitions: 1
        retention: 720h         # 死信保留 30 天
    # 生产者
    producers:
      - {name: order, delivery_timeout: 5s}
  - name: events
    connection: {driver: kafka}
    topics:
      - {name: audit.log, partitions: 1, retention: 24h}
`
	tests := []struct {
		name  string
		data  string
		conn  string
		spec  mqueue.TopicSpec
		want  string
		added []string
	}{
		{
			name: "block", data: block, conn: "main", spec: refunded,
			want: strings.Replace(block, "        retention: 720h         # 死信保留 30 天\n",
				"        retention: 720h         # 死信保留 30 天\n"+
					"      - name: order.refunded\n"+
					"        partitions: 6\n"+
					"        retention: 168h\n", 1),
			added: []string{"      - name: order.refunded", "        partitions: 6", "        retention: 168h"},
		},
		{
			name: "flow items, the last connection", data: block, conn: "events", spec: refunded,
			want:  block + "      - {name: order.refunded, partitions: 6, retention: 168h}\n",
			added: []string{"      - {name: order.refunded, partitions: 6, retention: 168h}"},
		},
		{
			name: "names that need quotes, forever", conn: "events", spec: mqueue.TopicSpec{Name: "123", Partitions: 1},
			data:  "queue:\n- name: events\n  topics:\n  -   {name: a, partitions: 1, retention: 1h}",
			want:  "queue:\n- name: events\n  topics:\n  -   {name: a, partitions: 1, retention: 1h}\n  -   {name: \"123\", partitions: 1, retention: 0s}\n",
			added: []string{`  -   {name: "123", partitions: 1, retention: 0s}`},
		},
		{
			name: "crlf", conn: "main", spec: refunded,
			data:  "queue:\r\n  - name: main\r\n    topics:\r\n      - name: a\r\n        partitions: 1\r\n        retention: 1h\r\n",
			want:  "queue:\r\n  - name: main\r\n    topics:\r\n      - name: a\r\n        partitions: 1\r\n        retention: 1h\r\n      - name: order.refunded\r\n        partitions: 6\r\n        retention: 168h\r\n",
			added: []string{"      - name: order.refunded", "        partitions: 6", "        retention: 168h"},
		},
		{
			name: "no topics, comments after the connection", conn: "main", spec: refunded,
			data: "queue:\n  - name: main   # 连接名\n    connection:\n      driver: database\n      poll_interval: 200ms   # 间隔\n\n" +
				"  # 另一个连接\n  - name: events\n    connection: {driver: kafka}\n",
			want: "queue:\n  - name: main   # 连接名\n    connection:\n      driver: database\n      poll_interval: 200ms   # 间隔\n" +
				"    topics:\n      - name: order.refunded\n        partitions: 6\n        retention: 168h\n\n" +
				"  # 另一个连接\n  - name: events\n    connection: {driver: kafka}\n",
			added: []string{"    topics:", "      - name: order.refunded", "        partitions: 6", "        retention: 168h"},
		},
		{
			name: "no topics, no newline at the end", conn: "main", spec: refunded,
			data:  "queue:\n- name: main\n  connection: {driver: database}",
			want:  "queue:\n- name: main\n  connection: {driver: database}\n  topics:\n    - name: order.refunded\n      partitions: 6\n      retention: 168h\n",
			added: []string{"  topics:", "    - name: order.refunded", "      partitions: 6", "      retention: 168h"},
		},
		{
			name: "already there", data: block, conn: "main", spec: mqueue.TopicSpec{Name: "order.dlq", Partitions: 9},
			want: block,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, added, err := addItem([]byte(tt.data), tt.conn, "topics", topicFields(tt.spec))
			require.NoError(t, err)
			assert.Equal(t, tt.want, string(out))
			assert.Equal(t, tt.added, added)
		})
	}

	for name, data := range map[string]string{
		"no queue section":     "app: {name: x}\n",
		"no such connection":   "queue:\n  - name: other\n    topics:\n      - {name: a, partitions: 1, retention: 1h}\n",
		"flow connection":      "queue:\n  - {name: main, connection: {driver: kafka}}\n",
		"merged connection":    "base: &base\n  topics:\n    - {name: a, partitions: 1, retention: 1h}\nqueue:\n  - <<: *base\n    name: main\n",
		"null topics":          "queue:\n  - name: main\n    topics:\n",
		"empty topics":         "queue:\n  - name: main\n    topics: []\n",
		"flow topics":          "queue:\n  - name: main\n    topics: [{name: a, partitions: 1, retention: 1h}]\n",
		"dash on its own line": "queue:\n  - name: main\n    topics:\n      -\n        name: a\n        partitions: 1\n        retention: 1h\n",
		"empty file":           "",
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := addItem([]byte(data), "main", "topics", topicFields(refunded))
			assert.ErrorIs(t, err, errNoPlace)
		})
	}

	_, _, err := addItem([]byte("queue: [\n"), "main", "topics", topicFields(refunded))
	require.Error(t, err)
	assert.NotErrorIs(t, err, errNoPlace, "invalid YAML reports the parse error")
}

func TestAddItemGroup(t *testing.T) {
	group := groupFields(mqueue.GroupInfo{GroupID: "group2", Topics: []string{"topic1", "123"}, AutoOffsetReset: mqueue.OffsetEarliest})
	const flow = `{group_id: group2, topics: [topic1, "123"], auto_offset_reset: earliest, session_timeout: 45s, ` +
		`auto_commit_interval: 1s, handle_timeout: 30s, attempts: 5, backoff: 1s, on_exhausted: drop}`
	block := func(indent string) string {
		return indent + "- group_id: group2\n" +
			indent + "  topics: [topic1, \"123\"]\n" +
			indent + "  auto_offset_reset: earliest\n" +
			indent + "  session_timeout: 45s\n" +
			indent + "  auto_commit_interval: 1s\n" +
			indent + "  handle_timeout: 30s\n" +
			indent + "  attempts: 5\n" +
			indent + "  backoff: 1s\n" +
			indent + "  on_exhausted: drop\n"
	}
	const head = "queue:\n  - name: main\n    topics:\n      - {name: topic1, partitions: 3, retention: 7h}\n"
	const tail = "\n# 日志\nlog: {level: info}\n"
	tests := []struct{ name, data, want string }{
		{"no consumers", head + tail, head + "    consumers:\n" + block("      ") + tail},
		{"block", head + "    consumers:\n      - group_id: a   # 第一个\n        topics: [topic1]\n" + tail,
			head + "    consumers:\n      - group_id: a   # 第一个\n        topics: [topic1]\n" + block("      ") + tail},
		{"flow items", head + "    consumers:\n      - {group_id: a, topics: [topic1]}\n" + tail,
			head + "    consumers:\n      - {group_id: a, topics: [topic1]}\n      - " + flow + "\n" + tail},
		{"already there", head + "    consumers:\n      - {group_id: group2, topics: [topic1]}\n",
			head + "    consumers:\n      - {group_id: group2, topics: [topic1]}\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, _, err := addItem([]byte(tt.data), "main", "consumers", group)
			require.NoError(t, err)
			assert.Equal(t, tt.want, string(out))
		})
	}

	assert.Equal(t, flow, flowItem(group))
	_, _, err := addItem([]byte(head+"    consumers: []\n"), "main", "consumers", group)
	assert.ErrorIs(t, err, errNoPlace)
}
