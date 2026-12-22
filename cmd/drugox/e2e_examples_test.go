//go:build e2e

package main

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/twmb/franz-go/pkg/kfake"
	"github.com/twmb/franz-go/pkg/kgo"
)

// book 是一本书。
type book struct {
	ID        uint64 `json:"id"`
	ISBN      string `json:"isbn"`
	Title     string `json:"title"`
	Copies    int    `json:"copies"`
	Available int    `json:"available"`
}

// loan 是一条借阅记录。
type loan struct {
	ID         uint64     `json:"id"`
	ReaderID   uint64     `json:"reader_id"`
	BookID     uint64     `json:"book_id"`
	BorrowedAt time.Time  `json:"borrowed_at"`
	DueAt      time.Time  `json:"due_at"`
	ReturnedAt *time.Time `json:"returned_at"`
}

// notification 是一条可借提醒。
type notification struct {
	EventID  string `json:"event_id"`
	ReaderID uint64 `json:"reader_id"`
	BookID   uint64 `json:"book_id"`
}

// subscription 是一条订阅。
type subscription struct {
	ReaderID uint64 `json:"reader_id"`
	Status   string `json:"status"`
	Attempts int    `json:"attempts"`
}

// TestE2ELite 验证图书管理：命令行登记，HTTP 查询、修改和删除。
func TestE2ELite(t *testing.T) {
	t.Parallel()
	p := newProject(t, "--example", "lite")
	p.check()
	p.init()
	p.build()

	b := decode[book](t, p.app("book", "add", "--isbn", "978-0-13-235088-4", "--title", "Clean Code"))
	assert.Equal(t, book{ID: 1, ISBN: "9780132350884", Title: "Clean Code", Copies: 1, Available: 1}, b)
	out := p.appFails("book", "add", "--isbn", "9780132350884", "--title", "Another")
	assert.Contains(t, out, "ISBN 9780132350884 已经登记过，是图书 1")
	out = p.appFails("book", "add", "--isbn", "invalid", "--title", "Bad")
	assert.Contains(t, out, "ISBN invalid")

	s := p.serve()
	assert.Equal(t, "Clean Code", decode[book](t, expect(t, http.StatusOK, http.MethodGet, s.url+"/books/1", nil)).Title, "a duplicate does not overwrite")
	expect(t, http.StatusOK, http.MethodPut, s.url+"/books/1", map[string]any{"title": "Clean Code (2nd)", "copies": 3})
	b = decode[book](t, expect(t, http.StatusOK, http.MethodGet, s.url+"/books/1", nil))
	assert.Equal(t, "Clean Code (2nd)", b.Title)
	assert.Equal(t, 3, b.Available)
	body := expect(t, http.StatusConflict, http.MethodPost, s.url+"/books", map[string]any{"isbn": "978 0132350884", "title": "X"})
	assert.Contains(t, body, "ISBN 9780132350884 is already registered as book 1")
	b2 := decode[book](t, expect(t, http.StatusCreated, http.MethodPost, s.url+"/books", map[string]any{"isbn": "9780134190440", "title": "The Go Programming Language"}))
	expect(t, http.StatusNoContent, http.MethodDelete, fmt.Sprintf("%s/books/%d", s.url, b2.ID), nil)
	expect(t, http.StatusNotFound, http.MethodGet, fmt.Sprintf("%s/books/%d", s.url, b2.ID), nil)

	// 重启和重复初始化后记录还在
	s.stop()
	p.init()
	s = p.serve()
	all := decode[list[book]](t, expect(t, http.StatusOK, http.MethodGet, s.url+"/books", nil))
	require.Len(t, all.Items, 1)
	assert.Equal(t, "Clean Code (2nd)", all.Items[0].Title)
}

