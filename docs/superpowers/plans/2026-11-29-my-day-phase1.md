# My day, phase 1 (no calendar source) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A My day view in the list window (meetings timeline, due and overdue work, owed replies, header counts) and a counts-only morning brief alert. Meetings come from an interface whose only implementation for now reports "not connected".

**Architecture:** A pure Go package `internal/myday` builds the day from the open items, the settings and a `MeetingsSource`. The bound `Service` gets `MyDay()` and `OpenMyDay()` (in a new file `internal/app/myday.go`). The scheduler gets a fourth alert kind, `brief`, planned like the end-of-day sweep; the app fills its text from the day's counts. The frontend's My day is a second *mode* of the existing list renderer (`list.ts`): in My day mode `buildSections` returns the My day sections, so rows, Done, snooze, the menu, the details panel and the keys work unchanged. A new `my-day.ts` holds the pure helpers (header line, timeline layout, morning rule) and draws the timeline column.

**Tech Stack:** Go 1.24, Wails v3 bindings, vanilla TypeScript, vitest + jsdom.

**Spec:** `docs/superpowers/specs/2026-11-29-my-day-design.md` (phase 1, without the calendar reader, the Calendar tab and AI).

## Global Constraints
- Black glossy tokens only: raw colours and sizes go in `frontend/src/tokens.css` (one new block at its end); component CSS goes in **one block at the end of `style.css`**.
- Do not touch `settings.ts`, `settings-tabs.ts` or `internal/voice`.
- Lucide icons only (`calendar`, `video`, `sun`), no emoji; every icon button has an `aria-label`; contrast at least 4.5:1; `prefers-reduced-motion` respected.
- Privacy: fixtures use made-up names ("Alex", "Sam", "Riya", "Jordan") and `example.com`; no real domains, colleagues or mail.
- Process: full suite after merging `origin/master`: `go build ./... && go vet ./... && go test ./...`, `npx tsc --noEmit -p .`, `npx vitest run`, `wails3 build`.

