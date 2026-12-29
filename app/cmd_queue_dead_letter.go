package app

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/internal/clilang"
	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mqueue"
)

// deadLetterTimeLayout 是 dead-letter list、show 显示时间的格式，精确到毫秒。
const deadLetterTimeLayout = "2006-01-02T15:04:05.000Z07:00"

// deadLetterCommand 返回 queue dead-letter 命令及其子命令：list 列出各消费组待处理的死信，show 查看死信，
// replay 把死信交给消费组的处理函数重新处理，skip 不处理、只把游标移过去（这两个加 --dry-run 时只打印选中的死信）。
// replay 要调用处理函数，所以用 a 启动应用（New 并 Boot，不启动 HTTP）；其余只 New 不 Boot。
// 帮助、提示和命令自己的错误信息用 lctx 翻译；表格和 show 的各项是给脚本解析的，不翻译。
func deadLetterCommand(lctx context.Context, opts *Options, a *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "dead-letter",
		Short: mlang.T(lctx, "Show, replay and skip the dead letters of consumer groups"),
		Long: mlang.T(lctx, "A consumer group with on_exhausted: dead_letter writes the messages it could not handle to its\n"+
			"dead letter topic. The offset its dead letter group has committed there is the cursor: the dead\n"+
			"letters before it are handled (replayed or skipped), the ones after it are pending. Only replay\n"+
			"and skip move the cursor; the dead letters stay in the topic until its retention deletes them.\n"+
			"Partitions and offsets in these commands are those on the dead letter topic."),
	}
	cmd.AddCommand(deadLetterListCommand(lctx, opts), deadLetterShowCommand(lctx, opts),
		deadLetterReplayCommand(lctx, opts, a), deadLetterSkipCommand(lctx, opts))
	return cmd
}

// deadLetterListCommand 返回 queue dead-letter list。
func deadLetterListCommand(lctx context.Context, opts *Options) *cobra.Command {
	var conn string
	cmd := &cobra.Command{
		Use:   "list [group_id...]",
		Short: mlang.T(lctx, "Show how many dead letters each consumer group has pending"),
		Long: mlang.T(lctx, "For each consumer group with a dead letter topic, all of them by default, show on every\n"+
			"partition of the topic how many dead letters are pending and when the oldest of them was\n"+
			"written: the retention of the dead letter topic counts from then.\n"+
			"The application is created but not booted."),
		Example: "  queue dead-letter list\n  queue dead-letter list order.inventory",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withQueue(lctx, cmd, opts, func(m *mqueue.Manager) error {
				groups, err := pickGroups(lctx, m, args, conn)
				if err != nil {
					return err
				}
				if len(args) == 0 { // 不给名字时只列有死信的；给了名字的消费组没有死信时由 mqueue 报错
					groups = slices.DeleteFunc(groups, func(g queueTarget[mqueue.GroupInfo]) bool {
						return g.item.OnExhausted != mqueue.ExhaustedDeadLetter
					})
				}
				if len(groups) == 0 {
					fmt.Fprintln(cmd.ErrOrStderr(), mlang.T(lctx, "no consumer groups with a dead letter topic"))
					return nil
				}
				rows, errs := pendingOf(cmd.Context(), groups)
				return errors.Join(append([]error{writeDeadLetterPending(cmd.OutOrStdout(), rows)}, errs...)...)
			})
		},
	}
	connectionFlag(lctx, cmd, &conn)
	return cmd
}

