//go:build e2e

package main

import (
	"fmt"
	"net"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/twmb/franz-go/pkg/kfake"
	"github.com/twmb/franz-go/pkg/kgo"
)

var (
	// tutorialFence 匹配教程里代码块的开头，分组是缩进和语言。
	tutorialFence = regexp.MustCompile("^( *)```(\\w+)$")
	// tutorialFile 匹配代码块前一行里写的文件，如 `internal/module/receipt/service/event.go` 整个换成：。
	tutorialFile = regexp.MustCompile("`([\\w./-]+\\.(?:go|yaml))`")
	// generatedBoot 匹配 module new --consume 生成的 Boot，连同它的注释。
	generatedBoot = regexp.MustCompile(`(?s)\t\t// Boot [^\n]*\n\t\tBoot: func.*?\n\t\t},\n`)
)

// codeBlock 是教程里要写进项目的一个代码块。
type codeBlock struct {
	file string // 写进哪个文件，相对项目根目录
	code string
}

// tutorialCode 返回教程 name 里的 Go 和 YAML 代码块，文件名取自代码块前面最近的一行文字。
func tutorialCode(t *testing.T, name string) []codeBlock {
	t.Helper()
	lines := strings.Split((&project{t: t, dir: repoRoot}).read("docs/tutorial/"+name), "\n")
	var blocks []codeBlock
	last := "" // 前面最近的一行文字
	for i := 0; i < len(lines); i++ {
		m := tutorialFence.FindStringSubmatch(lines[i])
		if m == nil {
			if strings.TrimSpace(lines[i]) != "" {
				last = lines[i]
			}
			continue
		}
		var code strings.Builder
		for i++; lines[i] != m[1]+"```"; i++ {
			code.WriteString(strings.TrimPrefix(lines[i], m[1]) + "\n")
		}
		if m[2] == "go" || m[2] == "yaml" {
			file := tutorialFile.FindStringSubmatch(last)
			require.NotNil(t, file, "%s: the line before the code block names its file: %s", name, last)
			blocks = append(blocks, codeBlock{file: file[1], code: code.String()})
		}
	}
	return blocks
}

// applyTutorial 照教程第 8 章改项目：Go 代码块写进它的文件，module.go 的只换掉 Boot，YAML 代码块加在配置文件最后。
// 代码里的 old 换成 new（练习用的接口的地址，测试时换成空闲的端口）。教程的代码就是测试的代码，改了教程不用改这里。
func (p *project) applyTutorial(old, new string) {
	p.t.Helper()
	blocks := tutorialCode(p.t, "08-existing-kafka.md")
	require.Equal(p.t, blocks, tutorialCode(p.t, "08-existing-kafka.en.md"), "both languages have the same code")
	require.Len(p.t, blocks, 6)
	for _, b := range blocks {
		text := strings.ReplaceAll(b.code, old, new)
		switch filepath.Base(b.file) {
		case "config.yaml":
			text = p.read(b.file) + "\n" + text
		case "module.go":
			module := p.read(b.file)
			require.Len(p.t, generatedBoot.FindAllString(module, -1), 1, "the generated Boot is in %s", b.file)
			text = generatedBoot.ReplaceAllLiteralString(module, text)
		}
		p.write(b.file, text)
	}
	assert.Empty(p.t, run(p.t, p.dir, "gofmt", "-l", "."), "the code is formatted")
}

