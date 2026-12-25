package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mqueue"
	"github.com/qq1060656096/drugox/mqueue/database"
)

func TestQueueNotConfigured(t *testing.T) {
	cfg, env := writeConfig(t, baseConfig(t))
	opts := Options{ConfigFile: cfg, EnvFile: env, LookupEnv: noEnv}
	for _, args := range [][]string{
		{"queue", "status"},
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
			require.ErrorIs(t, err, errQueueNotConfigured)
			assert.EqualError(t, err, "app: the queue section is not configured\n"+
				"to add a message queue to the project, run drugox queue add database (or kafka) in the project root "+
				"and follow the next steps it prints; the connection it adds is named main")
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
		assert.EqualError(t, err, `app: topic "order.paid" is not declared in the queue section, give --partitions and --retention to create it`+"\n"+
			`app: topic "order.shipped" is not declared in the queue section, give --partitions and --retention to create it`)
		_, _, err = f.run(t, "topic", "create", "audit.log", "--connection", "main")
		assert.EqualError(t, err, `app: topic "audit.log" is not declared on connection main, give --partitions and --retention to create it`)
		_, _, err = f.run(t, "topic", "list", "--connection", "kafka")
		require.ErrorIs(t, err, mqueue.ErrConnectionNotFound)
		assert.EqualError(t, err, `app: connection "kafka" is not in the queue section, the connections are: main, events`)
		_, _, err = f.run(t, "topic", "create", "--all", "--connection", "kafka")
		assert.EqualError(t, err, `app: connection "kafka" is not in the queue section, the connections are: main, events`,
			"--all creates what is declared, so there is nothing to say about new connections")

		out, _, err := f.run(t, "topic", "list")
		require.Error(t, err)
		assert.NotContains(t, out, "ok", "a command that failed to find its topics creates nothing")
	})

	t.Run("dry-run changes nothing and skips connections without sql", func(t *testing.T) {
		out, errOut := f.mustRun(t, "topic", "create", "--all", "--dry-run")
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

func TestQueueTopicCreateUndeclared(t *testing.T) {
	f := newQueueFixture(t)
	original, err := os.ReadFile(f.opts.ConfigFile)
	require.NoError(t, err)
	unchanged := func(t *testing.T) {
		t.Helper()
		b, err := os.ReadFile(f.opts.ConfigFile)
		require.NoError(t, err)
		assert.Equal(t, string(original), string(b), "the config file is unchanged")
	}
	// refunded 返回建 order.refunded 的参数，后面接上 extra
	refunded := func(extra ...string) []string {
		return append([]string{"topic", "create", "order.refunded", "--connection", "main", "--partitions", "6", "--retention", "168h"}, extra...)
	}

	t.Run("flags", func(t *testing.T) {
		_, _, err := f.run(t, "topic", "create", "--all", "--partitions", "3")
		assert.EqualError(t, err, "app: --partitions, --retention and --save-config are for topics given by name, not --all")
		_, _, err = f.run(t, "topic", "create", "--all", "--save-config")
		assert.EqualError(t, err, "app: --partitions, --retention and --save-config are for topics given by name, not --all")
		_, _, err = f.run(t, "topic", "create", "order.refunded", "--connection", "main", "--partitions", "6")
		assert.EqualError(t, err, `app: topic "order.refunded" is not declared on connection main, give --partitions and --retention to create it`)
		_, _, err = f.run(t, "topic", "create", "order.refunded", "--partitions", "6", "--retention", "168h")
		assert.EqualError(t, err, `app: topic "order.refunded" is not declared, say which connection to create it on with --connection`,
			"there are two connections")
		_, _, err = f.run(t, "topic", "create", "order.refunded", "--connection", "main", "--partitions", "0", "--retention", "-1s")
		assert.EqualError(t, err, `mqueue: topic "order.refunded" on connection main: partitions: must be at least 1`+"\n"+
			`mqueue: topic "order.refunded" on connection main: retention: must not be negative, 0 means forever`)
		_, _, err = f.run(t, "topic", "create", "audit.log", "--partitions", "2")
		assert.EqualError(t, err, `app: topic "audit.log" is declared on connection events with 1 partitions and retention 24h, leave out --partitions and --retention or give the same`)
		unchanged(t)
	})

	t.Run("dry-run", func(t *testing.T) {
		out, errOut := f.mustRun(t, refunded("--save-config", "--dry-run")...)
		assert.Empty(t, out)
		assert.Equal(t, "skipped connection main: driver memory has no SQL to print\n"+
			"would add topic order.refunded to connection main in "+f.opts.ConfigFile+":\n"+
			"      - {name: order.refunded, partitions: 6, retention: 168h}\n", errOut)
		unchanged(t)
	})

	t.Run("create without saving", func(t *testing.T) {
		out, errOut := f.mustRun(t, refunded()...)
		assert.Equal(t, "created topic order.refunded on connection main\n", out)
		assert.Equal(t, "topic order.refunded is not declared in the config, so the application cannot use it; "+
			"run this again with --save-config to add it\n", errOut)
		unchanged(t)
	})

	t.Run("save", func(t *testing.T) {
		out, _ := f.mustRun(t, refunded("--save-config")...)
		assert.Equal(t, "topic order.refunded already exists on connection main\n"+
			"added topic order.refunded to connection main in "+f.opts.ConfigFile+"\n", out)
		b, err := os.ReadFile(f.opts.ConfigFile)
		require.NoError(t, err)
		assert.Equal(t, strings.Replace(string(original), "      - {name: order.inventory.dlq, partitions: 1, retention: 720h}\n",
			"      - {name: order.inventory.dlq, partitions: 1, retention: 720h}\n"+
				"      - {name: order.refunded, partitions: 6, retention: 168h}\n", 1), string(b))
		info, err := os.Stat(f.opts.ConfigFile)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o600), info.Mode().Perm(), "the file keeps its permissions")

		out, _, err = f.run(t, "topic", "list", "order.refunded")
		require.NoError(t, err)
		assert.Equal(t, []string{"order.refunded", "main", "6", "168h", "6", "168h", "ok"}, table(out)[1], "the topic is declared now")

		out, _ = f.mustRun(t, refunded("--save-config")...)
		assert.Equal(t, "topic order.refunded already exists on connection main\n", out, "running it again changes nothing")
	})
}