// TestE2EQueue 验证图书批量导入，再在同一个项目里加 product：不用为它配置任何队列资源。
func TestE2EQueue(t *testing.T) {
	t.Parallel()
	p := newProject(t, "--example", "queue")
	config := p.read("config/config.yaml")
	p.moduleNew("product")
	assert.Equal(t, config, p.read("config/config.yaml"))
	p.check()
	p.init()
	p.build()
	decode[product](t, p.app("product", "create", "--name", "Desk"))

	// 不运行消费者，相当于暂停消费
	s := p.serve()
	body := expect(t, http.StatusAccepted, http.MethodPost, s.url+"/books/import", []map[string]any{
		{"isbn": "978-0-13-235088-4", "title": "Clean Code"},
		{"isbn": "9780132350884", "title": "Clean Code (another title)"},
		{"isbn": "invalid", "title": "Bad"},
	})
	assert.JSONEq(t, `{"accepted":3}`, body)
	assert.Zero(t, decode[list[book]](t, p.app("book", "list")).Total)
	assert.Equal(t, 3, tableSum(t, p.app("queue", "consumer", "lag"), "book.importer", "LAG"))

	c := p.consume()
	waitFor(t, time.Minute, func() (bool, string) {
		lag := tableSum(t, p.app("queue", "consumer", "lag"), "book.importer", "LAG")
		dead := tableSum(t, p.app("queue", "dead-letter", "list"), "book.importer", "PENDING")
		return lag == 0 && dead == 1, fmt.Sprintf("lag %d, dead letters %d\n%s", lag, dead, c.output())
	})
	books := decode[list[book]](t, p.app("book", "list"))
	require.Len(t, books.Items, 1)
	assert.Equal(t, "Clean Code", books.Items[0].Title, "the other spelling does not overwrite it")
	assert.Contains(t, p.app("queue", "dead-letter", "show", "book.importer"), `"isbn":"invalid"`)

	// 改正后重新提交，跳过原来的死信
	expect(t, http.StatusAccepted, http.MethodPost, s.url+"/books/import", []map[string]any{{"isbn": "9780134494166", "title": "Clean Architecture"}})
	waitFor(t, time.Minute, func() (bool, string) {
		total := decode[list[book]](t, p.app("book", "list")).Total
		return total == 2, fmt.Sprintf("total %d\n%s", total, c.output())
	})
	p.app("queue", "dead-letter", "skip", "book.importer", "--all")
	assert.Zero(t, tableSum(t, p.app("queue", "dead-letter", "list"), "book.importer", "PENDING"))

	// 重复初始化不重置消费进度，也不清空数据
	c.stop()
	p.init()
	assert.Zero(t, tableSum(t, p.app("queue", "consumer", "lag"), "book.importer", "LAG"))
	assert.Equal(t, int64(2), decode[list[book]](t, p.app("book", "list")).Total)
	assert.Equal(t, "Desk", decode[product](t, p.app("product", "get", "1")).Name)
}

// TestE2EStandard 验证图书借还和“归还事务回滚”演练。
func TestE2EStandard(t *testing.T) {
	t.Parallel()
	p := newProject(t, "--example", "standard")
	assert.NotContains(t, p.read("config/config.yaml"), "\nqueue:", "no message queue")
	p.check()
	p.init()
	p.build()
	p.app("book", "add", "--isbn", "9780132350884", "--title", "Clean Code", "--copies", "1")
	p.app("lending", "reader", "add", "--name", "Alice")
	p.app("lending", "reader", "add", "--name", "Bob")

	s := p.serve()
	available := func() int {
		return decode[book](t, expect(t, http.StatusOK, http.MethodGet, s.url+"/books/1", nil)).Available
	}
	require.Equal(t, 1, available()) // 预热缓存

	// 两个并发请求借最后一本
	var wg sync.WaitGroup
	codes := make([]int, 2)
	for i := range 2 {
		wg.Go(func() {
			codes[i], _ = call(t, http.MethodPost, s.url+"/loans", map[string]any{"reader_id": i + 1, "book_id": 1})
		})
	}
	wg.Wait()
	slices.Sort(codes)
	assert.Equal(t, []int{http.StatusCreated, http.StatusConflict}, codes)
	assert.Equal(t, 0, available())
	active := activeLoans(t, s.url, 1, nil)
	active = append(active, activeLoans(t, s.url, 2, nil)...)
	require.Len(t, active, 1)
	id := active[0].ID
	expect(t, http.StatusOK, http.MethodPost, fmt.Sprintf("%s/loans/%d/return", s.url, id), nil)
	assert.Equal(t, 1, available())
	expect(t, http.StatusConflict, http.MethodPost, fmt.Sprintf("%s/loans/%d/return", s.url, id), nil)
	assert.Equal(t, 1, available())

	// 归还在提交前失败：库存和借阅记录一起回滚，缓存和库里一致
	s.stop()
	p.edit("config/config.yaml", "fail_return: false", "fail_return: true")
	s = p.serve()
	l := decode[loan](t, expect(t, http.StatusCreated, http.MethodPost, s.url+"/loans", map[string]any{"reader_id": 1, "book_id": 1}))
	assert.Equal(t, 0, available())
	expect(t, http.StatusInternalServerError, http.MethodPost, fmt.Sprintf("%s/loans/%d/return", s.url, l.ID), nil)
	assert.Equal(t, 0, available())
	require.Len(t, activeLoans(t, s.url, 1, nil), 1)
	s.stop()
	p.edit("config/config.yaml", "fail_return: true", "fail_return: false")
	s = p.serve()
	assert.Equal(t, 0, available(), "the cache of the new process agrees")
	expect(t, http.StatusOK, http.MethodPost, fmt.Sprintf("%s/loans/%d/return", s.url, l.ID), nil)
	assert.Equal(t, 1, available())
	assert.Empty(t, activeLoans(t, s.url, 1, nil))
}

