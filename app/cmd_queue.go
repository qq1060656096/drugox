package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/internal/clilang"
	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mqueue"
)

// errQueueNotConfigured 是没配 queue 段时 queue 的子命令返回的错误，给用户看的消息经过翻译，见 queueNotConfigured。
var errQueueNotConfigured = errors.New("app: the queue section is not configured")

// queueNotConfigured 返回包装 errQueueNotConfigured 的错误，消息用 lctx 翻译。
func queueNotConfigured(lctx context.Context) error {
	return clilang.WrapError(mlang.T(lctx, "app: the queue section is not configured"), errQueueNotConfigured)
}

// queueCommand 返回 queue 命令及其子命令：topic list 列出 topic，topic create 建 topic（写 topic 名或 --all），
// consumer list 列出消费者，consumer lag 查看积压，consumer run 运行消费者（写消费者名或 --all），dead-letter 查看、处理死信（见 deadLetterCommand）。
// a 是 consumer run 用的 App，和模块的命令、任务共用，执行时才初始化；其他子命令只 New 不 Boot，各自创建 App。
// 帮助、提示和命令自己的错误信息用 lctx 翻译；表格的表头和内容是给脚本解析的，不翻译。
func queueCommand(lctx context.Context, opts *Options, a *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "queue",
		Short: mlang.T(lctx, "Run the consumers and inspect the queue"),
		Long: mlang.T(lctx, "Run the consumers that modules return from Consumers, inspect the topics and the lag\n"+
			"of the queue section (see the mqueue package), and handle the consumers' dead letters."),
	}
	// topic、consumer 和 job、module、route 一样只是分组，本身不执行
	topic := &cobra.Command{
		Use:   "topic",
		Short: mlang.T(lctx, "List and create topics"),
	}
	topic.AddCommand(&cobra.Command{
		Use:   "list",
		Short: mlang.T(lctx, "List the declared topics and their status in the backend"),
		Long: mlang.T(lctx, "List the topics declared in queue.topics, sorted by name: the connection, the role\n"+
			"(topic, retry or dead_letter), the consumer a retry or dead letter topic belongs to,\n"+
			"the partitions and retention in the config, and the status in the backend: ok, missing,\n"+
			"or the partitions in the backend when they differ from the config.\n"+
			"The application is created but not booted."),
		Args: clilang.NoArgs(lctx),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return withQueue(lctx, cmd, opts, func(m *mqueue.Manager) error {
				return listTopics(lctx, cmd, m)
			})
		},
	})

	// 建 topic 会改后端，要建哪些必须写明：写 topic 名，或者用 --all 建所有声明了的，和 consumer run 的 --all 一样
	var createAll bool
	var createConn string
	var createPartitions int
	create := &cobra.Command{
		Use:   "create (--all | topic...)",
		Short: mlang.T(lctx, "Create topics in the backend"),
		Long: mlang.T(lctx, "Create the named topics, or with --all every topic declared in queue.topics, that do not\n"+
			"exist in the backend; one of the two is required. Declared topics get the partitions in the\n"+
			"config. Existing topics are left as they are, so it can run on every deployment. It prints\n"+
			"what it created, lists the topics like queue topic list, and fails if one of them still does\n"+
			"not match the config, such as an existing topic with other partitions.\n"+
			"--connection and --partitions describe the one topic named. For a declared topic they must\n"+
			"equal the config, so the command says exactly what it creates. A topic that is not declared\n"+
			"yet is created as they say, before it is added to queue.topics: --partitions is required,\n"+
			"--connection too when queue.connections has more than one connection.\n"+
			"Connections whose driver does not create topics, such as kafka without create_topics, are\n"+
			"skipped with a note on stderr: create their topics with the backend's own tools, the check\n"+
			"afterwards still fails if they are missing or have other partitions. The database driver\n"+
			"needs its tables: add the migration and run migrate up."),
		Example: "  queue topic create --all\n" +
			"  queue topic create order_created\n" +
			"  queue topic create order_created --partitions 6\n" +
			"  queue topic create order_created --connection kafka --partitions 6",
		RunE: func(cmd *cobra.Command, args []string) error {
			switch {
			case createAll && len(args) > 0:
				return errors.New(mlang.T(lctx, "app: --all and topic names cannot be used together"))
			case !createAll && len(args) == 0:
				return errors.New(mlang.T(lctx, "app: say which topics to create with their names or --all"))
			case (createConn != "" || cmd.Flags().Changed("partitions")) && len(args) != 1:
				return errors.New(mlang.T(lctx, "app: --connection and --partitions describe one topic, give exactly one topic name"))
			case cmd.Flags().Changed("partitions") && createPartitions < 1:
				return errors.New(mlang.T(lctx, "app: --partitions must be at least 1"))
			}
			return withQueue(lctx, cmd, opts, func(m *mqueue.Manager) error {
				return createTopics(lctx, cmd, m, args, createConn, createPartitions)
			})
		},
	}
	create.Flags().BoolVar(&createAll, "all", false, mlang.T(lctx, "create all declared topics that do not exist"))
	create.Flags().StringVar(&createConn, "connection", "", mlang.T(lctx, "connection of the one topic named"))
	create.Flags().IntVar(&createPartitions, "partitions", 0, mlang.T(lctx, "partitions of the one topic named"))
	topic.AddCommand(create)

	consumer := &cobra.Command{
		Use:   "consumer",
		Short: mlang.T(lctx, "List and run the consumers and show their lag"),
	}
	consumer.AddCommand(&cobra.Command{
		Use:   "list",
		Short: mlang.T(lctx, "List the consumers and the topics they use"),
		Long: mlang.T(lctx, "List the consumers that modules return from Consumers, sorted by name: the connection,\n"+
			"the topics they subscribe to, the retry topics with their delays and the dead letter topic.\n"+
			"It does not read the backend. The application is created but not booted."),
		Args: clilang.NoArgs(lctx),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return withQueue(lctx, cmd, opts, func(m *mqueue.Manager) error {
				infos := m.ConsumerInfos()
				if len(infos) == 0 {
					fmt.Fprintln(cmd.ErrOrStderr(), mlang.T(lctx, "no consumers registered"))
					return nil
				}
				return writeConsumers(cmd.OutOrStdout(), infos)
			})
		},
	}, &cobra.Command{
		Use:   "lag [consumer...]",
		Short: mlang.T(lctx, "Show the consumers' lag on each partition"),
		Long: mlang.T(lctx, "For each consumer, all of them by default, show the committed position and the lag,\n"+
			"the messages after it not handled yet, on every partition of its topics and retry topics.\n"+
			"The application is created but not booted."),
		Example: "  queue consumer lag\n  queue consumer lag order_send_email",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withQueue(lctx, cmd, opts, func(m *mqueue.Manager) error {
				names := args
				if len(names) == 0 {
					names = m.Consumers()
				}
				if len(names) == 0 {
					fmt.Fprintln(cmd.ErrOrStderr(), mlang.T(lctx, "no consumers registered"))
					return nil
				}
				var rows []consumerLag
				for _, name := range names {
					lags, err := m.Lag(cmd.Context(), name)
					if err != nil {
						return err
					}
					for _, l := range lags {
						rows = append(rows, consumerLag{name, l})
					}
				}
				return writeLags(cmd.OutOrStdout(), rows)
			})
		},
	})
	// run 是常驻进程，要运行哪些消费者必须写明：写消费者名，或者用 --all 运行所有，和 dead-letter replay、skip 的 --all 一样
	var runAll bool
	run := &cobra.Command{
		Use:   "run (--all | consumer...)",
		Short: mlang.T(lctx, "Run the consumers until stopped"),
		Long: mlang.T(lctx, "Boot the application without starting HTTP and run the named consumers, or all of them\n"+
			"with --all, until SIGINT or SIGTERM; one of the two is required. Run it as a long-running\n"+
			"process next to serve, such as its own container or service; more instances share the\n"+
			"partitions of each consumer.\n"+
			"It first checks the consumers' topics and fails if one is missing or has other partitions.\n"+
			"On a signal it stops reading, finishes and commits the messages being handled (at most\n"+
			"handle_timeout), then shuts down; a second signal exits at once."),
		Example: "  queue consumer run --all\n  queue consumer run order_send_email order_stats",
		RunE: func(cmd *cobra.Command, args []string) error {
			switch {
			case runAll && len(args) > 0:
				return errors.New(mlang.T(lctx, "app: --all and consumer names cannot be used together"))
			case !runAll && len(args) == 0:
				return errors.New(mlang.T(lctx, "app: say which consumers to run with their names or --all"))
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			context.AfterFunc(ctx, stop) // 平滑停止期间再收到信号时按默认行为直接退出
			cmd.SetContext(ctx)
			return withApp(cmd, a, *opts, func() error {
				switch {
				case a.Queue == nil:
					return queueNotConfigured(lctx)
				case len(a.Queue.Consumers()) == 0:
					return errors.New(mlang.T(lctx, "app: no consumers registered, modules return them from Consumers"))
				}
				return a.Queue.Run(cmd.Context(), args...) // --all 时 args 为空，Run 运行所有消费者
			})
		},
	}
	run.Flags().BoolVar(&runAll, "all", false, mlang.T(lctx, "run all consumers"))
	consumer.AddCommand(run)
	cmd.AddCommand(topic, consumer, deadLetterCommand(lctx, opts))
	return cmd
}

