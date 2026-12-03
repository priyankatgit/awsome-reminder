# Plan tasks into free time, and the end-of-day wrap: design

Status: decided by Claude on the user's instruction ("you can take best decision"), 2026-12-03.

## Why

My day already shows the free stretches between meetings ("Free 11:00–12:30"). They are just labels: the user still has to decide what to do in them and remember to do it. At the other end of the day, the end-of-day sweep only lists the people waiting on a reply. Tasks due today that are still open quietly turn overdue overnight.

The user picked "dropping tasks into free slots, plus an end-of-day wrap".

## Goals

- **Plan into a gap.** From My day, put an open task into a free stretch in one or two actions. The task gets a time today (it becomes a reminder at the gap's start), shows on the timeline in that stretch, and the stretch shrinks by 30 minutes.
- **Gaps even without meetings.** A day with no meetings shows the rest of the working day as one free stretch, so planning works on quiet days too.
- **End-of-day wrap.** At the end of the working day, one card sums up the day:
  - what got done;
  - what is still open from today;
  - who is waiting on a reply;
  - how tomorrow starts.

  One click moves today's leftovers to tomorrow. This replaces the sweep card.

## Non-goals

- Task durations or estimates. A planned task takes a fixed 30-minute slot on the timeline. There is no new field.
- Automatic planning ("fill my day for me"). The user places tasks. The app only suggests what fits.
- Writing planned tasks into the Outlook calendar.
- Weekly reviews.

## Anti-goals

- A planned task that silently moves a real deadline. Placing a task that already has a due time **later** than the slot asks for nothing but keeps the deadline visible: the slot time replaces the due time only when the task had no time or was due earlier. A due time later than today is never moved earlier without the user doing it. Placing it shows "Planned 14:00 · Undo".
- A wrap card that nags on a clean day. When nothing from today is open and no reply is owed, the wrap is silent: it is marked as shown, with no card.
- Drag-and-drop as the only way. Every action has a keyboard path.

## Approaches considered

1. **Plan by setting the due time (chosen).** Placing a task sets its DueAt to the slot start, so the existing alert fires then and every view already understands it. A planned task is simply a reminder at that time today.
2. **A separate "planned at" field.** It keeps the deadline and the plan apart, but it needs a schema change, sync changes and a second time shown on every row. Not worth it for v1, because the anti-goal rule above protects later deadlines.
3. **Time-blocking in Outlook.** That is a different product, and it needs calendar write access.

## Design

### Gaps (`internal/myday/myday.go`)

- **Without meetings:** one gap from the working start (or now, rounded up to the next 15 minutes, if later) to the working end, when at least 30 minutes long.
- With meetings, gaps also start no earlier than now rounded up to 15 minutes. A gap entirely in the past is still returned, so the timeline draws it, but it is marked `Past bool` (`json:"past"`).
- **Planned tasks count as busy:** open, non-reply items with a DueAt today inside working hours take `[DueAt, DueAt+30m)` out of the gaps, the same way meetings do. Promises keep their deadlines and do not block time.
- `Day` gains `Planned []model.Item` (`json:"planned"`): those items, in time order, for the timeline.
- `Gap` gains `Fits []int64`: up to 5 suggestion item IDs for the gap, the same list for every gap (see below). The frontend reads it from the gap rather than computing it.
- **Suggestions** (`myday.Suggest`), up to 5, in this order:
  1. overdue tasks;
  2. tasks due today with no time;
  3. open undated todos with priority, highest first;
  4. the rest of the undated todos, oldest first.

  Notes, replies, promises and "waiting on them" items are excluded.

### Planning (`internal/core`)

- `core.PlanAt(id int64, at time.Time) (model.Item, error)`:
  - It refuses notes, done items and replies (`ErrNotATask`, or a new `ErrNotPlannable` for replies).
  - It sets DueAt to `at` and Kind to reminder, unless the item's current DueAt is after `at` and not today. In that case it returns `ErrLaterDeadline`, and the frontend says "Due Fri 17:00 — kept" without changing it.
  - A recurring item moves only this occurrence, using the existing occurrence-move logic.
  - It returns the updated item for Undo. Undo calls the existing `SetDue` with the old value.
- Binding: `Service.PlanAt(id, at)`.

### My day UI (`frontend/src/my-day.ts`)

- Each free gap on the rail shows `Free 11:00–12:30` and, on hover or focus, a small **Plan** ghost button. **Plan** opens a popover listing the gap's suggestions: each row has the task text with its tag and due chip. Clicking one places it at the gap's start. The popover also has a search box that filters all open plannable tasks by text.
- **Drag:** any task row in My day's Due list can be dragged onto a gap. On drop it is placed at the gap's start, or at the 15-minute mark under the pointer when the gap is longer than an hour.
- **Keyboard:** with a task selected in My day, `P` plans it into the next gap that hasn't started yet (or the current one, from now rounded up). With no gap left, the toast says "No free time left today".
- **Planned tasks** draw on the rail as 30-minute blocks inside the former gap. They use the meeting block's shape with the task style: a check icon and `--fg` text on `--surface-2`, without the meeting accent. Clicking one opens the item in the panel. Done ones are struck through.
- A toast after placing says `Planned 11:00 · Undo`.
- Tokens only. Add a "Planning into free time" note and sketch to `docs/superpowers/specs/2026-11-27-ui-design-guide.md`:
  ```
  10:00 ┃ ▌Standup                       │
  11:00 ┃  Free 11:00–12:30   [Plan]     │
  11:00 ┃ ☐ Send Acme the revised SOW    │
  11:30 ┃  Free 11:30–12:30              │
  ```

### End-of-day wrap (replaces the sweep)

- **Scheduler:** `scheduler.KindSweep` becomes the wrap. It is the same time (`EndOfDay`), the same working-day rule and the same key scheme ("sweep|date", so the notified history carries over). The condition becomes: open replies exist **or** open tasks were due today (an effective time today, before now). When neither holds, it is silent, as today's "silent" path does.
- **Card content** (`AlertCard` gains `Wrap *core.Wrap`, filled by `core.WrapUp(now)`):
  ```go
  type Wrap struct {
      Done      int          // items completed today (DoneAt today), excluding notes
      Left      []WrapLine   // open tasks due today (effective time before end of today), at most 5
      LeftMore  int
      People    []string     // people waiting on a reply (as the sweep has today)
      Tomorrow  string       // "Tomorrow starts 09:30 with Standup" or "Tomorrow: 3 tasks due"
  }
  type WrapLine struct { ID int64; Text string }
  ```
- **The card** (`alert.ts`, kind "sweep"):
  - the title is "Wrap up the day";
  - the body lines are `Done today: 6`, then the up to 5 leftover tasks (one line each), then `Still waiting on you: Priya, Sam` (today's sweep text), then the tomorrow line.
  - Buttons:
    - **Move to tomorrow**: every leftover task moves to tomorrow (the next working day), at the same clock time, or at the default time if it had none. Replies are untouched. It uses one batch binding `MoveToTomorrow(ids)` and shows "Moved 4 to tomorrow · Undo".
    - **Open My day**.
    - The existing **Open list**.
  - Clicking a leftover line opens it in the panel.
- **Tomorrow line:** read from the meetings source for the next working day. It shows the first timed meeting, or, without meetings, the count of tasks due then. With the calendar off it is only the count.
- **Settings:** Settings › General's "End-of-day sweep of replies" switch is relabelled "End-of-day wrap". The setting key is unchanged (`EndOfDaySweep`).

## Testing

- `myday`:
  - gaps with no meetings;
  - gaps start at now rounded up;
  - past gaps are flagged;
  - planned tasks shrink gaps;
  - promises do not block time;
  - the suggestion order and the cap of 5 hold, with no notes, replies or awaiting items.
- `core`:
  - PlanAt sets the time;
  - it refuses notes and replies;
  - a later deadline on another day returns ErrLaterDeadline and changes nothing;
  - a recurring item moves only the occurrence;
  - MoveToTomorrow keeps the clock time and skips non-working days;
  - WrapUp counts and caps correctly.
- `scheduler`:
  - the wrap fires with leftovers and no replies;
  - it is silent on a clean day;
  - the key is unchanged.
- Frontend (vitest):
  - the Plan popover lists suggestions and places on click;
  - `P` plans into the next gap;
  - the "no free time" toast;
  - planned blocks draw;
  - the wrap card renders its lines and Move to tomorrow calls the binding with the leftover IDs;
  - Undo restores.
- Manual: add PG1–PG4 to `docs/manual-test-checklist.md`:
  - plan from the popover;
  - drag onto a gap;
  - `P` on a quiet day;
  - the wrap card at end of day, then Move to tomorrow.

## Left to the builder

- The popover component: reuse the list's existing menu/popover pattern.
- How drag is implemented (HTML5 drag events are fine; the window is a WebView2).