## Rulings (our calls; the spec delegated them)
1. **No settings fields in this phase.** The morning brief and "Open My day in the morning" are always on; the Calendar tab (outlook-email follow-up) adds the switches `MorningBrief` and `MyDayMorning`. This keeps `settings.go`, which the email sessions also edit, out of this change.
2. **Calendar states:** `ok`, `outlookClosed` (Outlook not running; meetings may be a cached copy from today), `off` (the switch is off) and `notConnected` (no reader in this build; the no-op source). UI: `outlookClosed` → "Open classic Outlook to see your meetings"; `off` → "Calendar is off" with a **Settings** link; `notConnected` → "Calendar is off" with the line "Your Outlook meetings will show here." and no link (there is no tab to send the user to yet). `ok` with no meetings → "No meetings today".
3. **What lands where:** *Due & overdue* = open items (tasks and replies) with a due time whose effective time (the list's snooze rule) is before the end of today, oldest first. *Waiting on you* = open replies not in Due, grouped by person like the list. A reply with a due date due by tonight is a **promise** in the counts (promise items from sent mail arrive later; any reply with a due date counts).
4. **Counts:** `meetings` = timed meetings today (not all-day); `due` = non-reply items in Due; `waiting` = replies in Waiting; `promises` = replies in Due. Header line: the non-zero parts joined by " · " ("4 meetings · 3 due · 2 waiting · 1 promise"; singular "1 meeting"), or "Nothing due today" when all are zero.
5. **Free gaps:** stretches of 30 minutes or more inside the working day, from the default time (Settings › default time, "09:00") to the end of day ("17:30"), not covered by any timed meeting. Only computed when there are meetings (with none there is nothing to plan around).
6. **Timeline bounds:** the working day (default time to end of day) plus 1 hour before the first timed meeting and 1 hour after the last, clamped to today and rounded out to whole hours; with no timed meetings, 09:00–18:00. (Covering the working day keeps an afternoon gap visible when the only meeting is in the morning.)
7. **Morning brief:** scheduler kind `brief`, key `brief|YYYY-MM-DD`, at the default time on working days. If the app starts later the same working day it fires then (missed), but never at or after the end of day. The card reads, on the time line, `your day`, and in the body `Your day: 3 due, 2 waiting` (parts with a count, in the order meetings, due, waiting, promises; "1 promise"); with all counts zero it is not shown. Buttons: **Open My day** (primary) and the close button. No phone push (it has no item; `pushSeq` already returns false).
8. **Opens on My day:** when the list window loads on a working day before 12:00 local time, unless it was opened for an item (a pending focus). `OpenMyDay()` opens the list on My day through the existing focus slot, with the sentinel focus ID `"myday"` (item IDs are ULIDs, so it cannot collide).
9. **The switch:** two buttons "List" and "My day" with `aria-pressed`, in the header after the search. `Ctrl+D` toggles from anywhere in the list window except the details panel. Search filters My day rows too.
10. **Timeline interaction:** the timeline is one focusable region (`tabindex=0`, `aria-label="Today's meetings"`). Every meeting not yet ended with a join link has a **Join** button (opens through `OpenURL`, so only http/https links). The next meeting (the first not yet ended) is highlighted; `J` with focus in the timeline joins it.

## Review Focus
1. Midnight and DST: "end of today" and the timeline bounds are built from the local date, not `now + 24h`.
2. A snoozed overdue item: shown in Due with the list's effective-time rule (a snooze that ends after the due time does not hide it).
3. Overlapping meetings get side-by-side lanes; a meeting that starts before the bounds or ends after them is clipped, not drawn outside the rail.
4. The brief card and the sweep card are both itemless: neither may replace or block the other in the alert queue.
5. The list opened from an alert's **Open** before noon shows the list (the item), not My day.

---

### Task 1: `internal/myday` package

**Files:**
- Create: `internal/myday/myday.go`, `internal/myday/meetings.go`, `internal/myday/myday_test.go`
- Modify: `internal/core/view.go` (export `EffectiveTime` and `GroupReplies` as thin wrappers)

**Interfaces:**
- Produces:
  - `type CalendarState string` with `CalendarOK = "ok"`, `CalendarOutlookClosed = "outlookClosed"`, `CalendarOff = "off"`, `CalendarNotConnected = "notConnected"`.
  - `type Meeting struct { Key, Subject, Location, JoinURL string; Start, End time.Time; AllDay bool }` (json camelCase).
  - `type Calendar struct { State CalendarState; Meetings []Meeting }`.
  - `type MeetingsSource interface { Meetings(ctx context.Context, from, to time.Time) (Calendar, error) }`.
  - `type NoMeetings struct{}` whose `Meetings` returns `Calendar{State: CalendarNotConnected, Meetings: []Meeting{}}`.
  - `type Gap struct { Start, End time.Time }`, `type Counts struct { Meetings, Due, Waiting, Promises int }`.
  - `type Day struct { Date string; WorkDay bool; Due []model.Item; Waiting []core.PersonGroup; Meetings []Meeting; Calendar CalendarState; Gaps []Gap; Counts Counts; DayStart, DayEnd time.Time }` (slices never nil).
  - `type Input struct { Open []model.Item; Calendar Calendar; Settings settings.Settings; Now time.Time; Loc *time.Location }`; `func Build(in Input) Day`.
  - `func BriefText(c Counts) string` ("" when all zero).
- `core.EffectiveTime(it model.Item, now time.Time) time.Time`, `core.GroupReplies([]model.Item) []core.PersonGroup`.

- [ ] Write table tests: `TestBuildDueAndWaiting` (overdue task, task due 23:00 today, task due tomorrow excluded, done excluded, reply with due today counted as promise, reply without due in Waiting, reply due tomorrow in Waiting, Due sorted by effective time); `TestBuildSnoozedOverdueStaysDue`; `TestGaps` (meetings 10:00–11:00 and 10:30–12:00 merge; gap 12:00–13:00 kept, a 20-minute gap dropped, 09:00–10:00 kept, all-day ignored, none without meetings); `TestBounds` (none → 09:00–18:00; 08:15–08:45 and 16:10–17:00 → 07:00–18:00; a meeting ending after midnight clamps to 24:00); `TestCounts`; `TestBriefText` ("Your day: 2 meetings, 3 due, 1 waiting, 1 promise", "Your day: 1 due", "" for zero); `TestNoMeetings`.
- [ ] Run `go test ./internal/myday/` → fails (package missing).
- [ ] Implement; day boundaries via `time.Date(y, m, d, 0,0,0,0, loc)` and `AddDate(0,0,1)`.
- [ ] Run `go test ./internal/myday/ ./internal/core/` → pass. Commit `feat(myday): build today's view from items and meetings`.

### Task 2: Service bindings `MyDay` and `OpenMyDay`

**Files:**
- Create: `internal/app/myday.go`, `internal/app/myday_test.go`
- Modify: `internal/app/service.go` (`Deps.Meetings myday.MeetingsSource`; nil means `myday.NoMeetings{}`), `internal/app/app.go` (nothing unless Deps needs it: nil is fine)

**Interfaces:**
- Consumes: Task 1.
- Produces: `func (s *Service) MyDay() (myday.Day, error)`; `func (s *Service) OpenMyDay()` calls `s.d.Windows.OpenList(MyDayFocus)`; `const MyDayFocus = "myday"`; `func (s *Service) day() (myday.Day, error)` for the brief.

- [ ] Tests over the existing service test harness: `TestMyDayNotConnected` (calendar state notConnected, a due item listed); `TestMyDayUsesSource` (a fake source's meetings and state come through; the source is asked for today 00:00 to tomorrow 00:00); `TestMyDaySourceError` (an error gives state outlookClosed and no meetings, no error to the page); `TestOpenMyDay` (the fake windows record `OpenList("myday")`).
- [ ] Implement, run `go test ./internal/app/`, then `wails3 generate bindings -clean=true -ts -i` (as in `build/Taskfile.yml`). Commit `feat(app): MyDay and OpenMyDay bindings`.

### Task 3: Morning brief alert

**Files:**
- Modify: `internal/scheduler/plan.go` (`KindBrief = "brief"`, `Rules.Brief bool`, `brief()` beside `sweep()`), `internal/scheduler/plan_test.go`, `internal/core/sync.go` (`SchedulerRules` sets `Brief: true`), `internal/app/alerts.go` (`card()` fills the brief text from `s.day()`; an empty brief is dropped; itemless "day cards" (sweep, brief) dedupe per kind), `internal/app/alerts_test.go`.

- [ ] Scheduler tests: `TestBriefFiresAtDefaultTime` (Mon 08:59 → next = 09:00; at 09:00 fires key `brief|2026-11-30`; notified → nothing, next = Tue 09:00); `TestBriefMissedSameDay` (11:00 not notified → fires, Missed true); `TestBriefNotAfterEndOfDay` (18:00 → nothing, next = next working day 09:00); `TestBriefNotOnWeekend`; `TestBriefOff` (Rules.Brief false → nothing and next unaffected).
- [ ] App tests: `TestBriefCardText` (items due → card Text "Your day: 1 due, 1 waiting", Kind brief); `TestBriefEmptyNotShown` (no items → no window shown); `TestBriefAndSweepCoexist` (a sweep card then a brief card: both queued).
- [ ] Implement; run `go test ./internal/scheduler/ ./internal/app/ ./internal/core/`. Commit `feat(brief): morning brief alert with today's counts`.

### Task 4: My day helpers and timeline (`my-day.ts`)

**Files:**
- Create: `frontend/src/my-day.ts`, `frontend/src/my-day.test.ts`
- Modify: `frontend/src/api.ts` (`myDay()`, `openMyDay()`, `MyDay`/`Meeting`/`CalendarState` types with slices never null), `frontend/src/icons.ts` (`video`, `sun`)

**Interfaces:**
- Produces: `headerLine(c: Counts, showMeetings: boolean): string`; `shouldOpenMyDay(now: Date, workDays: string[]): boolean`; `layoutMeetings(ms: Meeting[], start: Date, end: Date): Block[]` with `Block { meeting; top: number; height: number; lane: number; lanes: number }` (fractions of the rail); `nowFraction(now, start, end): number | null`; `nextMeeting(ms, now): Meeting | null`; `calendarNote(state, hasMeetings): { text: string; sub?: string; settings?: boolean } | null`; `renderTimeline(box: HTMLElement, day: MyDay, now: Date, onJoin: (m: Meeting) => void, onSettings: () => void): void`; `clockRange(a: Date, b: Date): string` ("13:30–16:00").
- [ ] Tests: header line cases (rule 4); `shouldOpenMyDay` (Mon 11:59 true, Mon 12:00 false, Sat 09:00 false); lanes for overlaps (two overlapping → lanes 2, third after both → lane 0 lanes 1); clipping to the rail; now fraction null outside; next meeting skips ended and all-day; each calendar state's note (rule 2); `renderTimeline` draws blocks, "Free 12:00–13:00", the now-line, Join only on unended meetings with a link, `.is-next` on the next, `.is-past` on ended ones, and the empty-state note with no meetings.
- [ ] Implement; `npx vitest run src/my-day.test.ts`. Commit `feat(myday): timeline and header helpers`.

### Task 5: My day mode in the list window

**Files:**
- Modify: `frontend/src/list.ts` (mode state, template, buildSections branch, refresh fetches `myDay()`, focus sentinel, `Ctrl+D`, `J`, morning rule at load), `frontend/src/list.test.ts`, `frontend/src/list-demo.ts` (demo My day data for `?demo`), `frontend/src/tokens.css` (block at end), `frontend/src/style.css` (block at end).

- [ ] Tests in `list.test.ts` (or a new `list-myday.test.ts` with the same api mock): the switch toggles and sets `aria-pressed`; `Ctrl+D` toggles; My day shows the "Due & overdue" and "Waiting on you" sections from `myDay()` with the same row element (`.row` with `.row-check`); clicking a My day row's check calls `api.done`; the morning rule opens My day on a Monday at 10:00 and the list at 13:00; a pending focus item keeps the list; focus "myday" switches to My day; the layout class `is-myday` is on `.list-content`.
- [ ] CSS: two columns (timeline 40%) at `min-width: 900px`, stacked below; rail height `hours × --myday-hour`; meeting blocks, gap blocks (dashed border, `--fg-muted`), now-line (`--danger`, label in `--danger-text`), past dimmed (`--fg-muted`), next in `--accent-text`; segmented switch; reduced motion: no transitions.
- [ ] Run `npx vitest run`, `npx tsc --noEmit -p .`. Check the demo in the browser at 1100 px and 700 px. Commit `feat(myday): My day view in the list window`.

### Task 6: Brief card in the alert window

**Files:** `frontend/src/alert.ts`, `frontend/src/alert.test.ts`, `frontend/src/api.ts` (`AlertKind` adds `"brief"`).

- [ ] Tests: `whenLabel` of a brief is `{ text: "your day", state: "brief" }`; the card shows its text, a calendar icon, one **Open My day** button that calls `api.openMyDay` then dismisses, and no Done or Snooze.
- [ ] Implement, run vitest. Commit `feat(brief): Open My day card`.

### Task 7: Review, merge, suite, land
- [ ] Whole-branch review (fresh reviewer), fix findings.
- [ ] Update `docs/HANDOFF.md` and `docs/manual-test-checklist.md` (My day rows MD1–MD5).
- [ ] `git merge origin/master`, full suite, `wails3 build`; merge into master, push.
