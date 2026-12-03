# Waiting on Them Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Track the replies clients owe the user: an ask in a sent client email becomes a "Waiting on <Name>: <what>" item that chases once after N working days and closes itself when the client replies.

**Architecture:** The promise worker's existing per-sentence model pass keeps its "question or request" verdicts as asks (`promise.DetectAllAsks`); the worker and the AI-off rules pass (Outlook follow-up flag) turn one ask per email into an `Item` with `MailKind = "awaiting"`, `Reply = false`. Core places these only in a new `View.Awaiting` / `myday.Day.Awaiting`; the scheduler gives them a single at-time "chase" alert; the watcher's `closing` closes them on a client reply and restarts the clock when the user writes again.

**Tech Stack:** Go 1.x, Wails v3 (bindings: `wails3 generate bindings -clean=true -ts -i`), vanilla TypeScript + vitest, SQLite.

**Spec:** `docs/superpowers/specs/2026-12-03-waiting-on-them-design.md` (and `2026-12-02-ai-first-promises-design.md` "As built").

## Global Constraints

- Promise detection must not change: `internal/promise` `TestFixtures`, all `promise` tests and all existing `mailwatch` tests stay green **without edits to existing test functions or fakes**. New tests go in new test files.
- `MailKind` value is exactly `"awaiting"` (`model.MailKindAwaiting`); `MailTo` holds the To addresses (meeting-prep reads both).
- Awaiting items: `Kind = reminder`, `Reply = false`, `Text = "Waiting on <First name>: <what>"`, `MailKey = <sent key> + "#awaiting"`, `CreatedAt` = sent time.
- Default chase: 2 working days (setting 1–10), on by default.
- Never log subjects, bodies, names or addresses. The worker line gains `asks N`.
- UI uses tokens only (`docs/superpowers/specs/2026-11-27-ui-design-guide.md`).
- Keep `myday.go` / `my-day.ts` / `alert.ts` edits small and away from gaps, the timeline and the sweep card (parallel sessions touch those).
- Awaiting items never count as owed: not in Waiting on you, the badge's owed count, the sweep, nudges, or `Status.Waiting`.

## Rulings (decisions the spec left open or that the code forced)

1. **`DetectAll` keeps its signature.** A new `DetectAllAsks(...) ([]Candidate, []Ask, error)` does the work; `DetectAll` returns its first and third results. This keeps every existing `DetectAll` test unchanged (hard guard).
2. **Filler asks:** dropped when the What or the sentence, lower-cased with "please " and trailing punctuation removed, is one of the spec's list, starts with "feel free" / "don't hesitate" / "do not hesitate", or matches `let (me|us) know if (you )?(have|need|there (is|are)) …(questions|anything|concerns|issues)`. The spec's "same as `filler()`" cannot apply (`filler()` reads first-person commitments only), so this list stands in for it.
3. **Chasing rides on promises.** Asks are found only by the promise pass and its queue, so chasing works only while "Watch my promises" is on; Settings shows the chase switch under the promise switch and disables it when promises are off. Closing awaiting items works whatever the switches.
4. **`ChaseOn` and `ChaseDays` are per-device** (like `PromisesOn`): only the computer reading Outlook creates the items. `ChaseOn` defaults to true (wire pointer, nil = true); `ChaseDays` 0 = 2.
5. **Names:** `OwedTo` is the full display name (from the existing `senderName` helper, as promises); `Text` uses its first word. Groups follow `OwedTo` like Waiting on you.
6. **Got it** reuses `Done` (core sets `ReplyOutcome = replied` for awaiting too). **No reply needed** reuses `DropReply` (now accepts awaiting). **Tomorrow / Chase tomorrow** is a new binding `ChaseTomorrow(id)`: it moves `DueAt` to tomorrow at the default time (the next day, then into working hours), so a new single at-time alert fires; a snooze would not move "chase now".
7. **No creation card.** Awaiting items are created silently; the only card is the chase alert at DueAt. A catch-up drops an ask whose chase time is more than a working day past.
8. **The clock restart** stores the user's latest write in `MailWroteSince`: when the latest sent time in the conversation is after `max(CreatedAt+1s, MailWroteSince)`, DueAt becomes `chaseAt(that time)` and MailWroteSince that time. A user's "Chase tomorrow" is never overridden by a later poll.
9. **Chase card when line:** "no reply in N days" (calendar days since the sent time or the restart, at least 1; "no reply yet" under a day), from `waitingSince`.
10. **Out-of-hours sends:** the chase time keeps the sent clock time on the Nth working day; if that falls outside working hours it moves to the start of the next working window.

