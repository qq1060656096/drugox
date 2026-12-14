package app

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mqueue"
)

func TestAddTopic(t *testing.T) {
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
			name: "already there", data: block, conn: "main", spec: mqueue.TopicSpec{Name: "order.dlq", Partitions: 9},
			want: block,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, added, err := addTopic([]byte(tt.data), tt.conn, tt.spec)
			require.NoError(t, err)
			assert.Equal(t, tt.want, string(out))
			assert.Equal(t, tt.added, added)
		})
	}

	for name, data := range map[string]string{
		"no queue section":     "app: {name: x}\n",
		"no such connection":   "queue:\n  - name: other\n    topics:\n      - {name: a, partitions: 1, retention: 1h}\n",
		"no topics":            "queue:\n  - name: main\n    producers: []\n",
		"empty topics":         "queue:\n  - name: main\n    topics: []\n",
		"flow topics":          "queue:\n  - name: main\n    topics: [{name: a, partitions: 1, retention: 1h}]\n",
		"dash on its own line": "queue:\n  - name: main\n    topics:\n      -\n        name: a\n        partitions: 1\n        retention: 1h\n",
		"empty file":           "",
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := addTopic([]byte(data), "main", refunded)
			assert.ErrorIs(t, err, errNoPlace)
		})
	}

	_, _, err := addTopic([]byte("queue: [\n"), "main", refunded)
	require.Error(t, err)
	assert.NotErrorIs(t, err, errNoPlace, "invalid YAML reports the parse error")
}
