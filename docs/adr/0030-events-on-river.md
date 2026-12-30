# 0030: Events on River

Status: accepted. Date: 2026-12-09. Amends [0012](0012-web-push.md) and
[0025](0025-storage-backends.md); builds on [0029](0029-two-stateful-dependencies.md).
Amended by [0042](0042-teams.md): a team-visible first publish notifies the team's other members
(deployed), not only the owner.

## Context

A post's first publish notifies its owner. Two mechanisms did this:

- Deployed Web Push: `posts.Options.OnFirstPublish` ran after the commit and `notify` enqueued
  `push_deliver` jobs in a second transaction. A crash between the two dropped the notification.
- Local desktop notices: `posts.Options.RecordFirstPublish` wrote a row to
  `native_publish_outbox` in the publish transaction, and `localnotify` ran its own delivery loop
  (wake channel, ticker, claim, expiry) on top of `internal/store/native_notify.go`. ADR 0025 kept
  this outbox off River.

Two hooks, an outbox table and a hand-written loop duplicate what River already provides.

## Decision

- **First publish is an in-transaction event.** `posts.Options.Events` (consumer-side
  `posts.Events.FirstPublishedTx(ctx, tx, FirstPublished{OwnerID, Post, Via})`) is called inside
  the write transaction that first publishes a post (Create, Update, SetStatus; never CreateTx or
  a republish). An error rolls the publish back. It may run again on a transaction retry.
- **Subscribers enqueue River jobs in the same transaction.** Jobs exist exactly when the publish
  commits. `app` adapts `posts.FirstPublished` to `notify.Post` and wires the mode's channel:
  deployed → `notify.Service.PostPublishedTx` (`push_deliver` per live device, not for `via`
  `web`); local → `notify.Native.PostPublishedTx` (`native_notice` for `via` `cli` or `mcp` while
  the installation owner's preference is on, read in the transaction).
- **Desktop notices live in `notify`.** `notify.Native` owns the preference
  (`native_publish_preferences`), the enqueue and the worker; the desktop is a consumer-side
  `notify.Desktop` that `localnotify` adapts from `desktopnotify`. `localnotify` keeps only the
  settings' permission request.
- **At most once.** A `native_notice` job has `MaxAttempts` 1 and expires 5 minutes after the
  publish. The worker cancels when the preference is off now or the notice expired, turns the
  preference off on a revoked permission, retries every 5 s while the desktop cannot answer, and
  shows the notice once; a failed show is not retried. Turning notices off no longer deletes
  queued notices: the worker drops them.
- **No broker.** Events are function calls inside the transaction; River is the only queue.
  `native_publish_outbox` is dropped (migration 0003 on both engines). This reverses ADR 0025's
  "native outbox stays".

## Consequences

- No notification is lost between a publish and its enqueue; a failing enqueue fails the publish.
- On Postgres the publish transaction also reads push subscriptions and sessions, so it can see
  more serialization retries; `store.Tx` retries them.
- One durable queue, one worker model and one shutdown order for every background effect.