// deadLetterShowCommand 返回 queue dead-letter show。
func deadLetterShowCommand(lctx context.Context, opts *Options) *cobra.Command {
	var conn string
	var partitions []int
	var limit int
	var offset int64
	cmd := &cobra.Command{
		Use:   "show <group_id>",
		Short: mlang.T(lctx, "Show the pending dead letters of a consumer group, or one dead letter"),
		Long: mlang.T(lctx, "Show the oldest pending dead letters of the consumer group in order of partition and offset,\n"+
			"at most --limit of them (0 for all): the partition and offset on the dead letter topic, when it\n"+
			"was written there, the headers mqueue added (the original topic, partition, offset and time,\n"+
			"the consumer group, the attempts, the last error and the tenant), the key, the headers of the\n"+
			"message and the value (base64 when it is not UTF-8). With --offset, show that dead letter of\n"+
			"the one --partition, handled or not.\n"+
			"The application is created but not booted."),
		Example: "  queue dead-letter show order.inventory\n" +
			"  queue dead-letter show order.inventory --partition 2 --limit 50\n" +
			"  queue dead-letter show order.inventory --partition 2 --offset 41",
		Args: clilang.ExactArgs(lctx, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			one := cmd.Flags().Changed("offset")
			switch {
			case one && len(partitions) != 1:
				return errors.New(mlang.T(lctx, "app: --offset needs exactly one --partition"))
			case one && offset < 0:
				return errors.New(mlang.T(lctx, "app: --offset must not be negative"))
			case limit < 0:
				return errors.New(mlang.T(lctx, "app: --limit must not be negative"))
			}
			return withQueue(lctx, cmd, opts, func(m *mqueue.Manager) error {
				groups, err := pickGroups(lctx, m, args, conn)
				if err != nil {
					return err
				}
				g, id, ctx, out := groups[0].conn, groups[0].item.GroupID, cmd.Context(), cmd.OutOrStdout()
				if one {
					dl, err := g.DeadLetter(ctx, id, partitions[0], offset)
					if err != nil {
						return err
					}
					writeDeadLetter(out, dl)
					return nil
				}
				letters, err := g.DeadLetters(ctx, id, mqueue.DeadLetterFilter{Partitions: partitions, Limit: limit})
				if err != nil {
					return err
				}
				if len(letters) == 0 {
					fmt.Fprintln(cmd.ErrOrStderr(), noPendingDeadLetters(lctx, id))
					return nil
				}
				for i, dl := range letters {
					if i > 0 {
						fmt.Fprintln(out)
					}
					writeDeadLetter(out, dl)
				}
				pending, err := g.DeadLetterPending(ctx, id)
				if err != nil {
					return err
				}
				var total int64
				for _, p := range pending {
					if len(partitions) == 0 || slices.Contains(partitions, p.Partition) {
						total += p.Pending
					}
				}
				if int64(len(letters)) < total {
					fmt.Fprintln(cmd.ErrOrStderr(), mlang.T(lctx, "showing {{.Shown}} of {{.Pending}} pending dead letters, use --limit to see more",
						map[string]any{"Shown": len(letters), "Pending": total}))
				}
				return nil
			})
		},
	}
	connectionFlag(lctx, cmd, &conn)
	cmd.Flags().IntSliceVar(&partitions, "partition", nil, mlang.T(lctx, "show only these partitions of the dead letter topic"))
	cmd.Flags().IntVar(&limit, "limit", 10, mlang.T(lctx, "show at most this many pending dead letters, 0 for all"))
	cmd.Flags().Int64Var(&offset, "offset", 0, mlang.T(lctx, "show the dead letter at this offset of the one --partition"))
	return cmd
}

// deadLetterReplayCommand 返回 queue dead-letter replay。处理函数在这个命令自己的进程里执行，所以要启动应用。
func deadLetterReplayCommand(lctx context.Context, opts *Options, a *App) *cobra.Command {
	return advanceCommand(lctx, advanceTexts{
		use:   "replay",
		short: mlang.T(lctx, "Handle pending dead letters again with the consumer group's handler"),
		long: mlang.T(lctx, "Boot the application without starting HTTP and give the pending dead letters of the consumer\n"+
			"group, all of them or the first --limit in order of partition and offset, to the handler\n"+
			"registered for the group, one call each, in this process. The handler sees the original topic,\n"+
			"partition, offset and time, and an attempt one more than recorded on the dead letter. The\n"+
			"cursor moves past each dead letter that succeeds. Nothing is written to any topic, so other\n"+
			"consumer groups do not get the message again, and no consumer has to be running.\n"+
			"When the handler fails, the command stops at that dead letter and reports its partition,\n"+
			"offset and error: it is not retried and no new dead letter is written. Fix the cause and\n"+
			"replay again, skip it with skip --limit 1, or handle other partitions with --partition.\n"+
			"On SIGINT or SIGTERM the dead letter being handled is finished first.\n"+
			"With --dry-run nothing is changed: the application is booted all the same, and the dead\n"+
			"letters that would be replayed are printed without calling the handler."),
		example: "  queue dead-letter replay order.inventory --limit 1\n" +
			"  queue dead-letter replay order.inventory --all\n" +
			"  queue dead-letter replay order.inventory --all --dry-run",
		noCount: mlang.T(lctx, "app: say how many dead letters to replay with --all or a positive --limit"),
		dryRun:  mlang.T(lctx, "change nothing: print the dead letters that would be replayed"),
	},
		func(cmd *cobra.Command, fn func(*mqueue.Manager) error) error {
			return withApp(cmd, a, *opts, initOptions{}, func() error {
				if a.Queue == nil {
					return queueNotConfigured(lctx)
				}
				return explainMissingTables(lctx, fn(a.Queue))
			})
		},
		(*mqueue.Connection).ReplayDeadLetters,
		func(groupID string, n int, dryRun bool) string {
			data := map[string]any{"GroupID": groupID}
			if dryRun {
				return mlang.FormatPlural(lctx, n,
					"would replay {{.Count}} dead letter of {{.GroupID}}",
					"would replay {{.Count}} dead letters of {{.GroupID}}", data)
			}
			return mlang.FormatPlural(lctx, n,
				"replayed {{.Count}} dead letter of {{.GroupID}}",
				"replayed {{.Count}} dead letters of {{.GroupID}}", data)
		})
}