// TestQueueCreateOnNewConnection 检查按名字建 topic、消费组时，指明的连接不在配置里会给出连接的配置，
// 照着拷贝到配置文件末尾后同一条命令就能执行。
func TestQueueCreateOnNewConnection(t *testing.T) {
	const kafka = `  - name: audit
    connection:
      driver: kafka
      bootstrap_servers: 127.0.0.1:9092
      client_id: audit
      security_protocol: PLAINTEXT`
	const database = `  - name: audit
    connection:
      driver: database
      database_group: queue
      database_connection: default
      poll_interval: 200ms`

	dsn := filepath.Join(t.TempDir(), "queue.db") + "?_journal_mode=WAL&_busy_timeout=5000&_synchronous=FULL"
	config := baseConfig(t) + fmt.Sprintf("database:\n  queue:\n    default: {driver: sqlite, dsn: %q}\n", dsn) +
		fmt.Sprintf("queue:\n  - name: main\n    connection: {driver: memory, store: %q}\n", newStore(t))
	createTopic := []string{"queue", "topic", "create", "order.refunded", "--connection", "audit",
		"--partitions", "3", "--retention", "7h", "--save-config", "--dry-run"}
	createGroup := []string{"queue", "consumer", "create", "order.refund", "--connection", "audit",
		"--topic", "order.refunded", "--auto-offset-reset", "earliest"}

	cfg, env := writeConfig(t, config)
	opts := Options{ConfigFile: cfg, EnvFile: env, LookupEnv: noEnv}
	for _, args := range [][]string{createTopic, createGroup} {
		_, _, err := executeOptions(t, testContext(t), opts, args...)
		require.ErrorIs(t, err, mqueue.ErrConnectionNotFound)
		assert.EqualError(t, err, `app: connection "audit" is not in the queue section, the connections are: main`+"\n"+
			"to use a new connection, copy one of these to the end of the queue section in "+cfg+", change the values and run this again\n"+
			"Kafka:\n"+
			"queue:  # already in the file, copy only the lines below\n"+kafka+"\n"+
			"a database in the database section that has the queue tables:\n"+
			"queue:  # already in the file, copy only the lines below\n"+database)
	}

	for name, item := range map[string]string{"kafka": kafka, "database": database} {
		t.Run(name+" connection copied to the config file", func(t *testing.T) {
			cfg, env := writeConfig(t, config+item+"\n")
			opts := Options{ConfigFile: cfg, EnvFile: env, LookupEnv: noEnv}
			_, errOut, err := executeOptions(t, testContext(t), opts, createTopic...)
			require.NoError(t, err)
			assert.Contains(t, errOut, "would add topic order.refunded to connection audit in "+cfg+":\n"+
				"    topics:\n      - name: order.refunded\n", "topics can be saved to the copied connection")
		})
	}
}