// activeLoans 返回读者 reader 未归还的借阅记录。
func activeLoans(t *testing.T, url string, reader uint64, header []string) []loan {
	t.Helper()
	body := expect(t, http.StatusOK, http.MethodGet, fmt.Sprintf("%s/readers/%d/loans?active=true", url, reader), nil, header...)
	return decode[list[loan]](t, body).Items
}

// notices 返回读者 reader 的可借提醒。
func notices(t *testing.T, url string, reader uint64, header []string) []notification {
	t.Helper()
	body := expect(t, http.StatusOK, http.MethodGet, fmt.Sprintf("%s/notifications?reader_id=%d", url, reader), nil, header...)
	return decode[list[notification]](t, body).Items
}

// noticeRound 走一轮提醒：borrower 借走只有一册的书 bookID，subscribers 订阅，然后还书，返回借阅记录 ID。
func noticeRound(t *testing.T, url string, header []string, bookID, borrower uint64, subscribers ...uint64) uint64 {
	t.Helper()
	l := decode[loan](t, expect(t, http.StatusCreated, http.MethodPost, url+"/loans", map[string]any{"reader_id": borrower, "book_id": bookID}, header...))
	for _, r := range subscribers {
		expect(t, http.StatusCreated, http.MethodPost, url+"/subscriptions", map[string]any{"reader_id": r, "book_id": bookID}, header...)
	}
	expect(t, http.StatusOK, http.MethodPost, fmt.Sprintf("%s/loans/%d/return", url, l.ID), nil, header...)
	return l.ID
}

// waitNotices 等到读者 1、2、3 的提醒条数依次是 want。
func waitNotices(t *testing.T, url string, header []string, c *proc, want ...int) {
	t.Helper()
	waitFor(t, time.Minute, func() (bool, string) {
		var got []int
		for i := range want {
			got = append(got, len(notices(t, url, uint64(i+1), header)))
		}
		return slices.Equal(got, want), fmt.Sprintf("notifications per reader %v, want %v\n%s", got, want, c.output())
	})
}

