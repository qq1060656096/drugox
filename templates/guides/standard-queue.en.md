This project shows book availability notices (reliable events): readers subscribe to a book with no copies left, and when a return
takes its available copies from 0 to 1, the background sends each subscriber a simulated notice (a row in table
`notifications` and a log line; no real text message or email). The flow:

1. the return's transaction writes the event to the outbox `notice_outbox`, so it commits or rolls back with the return;
2. after the commit the event goes to topic `notice.available`; events left behind are sent by the job `notice:relay`;
3. consumer group `notice.notifier` sends a notice to each reader waiting for the book.

A reader gets one notice per event: repeated deliveries skip readers already notified, a message with failed readers is
retried or goes to the dead letter topic, and retries and replays only send to the readers that failed. The code is in
`internal/module/notice`, lending in `internal/module/lending`; the settings are the `notice` and `queue` sections of
`config/config.yaml`.

After `make init`, add a book with a single copy and three readers:

```bash
go run ./cmd/app book add --isbn 9780132350884 --title "Clean Code" --copies 1
for n in Alice Bob Carol; do go run ./cmd/app lending reader add --name $n; done   # readers 1, 2 and 3
```

Run `make run` in one terminal and `make consumer` in another, then:

```bash
curl -s localhost:8080/loans --json '{"reader_id":3,"book_id":1}'           # Carol takes the only copy: loan 1
curl -s localhost:8080/subscriptions --json '{"reader_id":1,"book_id":1}'   # Alice subscribes, 201
curl -s localhost:8080/subscriptions --json '{"reader_id":2,"book_id":1}'   # Bob subscribes; Carol does not
curl -s -X POST localhost:8080/loans/1/return                               # available copies 0 → 1
curl -s localhost:8080/notifications
# one notice each for Alice and Bob ("event_id":"return:1"), none for Carol; the consumer logs
# book available notice sent (simulated) for each
```

To rehearse failures, change the `notice` section of `config/config.yaml`, restart `make consumer` (`make run` restarts by
itself) and do another round: Carol borrows (loans 2, 3 and 4 in turn), Alice and Bob subscribe again, Carol returns.

| Drill | Settings | Expected |
| --- | --- | --- |
| Retry after a partial failure | `fail_reader_ids: [2]`<br>`fail_attempts: 2` | On the first attempt Alice gets her notice and Bob fails; the message is retried in place and Bob gets his on the third attempt. `go run ./cmd/app notice subscriptions --book 1` shows `attempts` 2 for Bob's subscription |
| Dead letter replay | `fail_reader_ids: [2]`<br>`fail_attempts: 0` | Bob fails all 3 attempts and the message becomes a dead letter: `go run ./cmd/app queue dead-letter list` shows 1 for `notice.notifier`. Set `fail_reader_ids` back to `[]` and run `go run ./cmd/app queue dead-letter replay notice.notifier --all`: only Bob is notified |
| Outbox relay | `publish_after_commit: false` | After the return the event stays in the outbox: `go run ./cmd/app notice outbox` lists it. `go run ./cmd/app job run notice:relay` sends it and the consumer then notifies; `notice outbox --all` also lists the events already sent, with `sent_at` set to when each was sent. In production run the job on a schedule |

After each round `curl -s 'localhost:8080/notifications?reader_id=1'` and `reader_id=2` show exactly one more notice, and
`reader_id=3` shows none. That repeated deliveries of one message never notify twice is covered by the tests in
`internal/module/notice/service` (`make test`). Restore the `notice` defaults when you are done.