// TestQueueMissingTables 检查数据库队列还没执行迁移时，queue 的每个命令都说明先执行迁移，而且同一个连接只说一次。
func TestQueueMissingTables(t *testing.T) {
	dsn := filepath.Join(t.TempDir(), "queue.db") + "?_journal_mode=WAL&_busy_timeout=5000&_synchronous=FULL"
	cfg, env := writeConfig(t, baseConfig(t)+fmt.Sprintf("database:\n  queue:\n    default: {driver: sqlite, dsn: %q}\n", dsn)+`queue:
  - name: main
    connection: {driver: database, database_group: queue, database_connection: default, poll_interval: 10ms}
    topics:
      - {name: order.created, partitions: 1, retention: 24h}
      - {name: order.inventory.dlq, partitions: 1, retention: 24h}
    consumers:
`+consumerYAML("order.inventory", "order.created", `        on_exhausted: dead_letter
        dead_letter_topic: order.inventory.dlq
        dead_letter_group_id: order.inventory.dead-letter
`)+consumerYAML("order.statistics", "order.created", "        on_exhausted: drop\n"))
	opts := Options{ConfigFile: cfg, EnvFile: env, LookupEnv: noEnv, Modules: []Module{{
		Name: "order",
		Consumers: func(*App) []Consumer {
			return []Consumer{
				{Connection: "main", GroupID: "order.inventory", Handler: noopHandler},
				{Connection: "main", GroupID: "order.statistics", Handler: noopHandler},
			}
		},
	}}}
	for _, args := range [][]string{
		{"status"},
		{"topic", "list"},
		{"topic", "create", "--all"},
		{"topic", "create", "order.refunded", "order.paid", "--partitions", "1", "--retention", "24h"},
		{"consumer", "create", "--all"},
		{"consumer", "create", "order.refund", "--topic", "order.created", "--auto-offset-reset", "latest"},
		{"consumer", "lag"},
		{"consumer", "run", "--all"},
		{"dead-letter", "list"},
		{"dead-letter", "replay", "order.inventory", "--all"},
		{"dead-letter", "skip", "order.inventory", "--all"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			_, _, err := executeOptions(t, testContext(t), opts, append([]string{"queue"}, args...)...)
			var missing *database.MissingTablesError
			require.ErrorAs(t, err, &missing)
			assert.EqualError(t, err, "app: the database queue.default of queue connection main does not have the queue tables yet, "+
				"run make init (or go run ./cmd/app migrate up) first; "+
				"if they are still missing after that, migrations/queue has no migration that creates them")
		})
	}
}

