package app

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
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

// deadLetterTimeLayout 是 dead-letter show 显示时间的格式，精确到毫秒。
const deadLetterTimeLayout = "2006-01-02T15:04:05.000Z07:00"

// deadLetterCommand 返回 queue dead-letter 命令及其子命令：list 列出各消费者还没处理的死信条数，show 查看死信，
// replay 把死信写回消费者的第一个重试 topic 重新处理，skip 不处理、直接标为已处理。都只 New 不 Boot。
// 帮助、提示和命令自己的错误信息用 lctx 翻译；表格和 show 的各项是给脚本解析的，不翻译。
func deadLetterCommand(lctx context.Context, opts *Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "dead-letter",
		Short: mlang.T(lctx, "Show, replay and skip the consumers' dead letters"),
		Long: mlang.T(lctx, "Each consumer with a dead_letter_topic keeps a cursor on it, the committed position of the\n"+
			"consumer group <consumer>.dead_letter: the dead letters up to the cursor are handled (replayed\n"+
			"or skipped), the ones after it are pending. replay and skip move the cursor; the dead letters\n"+
			"stay in the topic until its retention deletes them."),
	}
	list := &cobra.Command{
		Use:   "list [consumer...]",
		Short: mlang.T(lctx, "Show how many dead letters each consumer has pending"),
		Long: mlang.T(lctx, "For each consumer with a dead letter topic, all of them by default, show on every partition of\n"+
			"its dead letter topic the cursor, the last handled position, and how many dead letters are\n"+
			"pending after it. The application is created but not booted."),
		Example: "  queue dead-letter list\n  queue dead-letter list order_send_email",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withQueue(lctx, cmd, opts, func(m *mqueue.Manager) error {
				names := args
				if len(names) == 0 {
					for _, c := range m.ConsumerInfos() {
						if c.DeadLetterTopic != "" {
							names = append(names, c.Name)
						}
					}
				}
				if len(names) == 0 {
					fmt.Fprintln(cmd.ErrOrStderr(), mlang.T(lctx, "no consumers with a dead letter topic"))
					return nil
				}
				var rows []consumerLag
				for _, name := range names {
					lags, err := m.DeadLetterLag(cmd.Context(), name)
					if err != nil {
						return err
					}
					for _, l := range lags {
						rows = append(rows, consumerLag{name, l})
					}
				}
				return writeDeadLetterLags(cmd.OutOrStdout(), rows)
			})
		},
	}

	var showPartitions []int
	var showLimit int
	var showPosition string
	show := &cobra.Command{
		Use:   "show <consumer>",
		Short: mlang.T(lctx, "Show the pending dead letters of a consumer, or one dead letter"),
		Long: mlang.T(lctx, "Show the pending dead letters of the consumer in order of partition and position, at most\n"+
			"--limit of them (0 for all): where and when it was dead lettered, the original topic, partition,\n"+
			"position and time, the attempts, the last error, the tenant, the key, the headers and the value\n"+
			"(base64 when it is not UTF-8). With --position, show that dead letter of the one --partition,\n"+
			"handled or not. The application is created but not booted."),
		Example: "  queue dead-letter show order_send_email\n" +
			"  queue dead-letter show order_send_email --partition 2 --limit 50\n" +
			"  queue dead-letter show order_send_email --partition 2 --position 41",
		Args: clilang.ExactArgs(lctx, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]
			if showPosition != "" && len(showPartitions) != 1 {
				return errors.New(mlang.T(lctx, "app: --position needs exactly one --partition"))
			}
			return withQueue(lctx, cmd, opts, func(m *mqueue.Manager) error {
				topic := deadLetterTopic(m, name)
				if showPosition != "" {
					dl, err := m.DeadLetter(cmd.Context(), name, showPartitions[0], showPosition)
					if err != nil {
						return err
					}
					writeDeadLetter(cmd.OutOrStdout(), topic, dl)
					return nil
				}
				f := mqueue.DeadLetterFilter{Partitions: showPartitions, Limit: showLimit}
				letters, err := m.DeadLetters(cmd.Context(), name, f)
				if err != nil {
					return err
				}
				pending, err := pendingDeadLetters(cmd.Context(), m, name, showPartitions)
				if err != nil {
					return err
				}
				if len(letters) == 0 {
					fmt.Fprintln(cmd.ErrOrStderr(), noPendingDeadLetters(lctx, name))
					return nil
				}
				for i, dl := range letters {
					if i > 0 {
						fmt.Fprintln(cmd.OutOrStdout())
					}
					writeDeadLetter(cmd.OutOrStdout(), topic, dl)
				}
				if int64(len(letters)) < pending {
					fmt.Fprintln(cmd.ErrOrStderr(), mlang.T(lctx, "showing {{.Shown}} of {{.Pending}} pending dead letters, use --limit to see more",
						map[string]any{"Shown": len(letters), "Pending": pending}))
				}
				return nil
			})
		},
	}
	show.Flags().IntSliceVar(&showPartitions, "partition", nil, mlang.T(lctx, "show only these partitions of the dead letter topic"))
	show.Flags().IntVar(&showLimit, "limit", 10, mlang.T(lctx, "show at most this many pending dead letters, 0 for all"))
	show.Flags().StringVar(&showPosition, "position", "", mlang.T(lctx, "show the dead letter at this position of the one --partition"))

	replay := advanceCommand(lctx, opts, advanceTexts{
		use:   "replay",
		short: mlang.T(lctx, "Move pending dead letters back to the consumer's first retry topic"),
		long: mlang.T(lctx, "Write the pending dead letters of the consumer, all of them or the first --limit in order of\n"+
			"partition and position, to its first retry topic and move the cursor past them. The running\n"+
			"consumer handles them like any retry: once after that retry's delay, then through the remaining\n"+
			"retries, and back to the dead letter topic if they still fail. Headers, tenant, original topic\n"+
			"and position are kept and the attempts go on counting. A consumer without a retry topic cannot\n"+
			"replay: the dead letters go back only to topics of that consumer, never to the original topic\n"+
			"that other consumers read too. Dead letters that arrive while it runs wait for the next replay.\n"+
			"The application is created but not booted."),
		example: "  queue dead-letter replay order_send_email --limit 1\n  queue dead-letter replay order_send_email --all",
		noCount: mlang.T(lctx, "app: say how many dead letters to replay with --all or a positive --limit"),
	},
		func(ctx context.Context, m *mqueue.Manager, name string, f mqueue.DeadLetterFilter) ([]mqueue.DeadLetterProgress, error) {
			return m.ReplayDeadLetters(ctx, name, f)
		},
		func(m *mqueue.Manager, name string, n int) string {
			to := mlang.T(lctx, "its retry topic")
			if info, ok := consumerInfo(m, name); ok && len(info.Retry) > 0 {
				to = info.Retry[0].Topic
			}
			return mlang.FormatPlural(lctx, n,
				"replayed {{.Count}} dead letter of {{.Consumer}} to {{.Topic}}",
				"replayed {{.Count}} dead letters of {{.Consumer}} to {{.Topic}}",
				map[string]any{"Consumer": name, "Topic": to})
		})
	skip := advanceCommand(lctx, opts, advanceTexts{
		use:   "skip",
		short: mlang.T(lctx, "Mark pending dead letters as handled without handling them"),
		long: mlang.T(lctx, "Move the cursor past the pending dead letters of the consumer, all of them or the first --limit\n"+
			"in order of partition and position, without handling them. They stay in the dead letter topic\n"+
			"until its retention deletes them and show --position can still read them.\n"+
			"The application is created but not booted."),
		example: "  queue dead-letter skip order_send_email --partition 2 --limit 1\n  queue dead-letter skip order_send_email --all",
		noCount: mlang.T(lctx, "app: say how many dead letters to skip with --all or a positive --limit"),
	},
		func(ctx context.Context, m *mqueue.Manager, name string, f mqueue.DeadLetterFilter) ([]mqueue.DeadLetterProgress, error) {
			return m.SkipDeadLetters(ctx, name, f)
		},
		func(_ *mqueue.Manager, name string, n int) string {
			return mlang.FormatPlural(lctx, n,
				"skipped {{.Count}} dead letter of {{.Consumer}}",
				"skipped {{.Count}} dead letters of {{.Consumer}}",
				map[string]any{"Consumer": name})
		})
	cmd.AddCommand(list, show, replay, skip)
	return cmd
}