// TestE2EPlus 验证图书可借提醒和三项故障演练：部分发送失败后补发、死信重放、提交后发送前退出（发件箱补发）。
func TestE2EPlus(t *testing.T) {
	t.Parallel()
	p := newProject(t, "--example", "plus")
	p.check()
	p.init()
	p.build()
	p.app("book", "add", "--isbn", "9780132350884", "--title", "Clean Code", "--copies", "1")
	for _, name := range []string{"Alice", "Bob", "Carol"} {
		p.app("lending", "reader", "add", "--name", name)
	}

	s, c := p.serve(), p.consume()
	loanID := noticeRound(t, s.url, nil, 1, 3, 1, 2)
	waitNotices(t, s.url, nil, c, 1, 1, 0)
	assert.Equal(t, fmt.Sprintf("return:%d", loanID), notices(t, s.url, 1, nil)[0].EventID)

	// restart 改配置（成对的原文和新文）后重启 serve 和消费者
	restart := func(pairs ...string) {
		s.stop()
		c.stop()
		for i := 0; i+1 < len(pairs); i += 2 {
			p.edit("config/config.yaml", pairs[i], pairs[i+1])
		}
		s, c = p.serve(), p.consume()
	}

	// 部分发送失败：Bob 前两次失败，第三次补发，Alice 不重复
	restart("fail_reader_ids: []", "fail_reader_ids: [2]", "fail_attempts: 0", "fail_attempts: 2")
	noticeRound(t, s.url, nil, 1, 3, 1, 2)
	waitNotices(t, s.url, nil, c, 2, 2, 0)
	subs := decode[list[subscription]](t, expect(t, http.StatusOK, http.MethodGet, s.url+"/subscriptions?book_id=1", nil)).Items
	var bob []subscription
	for _, sub := range subs {
		if sub.ReaderID == 2 {
			bob = append(bob, sub)
		}
	}
	require.Len(t, bob, 2)
	assert.ElementsMatch(t, []int{0, 2}, []int{bob[0].Attempts, bob[1].Attempts}, "this round Bob failed twice")

	// 死信重放：Bob 一直失败，消息进死信；改好后重放只给 Bob 补发
	restart("fail_attempts: 2", "fail_attempts: 0")
	noticeRound(t, s.url, nil, 1, 3, 1, 2)
	waitFor(t, time.Minute, func() (bool, string) {
		dead := tableSum(t, p.app("queue", "dead-letter", "list"), "notice.notifier", "PENDING")
		return dead == 1, fmt.Sprintf("dead letters %d\n%s", dead, c.output())
	})
	waitNotices(t, s.url, nil, c, 3, 2, 0)
	restart("fail_reader_ids: [2]", "fail_reader_ids: []")
	p.app("queue", "dead-letter", "replay", "notice.notifier", "--all")
	waitNotices(t, s.url, nil, c, 3, 3, 0)
	assert.Zero(t, tableSum(t, p.app("queue", "dead-letter", "list"), "notice.notifier", "PENDING"))

	// 还书已提交、事件还没发出去：留在发件箱，job run notice:relay 补发
	restart("publish_after_commit: true", "publish_after_commit: false")
	loanID = noticeRound(t, s.url, nil, 1, 3, 1, 2)
	outbox := decode[[]notification](t, p.app("notice", "outbox"))
	require.Len(t, outbox, 1)
	assert.Equal(t, fmt.Sprintf("return:%d", loanID), outbox[0].EventID)
	time.Sleep(2 * time.Second)
	waitNotices(t, s.url, nil, c, 3, 3, 0)
	p.app("job", "run", "notice:relay")
	waitNotices(t, s.url, nil, c, 4, 4, 0)
	assert.Empty(t, decode[[]notification](t, p.app("notice", "outbox")))
	p.app("job", "run", "notice:relay") // 再执行一次不重复发送
	time.Sleep(2 * time.Second)
	waitNotices(t, s.url, nil, c, 4, 4, 0)
}