// deadLetterSkipCommand 返回 queue dead-letter skip。
func deadLetterSkipCommand(lctx context.Context, opts *Options) *cobra.Command {
	return advanceCommand(lctx, advanceTexts{
		use:   "skip",
		short: mlang.T(lctx, "Mark pending dead letters as handled without handling them"),
		long: mlang.T(lctx, "Move the cursor past the pending dead letters of the consumer group, all of them or the first\n"+
			"--limit in order of partition and offset, without calling the handler. They stay in the dead\n"+
			"letter topic until its retention deletes them, and show --partition --offset can still read them.\n"+
			"With --dry-run nothing is changed: the dead letters that would be skipped are printed.\n"+
			"The application is created but not booted."),
		example: "  queue dead-letter skip order.inventory --partition 2 --limit 1\n" +
			"  queue dead-letter skip order.inventory --all\n" +
			"  queue dead-letter skip order.inventory --all --dry-run",
		noCount: mlang.T(lctx, "app: say how many dead letters to skip with --all or a positive --limit"),
		dryRun:  mlang.T(lctx, "change nothing: print the dead letters that would be skipped"),
	},
		func(cmd *cobra.Command, fn func(*mqueue.Manager) error) error {
			return withQueue(lctx, cmd, opts, fn)
		},
		(*mqueue.Connection).SkipDeadLetters,
		func(groupID string, n int, dryRun bool) string {
			data := map[string]any{"GroupID": groupID}
			if dryRun {
				return mlang.FormatPlural(lctx, n,
					"would skip {{.Count}} dead letter of {{.GroupID}}",
					"would skip {{.Count}} dead letters of {{.GroupID}}", data)
			}
			return mlang.FormatPlural(lctx, n,
				"skipped {{.Count}} dead letter of {{.GroupID}}",
				"skipped {{.Count}} dead letters of {{.GroupID}}", data)
		})
}

// advanceTexts 是 advanceCommand 里 replay、skip 各不相同的文字，除了命令名和示例都已经翻译。
type advanceTexts struct {
	use     string // 命令名：replay 或 skip
	short   string // 一行说明
	long    string // 详细说明
	example string // 示例
	noCount string // 没写 --all 也没写 --limit 时的错误信息
	dryRun  string // --dry-run 的说明
}

// noPendingDeadLetters 返回消费组 groupID 没有待处理的死信时的提示，用 lctx 翻译。
func noPendingDeadLetters(lctx context.Context, groupID string) string {
	return mlang.T(lctx, "no pending dead letters of {{.GroupID}}", map[string]any{"GroupID": groupID})
}

