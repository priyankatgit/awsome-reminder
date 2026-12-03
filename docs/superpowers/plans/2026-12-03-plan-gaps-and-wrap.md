# Plan tasks into free time, and the end-of-day wrap: Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Let the user drop open tasks into My day's free gaps (Plan popover, drag, `P`), draw planned tasks on the timeline, show gaps on quiet days, and replace the end-of-day sweep with a wrap card that can move today's leftovers to tomorrow.

**Architecture:** `internal/myday` computes gaps (now-aware, `Past` flag, planned tasks count as busy), the planned blocks and the plannable/suggested tasks. `internal/core` gets `PlanAt`, `RestoreTimes` (Undo), `MoveToTomorrow`, `DoneSince` and `WrapUp`. The scheduler's sweep becomes the wrap (same key, new condition); the app fills `AlertCard.Wrap`. The frontend draws planned blocks and Plan buttons in `my-day.ts`, a small popover in `plan-popover.ts`, wires `P`/drag/Undo toasts in `list.ts`, and renders the wrap card in `alert.ts`.

**Tech Stack:** Go 1.x, Wails v3 (bindings: `wails3 generate bindings -clean=true -ts -i`), vanilla TypeScript + vitest (jsdom), SQLite.

**Spec:** `docs/superpowers/specs/2026-12-03-plan-gaps-and-wrap-design.md` (approved, binding). UI rules: `docs/superpowers/specs/2026-11-27-ui-design-guide.md`.

## Global Constraints

- A planned task takes a fixed 30-minute slot. No new item field, no schema or sync change.
- Gaps are at least 30 minutes; "now" is rounded **up** to the next 15 minutes.
- Suggestions: at most 5, same list for every gap.
- Notes, replies (`Reply`), promises and "waiting on them" items (any `MailKind != ""`) are never suggested, never planned blocks, never wrap leftovers, never moved.
- Wrap key stays `sweep|YYYY-MM-DD`; the setting key stays `EndOfDaySweep`; `scheduler.KindSweep` stays `"sweep"`.
- Copy (exact): `Free 11:00–12:30`, `Plan`, `Planned 11:00 · Undo` (toast text `Planned 11:00`, action `Undo`), `No free time left today`, `Due Fri 17:00 — kept`, `Wrap up the day`, `Done today: 6`, `Still waiting on you: Priya, Sam`, `Move to tomorrow`, `Moved 4 to tomorrow` + `Undo`, `Open My day`, `Open list`, `End-of-day wrap`.
- Tokens only in CSS (no raw colours/sizes); black glossy theme per the UI guide.
- Never log item text, people or meeting subjects.
- Other sessions edit `alert.ts` (heads-up card), `myday.Meeting`, `core/prep.go`, and add `Awaiting` fields to `core.View`/`myday.Day` plus a `MailKind "awaiting"`. Touch only the parts named here; add fields at the end of structs.

## Rulings (decided by the builder; the spec left these open or did not match the code)

1. **IDs are strings.** Items are ULIDs, so `Gap.Fits` is `[]string`, not `[]int64`; `WrapLine.ID` is `string`.
2. **How a plan is stored (no re-anchoring, deadlines kept).** `PlanAt` changes only `DueAt`/`SnoozeUntil`/`Kind`, never `RRule`:
   - no due time → `DueAt = at`, Kind reminder;
   - one-off due at or before `at` (overdue or earlier) → `DueAt = at`, snooze cleared;
   - due later **today** → `SnoozeUntil = at`: the alert fires at `at`, the effective time becomes `at`, and the deadline stays (spec anti-goal);
   - due later on **another day** → `ErrLaterDeadline`, nothing changes;
   - **recurring** due at or before `at` → `SnoozeUntil = at` (the existing per-occurrence postponement: the series anchor and clock are untouched).
   Undo restores the old `DueAt`, `SnoozeUntil` and Kind through `RestoreTimes` (not `SetDue`, which clears snoozes and re-anchors weekly rules).
