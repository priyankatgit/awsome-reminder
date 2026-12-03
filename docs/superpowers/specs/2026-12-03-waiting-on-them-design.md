# Waiting on them: replies clients owe you

Status: decided by Claude on the user's instruction ("you can take best decision"), 2026-12-03.

## Why

The app already tracks two directions of client email. "Waiting on you" covers client emails the user hasn't answered. Promises cover what the user said they would do. The third direction is missing: **the user asked a client something and the client never answered.** Today that lives in the user's head until a project slips. The user picked "tracking replies clients owe you" as one of three next-level improvements.

## Goals

- When the user sends a client an email that asks them something ("Could you confirm the go-live date?"), and that person hasn't replied in the conversation within **2 working days**, the user is reminded once to chase it.
- These live in a new **Waiting on them** section, grouped by person, in the List and in My day. Each one reads `Waiting on David: confirm the go-live date`.
- Each closes on its own when the client replies in the conversation. The user can also close it themselves:
  - **Got it**: done;
  - **No reply needed**: dropped.
- Works with AI on (the model spots asks), and partly with AI off (an Outlook follow-up flag on a sent email).

## Non-goals

- Reading the client's reply to judge whether it actually answers the question. Any reply from them in the conversation counts.
- Chasing internal colleagues. Only client recipients count, by the same rule as promises (`isClientRecipient`).
- Drafting the chase email.

## Anti-goals

- **Noise.** One item per sent email at most, even when it asks three things. No item for polite asks that expect nothing ("Let me know if you have questions", "Feel free to reach out"); a real ask such as "Could you confirm the date?" does count. Only one alert per item.
- Counting these as replies the user owes. They never appear under "Waiting on you", in the tray badge's owed count, or in the end-of-day sweep of owed replies.
- Slowing the Outlook poll. Asks are found by the existing promise worker, outside the poll, in the same model pass. No extra model call per sentence.

## Approaches considered

1. **Same model pass as promises (chosen).** The model already classifies every sentence the user wrote, and "question or request" is already one of its kinds. Today it is thrown away. Keeping it costs no extra model time.
2. **A separate "does this email expect a reply?" prompt per email.** It would be one call per email, but it adds 12 s per email to the single-slot model, and the per-sentence result already holds the answer.
3. **Rules only ("?" at the end of a sentence).** Fast, but "?" catches rhetorical questions and misses "Please send the logs." Used only as the AI-off fallback through the Outlook flag, not "?".

## Design

### Detection

- `promise.Verdict` gains `Ask bool`. `ai.confirmOne` returns `Verdict{Ask: true, What: …}` when the kind is "question or request". The prompt's `what` line becomes:

  > what: for "my promise", the promised action as a short command of at most 12 words; for "question or request", what the recipient is asked to do, as a short command of at most 12 words, such as "confirm the go-live date"; otherwise empty.

  The schema is unchanged.
- **Filler asks are dropped after the model.** An ask is dropped when its What, lower-cased, is empty or one of: "let me know", "let us know", "let me know if you have questions", "reach out", "get back to me", "feel free to reach out". The same goes for a sentence that `promise` already treats as filler (`filler()`), such as "Let me know if you need anything else."
- `promise.DetectAll` returns asks as well: `DetectAll(...) (cands []Candidate, asks []Ask, err error)`, where `Ask{Sentence, What string}`. It keeps the first confirmed ask in written order. **Promise behaviour must not change.** The existing promise tests are the guard, and `TestFixtures` stays green.
- **Outlook follow-up flag (AI on or off):** the Sent Items table read gains `FlagStatus` (cheap column). A sent email to a client that is flagged (`olFlagMarked`, 2) and has no ask from the model becomes an ask with What = the subject without "RE:/FW:" prefixes. With AI off, this is the only source.

### The item