// TestE2ESaaS 验证多图书馆运营：两馆 ID 相同，存储、配置、缓存、去重、异步处理和死信重放都按馆隔离；
// 再在同一个项目里用 --with-tenant-dbs 加 product，它也按馆分库。
func TestE2ESaaS(t *testing.T) {
	t.Parallel()
	p := newProject(t, "--example", "saas")
	p.moduleNew("product", "--with-tenant-dbs")
	p.check()
	p.init()
	p.build()
	tenants := []string{"a", "b"}
	for _, tn := range tenants {
		p.app("book", "add", "--tenant-id", tn, "--isbn", "9780132350884", "--title", "Branch "+tn+": Clean Code", "--copies", "10")
		p.app("book", "add", "--tenant-id", tn, "--isbn", "9780134190440", "--title", "The Go Programming Language")
		p.app("lending", "reader", "add", "--tenant-id", tn, "--name", "Alice")
		p.app("lending", "reader", "add", "--tenant-id", tn, "--name", "Bob")
	}
	p.app("lending", "policy", "set", "--tenant-id", "a", "--max-loans", "3", "--loan-days", "15")
	p.app("lending", "policy", "set", "--tenant-id", "b", "--max-loans", "10", "--loan-days", "30")
	h := func(tn string) []string { return []string{"x-tenant-id", tn} }

	s, c := p.serve(), p.consume()
	// 两馆 ID 相同的提醒都能完成
	for _, tn := range tenants {
		assert.Equal(t, uint64(1), noticeRound(t, s.url, h(tn), 2, 2, 1))
	}
	for _, tn := range tenants {
		waitFor(t, time.Minute, func() (bool, string) {
			n := notices(t, s.url, 1, h(tn))
			return len(n) == 1 && n[0].EventID == "return:1", fmt.Sprintf("tenant %s: %v\n%s", tn, n, c.output())
		})
	}

	// 各馆的借阅规则
	for _, tn := range tenants {
		for i := 1; i <= 4; i++ {
			want := http.StatusCreated
			if tn == "a" && i == 4 {
				want = http.StatusConflict
			}
			expect(t, want, http.MethodPost, s.url+"/loans", map[string]any{"reader_id": 1, "book_id": 1}, h(tn)...)
		}
	}
	for tn, days := range map[string]int{"a": 15, "b": 30} {
		loans := activeLoans(t, s.url, 1, h(tn))
		require.NotEmpty(t, loans)
		assert.Equal(t, time.Duration(days)*24*time.Hour, loans[0].DueAt.Sub(loans[0].BorrowedAt).Round(time.Hour), tn)
	}

	// 缓存按馆隔离
	for range 2 {
		for _, tn := range tenants {
			b := decode[book](t, expect(t, http.StatusOK, http.MethodGet, s.url+"/books/1", nil, h(tn)...))
			assert.Equal(t, "Branch "+tn+": Clean Code", b.Title)
		}
	}
	expect(t, http.StatusBadRequest, http.MethodGet, s.url+"/books/1", nil)
	expect(t, http.StatusBadRequest, http.MethodGet, s.url+"/books/1", nil, h("zzz")...)
	p.appFails("book", "get", "1")
	p.appFails("book", "get", "1", "--tenant-id", "zzz")

	// 死信按馆重放：两馆各一条消息进死信，重放回到各自的馆
	s.stop()
	c.stop()
	p.edit("config/config.yaml", "fail_reader_ids: []", "fail_reader_ids: [1]")
	s, c = p.serve(), p.consume()
	loans := map[string]uint64{}
	for _, tn := range tenants {
		loans[tn] = noticeRound(t, s.url, h(tn), 2, 2, 1)
	}
	assert.NotEqual(t, loans["a"], loans["b"], "the loan IDs differ: a has a rejected loan")
	waitFor(t, time.Minute, func() (bool, string) {
		dead := tableSum(t, p.app("queue", "dead-letter", "list"), "notice.notifier", "PENDING")
		return dead == 2, fmt.Sprintf("dead letters %d\n%s", dead, c.output())
	})
	c.stop()
	p.edit("config/config.yaml", "fail_reader_ids: [1]", "fail_reader_ids: []")
	c = p.consume()
	p.app("queue", "dead-letter", "replay", "notice.notifier", "--all")
	for _, tn := range tenants {
		waitFor(t, time.Minute, func() (bool, string) {
			n := notices(t, s.url, 1, h(tn))
			ids := make([]string, len(n))
			for i, x := range n {
				ids[i] = x.EventID
			}
			slices.Sort(ids)
			want := []string{"return:1", fmt.Sprintf("return:%d", loans[tn])}
			slices.Sort(want)
			return slices.Equal(ids, want), fmt.Sprintf("tenant %s: %v, want %v\n%s", tn, ids, want, c.output())
		})
	}

	// product 按馆
	decode[product](t, expect(t, http.StatusCreated, http.MethodPost, s.url+"/products", map[string]any{"name": "Desk"}, h("a")...))
	expect(t, http.StatusNotFound, http.MethodGet, s.url+"/products/1", nil, h("b")...)
	expect(t, http.StatusBadRequest, http.MethodGet, s.url+"/products/1", nil)
}

