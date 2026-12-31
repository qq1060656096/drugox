//go:build e2e

package main

import (
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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

// TestE2EHello 验证最小的项目 hello：只有 HTTP、配置、日志和多语言，GET /hello 按请求的语言问候。
// 它没有数据库：不能和 --db 一起用，项目里也不能 module new。
func TestE2EHello(t *testing.T) {
	t.Parallel()
	p := newProject(t, "--profile", "hello")
	assert.Contains(t, p.read(".drugox.yaml"), "db: none")
	assert.NotRegexp(t, `(?m)^tool\b`, p.read("go.mod"), "the project does not pin drugox as a go tool")
	assert.Empty(t, p.files("migrations"), "no migrations")
	p.check()
	p.build()

	s := p.serve()
	body := expect(t, http.StatusOK, http.MethodGet, s.url+"/hello?name=World&lang=en", nil)
	assert.JSONEq(t, `{"message":"Hi, World!"}`, body)
	body = expect(t, http.StatusOK, http.MethodGet, s.url+"/hello?name=World&lang=zh-CN", nil)
	assert.JSONEq(t, `{"message":"你好，World！"}`, body)

	// 不能选数据库：报错，什么都不生成
	dir := filepath.Join(t.TempDir(), "demo")
	stdout, stderr, err := runIn("", drugoxBin, "new", dir, "-m", demoModule, "--replace", repoRoot, "--profile", "hello", "--db", "mysql")
	require.Error(t, err, "drugox new --profile hello --db mysql should fail:\n%s%s", stdout, stderr)
	assert.Contains(t, stderr, `profile "hello" has no database, cache or message queue, so it cannot be used with --db`)
	assert.NoDirExists(t, dir)

	// 项目的 go.mod 里没有 drugox 的 tool 指令，直接用编译出的 drugox：module new 生成的模块要数据库，拒绝
	stdout, stderr, err = runIn(p.dir, drugoxBin, "module", "new", "product")
	require.Error(t, err, "module new in a hello project should fail:\n%s%s", stdout, stderr)
	assert.Contains(t, stderr, "this project has no database (.drugox.yaml says db: none)")
	assert.Equal(t, []string{"hello"}, p.files("internal/module"), "nothing is generated")
}

// TestE2ELite 验证图书管理：命令行登记，HTTP 查询、修改和删除。
func TestE2ELite(t *testing.T) {
	t.Parallel()
	p := newProject(t, "--profile", "lite")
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

	// 两个实例写同一个 SQLite 库：登记是先查 ISBN 再写的事务，连接串里的 _txlock=immediate 让它们排队，
	// 没有它时后拿到写锁的事务会失败（database is locked），请求返回 500
	s2 := p.serve()
	const clients, each = 8, 10
	codes := make([][]int, clients)
	var wg sync.WaitGroup
	for i := range clients {
		wg.Go(func() {
			url := []string{s.url, s2.url}[i%2] + "/books"
			for k := range each {
				n := isbn13(1000000 + i*100 + k)
				code, _ := call(t, http.MethodPost, url, map[string]any{"isbn": n, "title": n})
				codes[i] = append(codes[i], code)
			}
		})
	}
	wg.Wait()
	for i := range codes {
		assert.Equal(t, slices.Repeat([]int{http.StatusCreated}, each), codes[i], "client %d", i)
	}
	all = decode[list[book]](t, expect(t, http.StatusOK, http.MethodGet, s2.url+"/books?size=1", nil))
	assert.EqualValues(t, 1+clients*each, all.Total)

	// 后来要缓存：cache add 只补项目的缓存能力，不改模块；改完项目照样通过检查，应用用新的驱动运行
	s.stop()
	s2.stop()
	run(t, p.dir, "go", "tool", "drugox", "cache", "add", "memory")
	assert.Contains(t, p.read(".drugox.yaml"), "\ncache: memory\n")
	assert.Contains(t, p.read("config/config.yaml"), "driver: memory")
	p.check()
	p.build()
	assert.EqualValues(t, 1+clients*each, decode[list[book]](t, p.app("book", "list", "--size", "1")).Total)
}

// isbn13 返回以 978 开头、后面是 n 的合法 ISBN-13：最后一位是校验位。
func isbn13(n int) string {
	digits := fmt.Sprintf("978%09d", n)
	sum := 0
	for i, c := range digits {
		sum += int(c-'0') * (1 + 2*(i%2))
	}
	return fmt.Sprintf("%s%d", digits, (10-sum%10)%10)
}

// TestE2EQueue 验证图书批量导入，再在同一个项目里加 product：不用为它配置任何队列资源。
func TestE2EQueue(t *testing.T) {
	t.Parallel()
	p := newProject(t, "--profile", "queue")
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
	assert.Equal(t, 3, tableSum(t, p.app("queue", "status"), "book.importer", "LAG"), "one line with the partitions added up")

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
	status := p.app("queue", "status")
	assert.Zero(t, tableSum(t, status, "book.importer", "LAG"), status)
	assert.Equal(t, 1, tableSum(t, status, "book.importer", "DEAD_LETTERS"), status)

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
	p := newProject(t, "--profile", "standard")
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
	require.Equal(t, 1, available())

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

	// 归还在提交前失败：库存和借阅记录一起回滚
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
	assert.Equal(t, 0, available(), "the new process reads the same stock")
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

// TestE2EStandardQueue 验证图书可借提醒和三项故障演练：部分发送失败后补发、死信重放、提交后发送前退出（发件箱补发）。
func TestE2EStandardQueue(t *testing.T) {
	t.Parallel()
	p := newProject(t, "--profile", "standard-queue")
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
	p.job("notice:relay")
	waitNotices(t, s.url, nil, c, 4, 4, 0)
	assert.Empty(t, decode[[]notification](t, p.app("notice", "outbox")))
	p.job("notice:relay") // 再执行一次不重复发送
	time.Sleep(2 * time.Second)
	waitNotices(t, s.url, nil, c, 4, 4, 0)
}

// TestE2ETenantDB 验证多图书馆运营：两馆 ID 相同，存储、配置、去重、异步处理和死信重放都按馆隔离；
// 再在同一个项目里加 product，照项目 idb 包文档的步骤手工改成每个馆一个库（tenantDBsByHand），它也按馆分库。
func TestE2ETenantDB(t *testing.T) {
	t.Parallel()
	p := newProject(t, "--profile", "tenant-db")
	p.moduleNew("product")
	p.tenantDBsByHand("product")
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

	// 两馆 ID 相同的书各读各的
	for _, tn := range tenants {
		b := decode[book](t, expect(t, http.StatusOK, http.MethodGet, s.url+"/books/1", nil, h(tn)...))
		assert.Equal(t, "Branch "+tn+": Clean Code", b.Title)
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

// TestE2EConcurrentReturns 两个应用进程并发还书，先查实际入队条数，再启动消费者逐本核对提醒和库存。
// 两个馆的借阅 ID 相同，收件人不同，既能发现少发和重复入队，也能发现串馆。
func TestE2EConcurrentReturns(t *testing.T) {
	for _, profile := range []string{"standard-queue", "tenant-db"} {
		t.Run(profile, func(t *testing.T) {
			t.Parallel()
			p := newProject(t, "--profile", profile)
			p.init()
			p.build()
			servers := []*server{p.serve(), p.serve()}
			url := servers[0].url
			tenants := []string{""}
			if profile == "tenant-db" {
				tenants = []string{"a", "b"}
			}
			type delivery struct {
				header   []string
				event    notification
				endpoint string
			}
			const books = 16
			var deliveries []delivery
			for branch, tn := range tenants {
				var header []string
				if tn != "" {
					header = []string{"x-tenant-id", tn}
				}
				create := func(path string, body map[string]any) string {
					return expect(t, http.StatusCreated, http.MethodPost, url+path, body, header...)
				}
				for i := range books + 1 {
					create("/readers", map[string]any{"name": fmt.Sprintf("Reader %d", i)})
				}
				for i := range books {
					b := decode[book](t, create("/books", map[string]any{"isbn": isbn13(i + 1), "title": "Test"}))
					l := decode[loan](t, create("/loans", map[string]any{"book_id": b.ID, "reader_id": i + 1}))
					recipient := uint64((i+1+branch)%(books+1) + 1)
					create("/subscriptions", map[string]any{"book_id": b.ID, "reader_id": recipient})
					deliveries = append(deliveries, delivery{header, notification{fmt.Sprintf("return:%d", l.ID), recipient, b.ID}, fmt.Sprintf("/loans/%d/return", l.ID)})
				}
			}
			var wg sync.WaitGroup
			start := make(chan struct{})
			for i, d := range deliveries {
				req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, servers[i%2].url+d.endpoint, nil)
				require.NoError(t, err)
				if len(d.header) != 0 {
					req.Header.Set(d.header[0], d.header[1])
				}
				wg.Go(func() {
					<-start
					res, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
					if assert.NoError(t, err) {
						res.Body.Close()
						assert.Equal(t, http.StatusOK, res.StatusCode)
					}
				})
			}
			close(start)
			wg.Wait()
			for _, tn := range tenants {
				args := []string{"notice", "outbox"}
				if tn != "" {
					args = append(args, "--tenant-id", tn)
				}
				status := decode[struct {
					Pending int
					Failed  int
				}](t, p.app(append(args, "--status")...))
				require.Zero(t, status.Pending)
				require.Zero(t, status.Failed)
				page := decode[struct {
					Total   int
					HasMore bool `json:"has_more"`
					Items   []notification
				}](t, p.app(append(args, "--all", "--page", "2", "--size", "5")...))
				require.Equal(t, books, page.Total)
				assert.True(t, page.HasMore)
				require.Len(t, page.Items, 5)
			}
			// 尚无消费者，队列消息总数必须和还书次数一致，补发不能再增加消息。
			p.job("notice:relay")
			var count int
			require.NoError(t, p.openDB("runtime/queue.db").QueryRow("SELECT COUNT(*) FROM mqueue_records WHERE topic = 'notice.available'").Scan(&count))
			require.Equal(t, len(deliveries), count)
			c := p.consume()
			waitFor(t, time.Minute, func() (bool, string) {
				for _, d := range deliveries {
					got := notices(t, url, d.event.ReaderID, d.header)
					if len(got) != 1 || got[0] != d.event {
						return false, fmt.Sprintf("got %v, want %v\n%s", got, d.event, c.output())
					}
				}
				return true, ""
			})
			for _, d := range deliveries {
				b := decode[book](t, expect(t, http.StatusOK, http.MethodGet, fmt.Sprintf("%s/books/%d", url, d.event.BookID), nil, d.header...))
				assert.Equal(t, 1, b.Available)
			}
		})
	}
}