// withQueue 创建 App（不 Boot）后用 a.Queue 调用 fn，结束后用 http.shutdown_timeout 调用 Shutdown。
// 没配 queue 段时返回包装 errQueueNotConfigured 的错误，消息用 lctx 翻译。
func withQueue(lctx context.Context, cmd *cobra.Command, opts *Options, fn func(*mqueue.Manager) error) (err error) {
	a, err := New(*opts)
	if err != nil {
		return err
	}
	defer func() {
		sctx, cancel := context.WithTimeout(context.WithoutCancel(cmd.Context()), a.http.ShutdownTimeout)
		defer cancel()
		err = errors.Join(err, a.Shutdown(sctx))
	}()
	if a.Queue == nil {
		return queueNotConfigured(lctx)
	}
	return fn(a.Queue)
}

// createTopics 实现 queue topic create。names 为空（--all）时建所有声明了、后端里还没有的 topic，否则只建 names 里的。
// conn、partitions 是 --connection、--partitions（没写时是零值），只和一个名字一起用：topic 声明过时它们必须和配置一致；
// 没声明过时按它们建，见 createUndeclaredTopic。
//
// 声明过的 topic 建完后打印这次建了哪些（写了名字而它已经存在时也说明），再把这些 topic 像 topic list 一样列出来，
// 最后用 CheckTopics 检查它们在不在、分区数对不对：写了名字时只检查写了的，别的 topic 还没建不算失败。
func createTopics(lctx context.Context, cmd *cobra.Command, m *mqueue.Manager, names []string, conn string, partitions int) error {
	ctx, out := cmd.Context(), cmd.OutOrStdout()
	before, err := m.Topics(ctx)
	if err != nil {
		return err
	}
	declared := make(map[string]mqueue.TopicInfo, len(before))
	for _, t := range before {
		declared[t.Name] = t
	}
	all := len(names) == 0
	if all && len(before) == 0 {
		fmt.Fprintln(cmd.ErrOrStderr(), mlang.T(lctx, "no topics declared"))
		return nil
	}
	if all {
		for _, t := range before {
			names = append(names, t.Name)
		}
	}
	names = unique(names)

	for _, name := range names {
		if _, ok := declared[name]; ok {
			continue
		}
		// 没声明的 topic 要写明分区数才建：只写名字时多半是名字写错了
		if partitions == 0 {
			return errors.New(mlang.T(lctx, `app: topic "{{.Name}}" is not declared in queue.topics, give --partitions to create it before it is declared`,
				map[string]any{"Name": name}))
		}
		return createUndeclaredTopic(lctx, cmd, m, name, conn, partitions) // 写了 --partitions 时只有一个名字
	}
	if t := declared[names[0]]; conn != "" && conn != t.Connection {
		return errors.New(mlang.T(lctx, "app: queue.topics.{{.Name}}.connection is {{.Want}}, not {{.Got}}",
			map[string]any{"Name": t.Name, "Want": t.Connection, "Got": conn}))
	} else if partitions != 0 && partitions != t.Partitions {
		return errors.New(mlang.T(lctx, "app: queue.topics.{{.Name}}.partitions is {{.Want}}, not {{.Got}}",
			map[string]any{"Name": t.Name, "Want": t.Partitions, "Got": partitions}))
	}

	if err := createDeclaredTopics(lctx, cmd, m, names); err != nil {
		return err
	}
	after, err := m.Topics(ctx)
	if err != nil {
		return err
	}
	var rows []mqueue.TopicInfo
	for _, t := range after {
		if !slices.Contains(names, t.Name) {
			continue
		}
		rows = append(rows, t)
		data := map[string]any{"Name": t.Name, "Connection": t.Connection, "Partitions": t.Status.Partitions}
		switch existed := declared[t.Name].Status.Exists; {
		case !existed && t.Status.Exists:
			fmt.Fprintln(out, mlang.T(lctx, "created topic {{.Name}} on connection {{.Connection}}, partitions: {{.Partitions}}", data))
		case existed && !all:
			fmt.Fprintln(out, mlang.T(lctx, "topic {{.Name}} already exists on connection {{.Connection}}, partitions: {{.Partitions}}", data))
		}
	}
	return errors.Join(writeTopics(out, rows), m.CheckTopics(ctx, names...))
}