// advanceCommand 返回移动死信游标的子命令 replay 或 skip：必须写 --all 或 --limit 指明处理多少。
// texts 是这个命令的文字；with 准备好队列后调用给它的函数（replay 要启动应用，skip 不用）；
// run 处理选中的死信；summary 返回第一行的总结（已经翻译），dryRun 为 true 时是 --dry-run 的“would ...”。
//
// 收到 SIGINT、SIGTERM 时取消 ctx：已经移过游标的算处理完，正在处理的那条处理完才停，剩下的仍然待处理；
// 这时打印已经处理的并提示被打断，正常退出。第二次收到信号时直接退出。
//
// --dry-run 时照样检查参数、准备队列（replay 照样启动应用），再用只读的 DeadLetters 按同样的条件选出死信打印出来，
// 不调用 run：不调用处理函数，也不移动游标。
func advanceCommand(lctx context.Context, texts advanceTexts,
	with func(cmd *cobra.Command, fn func(*mqueue.Manager) error) error,
	run func(c *mqueue.Connection, ctx context.Context, groupID string, f mqueue.DeadLetterFilter) ([]mqueue.DeadLetterProgress, error),
	summary func(groupID string, n int, dryRun bool) string,
) *cobra.Command {
	var conn string
	var partitions []int
	var limit int
	var all, dryRun bool
	cmd := &cobra.Command{
		Use:     texts.use + " <group_id> (--all | --limit n)",
		Short:   texts.short,
		Long:    texts.long,
		Example: texts.example,
		Args:    clilang.ExactArgs(lctx, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			switch {
			case all && limit != 0:
				return errors.New(mlang.T(lctx, "app: --all and --limit cannot be used together"))
			case !all && limit <= 0:
				return errors.New(texts.noCount)
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			context.AfterFunc(ctx, stop) // 等正在处理的那条期间再收到信号时按默认行为直接退出
			cmd.SetContext(ctx)
			return with(cmd, func(m *mqueue.Manager) error {
				groups, err := pickGroups(lctx, m, args, conn)
				if err != nil {
					return err
				}
				id, f := groups[0].item.GroupID, mqueue.DeadLetterFilter{Partitions: partitions, Limit: limit}
				if dryRun {
					return previewAdvance(lctx, cmd, groups[0].conn, id, f, summary)
				}
				progress, err := run(groups[0].conn, cmd.Context(), id, f)
				interrupted := err != nil && errors.Is(err, context.Canceled) && ctx.Err() != nil
				if interrupted {
					err = nil
				}
				if len(progress) > 0 {
					total := 0
					for _, p := range progress {
						total += p.Count
					}
					fmt.Fprintln(cmd.OutOrStdout(), summary(id, total, false))
					if werr := writeDeadLetterProgress(cmd.OutOrStdout(), progress); werr != nil {
						return errors.Join(err, werr)
					}
				}
				switch {
				case interrupted:
					fmt.Fprintln(cmd.ErrOrStderr(), mlang.T(lctx, "interrupted: the remaining dead letters of {{.GroupID}} are still pending",
						map[string]any{"GroupID": id}))
				case len(progress) == 0 && err == nil:
					fmt.Fprintln(cmd.ErrOrStderr(), noPendingDeadLetters(lctx, id))
				}
				return err
			})
		},
	}
	connectionFlag(lctx, cmd, &conn)
	cmd.Flags().BoolVar(&all, "all", false, mlang.T(lctx, "handle all pending dead letters"))
	cmd.Flags().IntVar(&limit, "limit", 0, mlang.T(lctx, "handle at most this many pending dead letters"))
	cmd.Flags().IntSliceVar(&partitions, "partition", nil, mlang.T(lctx, "handle only these partitions of the dead letter topic"))
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, texts.dryRun)
	return cmd
}

// previewAdvance 实现 replay、skip 的 --dry-run：在 stdout 打印第一行的总结（summary）和 f 选中的死信，
// 选法和真的处理时一样；没有待处理的死信时同样在 stderr 提示。
func previewAdvance(lctx context.Context, cmd *cobra.Command, c *mqueue.Connection, groupID string, f mqueue.DeadLetterFilter,
	summary func(groupID string, n int, dryRun bool) string,
) error {
	letters, err := c.DeadLetters(cmd.Context(), groupID, f)
	if err != nil {
		return err
	}
	if len(letters) == 0 {
		fmt.Fprintln(cmd.ErrOrStderr(), noPendingDeadLetters(lctx, groupID))
		return nil
	}
	fmt.Fprintln(cmd.OutOrStdout(), summary(groupID, len(letters), true))
	return writeDeadLetterRows(cmd.OutOrStdout(), letters)
}

// groupPending 是一个消费组在死信 topic 的一个分区上待处理的死信。
type groupPending struct {
	group mqueue.GroupInfo
	mqueue.DeadLetterPending
}

// pendingOf 取各消费组在死信 topic 的各分区上待处理的死信；取不到的消费组跳过，错误一起返回。
func pendingOf(ctx context.Context, groups []queueTarget[mqueue.GroupInfo]) (rows []groupPending, errs []error) {
	for _, g := range groups {
		pending, err := g.conn.DeadLetterPending(ctx, g.item.GroupID)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		for _, p := range pending {
			rows = append(rows, groupPending{g.item, p})
		}
	}
	return rows, errs
}

