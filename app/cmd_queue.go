package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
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

// queueCommand 返回 queue 命令及其子命令：topic list 列出 topic，topic create 建 topic，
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
		Short: mlang.T(lctx, "List and create the declared topics"),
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
	}, &cobra.Command{
		Use:   "create",
		Short: mlang.T(lctx, "Create the declared topics that do not exist"),
		Long: mlang.T(lctx, "Create the topics declared in queue.topics that do not exist in the backend, with the\n"+
			"partitions in the config, then list the topics like queue topic list. Existing topics are left\n"+
			"as they are, so it can run on every deployment; it fails if a topic still does not match\n"+
			"the config, such as an existing topic with other partitions.\n"+
			"Connections whose driver does not create topics, such as kafka without create_topics, are\n"+
			"skipped with a note on stderr: create their topics with the backend's own tools, the check\n"+
			"afterwards still fails if they are missing or have other partitions. The database driver\n"+
			"needs its tables: add the migration and run migrate up."),
		Args: clilang.NoArgs(lctx),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return withQueue(lctx, cmd, opts, func(m *mqueue.Manager) error {
				if err := createTopics(lctx, cmd, m); err != nil {
					return err
				}
				if err := listTopics(lctx, cmd, m); err != nil {
					return err
				}
				return m.CheckTopics(cmd.Context())
			})
		},
	})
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

// createTopics 在各个连接上建出还不存在的 topic。驱动不负责建 topic 的连接（如没开 create_topics 的 kafka）
// 不算失败：在 stderr 提示跳过了，它们的 topic 由运维建，调用方接下来用 CheckTopics 检查在不在、分区数对不对。
// 其他连接的错误照样返回。
func createTopics(lctx context.Context, cmd *cobra.Command, m *mqueue.Manager) error {
	err := m.CreateTopics(cmd.Context())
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
