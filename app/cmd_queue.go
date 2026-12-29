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
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/internal/clilang"
	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mqueue"
	"github.com/qq1060656096/drugox/mqueue/database"
)

// errQueueNotConfigured 是没配 queue 段时 queue 的子命令返回的错误，给用户看的消息经过翻译，见 queueNotConfigured。
var errQueueNotConfigured = errors.New("app: the queue section is not configured")

// queueNotConfigured 返回包装 errQueueNotConfigured 的错误，消息用 lctx 翻译，说明怎么给项目加上队列。
// 只补 queue 段不够：数据库队列还要有自己的库和建表的迁移，所以让用户用 drugox queue add，不给出要拷贝的配置。
func queueNotConfigured(lctx context.Context) error {
	return clilang.WrapError(mlang.T(lctx, "app: the queue section is not configured\n"+
		"to add a message queue to the project, run drugox queue add database (or kafka) in the project root "+
		"and follow the next steps it prints; the connection it adds is named main"), errQueueNotConfigured)
}

// explainMissingTables 把 err 里“库里还没有队列的表”的错误换成用 lctx 翻译的说明，告诉用户先执行迁移，别的错误不变。
// 没有表时这个连接上的 topic、消费组全都失败，原因一样，所以同一个连接只说一次。
func explainMissingTables(lctx context.Context, err error) error {
	var missing *database.MissingTablesError
	if !errors.As(err, &missing) {
		return err
	}
	var errs []error
	seen := make(map[string]bool)
	var add func(error)
	add = func(err error) {
		if joined, ok := err.(interface{ Unwrap() []error }); ok {
			for _, e := range joined.Unwrap() {
				add(e)
			}
			return
		}
		if errors.As(err, &missing) {
			if seen[missing.Connection] {
				return
			}
			seen[missing.Connection] = true
			err = clilang.WrapError(mlang.T(lctx,
				"app: the database {{.Group}}.{{.Database}} of queue connection {{.Connection}} does not have the queue tables yet, "+
					"run make init (or go run ./cmd/app migrate up) first; "+
					"if they are still missing after that, migrations/{{.Group}} has no migration that creates them",
				map[string]any{"Connection": missing.Connection, "Group": missing.Group, "Database": missing.Database}), err)
		}
		errs = append(errs, err)
	}
	add(err)
	return errors.Join(errs...)
}

// queueCommand 返回 queue 命令及其子命令：status 一个消费组一行，看积压和待处理的死信，topic list、topic create 查看和建 topic，consumer list、consumer create、
// consumer lag 查看消费组、给消费组定下起始位置、查看积压，consumer run 运行消费者，dead-letter 查看、处理死信
// （见 deadLetterCommand）。
//
// topic、消费组都按名字给，名字在几个连接上都有时用 --connection 指明。会改动东西或运行消费者的命令
// （topic create、consumer create、consumer run）必须给名字或 --all；只读的命令不给名字时列出全部。
// a 是 consumer run 和 dead-letter replay 用的 App，和模块的命令、任务共用，执行时才初始化并 Boot；
// 其他子命令只 New 不 Boot，各自创建 App。
// 帮助、提示和命令自己的错误信息用 lctx 翻译；表格的表头和内容是给脚本解析的，不翻译。
func queueCommand(lctx context.Context, opts *Options, a *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "queue",
		Short: mlang.T(lctx, "Run the consumers and manage the topics and consumer groups of the queue"),
		Long: mlang.T(lctx, "Work with the queue section (see the mqueue package): list and create its topics and\n"+
			"consumer groups, show the lag, run the consumers that modules register, and handle dead letters.\n"+
			"queue status shows the lag and the pending dead letters of every consumer group on one line.\n"+
			"Topics and consumer groups are given by name; add --connection when a name is on several\n"+
			"connections. To deploy: migrate up, queue topic create --all, queue consumer create --all,\n"+
			"then start serve and queue consumer run."),
	}
	// topic、consumer 和 job、module、route 一样只是分组，本身不执行
	topic := &cobra.Command{
		Use:   "topic",
		Short: mlang.T(lctx, "List and create topics"),
	}
	topic.AddCommand(topicListCommand(lctx, opts), topicCreateCommand(lctx, opts))
	consumer := &cobra.Command{
		Use:   "consumer",
		Short: mlang.T(lctx, "List, create and run consumer groups and show their lag"),
	}
	consumer.AddCommand(consumerListCommand(lctx, opts), consumerCreateCommand(lctx, opts),
		consumerLagCommand(lctx, opts), consumerRunCommand(lctx, opts, a))
	cmd.AddCommand(queueStatusCommand(lctx, opts), topic, consumer, deadLetterCommand(lctx, opts, a))
	return cmd
}

// connectionFlag 给 cmd 加上 --connection。
func connectionFlag(lctx context.Context, cmd *cobra.Command, value *string) {
	cmd.Flags().StringVar(value, "connection", "", mlang.T(lctx, "only this connection of the queue section"))
}

// topicListCommand 返回 queue topic list。
func topicListCommand(lctx context.Context, opts *Options) *cobra.Command {
	var conn string
	cmd := &cobra.Command{
		Use:   "list [topic...]",
		Short: mlang.T(lctx, "List the declared topics and how they are in the backend"),
		Long: mlang.T(lctx, "List the topics declared in the queue section, all of them by default: the connection, the\n"+
			"partitions and retention in the config, the actual ones in the backend, and the status: ok,\n"+
			"missing, partitions_mismatch or retention_mismatch. A mismatch does not stop sending or\n"+
			"consuming, so only a missing topic makes the command fail.\n"+
			"The application is created but not booted."),
		Example: "  queue topic list\n  queue topic list order.created --connection main",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withQueue(lctx, cmd, opts, func(m *mqueue.Manager) error {
				return listTopics(lctx, cmd, m, args, conn)
			})
		},
	}
	connectionFlag(lctx, cmd, &conn)
	return cmd
}