// createDeclaredTopics 在各个连接上建出 names 里还不存在的 topic，names 都是声明过的。驱动不负责建 topic 的连接
// （如没开 create_topics 的 kafka）不算失败：在 stderr 提示跳过了，它们的 topic 由运维建，调用方接下来用 CheckTopics
// 检查在不在、分区数对不对。其他连接的错误照样返回。
func createDeclaredTopics(lctx context.Context, cmd *cobra.Command, m *mqueue.Manager, names []string) error {
	err := m.CreateTopics(cmd.Context(), names...)
	if err == nil {
		return nil
	}
	errs := []error{err}
	if joined, ok := err.(interface{ Unwrap() []error }); ok { // CreateTopics 用 errors.Join 返回各连接的错误
		errs = joined.Unwrap()
	}
	var failed []error
	for _, e := range errs {
		if errors.Is(e, mqueue.ErrUnsupported) {
			fmt.Fprintln(cmd.ErrOrStderr(), mlang.T(lctx, "skipped: {{.Err}}", map[string]any{"Err": e}))
			continue
		}
		failed = append(failed, e)
	}
	return errors.Join(failed...)
}

// createUndeclaredTopic 按 --connection、--partitions 建一个配置里还没有声明的 topic name：先建 topic、后补配置。
// conn 没写时，配置里只有一个连接就用它，否则要求写明。建完（或者它已经存在）后打印结果，
// 并在 stderr 提醒把它按同样的连接和分区数加进 queue.topics：应用只用声明了的 topic，topic list 也只列它们。
// 驱动不负责建 topic 时直接返回错误：只建这一个 topic，没有别的可做。
func createUndeclaredTopic(lctx context.Context, cmd *cobra.Command, m *mqueue.Manager, name, conn string, partitions int) error {
	if conn == "" {
		conns := m.Connections()
		if len(conns) != 1 {
			return errors.New(mlang.T(lctx, `app: topic "{{.Name}}" is not declared in queue.topics, say which connection to create it on with --connection`,
				map[string]any{"Name": name}))
		}
		conn = conns[0]
	}
	created, err := m.CreateTopic(cmd.Context(), conn, mqueue.TopicSpec{Name: name, Partitions: partitions})
	switch {
	case errors.Is(err, mqueue.ErrConnNotFound):
		return clilang.WrapError(mlang.T(lctx, `app: connection "{{.Connection}}" is not in queue.connections`, map[string]any{"Connection": conn}), err)
	case err != nil:
		return err
	}
	data := map[string]any{"Name": name, "Connection": conn, "Partitions": partitions}
	if created {
		fmt.Fprintln(cmd.OutOrStdout(), mlang.T(lctx, "created topic {{.Name}} on connection {{.Connection}}, partitions: {{.Partitions}}", data))
	} else {
		fmt.Fprintln(cmd.OutOrStdout(), mlang.T(lctx, "topic {{.Name}} already exists on connection {{.Connection}}, partitions: {{.Partitions}}", data))
	}
	fmt.Fprintln(cmd.ErrOrStderr(), mlang.T(lctx, "topic {{.Name}} is not declared in queue.topics: declare it with connection {{.Connection}} and partitions {{.Partitions}} before the application uses it", data))
	return nil
}

