package app

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mqueue"
)

func TestQueueStatus(t *testing.T) {
	f := newQueueFixture(t)
	header := []string{"GROUP_ID", "CONNECTION", "LAG", "DEAD_LETTERS", "OLDEST_DEAD_LETTER"}

	t.Run("topics must exist first", func(t *testing.T) {
		out, _, err := f.run(t, "status")
		require.ErrorIs(t, err, mqueue.ErrTopicNotFound)
		assert.Equal(t, [][]string{header}, table(out), "a group whose numbers cannot be read has no row")
	})

	f.mustRun(t, "topic", "create", "--all")
	f.mustRun(t, "consumer", "create", "--all")

	t.Run("nothing to do", func(t *testing.T) {
		out, _ := f.mustRun(t, "status")
		assert.Equal(t, [][]string{
			header,
			{"order.inventory", "main", "0", "0", "-"},
			{"order.statistics", "main", "0", "-", "-"},
			{"audit", "events", "0", "-", "-"},
		}, table(out), "one line per group; - without a dead letter topic")
	})

	// 5 条消息：order.inventory 都处理失败、进死信，order.statistics 没有运行、都积压着
	f.failing.Store(true)
	f.send(t, "m0", "m1", "m2", "m3", "m4")

	t.Run("lag is summed over the partitions", func(t *testing.T) {
		out, _ := f.mustRun(t, "status", "--connection", "main")
		assert.Equal(t, [][]string{
			header,
			{"order.inventory", "main", "5", "0", "-"},
			{"order.statistics", "main", "5", "-", "-"},
		}, table(out))
	})

	stop := f.consume(t, "order.inventory")
	require.Eventually(t, func() bool { return pendingTotal(t, f) == 5 }, 10*time.Second, 50*time.Millisecond)
	stop()

	t.Run("pending dead letters", func(t *testing.T) {
		out, _ := f.mustRun(t, "status", "order.inventory")
		rows := table(out)
		require.Len(t, rows, 2)
		assert.Equal(t, []string{"order.inventory", "main", "0", "5"}, rows[1][:4])
		assert.Regexp(t, timePattern, rows[1][4])

		list, _ := f.mustRun(t, "dead-letter", "list", "order.inventory")
		assert.Equal(t, table(list)[1][5], rows[1][4], "the time is the one dead-letter list shows")

		f.mustRun(t, "dead-letter", "skip", "order.inventory", "--limit", "2")
		out, _ = f.mustRun(t, "status", "order.inventory")
		assert.Equal(t, "3", table(out)[1][3], "skipped dead letters are not pending")
	})

	t.Run("unknown names", func(t *testing.T) {
		_, _, err := f.run(t, "status", "order.shipping")
		assert.EqualError(t, err, `app: consumer group "order.shipping" is not in the queue section`)
		_, _, err = f.run(t, "status", "audit", "--connection", "main")
		assert.EqualError(t, err, `app: consumer group "audit" is not on connection main`)
	})
}