// topicCreateCommand 返回 queue topic create。建 topic 会改后端，要建哪些必须写明：给 topic 名，或者 --all。
// 配置里没有声明的 topic 照 --partitions、--retention 建，--save-config 再把它加进配置文件。
func topicCreateCommand(lctx context.Context, opts *Options) *cobra.Command {
	var all, save, dryRun bool
	var conn string
	var nt newTopic
	cmd := &cobra.Command{
		Use:   "create (--all | topic...)",
		Short: mlang.T(lctx, "Create topics that do not exist in the backend"),
		Long: mlang.T(lctx, "Create the named topics, or with --all every topic declared in the queue section, with the\n"+
			"partitions and retention in the config; one of the two is required. A name that is not declared\n"+
			"is created with --partitions and --retention on the connection given by --connection, which\n"+
			"may be left out when there is only one; --save-config also adds it to the topics of that\n"+
			"connection in the config file and leaves the rest of the file as it is.\n"+
			"Existing topics are left as they are, even with other partitions or retention, so it can run\n"+
			"on every deployment. Every topic is tried; the command fails if the backend refused one, such\n"+
			"as an account that may not create topics. Database connections need their tables: run\n"+
			"migrate up first.\n"+
			"With --dry-run nothing is changed: the SQL for database connections is printed for a DBA to\n"+
			"run, other connections are skipped, and what --save-config would add goes to stderr.\n"+
			"The application is created but not booted."),
		Example: "  queue topic create --all\n" +
			"  queue topic create order.created order.inventory.dlq\n" +
			"  queue topic create order.refunded --connection main --partitions 6 --retention 168h --save-config\n" +
			"  queue topic create --all --connection main --dry-run",
		RunE: func(cmd *cobra.Command, args []string) error {
			nt.partitionsSet = cmd.Flags().Changed("partitions")
			nt.retentionSet = cmd.Flags().Changed("retention")
			switch {
			case all && len(args) > 0:
				return errors.New(mlang.T(lctx, "app: --all and topic names cannot be used together"))
			case !all && len(args) == 0:
				return errors.New(mlang.T(lctx, "app: say which topics to create with their names or --all"))
			case all && (nt.partitionsSet || nt.retentionSet || save):
				return errors.New(mlang.T(lctx, "app: --partitions, --retention and --save-config are for topics given by name, not --all"))
			}
			return withQueue(lctx, cmd, opts, func(m *mqueue.Manager) error {
				configFile := cmp.Or(opts.ConfigFile, defaultConfigFile)
				targets, err := topicsToCreate(lctx, m, args, conn, configFile, nt)
				if err != nil {
					return err
				}
				if len(targets) == 0 {
					fmt.Fprintln(cmd.ErrOrStderr(), mlang.T(lctx, "no topics declared"))
					return nil
				}
				var file string
				if save {
					file = configFile
				}
				return createTopics(lctx, cmd, targets, file, dryRun)
			})
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, mlang.T(lctx, "create all declared topics that do not exist"))
	cmd.Flags().IntVar(&nt.partitions, "partitions", 0, mlang.T(lctx, "partitions of a topic that is not declared"))
	cmd.Flags().DurationVar(&nt.retention, "retention", 0, mlang.T(lctx, "retention of a topic that is not declared, 0 for forever"))
	cmd.Flags().BoolVar(&save, "save-config", false, mlang.T(lctx, "add the topics that are not declared to the config file"))
	cmd.Flags().BoolVar(&dryRun, "dry-run", false,
		mlang.T(lctx, "change nothing: print the SQL for database connections and what --save-config would add"))
	connectionFlag(lctx, cmd, &conn)
	return cmd
}

// consumerListCommand 返回 queue consumer list。
func consumerListCommand(lctx context.Context, opts *Options) *cobra.Command {
	var conn string
	cmd := &cobra.Command{
		Use:   "list [group_id...]",
		Short: mlang.T(lctx, "List the consumer groups and the topics they use"),
		Long: mlang.T(lctx, "List the consumer groups in the queue section, all of them by default: the connection, the\n"+
			"topics they subscribe to, what happens when the attempts are used up, and the dead letter\n"+
			"topic and dead letter group. Together with queue topic list it is everything an operator\n"+
			"has to create and grant access to. It does not read the backend.\n"+
			"The application is created but not booted."),
		Example: "  queue consumer list\n  queue consumer list --connection main",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withQueue(lctx, cmd, opts, func(m *mqueue.Manager) error {
				groups, err := pickGroups(lctx, m, args, conn)
				if err != nil {
					return err
				}
				if len(groups) == 0 {
					fmt.Fprintln(cmd.ErrOrStderr(), mlang.T(lctx, "no consumer groups configured"))
					return nil
				}
				return writeGroups(cmd.OutOrStdout(), groups)
			})
		},
	}
	connectionFlag(lctx, cmd, &conn)
	return cmd
}