## Review Focus

1. An email with both a promise and an ask: both items, independent keys (`#promise`, `#awaiting`); closing the promise (user writes again) must not close the ask, it restarts it. → Task 3 test `TestPromiseAndAskFromOneEmail`.
2. A client reply that arrives before the item exists (worker slow): received after CreatedAt (= sent time), so the first poll after creation closes it. → Task 3 test `TestReplyBeforeWorkerClosesOnNextPoll`.
3. An awaiting item in the same conversation as a reply-owed item must not be closed as a duplicate thread nor suppress the owed reply. → Task 3 test `TestAwaitingNotADuplicateThread`.
4. Snoozed/"Chase tomorrow" items keep their new DueAt across polls. → Task 3 test `TestChaseTomorrowSurvivesPoll`.
5. Got it / No reply needed from the list on an item another device already closed: no error toast resurrection (DropReply returns ErrReplyClosed as for replies). → Task 2 test `TestDropAwaiting`.

---

### Task 1: Asks from the model pass (`ai`, `promise`)

**Files:**
- Modify: `internal/promise/promise.go` (Verdict gains `Ask bool`), `internal/promise/own.go` (`Ask`, `DetectAllAsks`, `DetectAll` wrapper)
- Create: `internal/promise/asks.go` (`fillerAsk`), `internal/promise/asks_test.go`
- Modify: `internal/ai/prompts.go` (what line, `confirmOne`, `PromptVersion = 5`), new test in `internal/ai/asks_test.go`

**Interfaces:**
- Produces: `type Ask struct{ Sentence, What string }`; `func DetectAllAsks(ctx context.Context, conf Confirmer, subject, body string, sentOn time.Time, opt Options) ([]Candidate, []Ask, error)` — at most one Ask (the first confirmed, non-filler, in `OwnSentences` order); nil Confirmer → `Detect` result, no asks. `Verdict.Ask bool` (an ask verdict has `IsPromise == false`).

- [ ] **Step 1: Failing tests** in `asks_test.go` with a fake Confirmer answering per sentence:
  - `TestDetectAllAsksFirstAsk`: body "Could you confirm the go-live date? Please send the logs." with both ask verdicts (What "confirm the go-live date", "send the logs") → one Ask, What "confirm the go-live date".
  - `TestDetectAllAsksDropsFiller`: "Let me know if you have any questions." (What "let me know") and What "" → no asks; "Feel free to reach out." → none.
  - `TestDetectAllAsksWithPromise`: "I'll send the deck tomorrow. Can you confirm the venue?" → 1 candidate and 1 ask.
  - `TestDetectAllUnchangedByAsks`: `DetectAll` on the same input returns the same candidates as `DetectAllAsks`.
  - Ask with empty What but a real sentence: What = sentence clipped to 12 words.
- [ ] **Step 2:** `go test ./internal/promise/ -run Asks` fails (undefined).
- [ ] **Step 3:** implement per Ruling 1–2. Promise path code must be byte-for-byte the current logic.
- [ ] **Step 4:** ai test `TestConfirmQuestionIsAsk` with the existing fake engine pattern (see `prompts_test.go`): kind "question or request", what "confirm the date" → `Verdict{Ask: true, What: "confirm the date"}`; "my promise" verdict unchanged. Prompt `what` line becomes exactly the spec's text. Schema unchanged.
- [ ] **Step 5:** `go test ./internal/promise/ ./internal/ai/` all green (incl. `TestFixtures`), commit `feat(promise): keep the model's asks`.

### Task 2: The awaiting item (`model`, `settings`, `core`, `myday`)

**Files:**
- Modify: `internal/model/item.go` (`MailKindAwaiting = "awaiting"`), `internal/settings/mail.go` (+test), `internal/mailwatch/awaiting.go` (new: `AwaitingCapture` only), `internal/mailwatch/watcher.go` (`Items` interface), `internal/core/promise.go` or new `internal/core/awaiting.go`, `internal/core/core.go` (`doneThrough`), `internal/core/setters.go` (`DropReply`), `internal/core/mail.go` (`OpenMail`, `CloseMail`), `internal/core/view.go`, `internal/core/sync.go`, `internal/myday/myday.go`, `internal/myday/lines.go`, `internal/app/service.go` (`ChaseTomorrow`)
- Test: `internal/core/awaiting_test.go`, `internal/myday/awaiting_test.go`, `internal/settings/mail_test.go` (new test funcs only)

