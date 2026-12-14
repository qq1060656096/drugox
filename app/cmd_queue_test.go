package app

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mqueue"
)

func TestQueueNotConfigured(t *testing.T) {
	cfg, env := writeConfig(t, baseConfig(t))
	opts := Options{ConfigFile: cfg, EnvFile: env, LookupEnv: noEnv}
	for _, args := range [][]string{
		{"queue", "topic", "list"},
		{"queue", "topic", "create", "--all"},
		{"queue", "consumer", "list"},
		{"queue", "consumer", "create", "--all"},
		{"queue", "consumer", "lag"},
		{"queue", "consumer", "run", "--all"},
		{"queue", "dead-letter", "list"},
		{"queue", "dead-letter", "show", "order.inventory"},
		{"queue", "dead-letter", "replay", "order.inventory", "--all"},
		{"queue", "dead-letter", "skip", "order.inventory", "--all"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			_, _, err := executeOptions(t, testContext(t), opts, args...)
			assert.ErrorIs(t, err, errQueueNotConfigured)
		})
	}
}

func TestQueueTopicCommands(t *testing.T) {
	f := newQueueFixture(t)
	header := []string{"NAME", "CONNECTION", "PARTITIONS", "RETENTION", "ACTUAL_PARTITIONS", "ACTUAL_RETENTION", "STATUS"}

	t.Run("list before the topics exist", func(t *testing.T) {
		out, _, err := f.run(t, "topic", "list")
		assert.EqualError(t, err, "app: 4 topics are missing in the backend, create them with queue topic create")
		assert.Equal(t, [][]string{
			header,
			{"order.created", "main", "2", "168h", "-", "-", "missing"},
			{"order.inventory.dlq", "main", "1", "720h", "-", "-", "missing"},
			{"order.created", "events", "1", "forever", "-", "-", "missing"},
			{"audit.log", "events", "1", "24h", "-", "-", "missing"},
		}, table(out))
	})

	t.Run("create needs names or --all", func(t *testing.T) {
		_, _, err := f.run(t, "topic", "create")
		assert.EqualError(t, err, "app: say which topics to create with their names or --all")
		_, _, err = f.run(t, "topic", "create", "--all", "order.created")
		assert.EqualError(t, err, "app: --all and topic names cannot be used together")
	})

	t.Run("names are looked up on the connections", func(t *testing.T) {
		_, _, err := f.run(t, "topic", "create", "order.created")
		assert.EqualError(t, err, `app: topic "order.created" is declared on several connections (main, events), say which one with --connection`)
		_, _, err = f.run(t, "topic", "create", "order.paid", "audit.log", "order.shipped")
		assert.EqualError(t, err, `app: topic "order.paid" is not declared in the queue section`+"\n"+
			`app: topic "order.shipped" is not declared in the queue section`)
		_, _, err = f.run(t, "topic", "create", "audit.log", "--connection", "main")
		assert.EqualError(t, err, `app: topic "audit.log" is not declared on connection main`)
		_, _, err = f.run(t, "topic", "list", "--connection", "kafka")
		require.ErrorIs(t, err, mqueue.ErrConnectionNotFound)
		assert.EqualError(t, err, `app: connection "kafka" is not in the queue section`)

		out, _, err := f.run(t, "topic", "list")
		require.Error(t, err)
		assert.NotContains(t, out, "ok", "a command that failed to find its topics creates nothing")
	})

	t.Run("print-sql changes nothing and skips connections without sql", func(t *testing.T) {
		out, errOut := f.mustRun(t, "topic", "create", "--all", "--print-sql")
		assert.Empty(t, out)
		assert.Equal(t, "skipped connection main: driver memory has no SQL to print\n"+
			"skipped connection events: driver memory has no SQL to print\n", errOut)
		_, _, err := f.run(t, "topic", "list")
		assert.ErrorContains(t, err, "4 topics are missing")
	})

	t.Run("create one, then all", func(t *testing.T) {
		out, _ := f.mustRun(t, "topic", "create", "order.created", "--connection", "main")
		assert.Equal(t, "created topic order.created on connection main\n", out)

		out, _, err := f.run(t, "topic", "list", "--connection", "main")
		assert.EqualError(t, err, "app: 1 topic is missing in the backend, create it with queue topic create")
		assert.Equal(t, [][]string{
			header,
			{"order.created", "main", "2", "168h", "2", "168h", "ok"},
			{"order.inventory.dlq", "main", "1", "720h", "-", "-", "missing"},
		}, table(out))

		out, _ = f.mustRun(t, "topic", "create", "--all")
		assert.Equal(t, "topic order.created already exists on connection main\n"+
			"created topic order.inventory.dlq on connection main\n"+
			"created topic order.created on connection events\n"+
			"created topic audit.log on connection events\n", out)

		out, _ = f.mustRun(t, "topic", "create", "--all")
		assert.Equal(t, 4, strings.Count(out, "already exists"), "running it again changes nothing")

		out, _ = f.mustRun(t, "topic", "list")
		assert.Equal(t, [][]string{
			header,
			{"order.created", "main", "2", "168h", "2", "168h", "ok"},
			{"order.inventory.dlq", "main", "1", "720h", "1", "720h", "ok"},
			{"order.created", "events", "1", "forever", "1", "forever", "ok"},
			{"audit.log", "events", "1", "24h", "1", "24h", "ok"},
		}, table(out))

		out, _ = f.mustRun(t, "topic", "list", "audit.log", "order.inventory.dlq")
		assert.Equal(t, [][]string{
			header,
			{"audit.log", "events", "1", "24h", "1", "24h", "ok"},
			{"order.inventory.dlq", "main", "1", "720h", "1", "720h", "ok"},
		}, table(out))
	})
}