// unique 返回去掉重复项的 names，保持第一次出现的顺序。
func unique(names []string) []string {
	out := make([]string, 0, len(names))
	for _, name := range names {
		if !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

// listTopics 查询所有声明的 topic，写成表格，见 writeTopics。没有声明 topic 时只提示。
func listTopics(lctx context.Context, cmd *cobra.Command, m *mqueue.Manager) error {
	topics, err := m.Topics(cmd.Context())
	if err != nil {
		return err
	}
	if len(topics) == 0 {
		fmt.Fprintln(cmd.ErrOrStderr(), mlang.T(lctx, "no topics declared"))
		return nil
	}
	return writeTopics(cmd.OutOrStdout(), topics)
}

// writeTopics 把 topic 按名字写成对齐的表格：名字、连接、用途、所属的消费者、配置的分区数和保留时间、后端里的状态。
// 业务 topic 没有所属的消费者，写 "-"；保留时间为 0 写 forever。状态是 ok、missing，或者分区数不一致时的
// mismatch: <后端里的分区数> partitions。
func writeTopics(w io.Writer, topics []mqueue.TopicInfo) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tCONNECTION\tROLE\tCONSUMER\tPARTITIONS\tRETENTION\tSTATUS")
	for _, t := range topics {
		status := "ok"
		switch {
		case !t.Status.Exists:
			status = "missing"
		case t.Status.Partitions != t.Partitions:
			status = fmt.Sprintf("mismatch: %d partitions", t.Status.Partitions)
		}
		consumer := t.Consumer
		if consumer == "" {
			consumer = "-"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%d\t%s\t%s\n",
			t.Name, t.Connection, t.Role, consumer, t.Partitions, retention(t.Retention), status)
	}
	return tw.Flush()
}

// retention 把保留时间写成 shortDuration 的短格式，0 写 forever。
func retention(d time.Duration) string {
	if d == 0 {
		return "forever"
	}
	return shortDuration(d)
}

// shortDuration 把时长写成 168h、1h30m、30s 这样的短格式，去掉 time.Duration.String 末尾为 0 的分、秒。
func shortDuration(d time.Duration) string {
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}

// writeConsumers 把消费者写成对齐的表格：名字、连接、订阅的 topic、重试和死信 topic。
// 多个 topic 用逗号分隔；重试按配置的顺序写成 <延迟>:<topic>；没有重试、没有死信时写 "-"。
func writeConsumers(w io.Writer, infos []mqueue.ConsumerInfo) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tCONNECTION\tTOPICS\tRETRY\tDEAD_LETTER")
	for _, c := range infos {
		retry := make([]string, len(c.Retry))
		for i, r := range c.Retry {
			retry[i] = shortDuration(r.Delay) + ":" + r.Topic
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", c.Name, c.Connection, strings.Join(c.Topics, ","),
			cmp.Or(strings.Join(retry, ","), "-"), cmp.Or(c.DeadLetterTopic, "-"))
	}
	return tw.Flush()
}

// consumerLag 是一个消费者在一个分区上的积压。
type consumerLag struct {
	consumer string
	mqueue.PartitionLag
}

// writeLags 把积压按消费者、topic、分区写成对齐的表格：消费者、topic、分区、已提交的位置和积压条数。
// 还没有提交过的位置写 "-"。
func writeLags(w io.Writer, rows []consumerLag) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "CONSUMER\tTOPIC\tPARTITION\tCOMMITTED\tLAG")
	for _, r := range rows {
		committed := r.Committed
		if committed == "" {
			committed = "-"
		}
		fmt.Fprintf(tw, "%s\t%s\t%d\t%s\t%d\n", r.consumer, r.Topic, r.Partition, committed, r.Lag)
	}
	return tw.Flush()
}