// advanceTexts 是 advanceCommand 里 replay、skip 各不相同的文字，除了命令名和示例都已经翻译。
type advanceTexts struct {
	use     string // 命令名：replay 或 skip
	short   string // 一行说明
	long    string // 详细说明
	example string // 示例
	noCount string // 没写 --all 也没写 --limit 时的错误信息
}

// noPendingDeadLetters 返回消费者 name 没有待处理的死信时的提示，用 lctx 翻译。
func noPendingDeadLetters(lctx context.Context, name string) string {
	return mlang.T(lctx, "no pending dead letters of {{.Consumer}}", map[string]any{"Consumer": name})
}

// advanceCommand 返回移动死信游标的子命令 replay 或 skip：必须写 --all 或 --limit 指明处理多少。
// 收到 SIGINT、SIGTERM 时取消 ctx：已经移过游标的批次算处理完，正在写的这批不移动游标，下次重新处理。
// texts 是这个命令的文字，run 处理选中的死信，summary 返回第一行的总结（已经翻译）。
func advanceCommand(lctx context.Context, opts *Options, texts advanceTexts,
	run func(ctx context.Context, m *mqueue.Manager, name string, f mqueue.DeadLetterFilter) ([]mqueue.DeadLetterProgress, error),
	summary func(m *mqueue.Manager, name string, n int) string,
) *cobra.Command {
	var partitions []int
	var limit int
	var all bool
	cmd := &cobra.Command{
		Use:     texts.use + " <consumer> (--all | --limit n)",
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
			cmd.SetContext(ctx)
			name := args[0]
			return withQueue(lctx, cmd, opts, func(m *mqueue.Manager) error {
				progress, err := run(cmd.Context(), m, name, mqueue.DeadLetterFilter{Partitions: partitions, Limit: limit})
				if len(progress) == 0 && err == nil {
					fmt.Fprintln(cmd.ErrOrStderr(), noPendingDeadLetters(lctx, name))
					return nil
				}
				if len(progress) > 0 {
					total := 0
					for _, p := range progress {
						total += p.Count
					}
					fmt.Fprintln(cmd.OutOrStdout(), summary(m, name, total))
					if werr := writeDeadLetterProgress(cmd.OutOrStdout(), progress); werr != nil {
						return errors.Join(err, werr)
					}
				}
				return err
			})
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, mlang.T(lctx, "handle all pending dead letters"))
	cmd.Flags().IntVar(&limit, "limit", 0, mlang.T(lctx, "handle at most this many pending dead letters"))
	cmd.Flags().IntSliceVar(&partitions, "partition", nil, mlang.T(lctx, "handle only these partitions of the dead letter topic"))
	return cmd
}