func TestQueueTopicMismatch(t *testing.T) {
	// 先按一份配置建 topic，再换一份分区数、保留时间不一样的配置去看
	store := newStore(t)
	cfg, env := writeConfig(t, baseConfig(t)+queueConfig(store))
	opts := Options{ConfigFile: cfg, EnvFile: env, LookupEnv: noEnv, Modules: newQueueFixture(t).opts.Modules}
	_, _, err := executeOptions(t, testContext(t), opts, "queue", "topic", "create", "--all")
	require.NoError(t, err)

	changed := strings.NewReplacer(
		"{name: order.created, partitions: 2, retention: 168h}", "{name: order.created, partitions: 6, retention: 24h}",
		"{name: order.inventory.dlq, partitions: 1, retention: 720h}", "{name: order.inventory.dlq, partitions: 1, retention: 0s}",
		"{name: audit.log, partitions: 1, retention: 24h}", "{name: audit.log, partitions: 3, retention: 24h}",
	).Replace(queueConfig(store))
	opts.ConfigFile, _ = writeConfig(t, baseConfig(t)+changed)

	out, _, err := executeOptions(t, testContext(t), opts, "queue", "topic", "list")
	require.NoError(t, err, "a mismatch does not stop sending or consuming, so the command succeeds")
	assert.Equal(t, [][]string{
		{"NAME", "CONNECTION", "PARTITIONS", "RETENTION", "ACTUAL_PARTITIONS", "ACTUAL_RETENTION", "STATUS"},
		{"order.created", "main", "6", "24h", "2", "168h", "partitions_mismatch,retention_mismatch"},
		{"order.inventory.dlq", "main", "1", "forever", "1", "720h", "retention_mismatch"},
		{"order.created", "events", "1", "forever", "1", "forever", "ok"},
		{"audit.log", "events", "3", "24h", "1", "24h", "partitions_mismatch"},
	}, table(out))

	out, _, err = executeOptions(t, testContext(t), opts, "queue", "topic", "create", "--all")
	require.NoError(t, err)
	assert.Equal(t, 4, strings.Count(out, "already exists"), "existing topics are left as they are")
}