// TestE2ELegacy 验证接入老系统：别的客户端往已有的 topic 写还书消息，消费者逐条调用老系统的接口。
// Kafka 是测试进程里的 kfake，老系统的接口是项目自己的 serve。
func TestE2ELegacy(t *testing.T) {
	t.Parallel()
	const topic = "legacy_returns"
	// 已有的 Kafka：topic 早就在了，分区数和配置里写的不一样
	cluster, err := kfake.NewCluster(kfake.NumBrokers(1), kfake.SeedTopics(1, topic))
	require.NoError(t, err)
	t.Cleanup(cluster.Close)
	old, err := kgo.NewClient(kgo.SeedBrokers(cluster.ListenAddrs()...), kgo.DefaultProduceTopic(topic))
	require.NoError(t, err)
	t.Cleanup(old.Close)
	produce := func(values ...string) {
		t.Helper()
		for _, v := range values {
			require.NoError(t, old.ProduceSync(t.Context(), kgo.StringRecord(v)).FirstErr())
		}
	}
	produce(`{"loan_id":"L-1000","reader":"R-2"}`) // 建消费组之前的消息，不处理

	addr := freeAddr(t)
	p := newProject(t, "--example", "legacy")
	p.check()
	p.write(".env", fmt.Sprintf("KAFKA_BOOTSTRAP_SERVERS=%s\nPOINTS_API_URL=http://%s/legacy/points\n", cluster.ListenAddrs()[0], addr))
	p.init()
	p.build()
	assert.Contains(t, p.app("queue", "topic", "list"), "partitions_mismatch", "the existing topic is left alone")

	s := p.serveAt(addr)
	c := p.consume()
	points := func() map[string]int {
		t.Helper()
		reply := decode[list[struct {
			Reader string `json:"reader"`
			Points int    `json:"points"`
		}]](t, expect(t, http.StatusOK, http.MethodGet, s.url+"/legacy/readers", nil))
		m := map[string]int{}
		for _, r := range reply.Items {
			m[r.Reader] = r.Points
		}
		return m
	}
	pending := func() int {
		t.Helper()
		return tableSum(t, p.app("queue", "dead-letter", "list"), "loanpoints.award", "PENDING")
	}
	settled := func(dead int) {
		t.Helper()
		waitFor(t, time.Minute, func() (bool, string) {
			lag := tableSum(t, p.app("queue", "consumer", "lag"), "loanpoints.award", "LAG")
			got := pending()
			return lag == 0 && got == dead, fmt.Sprintf("lag %d, dead letters %d\n%s", lag, got, c.output())
		})
	}

	// 重复的消息只加一次分；没登记的读者、不是 JSON 的消息进死信，不挡住后面的
	produce(`{"loan_id":"L-1001","reader":"R-1","isbn":"9780132350884"}`, `{"loan_id":"L-1001","reader":"R-1","isbn":"9780132350884"}`,
		`{"loan_id":"L-1002","reader":"R-9"}`, `not json`, `{"loan_id":"L-1003","reader":"R-2"}`)
	settled(2)
	assert.Equal(t, map[string]int{"R-1": 10, "R-2": 10}, points())
	assert.Contains(t, p.app("queue", "dead-letter", "show", "loanpoints.award"), "reader not found: R-9")

	// 登记读者后重放成功，停在内容不对的那条，跳过它
	expect(t, http.StatusOK, http.MethodPut, s.url+"/legacy/readers/R-9", nil)
	assert.Contains(t, p.appFails("queue", "dead-letter", "replay", "loanpoints.award", "--all"), "decode message")
	assert.Equal(t, map[string]int{"R-1": 10, "R-2": 10, "R-9": 10}, points())
	assert.Equal(t, 1, pending())
	p.app("queue", "dead-letter", "skip", "loanpoints.award", "--all")
	assert.Zero(t, pending())

	// 老系统停机：原地重试，恢复后自动接着处理，不进死信。模拟的老系统数据在内存里，重启后积分从 0 开始
	s.stop()
	produce(`{"loan_id":"L-1004","reader":"R-1"}`)
	waitFor(t, time.Minute, func() (bool, string) {
		return strings.Contains(c.output(), "call points api"), c.output()
	})
	s = p.serveAt(addr)
	settled(0)
	assert.Equal(t, map[string]int{"R-1": 10, "R-2": 0}, points())
}
