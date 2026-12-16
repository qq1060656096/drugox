package cli

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testQueueConfig 是测试用的一个模块的队列配置，缩进和样板的 _templates/ 一样。
var testQueueConfig = queueConfig{
	"topics":    "      - name: x.created\n        partitions: 1\n",
	"producers": "      - name: x\n",
	"consumers": "      - group_id: x.audit       # 注释\n        topics: [x.created]\n",
}

func TestAddQueueConfig(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "no lists, no trailing newline",
			src:  "queue:\n  - name: main\n    connection:\n      driver: database",
			want: "queue:\n  - name: main\n    connection:\n      driver: database\n" +
				"    topics:\n      - name: x.created\n        partitions: 1\n" +
				"    producers:\n      - name: x\n" +
				"    consumers:\n      - group_id: x.audit       # 注释\n        topics: [x.created]\n",
		},
		{
			name: "existing lists and comments are kept",
			src: "queue:\n  - name: main  # 连接\n    connection: {driver: database}\n    topics:\n      - name: a\n        partitions: 3  # 分区\n" +
				"    # 消费组\n    consumers:\n      - group_id: a.g\n        topics: [a]\n\n# 下一段\nother: 1\n",
			want: "queue:\n  - name: main  # 连接\n    connection: {driver: database}\n    topics:\n      - name: a\n        partitions: 3  # 分区\n" +
				"      - name: x.created\n        partitions: 1\n" +
				"    # 消费组\n    consumers:\n      - group_id: a.g\n        topics: [a]\n" +
				"      - group_id: x.audit       # 注释\n        topics: [x.created]\n" +
				"    producers:\n      - name: x\n" +
				"\n# 下一段\nother: 1\n",
		},
		{
			name: "other indentation",
			src:  "queue:\n- name: main\n  connection:\n    driver: database\n  producers:\n  - name: a\nother: 1\n",
			want: "queue:\n- name: main\n  connection:\n    driver: database\n  producers:\n  - name: a\n  - name: x\n" +
				"  topics:\n    - name: x.created\n      partitions: 1\n" +
				"  consumers:\n    - group_id: x.audit       # 注释\n      topics: [x.created]\nother: 1\n",
		},
		{
			name: "the connection main among others",
			src:  "queue:\n  - name: main\n    connection:\n      driver: database\n  - name: other\n    connection:\n      driver: database\n",
			want: "queue:\n  - name: main\n    connection:\n      driver: database\n" +
				"    topics:\n      - name: x.created\n        partitions: 1\n" +
				"    producers:\n      - name: x\n" +
				"    consumers:\n      - group_id: x.audit       # 注释\n        topics: [x.created]\n" +
				"  - name: other\n    connection:\n      driver: database\n",
		},
		{
			name: "windows line endings",
			src:  "queue:\r\n  - name: main\r\n    connection:\r\n      driver: database\r\n",
			want: "queue:\r\n  - name: main\r\n    connection:\r\n      driver: database\r\n" +
				"    topics:\r\n      - name: x.created\r\n        partitions: 1\r\n" +
				"    producers:\r\n      - name: x\r\n" +
				"    consumers:\r\n      - group_id: x.audit       # 注释\r\n        topics: [x.created]\r\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := addQueueConfig([]byte(tt.src), "main", testQueueConfig)
			require.NoError(t, err)
			assert.Equal(t, tt.want, string(got))
		})
	}
}

func TestAddQueueConfigErrors(t *testing.T) {
	tests := []struct {
		name    string
		src     string
		wantErr string
	}{
		{name: "not a mapping", src: "- a\n", wantErr: "not a YAML mapping"},
		{name: "no queue", src: "app: {}\n", wantErr: "there is no queue section"},
		{name: "flow queue", src: "queue: [{name: main}]\n", wantErr: "queue is not a block list"},
		{name: "no connection main", src: "queue:\n  - name: events\n", wantErr: "queue has no connection named main"},
		{name: "flow connection", src: "queue:\n  - {name: main}\n", wantErr: "queue connection main is not a block mapping"},
		{name: "flow list", src: "queue:\n  - name: main\n    topics: [{name: a}]\n", wantErr: "topics of queue connection main is not a block list"},
		{name: "empty list", src: "queue:\n  - name: main\n    producers:\n", wantErr: "producers of queue connection main is not a block list"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := addQueueConfig([]byte(tt.src), "main", testQueueConfig)
			assert.ErrorContains(t, err, tt.wantErr)
		})
	}
}

func TestQueueConfigText(t *testing.T) {
	r := strings.NewReplacer("ticket", "order_item")
	assert.Equal(t,
		"      - name: order_item.created            # 新建事件\n        partitions: 3                       # 分区\n"+
			"      - name: order_item.audit.dlq # order_item 的死信\n",
		replaceAligned(r,
			"      - name: ticket.created                # 新建事件\n        partitions: 3                       # 分区\n"+
				"      - name: ticket.audit.dlq     # ticket 的死信\n"),
		"comments stay in their column, or one space after a longer value")

	assert.Equal(t, "  - a\n\n    b: 1\n", reindent("      - a\n\n        b: 1", 2))
	assert.Equal(t, "    topics:\n      - name: x.created\n        partitions: 1\n    producers:\n      - name: x\n"+
		"    consumers:\n      - group_id: x.audit       # 注释\n        topics: [x.created]\n", testQueueConfig.snippet())
	names, err := testQueueConfig.names("consumers")
	require.NoError(t, err)
	assert.Equal(t, []string{"x.audit"}, names)
	_, err = queueConfig{"topics": "      - partitions: 1\n"}.names("topics")
	assert.ErrorContains(t, err, "topics: an item has no name")
}