func TestQueueConsumerCommands(t *testing.T) {
	f := newQueueFixture(t)

	t.Run("list", func(t *testing.T) {
		header := []string{"GROUP_ID", "CONNECTION", "TOPICS", "ON_EXHAUSTED", "DEAD_LETTER_TOPIC", "DEAD_LETTER_GROUP_ID"}
		out, _ := f.mustRun(t, "consumer", "list")
		assert.Equal(t, [][]string{
			header,
			{"order.inventory", "main", "order.created", "dead_letter", "order.inventory.dlq", "order.inventory.dead-letter"},
			{"order.statistics", "main", "order.created", "drop", "-", "-"},
			{"audit", "events", "audit.log", "drop", "-", "-"},
		}, table(out))

		out, _ = f.mustRun(t, "consumer", "list", "--connection", "events")
		assert.Equal(t, [][]string{header, {"audit", "events", "audit.log", "drop", "-", "-"}}, table(out))

		_, _, err := f.run(t, "consumer", "list", "order.shipping")
		assert.EqualError(t, err, `app: consumer group "order.shipping" is not in the queue section`)
		_, _, err = f.run(t, "consumer", "list", "audit", "--connection", "main")
		assert.EqualError(t, err, `app: consumer group "audit" is not on connection main`)
	})

	t.Run("create and run need group ids or --all", func(t *testing.T) {
		for _, c := range []struct{ cmd, verb string }{{"create", "create"}, {"run", "run"}} {
			_, _, err := f.run(t, "consumer", c.cmd)
			assert.EqualError(t, err, "app: say which consumer groups to "+c.verb+" with their group ids or --all")
			_, _, err = f.run(t, "consumer", c.cmd, "--all", "audit")
			assert.EqualError(t, err, "app: --all and group ids cannot be used together")
		}
	})

	t.Run("topics must exist first", func(t *testing.T) {
		_, _, err := f.run(t, "consumer", "create", "--all")
		require.ErrorIs(t, err, mqueue.ErrTopicNotFound)
		assert.ErrorContains(t, err, "topic order.created on connection main")
		assert.ErrorContains(t, err, "topic audit.log on connection events", "every group is tried")

		_, _, err = f.run(t, "consumer", "run", "--all")
		assert.ErrorIs(t, err, mqueue.ErrTopicNotFound)
		assert.True(t, f.booted.Load(), "consumer run boots the application")
	})

	f.mustRun(t, "topic", "create", "--all")

	t.Run("create", func(t *testing.T) {
		out, errOut := f.mustRun(t, "consumer", "create", "--all", "--print-sql")
		assert.Empty(t, out)
		assert.Contains(t, errOut, "skipped connection main: driver memory has no SQL to print")

		out, _ = f.mustRun(t, "consumer", "create", "audit")
		assert.Equal(t, "created consumer group audit on connection events: start offset set on 1 partition\n", out)

		out, _ = f.mustRun(t, "consumer", "create", "--all")
		assert.Equal(t, "created consumer group order.inventory on connection main: start offsets set on 3 partitions\n"+
			"created consumer group order.statistics on connection main: start offsets set on 2 partitions\n"+
			"consumer group audit on connection events: no start offsets to set, its partitions have them or it is running\n", out)

		out, _ = f.mustRun(t, "consumer", "create", "--all", "--connection", "main")
		assert.Equal(t, 2, strings.Count(out, "no start offsets to set"), "running it again changes nothing")
	})

	sent := f.send(t, "ok1", "ok2")
	lagHeader := []string{"GROUP_ID", "CONNECTION", "TOPIC", "PARTITION", "COMMITTED", "LAG"}

	t.Run("lag", func(t *testing.T) {
		rows := [][]string{lagHeader, nil, nil}
		for p := range 2 {
			lag := "0"
			if p == sent[0].Partition {
				lag = "2"
			}
			rows[p+1] = []string{"order.inventory", "main", "order.created", string(rune('0' + p)), "0", lag}
		}
		out, _ := f.mustRun(t, "consumer", "lag", "order.inventory")
		assert.Equal(t, rows, table(out))

		out, _ = f.mustRun(t, "consumer", "lag")
		assert.Len(t, table(out), 1+2+2+1, "all groups by default")
	})

	t.Run("run", func(t *testing.T) {
		_, _, err := f.run(t, "consumer", "run", "order.shipping")
		assert.EqualError(t, err, `app: consumer group "order.shipping" is not in the queue section`)

		stop := f.consume(t, "order.inventory")
		assert.Equal(t, "ok1", string(f.receive(t).Value))
		msg := f.receive(t)
		assert.Equal(t, "ok2", string(msg.Value))
		assert.Equal(t, "order.created", msg.Topic)
		assert.Equal(t, sent[1].Offset, msg.Offset)
		assert.Equal(t, map[string]string{"trace-id": "tok2"}, msg.Headers)
		stop()

		out, _ := f.mustRun(t, "consumer", "lag", "--connection", "main")
		var total [2]int
		for _, row := range table(out)[1:] {
			if row[5] != "0" {
				total[map[string]int{"order.inventory": 0, "order.statistics": 1}[row[0]]]++
			}
		}
		assert.Equal(t, [2]int{0, 1}, total, "only the group that ran has caught up")
	})
}

func TestQueueCommandsInChinese(t *testing.T) {
	useCLILang(t, "zh-CN")
	f := newQueueFixture(t)

	_, _, err := f.run(t, "consumer", "run")
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "app: ", "the translation drops the prefix")
	assert.Regexp(t, `\p{Han}`, err.Error())

	_, errOut, err := f.run(t, "topic", "list", "--connection", "kafka")
	require.ErrorIs(t, err, mqueue.ErrConnectionNotFound)
	assert.Regexp(t, `\p{Han}`, err.Error())
	assert.Empty(t, errOut)

	out, _ := f.mustRun(t, "consumer", "list")
	assert.Equal(t, []string{"GROUP_ID", "CONNECTION", "TOPICS", "ON_EXHAUSTED", "DEAD_LETTER_TOPIC", "DEAD_LETTER_GROUP_ID"},
		table(out)[0], "tables are for scripts and are not translated")

	out, _ = f.mustRun(t, "topic", "create", "--all")
	assert.Regexp(t, `\p{Han}`, out)
	assert.Contains(t, out, "order.created")
}

func TestShortDuration(t *testing.T) {
	for d, want := range map[time.Duration]string{
		168 * time.Hour:               "168h",
		90 * time.Minute:              "1h30m",
		30 * time.Second:              "30s",
		time.Hour + 30*time.Second:    "1h0m30s",
		1500 * time.Millisecond:       "1.5s",
		5 * time.Minute:               "5m",
		2*time.Minute + 3*time.Second: "2m3s",
		200 * time.Millisecond:        "200ms",
	} {
		assert.Equal(t, want, shortDuration(d), d.String())
	}
	assert.Equal(t, "forever", retention(0))
	assert.Equal(t, "168h", retention(168*time.Hour))
}