// writeDeadLetterPending 把各消费组待处理的死信写成对齐的表格：group_id、连接、死信 topic、分区、待处理的条数、
// 最早一条待处理的死信写进死信 topic 的时间。没有待处理的死信时时间写 "-"。
func writeDeadLetterPending(w io.Writer, rows []groupPending) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "GROUP_ID\tCONNECTION\tTOPIC\tPARTITION\tPENDING\tOLDEST_PENDING")
	for _, r := range rows {
		oldest := "-"
		if !r.Oldest.IsZero() {
			oldest = formatTime(r.Oldest)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%d\t%s\n", r.group.GroupID, r.group.Connection, r.Topic, r.Partition, r.Pending, oldest)
	}
	return tw.Flush()
}

// writeDeadLetterProgress 把 replay、skip 在各分区上处理的死信写成对齐的表格：分区、条数、游标现在的位置。
func writeDeadLetterProgress(w io.Writer, progress []mqueue.DeadLetterProgress) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "PARTITION\tCOUNT\tNEXT_OFFSET")
	for _, p := range progress {
		fmt.Fprintf(tw, "%d\t%d\t%d\n", p.Partition, p.Count, p.Next)
	}
	return tw.Flush()
}

// writeDeadLetterRows 把 replay、skip 的 --dry-run 选中的死信写成对齐的表格，一条一行：死信 topic、
// 在死信 topic 上的分区和位置（show --partition --offset 用它查看这一条）、写进死信 topic 的时间。
func writeDeadLetterRows(w io.Writer, letters []mqueue.DeadLetter) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "TOPIC\tPARTITION\tOFFSET\tTIME")
	for _, dl := range letters {
		fmt.Fprintf(tw, "%s\t%d\t%d\t%s\n", dl.Topic, dl.Partition, dl.Offset, formatTime(dl.Time))
	}
	return tw.Flush()
}

// writeDeadLetter 把一条死信写成一段：第一行是它在死信 topic 上的分区和位置，下面每行一项，多行的值后面几行缩进对齐。
// mqueue 加的 header 用它们的名字（mqueue.topic 等，和用 Kafka 的工具看到的一样），之后是 key、业务的 header、内容。
// 没有 key、没有内容时写 (none)，没有租户时不写 x-tenant-id。
func writeDeadLetter(w io.Writer, dl mqueue.DeadLetter) {
	fmt.Fprintf(w, "%s partition %d offset %d\n", dl.Topic, dl.Partition, dl.Offset)
	const width = len(mqueue.HeaderPartition) + 1 // 最长的名字 mqueue.partition: 的宽度
	field := func(name, value string) {
		indent := "\n" + strings.Repeat(" ", 2+width+1)
		fmt.Fprintf(w, "  %-*s %s\n", width, name+":", strings.ReplaceAll(value, "\n", indent))
	}
	msg := dl.Message
	field("time", formatTime(dl.Time))
	field(mqueue.HeaderTopic, msg.Topic)
	field(mqueue.HeaderPartition, strconv.Itoa(msg.Partition))
	field(mqueue.HeaderOffset, strconv.FormatInt(msg.Offset, 10))
	field(mqueue.HeaderTime, formatTime(msg.Time))
	field(mqueue.HeaderGroupID, dl.GroupID)
	field(mqueue.HeaderAttempts, strconv.Itoa(dl.Attempts))
	field(mqueue.HeaderError, dl.Error)
	if dl.Tenant != "" {
		field(mqueue.HeaderTenant, dl.Tenant)
	}
	field("key", printable([]byte(msg.Key)))
	for _, k := range slices.Sorted(maps.Keys(msg.Headers)) {
		field("header", k+": "+printable([]byte(msg.Headers[k])))
	}
	field("value", printable(msg.Value))
}

// formatTime 把时间按 deadLetterTimeLayout 写成本地时间。
func formatTime(t time.Time) string {
	return t.Local().Format(deadLetterTimeLayout)
}

// printable 返回能直接显示的内容：空的写 (none)，UTF-8 原样，否则写 base64: 加 base64 编码。
func printable(b []byte) string {
	switch {
	case len(b) == 0:
		return "(none)"
	case utf8.Valid(b):
		return string(b)
	default:
		return "base64:" + base64.StdEncoding.EncodeToString(b)
	}
}