// consumerCreateCommand 返回 queue consumer create。它会改后端，要建哪些必须写明：给 group_id，或者 --all。
// 配置里没有的消费组照 --topic、--auto-offset-reset 建，--save-config 再把它加进配置文件；加进去后要在代码里注册处理函数，应用才能启动。
func consumerCreateCommand(lctx context.Context, opts *Options) *cobra.Command {
	var all, save, dryRun bool
	var conn string
	var ng newGroup
	cmd := &cobra.Command{
		Use:   "create (--all | group_id...)",
		Short: mlang.T(lctx, "Set the start offsets of consumer groups that have none"),
		Long: mlang.T(lctx, "For the named consumer groups, or with --all every one in the queue section, set the start\n"+
			"offset on every partition they subscribe to: the earliest message still kept, or with\n"+
			"auto_offset_reset latest the end at this moment; one of the two is required. The dead letter\n"+
			"group of a group is created with it, at the earliest dead letter. A group that is not in the\n"+
			"queue section is created with --topic and --auto-offset-reset on the connection given by\n"+
			"--connection, which may be left out when there is only one; it has no dead letter group.\n"+
			"--save-config also adds it to the consumers of that connection in the config file, with\n"+
			"on_exhausted drop and the usual timeouts, and leaves the rest of the file as it is; its\n"+
			"topics must be declared there. The application then does not start until a module registers\n"+
			"a handler for the group.\n"+
			"Partitions that already have an offset, and Kafka groups that are running, are left as they\n"+
			"are, so it can run on every deployment. Every group is tried; the command fails if the\n"+
			"backend refused one or a topic is missing.\n"+
			"With --dry-run nothing is changed: the SQL for database connections is printed for a DBA\n"+
			"to run, the offsets are worked out when it runs; other connections are skipped, and what\n"+
			"--save-config would add goes to stderr.\n"+
			"The application is created but not booted."),
		Example: "  queue consumer create --all\n" +
			"  queue consumer create order.inventory\n" +
			"  queue consumer create order.refund --connection main --topic order.refunded --auto-offset-reset earliest --save-config\n" +
			"  queue consumer create --all --dry-run",
		RunE: func(cmd *cobra.Command, args []string) error {
			ng.topicsSet = cmd.Flags().Changed("topic")
			ng.resetSet = cmd.Flags().Changed("auto-offset-reset")
			switch {
			case all && len(args) > 0:
				return errors.New(mlang.T(lctx, "app: --all and group ids cannot be used together"))
			case !all && len(args) == 0:
				return errors.New(mlang.T(lctx, "app: say which consumer groups to create with their group ids or --all"))
			case all && (ng.topicsSet || ng.resetSet || save):
				return errors.New(mlang.T(lctx, "app: --topic, --auto-offset-reset and --save-config are for consumer groups given by group id, not --all"))
			}
			return withQueue(lctx, cmd, opts, func(m *mqueue.Manager) error {
				configFile := cmp.Or(opts.ConfigFile, defaultConfigFile)
				targets, err := groupsToCreate(lctx, m, args, conn, configFile, ng)
				if err != nil {
					return err
				}
				if len(targets) == 0 {
					fmt.Fprintln(cmd.ErrOrStderr(), mlang.T(lctx, "no consumer groups configured"))
					return nil
				}
				var file string
				if save {
					if err := checkSaveGroups(lctx, targets); err != nil {
						return err
					}
					file = configFile
				}
				return createGroups(lctx, cmd, targets, file, dryRun)
			})
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, mlang.T(lctx, "create all consumer groups"))
	cmd.Flags().StringSliceVar(&ng.topics, "topic", nil,
		mlang.T(lctx, "topics a consumer group that is not in the queue section subscribes to; repeat it or separate with commas"))
	cmd.Flags().StringVar(&ng.reset, "auto-offset-reset", "",
		mlang.T(lctx, "where a consumer group that is not in the queue section starts: earliest or latest"))
	cmd.Flags().BoolVar(&save, "save-config", false, mlang.T(lctx, "add the consumer groups that are not in the queue section to the config file"))
	cmd.Flags().BoolVar(&dryRun, "dry-run", false,
		mlang.T(lctx, "change nothing: print the SQL for database connections and what --save-config would add"))
	connectionFlag(lctx, cmd, &conn)
	return cmd
}

// consumerLagCommand 返回 queue consumer lag。
func consumerLagCommand(lctx context.Context, opts *Options) *cobra.Command {
	var conn string
	cmd := &cobra.Command{
		Use:   "lag [group_id...]",
		Short: mlang.T(lctx, "Show the lag of the consumer groups on each partition"),
		Long: mlang.T(lctx, "For each consumer group, all of them by default, show on every partition of the topics it\n"+
			"subscribes to the committed offset, the next message to read, and the lag, the messages not\n"+
			"handled yet. Pending dead letters are in queue dead-letter list.\n"+
			"The application is created but not booted."),
		Example: "  queue consumer lag\n  queue consumer lag order.inventory",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withQueue(lctx, cmd, opts, func(m *mqueue.Manager) error {
				groups, err := pickGroups(lctx, m, args, conn)
				if err != nil {
					return err
				}
				if len(groups) == 0 {
					fmt.Fprintln(cmd.ErrOrStderr(), mlang.T(lctx, "no consumer groups configured"))
					return nil
				}
				rows, errs := lagsOf(cmd.Context(), groups)
				return errors.Join(append([]error{writeLags(cmd.OutOrStdout(), rows)}, errs...)...)
			})
		},
	}
	connectionFlag(lctx, cmd, &conn)
	return cmd
}