// consumerInfo 返回消费者 name 用到的连接和 topic，没有这个消费者时返回 false。
func consumerInfo(m *mqueue.Manager, name string) (mqueue.ConsumerInfo, bool) {
	for _, c := range m.ConsumerInfos() {
		if c.Name == name {
			return c, true
		}
	}
	return mqueue.ConsumerInfo{}, false
}

// deadLetterTopic 返回消费者 name 的死信 topic，没有这个消费者或它没有死信 topic 时返回空字符串。
func deadLetterTopic(m *mqueue.Manager, name string) string {
	c, _ := consumerInfo(m, name)
	return c.DeadLetterTopic
}

// pendingDeadLetters 返回消费者 name 在死信 topic 的 partitions 分区（为空表示所有分区）上还没处理的死信条数。
func pendingDeadLetters(ctx context.Context, m *mqueue.Manager, name string, partitions []int) (int64, error) {
	lags, err := m.DeadLetterLag(ctx, name)
	if err != nil {
		return 0, err
	}
	var n int64
	for _, l := range lags {
		if len(partitions) == 0 || containsInt(partitions, l.Partition) {
			n += l.Lag
		}
	}
	return n, nil
}

// containsInt 报告 s 里有没有 v。
func containsInt(s []int, v int) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

// writeDeadLetterLags 把各消费者的死信游标按消费者、分区写成对齐的表格：消费者、死信 topic、分区、
// 处理到的位置和还没处理的条数。还没处理过的写 "-"。
func writeDeadLetterLags(w io.Writer, rows []consumerLag) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "CONSUMER\tTOPIC\tPARTITION\tHANDLED\tPENDING")
	for _, r := range rows {
		handled := r.Committed
		if handled == "" {
			handled = "-"
		}
		fmt.Fprintf(tw, "%s\t%s\t%d\t%s\t%d\n", r.consumer, r.Topic, r.Partition, handled, r.Lag)
	}
	return tw.Flush()
}

// writeDeadLetterProgress 把 replay、skip 在各分区上处理的死信写成对齐的表格：分区、条数、处理到的位置。
func writeDeadLetterProgress(w io.Writer, progress []mqueue.DeadLetterProgress) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "PARTITION\tCOUNT\tHANDLED")
	for _, p := range progress {
		fmt.Fprintf(tw, "%d\t%d\t%s\n", p.Partition, p.Count, p.Position)
	}
	return tw.Flush()
}

// writeDeadLetter 把一条死信写成一段：第一行是它在死信 topic 里的位置，下面每行一项，多行的值后面几行缩进对齐。
// 没有 key、没有内容时写 (none)，没有租户时不写。
func writeDeadLetter(w io.Writer, topic string, dl mqueue.DeadLetter) {
	fmt.Fprintf(w, "%s partition %d position %s\n", topic, dl.Partition, dl.Position)
	const width = 9 // 最长的名字 attempts: 的宽度
	field := func(name, value string) {
		indent := "\n" + strings.Repeat(" ", 2+width+1)
		fmt.Fprintf(w, "  %-*s %s\n", width, name+":", strings.ReplaceAll(value, "\n", indent))
	}
	msg := dl.Message
	field("time", formatTime(dl.Time))
	field("origin", fmt.Sprintf("%s partition %d position %s at %s", msg.Topic, msg.Partition, msg.Position, formatTime(msg.Time)))
	field("attempts", strconv.Itoa(dl.Attempts))
	field("error", dl.Error)
	if dl.Tenant != "" {
		field("tenant", dl.Tenant)
	}
	field("key", printable([]byte(msg.Key)))
	for _, h := range msg.Headers {
		field("header", h.Key+": "+printable(h.Value))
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
