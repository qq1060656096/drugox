package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mqueue"
)

// queueStatusCommand 返回 queue status：一个消费组一行，把 consumer lag 和 dead-letter list 各分区的数加在一起，
// 用来一眼看出哪个消费组有积压、哪个有死信没处理；要看各分区时用那两个命令。
func queueStatusCommand(lctx context.Context, opts *Options) *cobra.Command {
	var conn string
	cmd := &cobra.Command{
		Use:   "status [group_id...]",
		Short: mlang.T(lctx, "Show the lag and the pending dead letters of each consumer group on one line"),
		Long: mlang.T(lctx, "For each consumer group, all of them by default, show the lag summed over the partitions of\n"+
			"the topics it subscribes to, how many dead letters it has pending and when the oldest of them\n"+
			"was written. A consumer group without a dead letter topic shows - for the dead letters.\n"+
			"The numbers of each partition are in queue consumer lag and queue dead-letter list.\n"+
			"The application is created but not booted."),
		Example: "  queue status\n  queue status order.inventory",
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
				var rows []groupStatus
				var errs []error
				for _, g := range groups {
					one := []queueTarget[mqueue.GroupInfo]{g}
					lags, lagErrs := lagsOf(cmd.Context(), one)
					var pending []groupPending
					var pendingErrs []error
					hasDeadLetters := g.item.OnExhausted == mqueue.ExhaustedDeadLetter
					if hasDeadLetters {
						pending, pendingErrs = pendingOf(cmd.Context(), one)
					}
					errs = append(append(errs, lagErrs...), pendingErrs...)
					if len(lagErrs)+len(pendingErrs) > 0 { // 取不全的消费组不写：写一半会被当成没有积压或没有死信
						continue
					}
					rows = append(rows, newGroupStatus(g.item, hasDeadLetters, lags, pending))
				}
				return errors.Join(append([]error{writeStatus(cmd.OutOrStdout(), rows)}, errs...)...)
			})
		},
	}
	connectionFlag(lctx, cmd, &conn)
	return cmd
}

// groupStatus 是一个消费组的概况：各分区加在一起的积压和待处理的死信。
type groupStatus struct {
	group          mqueue.GroupInfo
	lag            int64     // 订阅的各 topic、各分区的积压之和
	hasDeadLetters bool      // 有没有死信 topic；没有时 deadLetters、oldest 没有意义
	deadLetters    int64     // 死信 topic 各分区待处理的死信之和
	oldest         time.Time // 最早一条待处理的死信写进死信 topic 的时间，没有待处理的死信时是零值
}

// newGroupStatus 把一个消费组各分区的积压和待处理的死信加在一起。
func newGroupStatus(group mqueue.GroupInfo, hasDeadLetters bool, lags []groupLag, pending []groupPending) groupStatus {
	s := groupStatus{group: group, hasDeadLetters: hasDeadLetters}
	for _, l := range lags {
		s.lag += l.Lag
	}
	for _, p := range pending {
		s.deadLetters += p.Pending
		if !p.Oldest.IsZero() && (s.oldest.IsZero() || p.Oldest.Before(s.oldest)) {
			s.oldest = p.Oldest
		}
	}
	return s
}

// writeStatus 把各消费组的概况写成对齐的表格：group_id、连接、积压条数、待处理的死信条数、
// 最早一条待处理的死信写进死信 topic 的时间。没有死信 topic 的消费组后两项写 "-"，没有待处理的死信时时间写 "-"。
func writeStatus(w io.Writer, rows []groupStatus) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "GROUP_ID\tCONNECTION\tLAG\tDEAD_LETTERS\tOLDEST_DEAD_LETTER")
	for _, r := range rows {
		deadLetters, oldest := "-", "-"
		if r.hasDeadLetters {
			deadLetters = strconv.FormatInt(r.deadLetters, 10)
		}
		if !r.oldest.IsZero() {
			oldest = formatTime(r.oldest)
		}
		fmt.Fprintf(tw, "%s\t%s\t%d\t%s\t%s\n", r.group.GroupID, r.group.Connection, r.lag, deadLetters, oldest)
	}
	return tw.Flush()
}