**Interfaces:**
- Produces:
  - `settings.Mail.ChaseOn bool` (json `chaseOn`, wire `*bool`, nil → true), `settings.Mail.ChaseDays int` (json `chaseDays`, 0 → 2, valid 1–10). `DefaultMail()` has ChaseOn true, ChaseDays 2.
  - `mailwatch.AwaitingCapture{Mail SentMail; To Recipient; ToAddrs []string; Sentence, What string; Due time.Time; Tag string}`, `func (a AwaitingCapture) Key() string` = `Mail.Key() + "#awaiting"`.
  - `mailwatch.Items` gains `CreateAwaiting(a AwaitingCapture) (model.Item, bool, error)` and `RestartAwaiting(id string, wrote, due time.Time) error`.
  - `core.View.Awaiting []PersonGroup` (`json:"awaiting"`, never nil, items in DueAt order within a group; groups by earliest DueAt).
  - `myday.Day.Awaiting []core.PersonGroup` (`json:"awaiting"`, never nil), `Counts.Awaiting int` (`json:"awaiting"`: chase time before end of today).
  - `(*Service).ChaseTomorrow(id string) error`; `(*Core).ChaseTomorrow(id string) (model.Item, error)`.
  - `core.OpenMail` returns open replies **and** open awaiting items; `CloseMail` closes either.

- [ ] **Step 1: Failing core tests** (`awaiting_test.go`):
  - `TestCreateAwaitingFields`: Text "Waiting on David: confirm the go-live date" for To `{Name: "David Roe"}`; OwedTo "David Roe"; Reply false; Kind reminder; MailKind "awaiting"; MailTo lower-cased deduped; CreatedAt = sent; Tags = [Tag] or ["inbox"]; DueAt = capture Due. Address without a name uses `senderName` (e.g. "david@x.com" → whatever `senderName` gives, first word).
  - `TestCreateAwaitingDedup`: second call → created false; also after the item was closed.
  - `TestViewAwaitingOnly`: an awaiting item due yesterday is in `View.Awaiting`, not Upcoming, Tags or Waiting.
  - `TestAwaitingNotOwed`: `SnoozeRepliesUntil` skips it; `scheduler.Plan` with sweep on and only an awaiting item yields no sweep alert.
  - `TestGotItAndDropAwaiting` / `TestDropAwaiting`: `Done` → done, ReplyOutcome replied; `DropReply` → done, dropped; DropReply on a closed one → `ErrReplyClosed`.
  - `TestRestartAwaiting`: sets DueAt and MailWroteSince; ignored when wrote is not after the current MailWroteSince or the item is closed.
  - `TestChaseTomorrow`: Wed 15:00 now, DefaultTime 09:00 → DueAt Thu 09:00; Fri → Mon 09:00 (next working day).
  - `TestRemoteAwaitingValidity`: `validRemoteItem` rejects awaiting with nil DueAt or Reply true; accepts the created item.