- A "waiting" item is an `Item` with:
  - `MailKind = "awaiting"` (new constant `model.MailKindAwaiting`);
  - `Kind = reminder`, `Reply = false`, `Text = "Waiting on <First name>: <what>"`;
  - `MailKey = <sent email key> + "#awaiting"`, plus MailEntryID, MailConversation, `MailTo` (the To addresses), MailFoundBy;
  - Tags = the mapped project, as for promises;
  - `DueAt` = the **chase time**: the sent time plus `Chase` working days (default 2), at the same clock time, moved into working hours with the existing `WorkHours` helpers.
- `core.CreateAwaiting(PromiseCapture-like input)` de-duplicates by MailKey, like `CreatePromise`.
- **Where it shows:**
  - Not in Today, Upcoming, the tag sections or Waiting on you.
  - `core.View` gains `Awaiting []PersonGroup` (`json:"awaiting"`, never null), grouped by first name like `Waiting`, in DueAt order.
  - `myday.Day` gains `Awaiting []core.PersonGroup` and `Counts.Awaiting` (items whose chase time is before the end of today).
  - The morning brief's day lines gain "Waiting on David since Mon: confirm the go-live date" for items due to chase today.
- **The one reminder:** at DueAt the scheduler shows a normal alert card worded `Chase David: confirm the go-live date`, with the when line `no reply in 2 days`. Its buttons are:
  - **Open in Outlook** (the sent email, the existing mail open action);
  - **Got it** (done, ReplyReplied);
  - **Tomorrow** (snooze to tomorrow's default time).

  There are no repeat nudges. Unanswered, it stays in the section, marked overdue.
- **The list section:** `WAITING ON THEM (n)` goes below "Waiting on you", same person grouping and row. The due column reads "chase Thu" before the chase time and "chase now" (accent) after it. The row's menu holds:
  - Got it;
  - No reply needed (ReplyDropped);
  - Chase tomorrow;
  - Open in Outlook.

  My day shows the same section under its Waiting group, only when non-empty.

### Closing (`internal/mailwatch/watcher.go`, `closing`)

For an open awaiting item, each poll:

- **Replied:** an Inbox row in the item's conversation, received after the item's CreatedAt, from an address in `MailTo` (or from any non-company sender when the address is unknown). The item becomes done with ReplyReplied and no card.
- **The user wrote again** in the conversation (`sentAfter`): the item stays open and its DueAt moves to that email's sent time plus Chase working days. The user nudged them, so the clock restarts. This needs the sent time, so `sentAfter` gets a sibling that returns the latest sent time in a conversation.
- Found on another computer: closing works from any computer whose Inbox holds the reply, because the conversation ID is synced.

### Settings and sync

- Settings › Email gains "Chase replies clients owe you" (on by default) and "after [2] working days" (1–10). Off: no new awaiting items. Existing items stay until closed.
- `validRemoteItem` accepts `MailKind == "awaiting"` with a DueAt and no Reply.

### Logging

The worker line gains `asks N`. No subjects or text are logged.

## Testing

- `ai`: a "question or request" verdict returns Ask with What, and a promise verdict is unchanged. Covered with the fake engine.
- `promise`:
  - `DetectAll` returns the first ask, drops filler asks, and returns asks and promises from the same email;
  - fixtures unchanged.
- `mailwatch`:
  - The worker creates one awaiting item for an ask email, with DueAt 2 working days later, inside working hours (a Friday send chases on Tuesday).
  - A flagged sent email with AI off creates one.
  - A reply from the client in the conversation closes it.
  - The user's own later email restarts the clock.
  - Turning the setting off creates none.
- `core`:
  - View and My day place awaiting items only in Awaiting;
  - the pending owed count and the sweep ignore them;
  - CreateAwaiting de-duplicates.
- `scheduler`: one alert at DueAt and no nudges.
- Frontend (vitest):
  - the section renders grouped by person;
  - "chase now" appears after DueAt;
  - the menu actions call the right bindings;
  - My day shows the section only when non-empty.
- Manual: add WT1–WT3 to `docs/manual-test-checklist.md`:
  - ask a client a question and see the item;
  - their reply closes it;
  - a flagged sent email with AI off.

## Left to the builder

- Name formatting for an address without a display name, reusing the promise "Promised <Name>" helper.
- Whether "No reply needed" and "Got it" reuse the existing reply-outcome bindings or get new ones.

## As built

Built on `claude/waiting-on-them-d94478` from the plan [2026-12-03-waiting-on-them](../plans/2026-12-03-waiting-on-them.md). These are the points where what shipped differs from, or fills in, the design above:

- **`DetectAll` keeps its signature.** `promise.DetectAllAsks` returns the candidates, at most one ask, and the error. `DetectAll` wraps it, so promise detection and its tests did not change. `PromptVersion` is 5.
- **Filler asks:** `filler()` reads only first-person commitments, so it can't apply to asks. Instead, an ask is dropped when its What or its sentence (lower-cased, without "please " and trailing punctuation) is one of the listed phrases, starts with "feel free", "don't hesitate" or "do not hesitate", or reads "let me/us know if you have/need … questions/anything/concerns/issues".
- **Chasing rides on promises.** Asks are found only by the promise pass and its queue, so new items need both "Watch my promises" and "Chase replies clients owe you". In Settings the chase controls sit inside the promise fields. Closing runs on every poll, so it stops when all three email switches are off.
- **Per-device settings.** `chaseOn` (missing reads as on) and `chaseDays` (1–10, default 2) are per device, like `promisesOn`. Only the computer reading Outlook creates the items. The days control is a select, like the promise days.
- **Names.** `OwedTo` is the full display name, and groups follow it as in Waiting on you. The text uses the first name, read from the display name as meeting prep reads it, so "Roe, David" gives David. With no display name it comes from the address, so "sam.lee@…" gives Sam. Meeting prep matches these items by the client who was asked, not by colleagues who were also on the To line.
- **Actions.** Got it is `Done` (outcome replied). No reply needed is `DropReply`, which now accepts these items. Tomorrow and Chase tomorrow use a new `ChaseTomorrow`, which moves the chase time to tomorrow's default time (the next working day), so a later poll never undoes it and "chase now" goes away.
- **Creation is silent.** The only card is the chase card. A catch-up drops an ask whose chase time is more than a working day past. A flagged email whose subject is empty (or only "RE:") makes no item.
- **Clock restart.** The user's latest email in the conversation is stored in `MailWroteSince`. The clock restarts only when a newer one appears: the chase time becomes that email's time plus the chase days, and a new single card follows.
- **One item per conversation.** A follow-up ask in the same conversation ("Just following up, could you confirm…") restarts the open item's clock. It does not add a second item. Once the item is closed, a new ask in the conversation makes a new one.
- **Out-of-hours sends.** The chase time keeps the sent clock time on the Nth working day. If that time is outside working hours, it moves to the start of the next working window.
- **The chase card.** Its when line reads "no reply in N days", counted in calendar days from the sent email (or the restart), and "no reply yet" under a day. It has no snooze row.
- **Colleagues don't close it.** A reply from the user's colleagues on the To line (a company address) does not close the item. Only a reply from the client, or from another To address outside the company, does.
- **Not owed.** These items stay out of the tray badge (`PendingCount`), the sweep, nudges and the watcher's waiting count. The Markdown export lists them under "Waiting on them". My day's header adds "· n to chase".
- **Worker log.** The line reads `decided N, created M, left K, asks A, …ms`. `asks` comes after `left` because an existing test pins the line's start.
- **Known limits.** An email the user already followed up in its conversation before the poll read it gets no item, as with promises. A client reply moved out of the Inbox before a poll sees it does not close the item. The user closes it with Got it.
- **Rollout.** A computer still on an older build shows synced awaiting items as plain reminders (in Today and Upcoming, with lead alerts, in the badge) until it updates. Phone push sends the chase as a plain reminder.