// TestE2EExistingKafka 照教程第 8 章走一遍：空项目用 module new --consume 生成消费模块，消费别的客户端写进已有 topic 的
// 消息，调用内网接口。Kafka 是测试进程里的 kfake，接口是教程里的 fakemall。
func TestE2EExistingKafka(t *testing.T) {
	t.Parallel()
	const topic, tutorialAddr = "mall.order.confirm_due", "127.0.0.1:18081"
	// 已有的 Kafka：topic 早就在了，分区数和生成的配置里写的不一样
	cluster, err := kfake.NewCluster(kfake.NumBrokers(1), kfake.SeedTopics(6, topic))
	require.NoError(t, err)
	t.Cleanup(cluster.Close)
	mall, err := kgo.NewClient(kgo.SeedBrokers(cluster.ListenAddrs()...), kgo.DefaultProduceTopic(topic))
	require.NoError(t, err)
	t.Cleanup(mall.Close)
	produce := func(values ...string) {
		t.Helper()
		for _, v := range values {
			// 同一个 key 在同一个分区里，按写入的顺序处理
			require.NoError(t, mall.ProduceSync(t.Context(), kgo.KeyStringRecord("mall", v)).FirstErr())
		}
	}
	produce(`{"order_no":"M1004"}`) // 建消费组之前的消息，不处理

	p := newProject(t, "--queue", "kafka", "--commands", "queue,config,version")
	p.write(".env", "KAFKA_BOOTSTRAP_SERVERS="+cluster.ListenAddrs()[0]+"\n")
	out := p.moduleNew("receipt", "--consume", topic)
	assert.Contains(t, out, "queue topic create receipt.consumer.dlq")
	p.check() // 生成的代码不改就能编译、通过测试

	addr := freeAddr(t)
	p.applyTutorial(tutorialAddr, addr)
	p.check()
	p.build()

	assert.Contains(t, p.app("queue", "topic", "list", topic), "partitions_mismatch")
	p.app("queue", "topic", "create", "receipt.consumer.dlq")
	p.app("queue", "consumer", "create", "receipt.consumer")
	assert.Contains(t, p.app("queue", "topic", "list", topic), "partitions_mismatch", "the existing topic is left alone")

	// fakemall 和应用一样在后台运行，用同一套启动和停止的方法
	api := &project{t: t, dir: p.dir, bin: filepath.Join(t.TempDir(), "fakemall")}
	run(t, p.dir, "go", "build", "-o", api.bin, "./tools/fakemall")
	fakemall := api.start(nil)
	c := p.consume()
	pending := func() int {
		t.Helper()
		return tableSum(t, p.app("queue", "dead-letter", "list"), "receipt.consumer", "PENDING")
	}
	settled := func(dead int) {
		t.Helper()
		waitFor(t, time.Minute, func() (bool, string) {
			lag := tableSum(t, p.app("queue", "consumer", "lag"), "receipt.consumer", "LAG")
			got := pending()
			return lag == 0 && got == dead, fmt.Sprintf("lag %d, dead letters %d\n%s", lag, got, c.output())
		})
	}

	// 重复的消息没有影响；退款中的订单算处理完；没有的订单、不是 JSON 的消息进死信，不挡住后面的
	produce(`{"order_no":"M1001","due_at":"2026-12-22T00:00:00+08:00"}`, `{"order_no":"M1001"}`, `{"order_no":"M1002"}`,
		`{"order_no":"M1009"}`, `not json`, `{"order_no":"M1003"}`)
	settled(2)
	for _, line := range []string{"M1001 confirmed", "M1001 already confirmed", "M1002 order is refunding", "M1009 order not found", "M1003 confirmed"} {
		assert.Equal(t, 1, strings.Count(fakemall.output(), line), "%s\n%s", line, fakemall.output())
	}
	assert.NotContains(t, fakemall.output(), "M1004", "messages written before the group was created are not handled")
	assert.Contains(t, c.output(), "receipt not confirmed")
	assert.Contains(t, p.app("queue", "dead-letter", "show", "receipt.consumer"), "receipt: message rejected: M1009: order not found")

	// 补上订单后重放成功，停在内容不对的那条，跳过它
	fakemall.stop()
	fakemall = api.start(nil, "M1009")
	waitListening(t, addr)
	assert.Contains(t, p.appFails("queue", "dead-letter", "replay", "receipt.consumer", "--all"), "decode message")
	assert.Contains(t, fakemall.output(), "M1009 confirmed")
	assert.Equal(t, 1, pending())
	p.app("queue", "dead-letter", "skip", "receipt.consumer", "--all")
	assert.Zero(t, pending())

	// 接口停机：原地重试，恢复后自动接着处理，不进死信
	fakemall.stop()
	produce(`{"order_no":"M1004"}`)
	waitFor(t, time.Minute, func() (bool, string) {
		return strings.Contains(c.output(), "connection refused"), c.output()
	})
	fakemall = api.start(nil)
	settled(0)
	assert.Contains(t, fakemall.output(), "M1004 confirmed")
}

// waitListening 等 addr 有人监听。
func waitListening(t *testing.T, addr string) {
	t.Helper()
	waitFor(t, 30*time.Second, func() (bool, string) {
		conn, err := net.Dial("tcp", addr)
		if err != nil {
			return false, err.Error()
		}
		return conn.Close() == nil, ""
	})
}
