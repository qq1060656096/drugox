package app

import (
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mqueue"
)

// timePattern 匹配 dead-letter list、show 显示的时间。
var timePattern = regexp.MustCompile(`\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{3}(Z|[+-]\d{2}:\d{2})`)

// pendingTotal 返回 dead-letter list 的表格里 order.inventory 待处理的死信条数之和。
func pendingTotal(t *testing.T, f *queueFixture) int {
	t.Helper()
	out, _ := f.mustRun(t, "dead-letter", "list", "order.inventory")
	n := 0
	for _, row := range table(out)[1:] {
		v, err := strconv.Atoi(row[4])
		require.NoError(t, err)
		n += v
	}
	return n
}

func TestDeadLetterCommands(t *testing.T) {
	f := newQueueFixture(t)
	f.mustRun(t, "topic", "create", "--all")
	f.mustRun(t, "consumer", "create", "--all")
	f.failing.Store(true)

	t.Run("nothing pending yet", func(t *testing.T) {
		out, _ := f.mustRun(t, "dead-letter", "list")
		assert.Equal(t, [][]string{
			{"GROUP_ID", "CONNECTION", "TOPIC", "PARTITION", "PENDING", "OLDEST_PENDING"},
			{"order.inventory", "main", "order.inventory.dlq", "0", "0", "-"},
		}, table(out), "only groups with a dead letter topic")
		_, errOut := f.mustRun(t, "dead-letter", "show", "order.inventory")
		assert.Equal(t, "no pending dead letters of order.inventory\n", errOut)
		_, errOut = f.mustRun(t, "dead-letter", "skip", "order.inventory", "--all")
		assert.Equal(t, "no pending dead letters of order.inventory\n", errOut)
		out, errOut = f.mustRun(t, "dead-letter", "replay", "order.inventory", "--all", "--dry-run")
		assert.Empty(t, out)
		assert.Equal(t, "no pending dead letters of order.inventory\n", errOut)
	})

	t.Run("groups without dead letters", func(t *testing.T) {
		_, _, err := f.run(t, "dead-letter", "list", "order.statistics")
		assert.ErrorIs(t, err, mqueue.ErrNoDeadLetter)
		_, _, err = f.run(t, "dead-letter", "skip", "audit", "--all")
		assert.ErrorIs(t, err, mqueue.ErrNoDeadLetter)
		_, _, err = f.run(t, "dead-letter", "skip", "audit", "--all", "--dry-run")
		assert.ErrorIs(t, err, mqueue.ErrNoDeadLetter, "a dry run fails as the real one does")
	})

	t.Run("flags", func(t *testing.T) {
		for _, c := range []struct {
			args []string
			want string
		}{
			{[]string{"replay", "order.inventory"}, "app: say how many dead letters to replay with --all or a positive --limit"},
			{[]string{"skip", "order.inventory", "--limit", "0"}, "app: say how many dead letters to skip with --all or a positive --limit"},
			{[]string{"skip", "order.inventory", "--all", "--limit", "2"}, "app: --all and --limit cannot be used together"},
			{[]string{"replay", "order.inventory", "--dry-run"}, "app: say how many dead letters to replay with --all or a positive --limit"},
			{[]string{"show", "order.inventory", "--offset", "3"}, "app: --offset needs exactly one --partition"},
			{[]string{"show", "order.inventory", "--offset", "-1", "--partition", "0"}, "app: --offset must not be negative"},
			{[]string{"show", "order.inventory", "--limit", "-1"}, "app: --limit must not be negative"},
			{[]string{"show", "order.shipping"}, `app: consumer group "order.shipping" is not in the queue section`},
		} {
			_, _, err := f.run(t, append([]string{"dead-letter"}, c.args...)...)
			assert.EqualError(t, err, c.want, c.args)
		}
	})

	// 5 条消息都处理失败，进死信
	sent := f.send(t, "m0", "m1", "m2", "m3", "m4")
	stop := f.consume(t, "order.inventory")
	require.Eventually(t, func() bool { return pendingTotal(t, f) == 5 }, 10*time.Second, 50*time.Millisecond)
	stop()

	t.Run("list", func(t *testing.T) {
		out, _ := f.mustRun(t, "dead-letter", "list", "--connection", "main")
		rows := table(out)
		require.Len(t, rows, 2)
		assert.Equal(t, []string{"order.inventory", "main", "order.inventory.dlq", "0", "5"}, rows[1][:5])
		assert.Regexp(t, timePattern, rows[1][5])
	})

	t.Run("show", func(t *testing.T) {
		out, errOut := f.mustRun(t, "dead-letter", "show", "order.inventory", "--limit", "2")
		assert.Equal(t, "showing 2 of 5 pending dead letters, use --limit to see more\n", errOut)
		parts := strings.Split(out, "\n\n")
		require.Len(t, parts, 2)
		first := timePattern.ReplaceAllString(parts[0], "<time>")
		assert.Equal(t, strings.Join([]string{
			"order.inventory.dlq partition 0 offset 0",
			"  time:             <time>",
			"  mqueue.topic:     order.created",
			"  mqueue.partition: " + strconv.Itoa(sent[0].Partition),
			"  mqueue.offset:    " + strconv.FormatInt(sent[0].Offset, 10),
			"  mqueue.time:      <time>",
			"  mqueue.group_id:  order.inventory",
			"  mqueue.attempts:  1",
			"  mqueue.error:     cannot reserve m0",
			"  key:              A1001",
			"  header:           trace-id: tm0",
			"  value:            m0",
		}, "\n"), first)

		out, _ = f.mustRun(t, "dead-letter", "show", "order.inventory", "--partition", "0", "--offset", "3")
		assert.True(t, strings.HasPrefix(out, "order.inventory.dlq partition 0 offset 3\n"))
		assert.Contains(t, out, "  value:            m3\n")

		_, _, err := f.run(t, "dead-letter", "show", "order.inventory", "--partition", "0", "--offset", "99")
		assert.ErrorIs(t, err, mqueue.ErrDeadLetterNotFound)
	})

	t.Run("dry-run", func(t *testing.T) {
		// 处理函数现在会失败：replay 真的调用它时会报错，--dry-run 不调用，也不移动游标
		for _, c := range []struct {
			args    []string
			summary string
			offsets []string
		}{
			{[]string{"skip", "order.inventory", "--limit", "2"}, "would skip 2 dead letters of order.inventory", []string{"0", "1"}},
			{[]string{"replay", "order.inventory", "--all"}, "would replay 5 dead letters of order.inventory", []string{"0", "1", "2", "3", "4"}},
			{[]string{"replay", "order.inventory", "--limit", "1", "--partition", "0"}, "would replay 1 dead letter of order.inventory", []string{"0"}},
		} {
			out, errOut := f.mustRun(t, append(append([]string{"dead-letter"}, c.args...), "--dry-run")...)
			assert.Empty(t, errOut, c.args)
			summary, rows, _ := strings.Cut(out, "\n")
			assert.Equal(t, c.summary, summary, c.args)
			want := [][]string{{"TOPIC", "PARTITION", "OFFSET", "TIME"}}
			for _, o := range c.offsets {
				want = append(want, []string{"order.inventory.dlq", "0", o, "<time>"})
			}
			assert.Equal(t, want, table(timePattern.ReplaceAllString(rows, "<time>")), c.args)
		}
		assert.Equal(t, 5, pendingTotal(t, f), "nothing is skipped or replayed")
		assert.Empty(t, f.handled, "the handler is not called")

		_, _, err := f.run(t, "dead-letter", "skip", "order.inventory", "--all", "--partition", "7", "--dry-run")
		assert.ErrorContains(t, err, "has no partition 7", "the same checks as a real run")
	})

	t.Run("skip", func(t *testing.T) {
		out, _ := f.mustRun(t, "dead-letter", "skip", "order.inventory", "--limit", "1")
		assert.Equal(t, "skipped 1 dead letter of order.inventory\n"+
			"PARTITION  COUNT  NEXT_OFFSET\n"+
			"0          1      1\n", out)
		assert.Equal(t, 4, pendingTotal(t, f))
		out, _ = f.mustRun(t, "dead-letter", "show", "order.inventory", "--partition", "0", "--offset", "0")
		assert.Contains(t, out, "value:            m0", "a skipped dead letter can still be read")
	})

	t.Run("replay stops at the first failure", func(t *testing.T) {
		out, _, err := f.run(t, "dead-letter", "replay", "order.inventory", "--all")
		var stopped *mqueue.DeadLetterError
		require.ErrorAs(t, err, &stopped)
		assert.EqualValues(t, 1, stopped.Offset)
		assert.ErrorContains(t, err, "cannot reserve m1")
		assert.Empty(t, out)
		assert.Equal(t, 4, pendingTotal(t, f))
	})

	t.Run("replay", func(t *testing.T) {
		f.failing.Store(false)
		out, _ := f.mustRun(t, "dead-letter", "replay", "order.inventory", "--limit", "2")
		assert.Equal(t, "replayed 2 dead letters of order.inventory\n"+
			"PARTITION  COUNT  NEXT_OFFSET\n"+
			"0          2      3\n", out)
		for i := 1; i <= 2; i++ {
			msg := f.receive(t)
			assert.Equal(t, "m"+strconv.Itoa(i), string(msg.Value))
			assert.Equal(t, "order.created", msg.Topic, "the handler sees the original message")
			assert.Equal(t, sent[i].Offset, msg.Offset)
			assert.Equal(t, 2, msg.Attempt)
		}
		assert.Equal(t, 2, pendingTotal(t, f))

		out, _ = f.mustRun(t, "dead-letter", "replay", "order.inventory", "--all", "--partition", "0")
		assert.True(t, strings.HasPrefix(out, "replayed 2 dead letters of order.inventory\n"))
		assert.Equal(t, 0, pendingTotal(t, f))

		out, _ = f.mustRun(t, "consumer", "lag", "order.statistics")
		lag := 0
		for _, row := range table(out)[1:] {
			n, err := strconv.Atoi(row[5])
			require.NoError(t, err)
			lag += n
		}
		assert.Equal(t, 5, lag, "replay writes nothing to order.created, other groups do not get the messages again")
	})
}

func TestDeadLetterReplayBoots(t *testing.T) {
	// replay 要调用处理函数，所以要 Boot；处理函数在 Boot 之前被调用时返回错误（见 newQueueFixture）
	f := newQueueFixture(t)
	f.mustRun(t, "topic", "create", "--all")
	f.failing.Store(true)
	f.send(t, "m0")
	stop := f.consume(t, "order.inventory")
	require.Eventually(t, func() bool { return pendingTotal(t, f) == 1 }, 10*time.Second, 50*time.Millisecond)
	stop()

	f.booted.Store(false)
	f.failing.Store(false)
	out, _ := f.mustRun(t, "dead-letter", "replay", "order.inventory", "--all", "--dry-run")
	assert.True(t, strings.HasPrefix(out, "would replay 1 dead letter of order.inventory\n"), out)
	assert.True(t, f.booted.Load(), "a dry run boots the application all the same")
	assert.Empty(t, f.handled, "a dry run does not call the handler")
	assert.Equal(t, 1, pendingTotal(t, f))

	f.booted.Store(false)
	f.mustRun(t, "dead-letter", "replay", "order.inventory", "--all")
	assert.True(t, f.booted.Load())
	assert.Equal(t, "m0", string(f.receive(t).Value))
}