- [ ] **Step 2: myday tests:** awaiting item appears only in `Day.Awaiting`, never in Due/Waiting/Counts.Due/Promises; `Counts.Awaiting` counts only chase time before tomorrow midnight; `Lines` gains `waiting on David since Mon: confirm the go-live date` (match the existing lines' case/style) for awaiting items with chase time today or earlier, where "since" is the sent weekday (`Mon 2 Jan` style only if older than 6 days).
- [ ] **Step 3: settings test:** missing `chaseOn` in stored JSON → true; ChaseDays 11 → Validate error; round-trip keeps false.
- [ ] **Step 4:** run, see failures; implement. In `buildView` and `myday.Build`, check `it.MailKind == model.MailKindAwaiting` **before** the existing branches. `openAwaiting(it) = it.MailKind == awaiting && Status open && ReplyOutcome == ""`.
- [ ] **Step 5:** `go test ./internal/core/ ./internal/myday/ ./internal/settings/ ./internal/mailwatch/` green (mailwatch compiles with the bigger interface: core implements it). Commit `feat(core): awaiting items`.

### Task 3: Finding and closing asks (`mailwatch`, `outlook`)

**Files:**
- Modify: `internal/mailwatch/promises.go` (`SentMail.Flagged bool`; AI-off path), `internal/mailwatch/queue.go` (worker uses `DetectAllAsks`, creates awaiting, `asks N` in log), `internal/mailwatch/awaiting.go` (`chaseAt`, `awaitingFrom`, closing helpers), `internal/mailwatch/watcher.go` (`closing`, threads skip, `r.open` excludes awaiting, `sentAt`), `internal/mailwatch/outlook/outlook_windows.go` (`sentCols` + `propFlagStatus`, `Flagged: flag == 2`)
- Test: `internal/mailwatch/awaiting_test.go` (new, own `askAI` fake implementing `mailwatch.AI`; may add helpers but never edit existing test code)

**Interfaces:**
- Consumes: Task 1 `DetectAllAsks`, `Ask`; Task 2 `AwaitingCapture`, `Items.CreateAwaiting`, `Items.RestartAwaiting`, `settings.Mail.ChaseOn/ChaseDays`.
- Produces: `func chaseAt(sent time.Time, days int, hours WorkHours) time.Time` (Ruling 10); `func (j PromiseJob) awaiting(asks []promise.Ask, hours WorkHours, days int, now time.Time) (AwaitingCapture, bool)` — model ask first, else `Mail.Flagged` → What = subject without leading `RE:`/`FW:`/`FWD:` (repeated, case-insensitive); catch-up drop per Ruling 7.

- [ ] **Step 1: Failing tests:**
  - `TestChaseAtWorkingDays`: Wed 15:00 +2 → Fri 15:00; Fri 15:00 +2 → Tue 15:00; Wed 20:00 (after hours, 9–17:30 default) +2 → Mon 09:00 (start of next window after Fri 20:00).
  - `TestAskCreatesAwaiting`: AI on, ask verdict, sent Wed 14:00 to ana@client-a.com → after poll + `RunPromiseQueue`, one awaiting item, DueAt Fri 14:00, Text "Waiting on Ana: …"; log line contains `asks 1` (capture `log` output as the existing tests do).
  - `TestFlaggedSentAIOff`: AI off, flagged sent email "RE: Go-live date" with no promise → one awaiting item, What "Go-live date". Unflagged → none.
  - `TestFlaggedSentAIOnNoAsk`: model gives no ask, email flagged → awaiting from subject.
  - `TestChaseOffCreatesNone`.
  - `TestClientReplyClosesAwaiting`: Inbox row in the conversation from ana@client-a.com received after CreatedAt → done, replied, `OnClosed` called. A reply from a colleague (mycompany.test) does not close it; with `MailTo` empty any non-company sender does.
  - `TestOwnEmailRestartsClock`: `sent[conv]` later than CreatedAt → DueAt = chaseAt(that time), item still open; a second poll with no new email leaves DueAt as it is.
  - Review Focus tests 1–4 (names above).
- [ ] **Step 2:** run, see failures.
- [ ] **Step 3: implement.**
  - Worker: `cands, asks, err = promise.DetectAllAsks(...)`; the rules fallbacks give no model asks (flag only). In `finish`, create the awaiting item before `MarkSentSeen` (same crash rule), only when `st.Mail.ChaseOn`. Count `asks` (created awaiting items) in the worker log line.
  - Over-cap `enqueue` and AI-off `promiseIn` path: flag only.
  - `closing`: for `MailKind == awaiting`, never fall through to the reply logic; needs the poll's Inbox rows by conversation (build `byConv map[string][]Header` once in `pass`) and `cfg` for `company()`. Restart via `Items.RestartAwaiting` uses `sentAt(conv)` (the `sent` map). Skip awaiting in the `threads` loop and in `r.open`/`unmapped`.
  - Outlook: add `propFlagStatus` to `sentCols` (index 6 → shift ConversationID binary read accordingly; check `binaryString(row, n)` uses the column index).
- [ ] **Step 4:** `go test ./internal/mailwatch/... ./internal/promise/...` green, `go vet ./internal/...`. Commit `feat(mailwatch): find and close replies clients owe`.

### Task 4: The chase alert (`scheduler`, `app`, `alert.ts`)

**Files:**
- Modify: `internal/scheduler/plan.go` (`KindChase = "chase"`; awaiting items: no lead alerts, at-time alert Kind chase, Text `"Chase " + strings.TrimPrefix(it.Text, "Waiting on ")`, WaitingSince = MailWroteSince if set else CreatedAt; snooze alert of an awaiting item is a chase card too), `internal/app/alerts.go` (comment on Kind), `frontend/src/alert.ts`, `frontend/src/waiting.ts` (`noReplyLabel`)
- Test: `internal/scheduler/chase_test.go`, `frontend/src/waiting.test.ts` (append new `describe`), `frontend/src/alert.test.ts` (append new `describe`)

**Interfaces:**
- Consumes: Task 2 `ChaseTomorrow` binding, existing `Done`, the existing open-in-Outlook binding used by reply cards.
- Produces: `noReplyLabel(since: Date, now: Date): string` ("no reply yet" < 24 h, "no reply in 1 day", "no reply in N days" by calendar date).

- [ ] **Step 1: Failing tests:** `TestChaseOneAlert` (item with LeadTimes nil and Rules.Leads {1h,10m}: exactly one candidate key `<id>|<due>|0`, Kind chase, after DueAt passes and is marked notified nothing more fires for a day — no nudges); vitest: chase card shows the text, "no reply in 2 days", three buttons "Open in Outlook", "Got it", "Tomorrow" calling the right bindings (mock as the existing alert tests do).
- [ ] **Step 2:** run, see failures; implement in the smallest branch in `alert.ts` (a `kind === "chase"` case next to the nudge card; no edits to the sweep or heads-up code).
- [ ] **Step 3:** `go test ./internal/scheduler/ ./internal/app/`, `npx vitest run src/alert.test.ts src/waiting.test.ts`, regenerate bindings. Commit `feat(alerts): one chase card per awaiting item`.

### Task 5: Waiting on them in the List, My day and Settings (frontend)

**Files:**
- Modify: `frontend/src/list.ts` (section key `"awaiting"` below Waiting on you in List; `"myday-awaiting"` under My day's Waiting group; due column label; row menu), `frontend/src/waiting.ts` (`chaseLabel(due: Date, now: Date): {text: string, now: boolean}`), `frontend/src/my-day.ts` (types/count only if needed), `frontend/src/email-settings.ts` (switch + days field under the promise switch), `frontend/src/style.css` (only if a new class is unavoidable; tokens only)
- Test: `frontend/src/list-awaiting.test.ts` (new), `frontend/src/email-settings.test.ts` (append), `frontend/src/waiting.test.ts` (append)

**Interfaces:**
- Consumes: `View.awaiting`, `MyDay.awaiting`, `Counts.awaiting`, settings `mail.chaseOn`/`mail.chaseDays`, bindings `Done`, `DropReply`, `ChaseTomorrow`, the open-in-Outlook binding.
- Produces: `chaseLabel` — before due: `chase Thu` (weekday short; "chase today HH:MM"? no: `chase today` when same day), after due: `chase now` with `now: true` (row label gets the accent class the list already uses for overdue/accent labels).

- [ ] **Step 1: Failing tests:** section title `Waiting on them (2)` renders below Waiting on you, grouped by person subheadings; row with due in the past shows "chase now" with the accent class, future shows "chase Thu"; menu has exactly Got it / No reply needed / Chase tomorrow / Open in Outlook and each calls its binding with the id; My day shows the awaiting section only when non-empty; Settings: switch checked by default, disabled when promises off, days input 1–10 saves `chaseDays`.
- [ ] **Step 2:** run, see failures; implement following the Waiting on you code paths (`buildSections`, `buildDaySections`, `menuItems`). Awaiting ids are excluded from other sections the same way `waitingIds` are.
- [ ] **Step 3:** `npx tsc --noEmit -p .` and `npx vitest run` green. Commit `feat(list): Waiting on them section`.

### Task 6: Docs, checklist, full verification

**Files:**
- Modify: `docs/manual-test-checklist.md` (WT1–WT3 as in the spec), the spec's new "As built" section listing Rulings 1–10, `README`/user docs if they list sections.

- [ ] **Step 1:** write WT1 (ask a client a question → item "Waiting on <Name>" with chase time), WT2 (their reply closes it within a poll), WT3 (AI off, flag a sent client email → item from the subject).
- [ ] **Step 2:** `wails3 build`, `go build ./... && go vet ./... && go test ./...`, in `frontend/`: `npx tsc --noEmit -p .`, `npx vitest run`. All green.
- [ ] **Step 3:** commit `docs: waiting on them as built`.