func TestExplainMissingTables(t *testing.T) {
	missing := func(conn string) error {
		return fmt.Errorf("create topic: %w", &database.MissingTablesError{Connection: conn, Group: "queue", Database: "default", Driver: "sqlite"})
	}
	other := errors.New("broker refused")
	assert.NoError(t, explainMissingTables(t.Context(), nil))
	assert.Same(t, other, explainMissingTables(t.Context(), other), "other errors are returned as they are")

	err := explainMissingTables(t.Context(), errors.Join(missing("main"), other, errors.Join(missing("events"), missing("main"))))
	lines := strings.Split(err.Error(), "\n")
	require.Len(t, lines, 3, "one line for each connection and the other error")
	assert.Contains(t, lines[0], "queue connection main ")
	assert.Equal(t, "broker refused", lines[1])
	assert.Contains(t, lines[2], "queue connection events ")
	assert.ErrorIs(t, err, other)
}

func TestQueueTopicCreateOneConnection(t *testing.T) {
	cfg, env := writeConfig(t, baseConfig(t)+fmt.Sprintf(`queue:
  - name: main
    connection: {driver: memory, store: %q}
    topics:
      - name: order.created
        partitions: 2
        retention: 168h   # 保留 7 天

    producers:
      - {name: order, delivery_timeout: 5s}
`, newStore(t)))
	opts := Options{ConfigFile: cfg, EnvFile: env, LookupEnv: noEnv}
	out, _, err := executeOptions(t, testContext(t), opts, "queue", "topic", "create", "order.refunded", "--partitions", "3",
		"--retention", "0s", "--save-config")
	require.NoError(t, err, "the connection may be left out when there is only one")
	assert.Equal(t, "created topic order.refunded on connection main\n"+
		"added topic order.refunded to connection main in "+cfg+"\n", out)
	b, err := os.ReadFile(cfg)
	require.NoError(t, err)
	assert.Contains(t, string(b), `      - name: order.created
        partitions: 2
        retention: 168h   # 保留 7 天
      - name: order.refunded
        partitions: 3
        retention: 0s

    producers:
`)

	// drugox queue add 刚加上的连接只有 connection，没有 topics
	base := baseConfig(t) + fmt.Sprintf(`queue:
  - name: main
    connection:
      driver: memory
      store: %q   # 消息存在内存里
`, newStore(t))
	cfg, env = writeConfig(t, base)
	opts = Options{ConfigFile: cfg, EnvFile: env, LookupEnv: noEnv}
	out, errOut, err := executeOptions(t, testContext(t), opts, "queue", "topic", "create", "order.refunded", "order.paid",
		"--partitions", "3", "--retention", "7h", "--save-config")
	require.NoError(t, err)
	assert.Empty(t, errOut)
	assert.Equal(t, "created topic order.refunded on connection main\n"+
		"created topic order.paid on connection main\n"+
		"added topic order.refunded to connection main in "+cfg+"\n"+
		"added topic order.paid to connection main in "+cfg+"\n", out)
	b, err = os.ReadFile(cfg)
	require.NoError(t, err)
	assert.Equal(t, base+`    topics:
      - name: order.refunded
        partitions: 3
        retention: 7h
      - name: order.paid
        partitions: 3
        retention: 7h
`, string(b))
	out, _, err = executeOptions(t, testContext(t), opts, "queue", "topic", "list")
	require.NoError(t, err)
	assert.Equal(t, []string{"order.paid", "main", "3", "7h", "3", "7h", "ok"}, table(out)[2], "both topics are declared now")

	cfg, env = writeConfig(t, baseConfig(t)+fmt.Sprintf(`queue:
  - name: main
    connection: {driver: memory, store: %q}
    topics: [{name: order.created, partitions: 2, retention: 168h}]
`, newStore(t)))
	opts = Options{ConfigFile: cfg, EnvFile: env, LookupEnv: noEnv}
	out, _, err = executeOptions(t, testContext(t), opts, "queue", "topic", "create", "order.refunded", "--partitions", "3",
		"--retention", "1h", "--save-config")
	assert.EqualError(t, err, "app: cannot find where to add topic order.refunded in "+cfg+
		", add it to the topics of connection main by hand: {name: order.refunded, partitions: 3, retention: 1h}")
	assert.Equal(t, "created topic order.refunded on connection main\n", out, "the topic is created all the same")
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
		out, errOut := f.mustRun(t, "consumer", "create", "--all", "--dry-run")
		assert.Empty(t, out)
		assert.Contains(t, errOut, "skipped connection main: driver memory has no SQL to print")

		out, _ = f.mustRun(t, "consumer", "create", "audit")
		assert.Equal(t, "created consumer group audit on connection events: start offset set on 1 partition\n", out)

		out, _ = f.mustRun(t, "consumer", "create", "--all")
		assert.Equal(t, "created consumer group order.inventory on connection main: start offsets set on 2 partitions\n"+
			"created consumer group order.inventory.dead-letter on connection main: start offset set on 1 partition\n"+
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

func TestQueueConsumerCreateUndeclared(t *testing.T) {
	f := newQueueFixture(t)
	f.mustRun(t, "topic", "create", "--all")
	original, err := os.ReadFile(f.opts.ConfigFile)
	require.NoError(t, err)
	// refund 返回建 order.refund 的参数，后面接上 extra
	refund := func(extra ...string) []string {
		return append([]string{"consumer", "create", "order.refund", "--connection", "main", "--topic", "order.created", "--auto-offset-reset", "earliest"}, extra...)
	}

	t.Run("flags", func(t *testing.T) {
		_, _, err := f.run(t, "consumer", "create", "--all", "--topic", "order.created")
		assert.EqualError(t, err, "app: --topic, --auto-offset-reset and --save-config are for consumer groups given by group id, not --all")
		_, _, err = f.run(t, "consumer", "create", "--all", "--save-config")
		assert.EqualError(t, err, "app: --topic, --auto-offset-reset and --save-config are for consumer groups given by group id, not --all")
		_, _, err = f.run(t, "consumer", "create", "order.refund")
		assert.EqualError(t, err, `app: consumer group "order.refund" is not in the queue section, give --topic and --auto-offset-reset to create it`)
		_, _, err = f.run(t, "consumer", "create", "order.refund", "--connection", "main", "--topic", "order.created")
		assert.EqualError(t, err, `app: consumer group "order.refund" is not on connection main, give --topic and --auto-offset-reset to create it`)
		_, _, err = f.run(t, "consumer", "create", "order.refund", "--topic", "order.created", "--auto-offset-reset", "earliest")
		assert.EqualError(t, err, `app: consumer group "order.refund" is not in the queue section, say which connection to create it on with --connection`,
			"there are two connections")
		_, _, err = f.run(t, "consumer", "create", "order.refund", "--connection", "main", "--topic", "order.created,order.created",
			"--auto-offset-reset", "newest")
		assert.EqualError(t, err, `mqueue: consumer group "order.refund" on connection main: topics[1]: duplicate topic "order.created"`+"\n"+
			`mqueue: consumer group "order.refund" on connection main: auto_offset_reset: invalid value "newest", must be earliest or latest`)
		_, _, err = f.run(t, "consumer", "create", "audit", "--topic", "order.created")
		assert.EqualError(t, err, `app: consumer group "audit" on connection events subscribes to audit.log with auto_offset_reset earliest, leave out --topic and --auto-offset-reset or give the same`)
		_, _, err = f.run(t, "consumer", "create", "order.refund", "--connection", "main", "--topic", "order.refunded", "--auto-offset-reset", "latest")
		assert.ErrorIs(t, err, mqueue.ErrTopicNotFound, "the topics must exist in the backend")
	})

	t.Run("dry-run", func(t *testing.T) {
		out, errOut := f.mustRun(t, refund("--dry-run")...)
		assert.Empty(t, out)
		assert.Equal(t, "skipped connection main: driver memory has no SQL to print\n", errOut)
	})

	t.Run("create", func(t *testing.T) {
		out, errOut := f.mustRun(t, refund()...)
		assert.Equal(t, "created consumer group order.refund on connection main: start offsets set on 2 partitions\n", out)
		assert.Equal(t, "consumer group order.refund is not in the queue section, so the application cannot run it; "+
			"run this again with --save-config to add it and register a handler for it in code, "+
			"or add both to a module with drugox module consumer add <module> --connection main --topic <topic> --group order.refund\n", errOut)
		out, _ = f.mustRun(t, refund()...)
		assert.Equal(t, "consumer group order.refund on connection main: no start offsets to set, its partitions have them or it is running\n", out,
			"running it again changes nothing")

		out, errOut = f.mustRun(t, "consumer", "create", "order.inventory.dead-letter", "--connection", "main",
			"--topic", "order.inventory.dlq", "--auto-offset-reset", "earliest")
		assert.Equal(t, "created consumer group order.inventory.dead-letter on connection main: start offset set on 1 partition\n", out,
			"a dead letter group can be created on its own")
		assert.Empty(t, errOut, "the dead letter group of a group in the config is not run, so there is nothing to add")
		out, errOut = f.mustRun(t, "consumer", "create", "order.inventory")
		assert.Equal(t, "created consumer group order.inventory on connection main: start offsets set on 2 partitions\n", out,
			"the dead letter group already has its offset")
		assert.Empty(t, errOut)
		out, _ = f.mustRun(t, "consumer", "create", "audit", "--topic", "audit.log", "--auto-offset-reset", "earliest")
		assert.Equal(t, "created consumer group audit on connection events: start offset set on 1 partition\n", out,
			"a group in the config takes flags that match it")
	})

	b, err := os.ReadFile(f.opts.ConfigFile)
	require.NoError(t, err)
	assert.Equal(t, string(original), string(b), "consumer create does not change the config file without --save-config")
}

func TestQueueConsumerCreateSaveConfig(t *testing.T) {
	// drugox queue add 刚加上的连接，加了一个 topic，还没有消费组
	base := baseConfig(t) + sqliteDatabase(t) + fmt.Sprintf(`queue:
  - name: main
    connection: {driver: memory, store: %q}
    topics:
      - {name: topic1, partitions: 3, retention: 7h}
`, newStore(t))
	cfg, env := writeConfig(t, base)
	opts := Options{ConfigFile: cfg, EnvFile: env, LookupEnv: noEnv}
	run := func(t *testing.T, args ...string) (string, string, error) {
		t.Helper()
		return executeOptions(t, testContext(t), opts, append([]string{"queue"}, args...)...)
	}
	create := func(group, topic string, extra ...string) []string {
		return append([]string{"consumer", "create", group, "--topic", topic, "--auto-offset-reset", "earliest", "--save-config"}, extra...)
	}
	config := func(t *testing.T) string {
		t.Helper()
		b, err := os.ReadFile(cfg)
		require.NoError(t, err)
		return string(b)
	}
	const added = `    consumers:
      - group_id: group2
        topics: [topic1]
        auto_offset_reset: earliest
        session_timeout: 45s
        auto_commit_interval: 1s
        handle_timeout: 30s
        attempts: 5
        backoff: 1s
        on_exhausted: drop
`
	_, _, err := run(t, "topic", "create", "topic1")
	require.NoError(t, err)
	_, _, err = run(t, "topic", "create", "topic2", "--partitions", "1", "--retention", "7h")
	require.NoError(t, err)

	t.Run("undeclared topic", func(t *testing.T) {
		out, _, err := run(t, create("group2", "topic1,topic2")...)
		assert.EqualError(t, err, `app: consumer group "group2" cannot be added to the config, its topic topic2 is not declared on connection main; `+
			"declare it first with queue topic create topic2 --connection main --partitions <n> --retention <duration> --save-config")
		assert.Empty(t, out, "nothing is created in the backend")
		assert.Equal(t, base, config(t))
	})

	t.Run("dry-run", func(t *testing.T) {
		out, errOut, err := run(t, create("group2", "topic1", "--dry-run")...)
		require.NoError(t, err)
		assert.Empty(t, out)
		assert.Equal(t, "skipped connection main: driver memory has no SQL to print\n"+
			"would add consumer group group2 to connection main in "+cfg+":\n"+added, errOut)
		assert.Equal(t, base, config(t))
	})

	t.Run("save", func(t *testing.T) {
		out, errOut, err := run(t, create("group2", "topic1")...)
		require.NoError(t, err)
		assert.Equal(t, "created consumer group group2 on connection main: start offsets set on 3 partitions\n"+
			"added consumer group group2 to connection main in "+cfg+"\n", out)
		assert.Equal(t, "the application does not start until a module registers a handler for consumer group group2, "+
			`add this to its Consumers: {Connection: "main", GroupID: "group2", Handler: ...}`+"\n"+
			"or generate the handler and register it with drugox module consumer add <module> --connection main --topic topic1 --group group2\n"+
			"messages are dropped when the attempts are used up; to keep them, change on_exhausted to dead_letter "+
			"and add a dead letter topic and group\n", errOut)
		assert.Equal(t, base+added, config(t))
	})

	t.Run("the config is valid and needs a handler", func(t *testing.T) {
		out, errOut, err := run(t, create("group2", "topic1")...)
		require.NoError(t, err)
		assert.Contains(t, out, "no start offsets to set")
		assert.Empty(t, errOut, "the group is in the config now, there is nothing to add")
		assert.Equal(t, base+added, config(t))

		_, _, err = run(t, create("group3", "topic1", "--dry-run")...)
		assert.NoError(t, err, "commands that do not boot work before the handler is written")
		for _, args := range [][]string{{"queue", "consumer", "run", "--all"}, {"route", "list"}} {
			_, _, err = executeOptions(t, testContext(t), opts, args...)
			assert.ErrorIs(t, err, mqueue.ErrInvalidConsumer, "%v boots the application", args)
		}
		withMigrations := opts
		withMigrations.Migrations = fstest.MapFS{"local/000001_20261224_create_a.m._.sql": {Data: []byte("CREATE TABLE a (id INTEGER);")}}
		out, _, err = executeOptions(t, testContext(t), withMigrations, "migrate", "status")
		assert.NoError(t, err)
		assert.Contains(t, out, "local")

		withHandler := opts
		withHandler.Modules = []Module{{Name: "m", Consumers: func(*App) []Consumer {
			return []Consumer{{Connection: "main", GroupID: "group2", Handler: func(context.Context, mqueue.TopicMessage) error { return nil }}}
		}}}
		_, _, err = executeOptions(t, testContext(t), withHandler, "route", "list")
		assert.NoError(t, err, "the application boots once a module registers the handler")
	})

	t.Run("dead letters", func(t *testing.T) {
		f := newQueueFixture(t)
		f.mustRun(t, "topic", "create", "--all")
		want := `app: consumer group "%s" reads the dead letters of consumer group order.inventory and cannot be added to the config, leave out --save-config`
		_, _, err := f.run(t, "consumer", "create", "order.inventory.dead-letter", "--connection", "main",
			"--topic", "order.created", "--auto-offset-reset", "earliest", "--save-config")
		assert.EqualError(t, err, fmt.Sprintf(want, "order.inventory.dead-letter"))
		_, _, err = f.run(t, "consumer", "create", "other", "--connection", "main",
			"--topic", "order.inventory.dlq", "--auto-offset-reset", "earliest", "--save-config")
		assert.EqualError(t, err, fmt.Sprintf(want, "other"))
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