3. **Plan time.** An item's plan time is `SnoozeUntil` when it is set and falls today, else `DueAt`. Planned blocks are open plannable items whose plan time is today inside `[workStart, workEnd)`. A plain snooze into working hours therefore also shows as a block; that is what it is (the reminder returns then).
4. **Suggestion categories.** (1) overdue: effective time before now, oldest first; (2) "due today with no time": due later today but holding no slot (plan time outside working hours, e.g. "tonight"), earliest first; (3) undated todos with priority, high → low, then oldest; (4) other undated todos, oldest first. Items snoozed into the future (`SnoozeUntil > now`) are already planned and not suggested.
5. **Day carries the tasks.** `Day.Plannable []model.Item` holds every open plannable task (suggestions first in order, then the rest oldest first) so the popover's search and the frontend can show text, tag and due chip for `Fits` IDs.
6. **`Day.Planned` is `[]PlannedTask{Item, Start}`** (JSON `item`, `start`), not `[]model.Item`, so the frontend never re-derives the plan time. Tasks done today whose DueAt was today in working hours are included with `Item.Status == "done"` (struck through); they do not block time.
7. **Gaps.** Raw gaps are computed over the working hours minus meetings minus open planned blocks. A gap that ends at or before now-rounded is returned with `Past: true`. A gap that straddles now starts at now-rounded; if that leaves under 30 minutes it is returned whole and `Past: true`. On a non-working day with no timed meetings there are no gaps (as before).
8. **Timeline bounds without meetings** are the working hours rounded out to whole hours (09:00–18:00 with the defaults, as today).
9. **Wrap leftovers** (`Wrap.Left`) are open plannable tasks with an effective time before the end of today (older overdue ones included), oldest effective time first, at most 5, `LeftMore` the rest. **The wrap fires** (not silent) when an open reply was saved before the wrap time **or** some open plannable task has an effective time today at or before now. Otherwise the key is covered silently. With the wrap on, the scheduler always wakes for today's wrap time.
10. **Tomorrow line** is built in the app (core cannot import myday): the next working day is `Rules.NextWorkDay(now, DefaultTime)`; its label is `Tomorrow` when it is tomorrow, else the weekday (`Monday`). With a first timed meeting: `Tomorrow starts 09:30 with Standup`; else with tasks due that day: `Tomorrow: 3 tasks due` (`1 task due`); else no line. Calendar off or failing → count only.
11. **Move to tomorrow** targets the next working day at the item's clock time (in its zone), or the default time for undated todos. A **recurring** leftover skips to its next occurrence after today instead (it is not marked done; the rule is untouched). Snoozes are cleared. Items that are no longer leftovers (closed, replies, notes, MailKind set) are skipped. Replies are untouched.
12. **The wrap card in the alert window keeps its own Undo.** Move to tomorrow does not drop the wrap card; the card switches to `Moved 4 to tomorrow` with **Undo** and dismisses itself after the toast time (6 s) or on ×. Undo calls `RestoreTimes` and dismisses the card. The moved items' own alert cards are dropped.
13. **The old Tomorrow button** (snooze every reply) leaves the card: the spec lists only Move to tomorrow, Open My day and Open list. `SnoozeReplies` stays as a binding (unused by the card) to keep the API stable.
14. **The wrap is shown only when it says something:** an `AlertCard` of kind sweep whose `Wrap` has no leftovers and no people is stale (not shown), as the brief already does.
15. **Phone push** for the sweep stays replies-only (unchanged `upcoming.go`); the wrap is a desktop card.
16. **`ErrLaterDeadline` is checked in the frontend first** (it knows the item's due), so the toast can say `Due Fri 17:00 — kept`; the Go error (`"Due later — kept"`) is the safety net.
17. **Drag** uses HTML5 drag events on My day's Due rows (`draggable="true"`, data `text/x-item-id`); drop targets are non-past gaps. Over a gap longer than an hour the drop time is the 15-minute mark under the pointer, clamped so the 30-minute slot fits in the gap.
18. **`P` with no row selected** does nothing; with a selected row that is not plannable (reply, note) it shows `Replies can't be planned`.

## Review Focus

1. **Planning just before the end of the day** (now 17:10, working end 17:30): no plannable gap is left → `P` says `No free time left today`; the gap is drawn as past, no Plan button. Test in Task 1 (`TestGapStraddlingNowTooShortIsPast`) and Task 6 (`P with no gap left`).
2. **Planning a task due later today into an earlier gap** keeps the deadline (snooze, not DueAt). Test in Task 2 (`TestPlanAtDueLaterTodayKeepsDeadline`).
3. **A recurring daily task's clock never changes** after PlanAt or MoveToTomorrow. Tests in Task 2 (`TestPlanAtRecurringKeepsRule`, `TestMoveToTomorrowRecurringSkipsToNext`).
4. **Friday wrap** moves to Monday and the line says `Monday …`. Tests in Task 2 (`TestMoveToTomorrowSkipsWeekend`) and Task 4 (`TestWrapTomorrowLine`).
5. **Awaiting / promise items** (`MailKind != ""`) with a DueAt today never block time, never get suggested, never become leftovers. Tests in Task 1 (`TestPlannableExcludesMailKinds`) and Task 2 (`TestWrapUpExcludesMailKinds`).

---

### Task 1: My day gaps, planned blocks and suggestions

**Files:**
- Modify: `internal/myday/myday.go`
- Test: `internal/myday/myday_test.go`

**Interfaces:**
- Produces:
  - `type Gap struct { Start, End time.Time; Past bool \`json:"past"\`; Fits []string \`json:"fits"\` }` (Fits never nil).
  - `type PlannedTask struct { Item model.Item \`json:"item"\`; Start time.Time \`json:"start"\` }`.
  - `Day` gains (at the end) `Planned []PlannedTask \`json:"planned"\``, `Plannable []model.Item \`json:"plannable"\`` (never nil).
  - `Input` gains `Done []model.Item` (items done today; may be nil).
  - `const Slot = 30 * time.Minute`.
  - `func Plannable(it model.Item) bool` — open, Kind != note, !Reply, MailKind == "".
  - `func PlanTime(it model.Item, midnight, tomorrow time.Time) (time.Time, bool)` — ruling 3; false when the item has no due and no snooze today.
  - `func Suggest(open []model.Item, now time.Time, workStart, workEnd time.Time) []model.Item` — ruling 4, cap 5.
  - `func RoundUp15(t time.Time) time.Time`.

- [ ] **Step 1: Update existing tests and write the failing ones.** `now` is 10:12 (Monday), working hours 09:00–17:30.
  - `TestGaps`: gaps `09:00-10:00`(past) `12:00-13:00` `16:00-17:30`; assert `Past` = `[true,false,false]`.
  - `TestGapsEdges`: "no meetings" now yields `["10:15-17:30"]` (rename case to "no meetings: rest of the day").
  - `TestGapsNoMeetingsNonWorkDay`: Saturday, no meetings → no gaps.
  - `TestGapStraddlingNowTooShortIsPast`: now 17:10, no meetings → one gap `09:00-17:30` with `Past: true`.
  - `TestPlannedTasksShrinkGaps`: open task due 14:00 today → gaps `10:15-14:00`, `14:30-17:30`; `Planned` = that task with Start 14:00.
  - `TestPromisesDoNotBlockTime`: reply with due 14:00 and an item with `MailKind: "promise"` due 15:00 → gap `10:15-17:30`, `Planned` empty.
  - `TestPlannedDoneTodayIsDrawnNotBusy`: `Input.Done` holds a task due 11:00 today, Status done → in `Planned`, gap still `10:15-17:30`.
  - `TestPlannedUsesSnoozeToday`: task due 16:00 with SnoozeUntil 11:00 → Planned Start 11:00, gaps `10:15-11:00`(45m) and `11:30-17:30`.
  - `TestSuggestOrderAndCap`: items: overdue 08:00 ("o1"), overdue 09:30 ("o2"), due today 20:00 ("tonight"), due 15:00 ("slot" — holds a slot, not suggested), todo priority low ("low"), todo priority high ("high"), todo plain older ("old"), todo plain newer ("new"), a note, a reply → `Suggest` IDs `["o1","o2","tonight","high","low"]`; every gap's `Fits` equals that list.
  - `TestSuggestSkipsSnoozedAhead`: overdue task with SnoozeUntil 11:00 → not suggested.
  - `TestPlannableExcludesMailKinds`: item with `MailKind: "awaiting"` and DueAt 14:00 → not in Planned, not in Plannable, not in Fits.
  - `TestPlannableOrder`: `Plannable` starts with the suggestions in order, then the rest oldest first (include a task due Friday).
  - `TestBuildEmptyIsNeverNil` also checks `Planned`, `Plannable` non-nil.
- [ ] **Step 2:** `go test ./internal/myday/` — expect failures (missing fields).
- [ ] **Step 3: Implement.** `gaps(busy []span, start, end)` takes meetings and open planned blocks as busy spans sorted by start; then apply the now-rounded rule (ruling 7). `bounds` without meetings: `floorHour(workStart)`–`ceilHour(workEnd)`. Gaps on working days always; on non-working days only with timed meetings. Fill `Fits` from `Suggest` IDs on every gap. Update the `Day.Gaps`/`DayStart` doc comments.
- [ ] **Step 4:** `go test ./internal/myday/ && go vet ./internal/myday/` — PASS.
- [ ] **Step 5: Commit** `feat(myday): gaps on quiet days, planned blocks and plan suggestions`.

### Task 2: Core planning, move to tomorrow and the wrap

**Files:**
- Create: `internal/core/plan.go`, `internal/core/plan_test.go`
- (Read only: `internal/core/core.go` `mutate`, `write`, `save`, `changed`, `settings`; `internal/core/sync.go` `SchedulerRules`.)

**Interfaces:**
- Produces:
  - `var ErrNotPlannable = errors.New("Replies can't be planned")`, `var ErrLaterDeadline = errors.New("Due later — kept")`.
  - `type Times struct { ID string \`json:"id"\`; DueAt *time.Time \`json:"dueAt"\`; SnoozeUntil *time.Time \`json:"snoozeUntil"\` }` — an item's times before a change.
  - `func (c *Core) PlanAt(id string, at time.Time) (Times, error)` — ruling 2; returns the times before; `ErrNotATask` for notes and done/deleted items; `ErrNotPlannable` for replies and `MailKind != ""`.
  - `func (c *Core) RestoreTimes(ts []Times) error` — sets each item's DueAt, SnoozeUntil and `Kind = kindFor(DueAt)` exactly; one write, one notify; missing items skipped.
  - `func (c *Core) MoveToTomorrow(ids []string) ([]Times, error)` — ruling 11; returns the times before for the items it moved; one write under opMu, one notify if any moved. Uses `SchedulerRules(settings, c.loc).NextWorkDay(now, s.DefaultTime)` for the target day; error `ErrNoWorkDays = errors.New("No working days are set")` when zero.
  - `func (c *Core) DoneSince(t time.Time) ([]model.Item, error)` — status-done items with `DoneAt >= t`, plus open recurring items with `DoneAt >= t`; notes excluded.
  - `type WrapLine struct { ID string \`json:"id"\`; Text string \`json:"text"\` }`
  - `type Wrap struct { Done int \`json:"done"\`; Left []WrapLine \`json:"left"\`; LeftMore int \`json:"leftMore"\`; People []string \`json:"people"\`; Tomorrow string \`json:"tomorrow"\`; NextDay time.Time \`json:"nextDay"\`; NextDue int \`json:"nextDue"\` }` (slices never nil).
  - `func (c *Core) WrapUp(now time.Time) (Wrap, error)` — Done = `len(DoneSince(local midnight))`; Left/LeftMore per ruling 9; People = the scheduler's `people` rule (export `scheduler.People(replies []model.Item) []string` from `plan.go` and use it); NextDay = next working day's midnight (local); NextDue = open plannable tasks with DueAt on NextDay. `Tomorrow` is left "" (the app fills it).
  - `func Leftover(it model.Item, now, endOfToday time.Time) bool` — exported for the scheduler-agnostic tests and the app.
- Consumes: `myday` is **not** imported (cycle); duplicate `Plannable` as an unexported `plannable(it)` in core with the same rule and a comment pointing at `myday.Plannable`.

- [ ] **Step 1: Write failing tests** (fake clock Monday 30 Nov 2026 10:12 local `time.UTC`, store per existing `core_test.go` helpers):
  - `TestPlanAtSetsTime`: todo → DueAt 14:00, Kind reminder, returned Times has nil DueAt.
  - `TestPlanAtOverdueMovesLater`: due 08:00 → DueAt 14:00, snooze nil.
  - `TestPlanAtDueLaterTodayKeepsDeadline`: due 17:00, plan 14:00 → DueAt 17:00 unchanged, SnoozeUntil 14:00.
  - `TestPlanAtLaterDeadlineOtherDay`: due Fri 17:00 → `errors.Is(err, ErrLaterDeadline)`, item unchanged (UpdatedAt unchanged).
  - `TestPlanAtRefusesNotesRepliesAndMailKinds`: note → `ErrNotATask`; reply → `ErrNotPlannable`; `MailKind:"awaiting"` → `ErrNotPlannable`; done → `ErrNotATask`.
  - `TestPlanAtRecurringKeepsRule`: `FREQ=DAILY` due 08:00 today → RRule and DueAt unchanged, SnoozeUntil 14:00.
  - `TestRestoreTimesUndoesPlan`: PlanAt then RestoreTimes(returned) → DueAt, SnoozeUntil, Kind as before.
  - `TestMoveToTomorrowKeepsClock`: due today 15:00 → tomorrow 15:00; todo → tomorrow at DefaultTime 09:00; reply id in the list → untouched; returned Times has 2 entries.
  - `TestMoveToTomorrowSkipsWeekend`: clock Friday 4 Dec 2026 17:40, due Fri 11:00 → Mon 7 Dec 11:00.
  - `TestMoveToTomorrowRecurringSkipsToNext`: `FREQ=DAILY` due today 08:00 → DueAt tomorrow 08:00, RRule unchanged, Status open, DoneAt nil.
  - `TestWrapUpCountsAndCaps`: 2 done today (one one-off, one recurring open with DoneAt today), 1 note done today (not counted), 7 leftovers → Done 2, Left 5 (oldest effective first), LeftMore 2; People from 2 replies `["Priya","Sam"]` (oldest first); NextDue counts 1 task due tomorrow.
  - `TestWrapUpExcludesMailKinds`: `MailKind:"awaiting"` due 09:00 today → not in Left.
- [ ] **Step 2:** `go test ./internal/core/ -run 'PlanAt|RestoreTimes|MoveToTomorrow|WrapUp'` — FAIL.
- [ ] **Step 3: Implement** in `internal/core/plan.go` (and the `scheduler.People` export in `internal/scheduler/plan.go`, renaming the unexported `people` and updating its callers).
- [ ] **Step 4:** `go test ./internal/core/ ./internal/scheduler/ && go vet ./internal/...` — PASS.
- [ ] **Step 5: Commit** `feat(core): PlanAt, RestoreTimes, MoveToTomorrow and WrapUp`.

### Task 3: Scheduler sweep becomes the wrap

**Files:**
- Modify: `internal/scheduler/plan.go` (`Plan`, `sweep`, `sweepShows`, doc comments)
- Test: `internal/scheduler/plan_test.go`

**Interfaces:**
- Consumes: nothing new. The scheduler cannot import core; add `func leftoverDue(it model.Item, midnight, now time.Time) bool` (open, not note, not Reply, `MailKind == ""`, DueAt set, effective time — snooze if after now and before due, else due — in `[midnight, now]`).
- Produces: unchanged `Alert` shape; `Kind: KindSweep`, key `sweep|YYYY-MM-DD`, `People` as before.

- [ ] **Step 1: Tests.**
  - `TestWrapFiresWithLeftoversNoReplies`: one open task due Wed 15:00, no replies, Wed 17:30 → one sweep alert, key `sweep|2026-12-02`, People empty (non-nil not required).
  - `TestWrapSilentOnCleanDay`: no replies, no leftovers (a task due Thursday) at Wed 17:30 → no sweep in fire, but `sweep|2026-12-02` in covered.
  - `TestWrapWakesWithoutReplies`: no items at Wed 17:00 → `next` is Wed 17:30.
  - Update the old "No open replies: no sweep, and no wake for one" block in `TestSweepAtEndOfDay` to the new rule (covered silently, wake at 17:30).
  - `TestWrapIgnoresMailKindsAndNotes`: an `awaiting` item and a note due 15:00 → silent.
  - Keep `TestSweepNextWorkingDay` and `TestSweepSameDayOnly` passing unchanged (key unchanged).
- [ ] **Step 2:** `go test ./internal/scheduler/` — FAIL.
- [ ] **Step 3: Implement.** `sweep(replies, leftovers bool, r, now, notified)`: with `r.Sweep` off → nothing; else today's logic regardless of replies; `silent := !sweepShows(replies, at) && !leftovers`. Compute `leftovers` in `Plan`'s item loop.
- [ ] **Step 4:** `go test ./internal/scheduler/ ./internal/push/ ./internal/app/` — PASS.
- [ ] **Step 5: Commit** `feat(scheduler): the end-of-day sweep becomes the wrap`.

### Task 4: App bindings, the wrap card's data and regenerated bindings

**Files:**
- Modify: `internal/app/myday.go` (pass `Done`), `internal/app/alerts.go` (`AlertCard.Wrap`, `card()`), `internal/app/service.go` (bindings)
- Create: `internal/app/wrap.go` (`wrapCard`, `wrapTomorrow`), `internal/app/wrap_test.go`
- Regenerate: `frontend/bindings/**`

**Interfaces:**
- Consumes: Task 1 `myday.Input.Done`; Task 2 `core.PlanAt/RestoreTimes/MoveToTomorrow/DoneSince/WrapUp`, `core.Times`, `core.Wrap`.
- Produces (bindings):
  - `func (s *Service) PlanAt(id string, at time.Time) (core.Times, error)` — then `s.dropItemAlerts(id)`.
  - `func (s *Service) RestoreTimes(ts []core.Times) error` — then `dropItemAlerts` for each ID.
  - `func (s *Service) MoveToTomorrow(ids []string) ([]core.Times, error)` — drops the moved items' cards, **not** the sweep card (ruling 12).
  - `AlertCard` gains (at the end) `Wrap *core.Wrap \`json:"wrap"\`` — nil except kind sweep.
  - `func wrapTomorrow(w core.Wrap, now time.Time, cal myday.Calendar) string` — ruling 10.
  - `func (s *Service) wrapCard(c AlertCard) (AlertCard, bool)` — fills `c.Wrap` (People from WrapUp, Tomorrow from `s.meetings(nextDay, nextDay+1d)` unless `NextDay` is zero), stale when no leftovers and no people; called from `card()` for `scheduler.KindSweep`.
- [ ] **Step 1: Tests** (`wrap_test.go`, using existing app test fakes in `myday_test.go`/`alerts_test.go`):
  - `TestWrapTomorrowLine`: meeting "Standup" 09:30 tomorrow → `Tomorrow starts 09:30 with Standup`; no meetings, NextDue 3 → `Tomorrow: 3 tasks due`; NextDue 1 → `Tomorrow: 1 task due`; nothing → `""`; NextDay is Monday from Friday → `Monday starts 09:30 with Standup`; all-day meeting only → count line.
  - `TestSweepCardCarriesWrap`: a task due today 15:00, now 17:30, sweep alert → card `Wrap.Left` has it, not stale.
  - `TestSweepCardStaleWhenClean`: nothing left, no replies → stale.
  - `TestMoveToTomorrowKeepsWrapCard`: queue holds the sweep card and the task's alert card → after `MoveToTomorrow`, only the sweep card remains.
  - `TestPlanAtDropsCards`.
  - Update existing `myday_test.go` app tests if `Gaps` expectations changed.
- [ ] **Step 2:** `go test ./internal/app/` — FAIL.
- [ ] **Step 3: Implement**, then `wails3 generate bindings -clean=true -ts -i` and check the generated `Gap.fits`, `Day.planned`, `Day.plannable`, `AlertCard.wrap`, `Service.PlanAt/RestoreTimes/MoveToTomorrow`.
- [ ] **Step 4:** `go vet ./internal/... && go test ./internal/...` and `cd frontend && npx tsc --noEmit -p .` — PASS.
- [ ] **Step 5: Commit** `feat(app): plan, undo and move-to-tomorrow bindings; the wrap card's data`.

### Task 5: Timeline: planned blocks, Plan button and the popover

**Files:**
- Modify: `frontend/src/api.ts` (types + calls), `frontend/src/my-day.ts`, `frontend/src/menu.ts` (export `position`), `frontend/src/style.css`, `frontend/src/icons.ts` (only if a check icon is missing)
- Create: `frontend/src/plan-popover.ts`, `frontend/src/plan-popover.test.ts`
- Test: `frontend/src/my-day.test.ts`

**Interfaces:**
- Consumes: Task 4 bindings.
- Produces:
  - `api.ts`: `MyDay` adds `planned: PlannedTask[]`, `plannable: Item[]`, gaps with `fits: string[]` and `past: boolean` (all never null); `api.planAt(id: string, at: Date): Promise<Times>`, `api.restoreTimes(ts: Times[]): Promise<void>`, `api.moveToTomorrow(ids: string[]): Promise<Times[]>`; `AlertCard.wrap: Wrap | null`; types `PlannedTask`, `Times`, `Wrap`, `WrapLine` re-exported.
  - `my-day.ts`:
    - `export const SLOT_MS = 30 * MINUTE;`
    - `export function roundUp15(d: Date): Date`
    - `export function planStart(gap: Gap, now: Date): Date | null` — `max(gap.start, roundUp15(now))`, null when that leaves under 30 min or the gap is past.
    - `export function nextPlanGap(gaps: Gap[], now: Date): { gap: Gap; at: Date } | null` — first gap with a non-null `planStart`.
    - `export function dropTime(gap: Gap, pointerFrac: number, now: Date): Date | null` — ruling 17 (`pointerFrac` 0..1 within the gap element).
    - `TimelineActions` gains `plan: (gap: Gap, anchor: HTMLElement) => void`, `open: (id: string) => void`, `drop: (id: string, at: Date) => void`.
    - `renderTimeline` draws the rail whenever there are timed meetings, gaps or planned tasks.
  - `plan-popover.ts`: `export function openPlanPopover(anchor: HTMLElement, opts: { suggestions: Item[]; all: Item[]; label: string; pick: (it: Item) => void; returnFocus: HTMLElement }): void` and `closePlanPopover()`, `isPlanPopoverOpen()`.
- UI details (UI guide terms): each non-past gap is a `.myday-gap` with the label and a ghost `Plan` button (`.myday-gap-plan`, visible on hover/focus-within, `aria-label="Plan a task into 11:00–12:30"`). Planned blocks are `li.myday-planned` in a `ul.myday-planned-list` (aria-label "Planned"), placed like meetings (`--top`, `--height` from Start..Start+30m), check icon + `--fg` text on `--surface-2`, no accent; `is-done` strikes the text; click/Enter → `act.open(id)`. Popover: `.menu .plan-popover` with a search `input` (`placeholder="Search tasks"`, `aria-label="Search tasks"`), a `role="listbox"` of `role="option"` rows (text + first tag chip + due chip via `timeLabel`), ArrowUp/Down, Enter picks, Esc closes; empty search shows suggestions, typed text filters `all` (case-insensitive substring of text and `#tags`), max 8 rows; empty state `No tasks to plan`.
- [ ] **Step 1: Tests.**
  - `my-day.test.ts`: `roundUp15` (10:12→10:15, 10:15→10:15); `planStart` (gap 10:00–12:00 at 10:12 → 10:15; gap 17:00–17:30 at 17:10 → null; past → null); `nextPlanGap` skips past gaps; `dropTime` (60-min gap → start; 2-h gap 11:00–13:00 at frac 0.5 → 12:00; at frac 0.99 → 12:30 clamp); `renderTimeline` with no meetings and one gap draws `.myday-rail` with `Free 10:15–17:30` and a `Plan` button; planned blocks draw with text and `is-done` for a done item; past gaps have no Plan button.
  - `plan-popover.test.ts`: lists suggestions; typing filters `all`; clicking a row calls `pick` with that item and closes; Esc closes and returns focus; `No tasks to plan`.
- [ ] **Step 2:** `cd frontend && npx vitest run src/my-day.test.ts src/plan-popover.test.ts` — FAIL.
- [ ] **Step 3: Implement** (tokens only in CSS; reuse `.menu`/`.menu-item` styles; `position` exported from `menu.ts`).
- [ ] **Step 4:** `npx tsc --noEmit -p . && npx vitest run` — PASS.
- [ ] **Step 5: Commit** `feat(my-day): planned blocks, Plan button and plan popover on the timeline`.

### Task 6: Planning from the list window: popover pick, drag, `P`, Undo

**Files:**
- Create: `frontend/src/plan.ts` (the plan action, shared by popover, drag and `P`)
- Modify: `frontend/src/list.ts` (wire the actions; keep edits small and local: the `renderDay` call, the My day key switch, the Due rows' `draggable`)
- Test: `frontend/src/list-myday.test.ts`, `frontend/src/plan.test.ts`

**Interfaces:**
- Consumes: Task 5 helpers and popover; `api.planAt`, `api.restoreTimes`.
- Produces: `export async function planTask(item: Item, at: Date, now: Date, ui: { toast: (msg: string, action?: { label: string; run: () => void }) => void; fail: (err: unknown) => void }): Promise<boolean>` — if `item.dueAt` is after `at` and not today → toast `Due Fri 17:00 — kept` (format `${weekday short} ${clock}` via `dayLabel`'s weekday and `clock`) and no call; else `api.planAt` then toast `Planned 11:00` with `Undo` → `api.restoreTimes([times])`.
- [ ] **Step 1: Tests.**
  - `plan.test.ts`: later deadline → no `planAt` call, toast text `Due Fri 17:00 — kept`; normal → `planAt(id, at)` and toast `Planned 11:00`; Undo runs `restoreTimes` with the returned times.
  - `list-myday.test.ts` (fake clock 14:00 Monday): Plan button opens the popover with `fits` items; clicking one calls `planAt` with the gap's start; `P` on a selected Due row plans into the next gap (`planAt` with 14:00 rounded up start); `P with no gap left` (all gaps past) → toast `No free time left today`, no call; `P` on a reply row → `Replies can't be planned`; Undo in the toast calls `restoreTimes`; a drop event with `text/x-item-id` on a gap calls `planAt`; Due rows in My day have `draggable="true"`.
- [ ] **Step 2:** `npx vitest run src/plan.test.ts src/list-myday.test.ts` — FAIL.
- [ ] **Step 3: Implement.** `P`/`p` handled in list.ts only when `mode === "myday"` and not typing; the timeline signature in `renderDay` includes `day.planned`, `day.plannable` and `day.gaps`. After planning, `items:changed` refetches the day (existing path).
- [ ] **Step 4:** `npx tsc --noEmit -p . && npx vitest run` — PASS.
- [ ] **Step 5: Commit** `feat(list): plan into free time by popover, drag or P, with Undo`.

### Task 7: The wrap card, the Settings label, the demo

**Files:**
- Modify: `frontend/src/alert.ts` (the `card.kind === "sweep"` branch, `cardText`, `whenLabel` sweep case only), `frontend/src/settings.ts` (label + help texts), `frontend/src/list-demo.ts` (sweep demo card gets a `wrap`), `frontend/src/style.css`
- Test: `frontend/src/alert.test.ts`, settings test if one asserts the label

**Interfaces:**
- Consumes: `AlertCard.wrap`, `api.moveToTomorrow`, `api.restoreTimes`, `api.openMyDay`, `api.openList`.
- Produces: `export function wrapLines(w: Wrap): string[]` — `["Done today: 6", ...left texts, "+2 more" (when leftMore>0), "Still waiting on you: Priya, Sam" (when people), tomorrow (when not "")]`.
- Card: text `Wrap up the day`; when-line `end of day`; a `ul.alert-wrap` under the text: `Done today: N` line, leftover lines as buttons (`.alert-wrap-item`, click → `api.openList(id)` + dismiss), `+N more`, people line, tomorrow line. Buttons: **Move to tomorrow** (primary, only with leftovers; icon `snooze`), **Open My day** (ghost, or primary when there are no leftovers), **Open list** (ghost). After Move: text `Moved 4 to tomorrow`, buttons replaced by **Undo**; auto-dismiss after 6 s; Undo → `restoreTimes(moved)` then dismiss. A card without `wrap` (older Go) falls back to `sweepText(people)`.
- Settings: label `End-of-day wrap`; help `At the end of day, sums up what got done and what is left, and offers to move the rest to tomorrow.`; End of day help `Where your working day ends: the end-of-day wrap runs then, and working hours stop counting.`
- [ ] **Step 1: Tests** (`alert.test.ts`): `wrapLines` exact output; the card renders `Wrap up the day` and the lines; Move to tomorrow calls `moveToTomorrow(["a","b"])` (the leftover IDs) and shows `Moved 2 to tomorrow` + Undo; Undo calls `restoreTimes` with the returned times; no Move button when `left` is empty; clicking a leftover line calls `openList("a")`.
- [ ] **Step 2:** `npx vitest run src/alert.test.ts` — FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4:** `npx tsc --noEmit -p . && npx vitest run` — PASS.
- [ ] **Step 5: Commit** `feat(alert): the end-of-day wrap card with Move to tomorrow`.

### Task 8: Docs and the full suite

**Files:**
- Modify: `docs/superpowers/specs/2026-11-27-ui-design-guide.md` (a "Planning into free time" subsection under My day with the spec's sketch; rewrite "Reply nudge and end-of-day sweep cards" → the wrap card; Settings line `End-of-day wrap`), `docs/manual-test-checklist.md` (new section "Planning into free time and the wrap" with PG1–PG4 from the spec).
- [ ] **Step 1:** Write the docs.
- [ ] **Step 2:** `wails3 build`, then `go build ./... && go vet ./... && go test ./...`, `cd frontend && npx tsc --noEmit -p . && npx vitest run` — all PASS.
- [ ] **Step 3: Commit** `docs: planning into free time and the wrap card`.