// consumerRunCommand 返回 queue consumer run。它是常驻进程，要运行哪些消费组必须写明：给 group_id，或者 --all。
func consumerRunCommand(lctx context.Context, opts *Options, a *App) *cobra.Command {
	var all bool
	var conn string
	cmd := &cobra.Command{
		Use:   "run (--all | group_id...)",
		Short: mlang.T(lctx, "Run consumers until stopped"),
		Long: mlang.T(lctx, "Boot the application without starting HTTP and run the consumers of the named consumer\n"+
			"groups, or of all of them with --all, until SIGINT or SIGTERM; one of the two is required.\n"+
			"Run it as a long-running process next to serve, such as its own container or service;\n"+
			"more instances share the partitions of each group.\n"+
			"It first checks that the topics and dead letter topics of these groups exist and runs\n"+
			"nothing if one is missing. On a signal it stops reading, waits for the messages being\n"+
			"handled, commits them, then shuts down; a second signal exits at once."),
		Example: "  queue consumer run --all\n  queue consumer run order.inventory order.statistics",
		RunE: func(cmd *cobra.Command, args []string) error {
			switch {
			case all && len(args) > 0:
				return errors.New(mlang.T(lctx, "app: --all and group ids cannot be used together"))
			case !all && len(args) == 0:
				return errors.New(mlang.T(lctx, "app: say which consumer groups to run with their group ids or --all"))
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			context.AfterFunc(ctx, stop) // 平滑停止期间再收到信号时按默认行为直接退出
			cmd.SetContext(ctx)
			return withApp(cmd, a, *opts, initOptions{service: true}, func() error {
				if a.Queue == nil {
					return queueNotConfigured(lctx)
				}
				groups, err := pickGroups(lctx, a.Queue, args, conn)
				if err != nil {
					return err
				}
				if len(groups) == 0 {
					return errors.New(mlang.T(lctx, "app: no consumer groups configured, there is nothing to run"))
				}
				consumers := make([]*mqueue.Consumer, len(groups))
				for i, g := range groups {
					consumers[i] = registeredConsumer(g)
				}
				return explainMissingTables(lctx, a.Queue.Run(cmd.Context(), consumers...))
			})
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, mlang.T(lctx, "run the consumers of all consumer groups"))
	connectionFlag(lctx, cmd, &conn)
	return cmd
}

// withQueue 创建 App（见 newWithoutHandlers，不 Boot）后用 a.Queue 调用 fn，结束后用 http.shutdown_timeout 调用 Shutdown。
// 没配 queue 段时返回包装 errQueueNotConfigured 的错误，消息用 lctx 翻译。
func withQueue(lctx context.Context, cmd *cobra.Command, opts *Options, fn func(*mqueue.Manager) error) (err error) {
	a, err := newWithoutHandlers(cmd.Context(), *opts)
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
	return explainMissingTables(lctx, fn(a.Queue))
}

// queueTarget 是命令行里选中的、某个连接上的一个 topic 或消费组。
type queueTarget[T any] struct {
	conn *mqueue.Connection
	item T
}

// pickTexts 是 pick 按名字找不到唯一的一个时的错误信息，已经翻译。
type pickTexts struct {
	notFound     func(name string) string        // 哪个连接上都没有这个名字
	notOnConn    func(name, conn string) string  // --connection 指明的连接上没有这个名字
	onSeveral    func(name, conns string) string // 几个连接上都有这个名字，没有用 --connection 指明
	noConnection func(conn string) string        // 配置里没有 --connection 指明的连接
}

// pick 按名字在各连接上找 topic 或消费组，list 返回一个连接上的全部，nameOf 返回其中一项的名字。
// names 为空时返回全部（connName 不为空时只有那个连接上的），按配置的顺序。否则每个名字找出一项：
// 只有一个连接上有就是它；几个连接上都有时要用 connName 指明；哪里都没有、指明的连接上没有都是错误，所有错误一次返回。
func pick[T any](m *mqueue.Manager, names []string, connName string,
	list func(*mqueue.Connection) []T, nameOf func(T) string, texts pickTexts) ([]queueTarget[T], error) {
	conns := m.Connections()
	if connName != "" {
		c, err := m.Connection(connName)
		if err != nil {
			return nil, clilang.WrapError(texts.noConnection(connName), err)
		}
		if len(names) == 0 {
			conns = []*mqueue.Connection{c}
		}
	}
	var out []queueTarget[T]
	if len(names) == 0 {
		for _, c := range conns {
			for _, item := range list(c) {
				out = append(out, queueTarget[T]{c, item})
			}
		}
		return out, nil
	}
	var errs []error
	for _, name := range unique(names) {
		var found []queueTarget[T]
		for _, c := range conns {
			for _, item := range list(c) {
				if nameOf(item) == name {
					found = append(found, queueTarget[T]{c, item})
				}
			}
		}
		on := slices.IndexFunc(found, func(t queueTarget[T]) bool { return t.conn.Name() == connName })
		switch {
		case len(found) == 0:
			errs = append(errs, errors.New(texts.notFound(name)))
		case connName != "" && on < 0:
			errs = append(errs, errors.New(texts.notOnConn(name, connName)))
		case connName != "":
			out = append(out, found[on])
		case len(found) > 1:
			names := make([]string, len(found))
			for i, t := range found {
				names[i] = t.conn.Name()
			}
			errs = append(errs, errors.New(texts.onSeveral(name, strings.Join(names, ", "))))
		default:
			out = append(out, found[0])
		}
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return out, nil
}

// noConnectionText 返回配置里没有连接 conn 时的错误信息，列出 m 里已有的连接。
func noConnectionText(lctx context.Context, m *mqueue.Manager) func(conn string) string {
	return func(conn string) string {
		return mlang.T(lctx, `app: connection "{{.Connection}}" is not in the queue section, the connections are: {{.Connections}}`,
			map[string]any{"Connection": conn, "Connections": connectionNames(m)})
	}
}

// newConnectionText 同 noConnectionText，给按名字建 topic、消费组的命令用：用户可能要用新的连接，
// 所以再给出各种驱动的连接配置，照着拷贝到配置文件 file 里。配置前写上 queue: 一行，看得出加在哪一段；
// 文件里已经有这个键，再拷贝一遍会重复，所以在这一行注明。
func newConnectionText(lctx context.Context, m *mqueue.Manager, file string) func(conn string) string {
	return func(conn string) string {
		return mlang.T(lctx, "app: connection \"{{.Connection}}\" is not in the queue section, the connections are: {{.Connections}}\n"+
			"to use a new connection, copy one of these to the end of the queue section in {{.File}}, change the values and run this again\n"+
			"Kafka:\n"+
			"queue:  # already in the file, copy only the lines below\n"+
			"{{.Kafka}}\n"+
			"a database in the database section that has the queue tables:\n"+
			"queue:  # already in the file, copy only the lines below\n"+
			"{{.Database}}",
			map[string]any{"Connection": conn, "Connections": connectionNames(m), "File": file,
				"Kafka": kafkaConnection(conn), "Database": databaseConnection(conn)})
	}
}

// connectionNames 返回 m 里各连接的名字，按配置的顺序，用逗号分隔；一个连接都没有时返回 "-"。
func connectionNames(m *mqueue.Manager) string {
	conns := m.Connections()
	names := make([]string, len(conns))
	for i, c := range conns {
		names[i] = c.Name()
	}
	return cmp.Or(strings.Join(names, ", "), "-")
}

// pickTopics 按 pick 的规则找出命令行里给的 topic。
func pickTopics(lctx context.Context, m *mqueue.Manager, names []string, connName string) ([]queueTarget[mqueue.TopicSpec], error) {
	return pick(m, names, connName, (*mqueue.Connection).TopicSpecs, func(t mqueue.TopicSpec) string { return t.Name }, pickTexts{
		notFound: func(name string) string {
			return mlang.T(lctx, `app: topic "{{.Name}}" is not declared in the queue section`, map[string]any{"Name": name})
		},
		notOnConn: func(name, conn string) string {
			return mlang.T(lctx, `app: topic "{{.Name}}" is not declared on connection {{.Connection}}`,
				map[string]any{"Name": name, "Connection": conn})
		},
		onSeveral: func(name, conns string) string {
			return mlang.T(lctx, `app: topic "{{.Name}}" is declared on several connections ({{.Connections}}), say which one with --connection`,
				map[string]any{"Name": name, "Connections": conns})
		},
		noConnection: noConnectionText(lctx, m),
	})
}

// pickGroups 按 pick 的规则找出命令行里给的消费组。
func pickGroups(lctx context.Context, m *mqueue.Manager, names []string, connName string) ([]queueTarget[mqueue.GroupInfo], error) {
	return pick(m, names, connName, (*mqueue.Connection).Groups, func(g mqueue.GroupInfo) string { return g.GroupID }, pickTexts{
		notFound: func(name string) string {
			return mlang.T(lctx, `app: consumer group "{{.Name}}" is not in the queue section`, map[string]any{"Name": name})
		},
		notOnConn: func(name, conn string) string {
			return mlang.T(lctx, `app: consumer group "{{.Name}}" is not on connection {{.Connection}}`,
				map[string]any{"Name": name, "Connection": conn})
		},
		onSeveral: func(name, conns string) string {
			return mlang.T(lctx, `app: consumer group "{{.Name}}" is on several connections ({{.Connections}}), say which one with --connection`,
				map[string]any{"Name": name, "Connections": conns})
		},
		noConnection: noConnectionText(lctx, m),
	})
}

// registeredConsumer 返回消费组 g 注册的消费者。应用 Boot 之前已经对照过配置（mqueue.Manager.CheckConsumers），每个消费组都有。
func registeredConsumer(g queueTarget[mqueue.GroupInfo]) *mqueue.Consumer {
	for _, c := range g.conn.Consumers() {
		if c.GroupID() == g.item.GroupID {
			return c
		}
	}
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

// connectionsOf 返回 targets 所在的连接，去掉重复的，保持第一次出现的顺序。
func connectionsOf[T any](targets []queueTarget[T]) []*mqueue.Connection {
	var conns []*mqueue.Connection
	for _, t := range targets {
		if !slices.Contains(conns, t.conn) {
			conns = append(conns, t.conn)
		}
	}
	return conns
}

// listTopics 实现 queue topic list：查出选中的 topic 在后端里的实际情况，写成表格。后端里缺 topic 时在表格之后返回错误；
// 某个连接查不了时照样列出别的连接上的，再返回它的错误。
func listTopics(lctx context.Context, cmd *cobra.Command, m *mqueue.Manager, names []string, connName string) error {
	targets, err := pickTopics(lctx, m, names, connName)
	if err != nil {
		return err
	}
	if len(targets) == 0 {
		fmt.Fprintln(cmd.ErrOrStderr(), mlang.T(lctx, "no topics declared"))
		return nil
	}
	var errs []error
	infos := make(map[*mqueue.Connection]map[string]mqueue.TopicInfo)
	for _, c := range connectionsOf(targets) {
		all, err := c.Topics(cmd.Context())
		if err != nil {
			errs = append(errs, err)
			continue
		}
		infos[c] = make(map[string]mqueue.TopicInfo, len(all))
		for _, info := range all {
			infos[c][info.Name] = info
		}
	}
	var rows []mqueue.TopicInfo
	missing := 0
	for _, t := range targets {
		info, ok := infos[t.conn][t.item.Name]
		if !ok {
			continue
		}
		rows = append(rows, info)
		if !info.Status.Exists {
			missing++
		}
	}
	if err := writeTopics(cmd.OutOrStdout(), rows); err != nil {
		errs = append(errs, err)
	}
	if missing > 0 {
		errs = append(errs, errors.New(mlang.FormatPlural(lctx, missing,
			"app: {{.Count}} topic is missing in the backend, create it with queue topic create",
			"app: {{.Count}} topics are missing in the backend, create them with queue topic create")))
	}
	return errors.Join(errs...)
}

// newTopic 是 queue topic create 的 --partitions、--retention：没有声明的 topic 照它建，声明了的要和配置一样。
type newTopic struct {
	partitions    int
	retention     time.Duration
	partitionsSet bool // 命令行里给了 --partitions
	retentionSet  bool // 命令行里给了 --retention
}

// topicTarget 是 queue topic create 要建的一个 topic。
type topicTarget = createTarget[mqueue.TopicSpec]

// topicsToCreate 找出 queue topic create 要建的 topic：names 为空（--all）时是声明的全部，connName 不为空时只有那个连接上的；
// 否则按 pickToCreate 的规则，没有声明的照 --partitions、--retention 建。file 是配置文件，只写在错误信息里。
func topicsToCreate(lctx context.Context, m *mqueue.Manager, names []string, connName, file string, nt newTopic) ([]topicTarget, error) {
	if len(names) == 0 {
		picked, err := pickTopics(lctx, m, nil, connName)
		return inConfig(picked), err
	}
	return pickToCreate(lctx, m, names, connName, createRules[mqueue.TopicSpec]{
		list:   (*mqueue.Connection).TopicSpecs,
		nameOf: func(t mqueue.TopicSpec) string { return t.Name },
		given:  nt.partitionsSet && nt.retentionSet,
		match: func(c *mqueue.Connection, t mqueue.TopicSpec) error {
			if nt.partitionsSet && nt.partitions != t.Partitions || nt.retentionSet && nt.retention != t.Retention {
				return errors.New(mlang.T(lctx,
					`app: topic "{{.Name}}" is declared on connection {{.Connection}} with {{.Partitions}} partitions and retention {{.Retention}}, leave out --partitions and --retention or give the same`,
					map[string]any{"Name": t.Name, "Connection": c.Name(), "Partitions": t.Partitions, "Retention": retention(t.Retention)}))
			}
			return nil
		},
		build: func(c *mqueue.Connection, name string) (mqueue.TopicSpec, error) {
			spec := mqueue.TopicSpec{Name: name, Partitions: nt.partitions, Retention: nt.retention}
			return spec, c.CheckTopicSpec(spec)
		},
		onSeveral: func(name, conns string) string {
			return mlang.T(lctx, `app: topic "{{.Name}}" is declared on several connections ({{.Connections}}), say which one with --connection`,
				map[string]any{"Name": name, "Connections": conns})
		},
		missing: func(name string) string {
			return mlang.T(lctx, `app: topic "{{.Name}}" is not declared in the queue section, give --partitions and --retention to create it`,
				map[string]any{"Name": name})
		},
		notOnConn: func(name, conn string) string {
			return mlang.T(lctx, `app: topic "{{.Name}}" is not declared on connection {{.Connection}}, give --partitions and --retention to create it`,
				map[string]any{"Name": name, "Connection": conn})
		},
		needConn: func(name string) string {
			return mlang.T(lctx, `app: topic "{{.Name}}" is not declared, say which connection to create it on with --connection`,
				map[string]any{"Name": name})
		},
		noConnection: newConnectionText(lctx, m, file),
	})
}

// groupTarget 是 queue consumer create 要建的一个消费组。
type groupTarget = createTarget[mqueue.GroupInfo]

// newGroup 是 queue consumer create 的 --topic、--auto-offset-reset：配置里没有的消费组照它建，配置里有的要和配置一样。
type newGroup struct {
	topics    []string
	reset     string
	topicsSet bool // 命令行里给了 --topic
	resetSet  bool // 命令行里给了 --auto-offset-reset
}

// groupsToCreate 找出 queue consumer create 要建的消费组：names 为空（--all）时是配置里的全部，connName 不为空时只有那个连接上的；
// 否则按 pickToCreate 的规则，配置里没有的照 --topic、--auto-offset-reset 建，没有死信消费组。file 是配置文件，只写在错误信息里。
func groupsToCreate(lctx context.Context, m *mqueue.Manager, names []string, connName, file string, ng newGroup) ([]groupTarget, error) {
	if len(names) == 0 {
		picked, err := pickGroups(lctx, m, nil, connName)
		return inConfig(picked), err
	}
	return pickToCreate(lctx, m, names, connName, createRules[mqueue.GroupInfo]{
		list:   (*mqueue.Connection).Groups,
		nameOf: func(g mqueue.GroupInfo) string { return g.GroupID },
		given:  ng.topicsSet && ng.resetSet,
		match: func(c *mqueue.Connection, g mqueue.GroupInfo) error {
			sameTopics := slices.Equal(slices.Sorted(slices.Values(ng.topics)), slices.Sorted(slices.Values(g.Topics)))
			if ng.topicsSet && !sameTopics || ng.resetSet && ng.reset != string(g.AutoOffsetReset) {
				return errors.New(mlang.T(lctx,
					`app: consumer group "{{.Name}}" on connection {{.Connection}} subscribes to {{.Topics}} with auto_offset_reset {{.Reset}}, leave out --topic and --auto-offset-reset or give the same`,
					map[string]any{"Name": g.GroupID, "Connection": c.Name(), "Topics": strings.Join(g.Topics, ","), "Reset": g.AutoOffsetReset}))
			}
			return nil
		},
		build: func(c *mqueue.Connection, name string) (mqueue.GroupInfo, error) {
			spec := mqueue.GroupSpec{GroupID: name, Topics: ng.topics, AutoOffsetReset: mqueue.OffsetReset(ng.reset)}
			info := mqueue.GroupInfo{GroupID: name, Connection: c.Name(), Topics: spec.Topics, AutoOffsetReset: spec.AutoOffsetReset}
			return info, c.CheckGroupSpec(spec)
		},
		onSeveral: func(name, conns string) string {
			return mlang.T(lctx, `app: consumer group "{{.Name}}" is on several connections ({{.Connections}}), say which one with --connection`,
				map[string]any{"Name": name, "Connections": conns})
		},
		missing: func(name string) string {
			return mlang.T(lctx, `app: consumer group "{{.Name}}" is not in the queue section, give --topic and --auto-offset-reset to create it`,
				map[string]any{"Name": name})
		},
		notOnConn: func(name, conn string) string {
			return mlang.T(lctx, `app: consumer group "{{.Name}}" is not on connection {{.Connection}}, give --topic and --auto-offset-reset to create it`,
				map[string]any{"Name": name, "Connection": conn})
		},
		needConn: func(name string) string {
			return mlang.T(lctx, `app: consumer group "{{.Name}}" is not in the queue section, say which connection to create it on with --connection`,
				map[string]any{"Name": name})
		},
		noConnection: newConnectionText(lctx, m, file),
	})
}

// createTarget 是 topic create、consumer create 要建的一项；declared 为 false 表示配置里没有，照命令行的参数建。
type createTarget[T any] struct {
	queueTarget[T]
	declared bool
}

// inConfig 把 pick 选出的配置里的项转成 createTarget。
func inConfig[T any](picked []queueTarget[T]) []createTarget[T] {
	out := make([]createTarget[T], len(picked))
	for i, t := range picked {
		out[i] = createTarget[T]{t, true}
	}
	return out
}

// createRules 是 pickToCreate 怎么对待命令行里的名字：怎么在配置里找，配置里没有时怎么照命令行的参数建，各种情况的错误信息。
// 错误信息都已经翻译。
type createRules[T any] struct {
	list   func(*mqueue.Connection) []T // 连接上配置的全部
	nameOf func(T) string
	given  bool // 命令行给全了建配置里没有的项要的参数
	// match 检查命令行给的参数和配置里连接 c 上的 t 一样，不一样时返回错误；没给参数时总是返回 nil。
	match func(c *mqueue.Connection, t T) error
	// build 照命令行的参数在连接 c 上组成名为 name 的一项，返回它和校验的错误。
	build     func(c *mqueue.Connection, name string) (T, error)
	onSeveral func(name, conns string) string // 几个连接上都有，没有用 --connection 指明
	missing   func(name string) string        // 配置里没有，命令行也没给全参数
	notOnConn func(name, conn string) string  // --connection 指明的连接上没有，命令行也没给全参数
	needConn  func(name string) string        // 配置里没有，有几个连接，没有用 --connection 指明在哪个上建
	// noConnection 用在配置里没有 --connection 指明的连接时。
	noConnection func(conn string) string
}

// pickToCreate 找出 create 命令要建的项。每个名字按 pick 的规则在配置里找，找到的要通过 r.match；
// 找不到时，命令行给全了参数就照它们建在 connName 上，只有一个连接时可以不给 connName。所有错误一次返回。
func pickToCreate[T any](lctx context.Context, m *mqueue.Manager, names []string, connName string, r createRules[T]) ([]createTarget[T], error) {
	conns := m.Connections()
	var on *mqueue.Connection // --connection 指明的连接
	if connName != "" {
		c, err := m.Connection(connName)
		if err != nil {
			return nil, clilang.WrapError(r.noConnection(connName), err)
		}
		on = c
	}
	var targets []createTarget[T]
	var errs []error
	for _, name := range unique(names) {
		var found []queueTarget[T]
		for _, c := range conns {
			if on != nil && c != on {
				continue
			}
			for _, item := range r.list(c) {
				if r.nameOf(item) == name {
					found = append(found, queueTarget[T]{c, item})
				}
			}
		}
		switch {
		case len(found) > 1:
			where := make([]string, len(found))
			for i, t := range found {
				where[i] = t.conn.Name()
			}
			errs = append(errs, errors.New(r.onSeveral(name, strings.Join(where, ", "))))
		case len(found) == 1:
			if err := r.match(found[0].conn, found[0].item); err != nil {
				errs = append(errs, err)
				continue
			}
			targets = append(targets, createTarget[T]{found[0], true})
		case !r.given && on != nil:
			errs = append(errs, errors.New(r.notOnConn(name, on.Name())))
		case !r.given:
			errs = append(errs, errors.New(r.missing(name)))
		default:
			c := on
			if c == nil {
				if len(conns) != 1 {
					errs = append(errs, errors.New(r.needConn(name)))
					continue
				}
				c = conns[0]
			}
			item, err := r.build(c, name)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			targets = append(targets, createTarget[T]{queueTarget[T]{c, item}, false})
		}
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return targets, nil
}

// createTopics 实现 queue topic create：逐个建出 targets 里还不存在的，每个打印一行结果；全部试完后返回失败的那些的错误。
// file 不为空（--save-config）时再把建好或已经存在的、没有声明的 topic 加进配置文件 file，为空时在 stderr 提示它们没有加进配置。
// dryRun 为 true 时什么都不改，只打印数据库连接上要执行的 SQL，要加进配置文件的内容打到 stderr。
func createTopics(lctx context.Context, cmd *cobra.Command, targets []topicTarget, file string, dryRun bool) error {
	var save []topicTarget
	if file != "" {
		for _, t := range targets {
			if !t.declared {
				save = append(save, t)
			}
		}
	}
	if dryRun {
		err := writeSQL(lctx, cmd, targets, func(t topicTarget) ([]string, error) {
			return t.conn.CreateTopicSpecSQL(t.item)
		})
		return errors.Join(err, saveTopics(lctx, cmd, file, save, true))
	}
	var errs []error
	var ok []topicTarget // 要加进配置文件、后端里也已经有了的
	for _, t := range targets {
		created, err := t.conn.CreateTopicSpec(cmd.Context(), t.item)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		data := map[string]any{"Name": t.item.Name, "Connection": t.conn.Name()}
		if created {
			fmt.Fprintln(cmd.OutOrStdout(), mlang.T(lctx, "created topic {{.Name}} on connection {{.Connection}}", data))
		} else {
			fmt.Fprintln(cmd.OutOrStdout(), mlang.T(lctx, "topic {{.Name}} already exists on connection {{.Connection}}", data))
		}
		switch {
		case t.declared:
		case file != "":
			ok = append(ok, t)
		default:
			fmt.Fprintln(cmd.ErrOrStderr(), mlang.T(lctx,
				"topic {{.Name}} is not declared in the config, so the application cannot use it; run this again with --save-config to add it", data))
		}
	}
	return errors.Join(append(errs, saveTopics(lctx, cmd, file, ok, false))...)
}

// createGroups 实现 queue consumer create：逐个给 targets 定下起始位置，配置里的消费组连同死信消费组，每个打印一行结果；
// 全部试完后返回失败的那些的错误。file 不为空（--save-config）时再把建好的、配置里没有的消费组加进配置文件 file；
// 为空时在 stderr 提示应用运行不了它们，它是配置里某个消费组的死信消费组时不提示。
// dryRun 为 true 时什么都不改，只打印数据库连接上要执行的 SQL，要加进配置文件的内容打到 stderr。
func createGroups(lctx context.Context, cmd *cobra.Command, targets []groupTarget, file string, dryRun bool) error {
	// spec 返回配置里没有的消费组 g 的参数
	spec := func(g mqueue.GroupInfo) mqueue.GroupSpec {
		return mqueue.GroupSpec{GroupID: g.GroupID, Topics: g.Topics, AutoOffsetReset: g.AutoOffsetReset}
	}
	if dryRun {
		err := writeSQL(lctx, cmd, targets, func(t groupTarget) ([]string, error) {
			if t.declared {
				return t.conn.CreateGroupSQL(t.item.GroupID)
			}
			return t.conn.CreateGroupSpecSQL(spec(t.item))
		})
		save := slices.DeleteFunc(slices.Clone(targets), func(t groupTarget) bool { return t.declared })
		return errors.Join(err, saveGroups(lctx, cmd, file, save, true))
	}
	var errs []error
	var ok []groupTarget // 要加进配置文件、后端里也已经定下了位置的
	for _, t := range targets {
		var n, dead int
		var err error
		if t.declared {
			n, dead, err = t.conn.CreateGroup(cmd.Context(), t.item.GroupID)
		} else {
			n, err = t.conn.CreateGroupSpec(cmd.Context(), spec(t.item))
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		// 死信消费组这次定下了位置时单独一行，分区数和 queue consumer lag 列出的对得上
		printGroupCreated(lctx, cmd, t.item.GroupID, t.conn.Name(), n)
		if dead > 0 {
			printGroupCreated(lctx, cmd, t.item.DeadLetterGroupID, t.conn.Name(), dead)
		}
		isDeadLetter := slices.ContainsFunc(t.conn.Groups(), func(g mqueue.GroupInfo) bool {
			return g.DeadLetterGroupID == t.item.GroupID
		})
		switch {
		case t.declared:
		case file != "":
			ok = append(ok, t)
		case !isDeadLetter:
			fmt.Fprintln(cmd.ErrOrStderr(), mlang.T(lctx,
				"consumer group {{.GroupID}} is not in the queue section, so the application cannot run it; run this again with --save-config to add it and register a handler for it in code, or add both to a module with drugox module consumer add <module> --connection {{.Connection}} --topic <topic> --group {{.GroupID}}",
				map[string]any{"GroupID": t.item.GroupID, "Connection": t.conn.Name()}))
		}
	}
	return errors.Join(append(errs, saveGroups(lctx, cmd, file, ok, false))...)
}

// checkSaveGroups 检查 targets 里配置里没有的消费组加进配置后配置仍然合法，在改动后端之前调用：订阅的 topic 都在连接上声明过；
// 不是配置里别的消费组的死信消费组，也不订阅死信 topic。所有错误一次返回。
func checkSaveGroups(lctx context.Context, targets []groupTarget) error {
	var errs []error
	for _, t := range targets {
		if t.declared {
			continue
		}
		vars := map[string]any{"Name": t.item.GroupID, "Connection": t.conn.Name()}
		groups := t.conn.Groups()
		if i := slices.IndexFunc(groups, func(g mqueue.GroupInfo) bool {
			return g.DeadLetterGroupID == t.item.GroupID || g.DeadLetterTopic != "" && slices.Contains(t.item.Topics, g.DeadLetterTopic)
		}); i >= 0 {
			vars["Owner"] = groups[i].GroupID
			errs = append(errs, errors.New(mlang.T(lctx,
				`app: consumer group "{{.Name}}" reads the dead letters of consumer group {{.Owner}} and cannot be added to the config, leave out --save-config`, vars)))
			continue
		}
		specs := t.conn.TopicSpecs()
		for _, topic := range t.item.Topics {
			if slices.ContainsFunc(specs, func(s mqueue.TopicSpec) bool { return s.Name == topic }) {
				continue
			}
			vars["Topic"] = topic
			errs = append(errs, errors.New(mlang.T(lctx,
				`app: consumer group "{{.Name}}" cannot be added to the config, its topic {{.Topic}} is not declared on connection {{.Connection}}; declare it first with queue topic create {{.Topic}} --connection {{.Connection}} --partitions <n> --retention <duration> --save-config`, vars)))
		}
	}
	return errors.Join(errs...)
}

// printGroupCreated 打印 queue consumer create 给连接 conn 上的消费组 groupID 在 n 个分区上定下起始位置的结果。
func printGroupCreated(lctx context.Context, cmd *cobra.Command, groupID, conn string, n int) {
	data := map[string]any{"GroupID": groupID, "Connection": conn}
	if n == 0 {
		fmt.Fprintln(cmd.OutOrStdout(), mlang.T(lctx,
			"consumer group {{.GroupID}} on connection {{.Connection}}: no start offsets to set, its partitions have them or it is running", data))
		return
	}
	fmt.Fprintln(cmd.OutOrStdout(), mlang.FormatPlural(lctx, n,
		"created consumer group {{.GroupID}} on connection {{.Connection}}: start offset set on {{.Count}} partition",
		"created consumer group {{.GroupID}} on connection {{.Connection}}: start offsets set on {{.Count}} partitions", data))
}

// writeSQL 实现 --dry-run：把 sql 给每个 target 返回的语句一行一条打印出来，以分号结尾，不执行。
// 没有 SQL 可以打印的连接（如 Kafka）在 stderr 提示一次后跳过。
func writeSQL[T any](lctx context.Context, cmd *cobra.Command, targets []createTarget[T], sql func(createTarget[T]) ([]string, error)) error {
	var errs []error
	var skipped []*mqueue.Connection
	for _, t := range targets {
		stmts, err := sql(t)
		switch {
		case errors.Is(err, mqueue.ErrUnsupported):
			if !slices.Contains(skipped, t.conn) {
				skipped = append(skipped, t.conn)
				fmt.Fprintln(cmd.ErrOrStderr(), mlang.T(lctx, "skipped connection {{.Connection}}: driver {{.Driver}} has no SQL to print",
					map[string]any{"Connection": t.conn.Name(), "Driver": t.conn.Driver()}))
			}
		case err != nil:
			errs = append(errs, err)
		default:
			for _, s := range stmts {
				fmt.Fprintln(cmd.OutOrStdout(), strings.TrimRight(strings.TrimSpace(s), ";")+";")
			}
		}
	}
	return errors.Join(errs...)
}

// writeTopics 把 topic 写成对齐的表格：名字、连接、配置的分区数和保留时间、后端里实际的分区数和保留时间、状态。
// 保留时间为 0 写 forever。后端里没有这个 topic 时实际值写 "-"；保留时间读不到时写 unknown，后端不单独保存时写 "-"，
// 这两种都不算不一致。状态是 ok、missing、partitions_mismatch、retention_mismatch，两项都不一致时用逗号连起来。
func writeTopics(w io.Writer, topics []mqueue.TopicInfo) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tCONNECTION\tPARTITIONS\tRETENTION\tACTUAL_PARTITIONS\tACTUAL_RETENTION\tSTATUS")
	for _, t := range topics {
		partitions, actual := "-", "-"
		var status []string
		if !t.Status.Exists {
			status = append(status, "missing")
		} else {
			partitions = strconv.Itoa(t.Status.Partitions)
			if t.Status.Partitions != t.Partitions {
				status = append(status, "partitions_mismatch")
			}
			switch r := t.Status.Retention; {
			case r == mqueue.RetentionUnknown:
				actual = "unknown"
			case r == mqueue.RetentionByConfig:
			default:
				actual = retention(r)
				if r != t.Retention {
					status = append(status, "retention_mismatch")
				}
			}
		}
		fmt.Fprintf(tw, "%s\t%s\t%d\t%s\t%s\t%s\t%s\n", t.Name, t.Connection, t.Partitions, retention(t.Retention),
			partitions, actual, cmp.Or(strings.Join(status, ","), "ok"))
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

// writeGroups 把消费组写成对齐的表格：group_id、连接、订阅的 topic、次数用完后怎么办、死信 topic、死信消费组。
// 多个 topic 用逗号分隔；没有死信时写 "-"。
func writeGroups(w io.Writer, groups []queueTarget[mqueue.GroupInfo]) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "GROUP_ID\tCONNECTION\tTOPICS\tON_EXHAUSTED\tDEAD_LETTER_TOPIC\tDEAD_LETTER_GROUP_ID")
	for _, g := range groups {
		info := g.item
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", info.GroupID, info.Connection, strings.Join(info.Topics, ","),
			info.OnExhausted, cmp.Or(info.DeadLetterTopic, "-"), cmp.Or(info.DeadLetterGroupID, "-"))
	}
	return tw.Flush()
}

// groupLag 是一个消费组在一个分区上的积压。
type groupLag struct {
	group mqueue.GroupInfo
	mqueue.PartitionLag
}

// lagsOf 取各消费组在各分区上的积压；取不到的消费组跳过，错误一起返回。
func lagsOf(ctx context.Context, groups []queueTarget[mqueue.GroupInfo]) (rows []groupLag, errs []error) {
	for _, g := range groups {
		lags, err := g.conn.Lag(ctx, g.item.GroupID)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		for _, l := range lags {
			rows = append(rows, groupLag{g.item, l})
		}
	}
	return rows, errs
}

// writeLags 把积压写成对齐的表格：group_id、连接、topic、分区、已提交的位置（下一条要读的 offset）和积压条数。
// 还没有提交过位置时写 "-"。
func writeLags(w io.Writer, rows []groupLag) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "GROUP_ID\tCONNECTION\tTOPIC\tPARTITION\tCOMMITTED\tLAG")
	for _, r := range rows {
		committed := "-"
		if r.Committed >= 0 {
			committed = strconv.FormatInt(r.Committed, 10)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%s\t%d\n", r.group.GroupID, r.group.Connection, r.Topic, r.Partition, committed, r.Lag)
	}
	return tw.Flush()
}
