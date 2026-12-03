// My day (the list window's second view): the header line, the morning
// rule and the timeline (meetings, free gaps to plan into, planned tasks).
// The due and waiting rows are list rows; list.ts renders them with the row
// component, so they act like the list's.
// Follows docs/superpowers/specs/2026-11-29-my-day-design.md and
// 2026-12-03-plan-gaps-and-wrap-design.md.
import type { CalendarState, Gap, Meeting, MyDay, MyDayCounts, PlannedTask } from "./api";
import { el } from "./dom";
import { icons } from "./icons";

const MINUTE = 60_000;
const HOUR = 60 * MINUTE;

/** A planned task holds a fixed 30-minute slot. */
export const SLOT_MS = 30 * MINUTE;

/** The drag data type carrying an item ID (My day's Due rows). */
export const DRAG_ITEM_TYPE = "text/x-item-id";

/** The view the list window shows. */
export type ListMode = "list" | "myday" | "notes";

/** The focus ID that opens the list on My day (internal/app MyDayFocus). */
export const MY_DAY_FOCUS = "myday";

/** My day opens by itself before this hour on working days. */
const MORNING_UNTIL_HOUR = 12;

const WEEKDAYS = ["sunday", "monday", "tuesday", "wednesday", "thursday", "friday", "saturday"];

function plural(n: number, one: string, many: string): string {
  return `${n} ${n === 1 ? one : many}`;
}

/** "4 meetings · 3 due · 2 waiting · 1 promise · 1 to chase", the zero counts left out; "Nothing due today" when all are zero. */
export function headerLine(c: MyDayCounts): string {
  const parts: string[] = [];
  if (c.meetings > 0) parts.push(plural(c.meetings, "meeting", "meetings"));
  if (c.due > 0) parts.push(`${c.due} due`);
  if (c.waiting > 0) parts.push(`${c.waiting} waiting`);
  if (c.promises > 0) parts.push(plural(c.promises, "promise", "promises"));
  if (c.awaiting > 0) parts.push(`${c.awaiting} to chase`);
  return parts.length ? parts.join(" · ") : "Nothing due today";
}

/** Whether the list window opens on My day: a working day, before noon. */
export function shouldOpenMyDay(now: Date, workDays: string[]): boolean {
  return now.getHours() < MORNING_UNTIL_HOUR && workDays.includes(WEEKDAYS[now.getDay()]);
}

function pad(n: number): string {
  return String(n).padStart(2, "0");
}

/** "09:30". */
export function clock(d: Date): string {
  return `${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

/** "13:30–16:00". */
export function clockRange(a: Date, b: Date): string {
  return `${clock(a)}–${clock(b)}`;
}

/** "15m", "1h", "1h 30m". */
export function durationLabel(ms: number): string {
  const min = Math.max(1, Math.round(ms / MINUTE));
  if (min < 60) return `${min}m`;
  const h = Math.floor(min / 60);
  const m = min % 60;
  return m ? `${h}h ${m}m` : `${h}h`;
}

const dateLabel = new Intl.DateTimeFormat("en-GB", { weekday: "short", day: "numeric", month: "short" });

/** "Mon 30 Nov". */
export function dayLabel(d: Date): string {
  return dateLabel.format(d).replace(",", "");
}

/** Where a block sits on the rail: top and height are fractions of it. */
interface Placement {
  top: number;
  height: number;
  /** Side-by-side position among the blocks it overlaps. */
  lane: number;
  lanes: number;
}

/** A meeting placed on the rail. */
export interface Block extends Placement {
  meeting: Meeting;
}

/** A planned task placed on the rail, in lanes shared with the meetings. */
export interface PlannedBlock extends Placement {
  task: PlannedTask;
}

const ms = (iso: string) => new Date(iso).getTime();

interface Entry {
  meeting?: Meeting;
  task?: PlannedTask;
  start: number;
  end: number;
}

/**
 * Places the timed meetings and the planned tasks (30-minute blocks) on a
 * rail from start to end, clipped to it. Blocks that overlap (directly or
 * through a chain) share a cluster and sit side by side: each takes the
 * first lane free at its start, and every block of a cluster is as wide as
 * the cluster's lane count allows. At the same start a meeting comes first.
 */
export function layoutTimeline(meetings: Meeting[], planned: PlannedTask[], start: Date, end: Date): { meetings: Block[]; planned: PlannedBlock[] } {
  const out = { meetings: [] as Block[], planned: [] as PlannedBlock[] };
  const s = start.getTime();
  const e = end.getTime();
  const span = e - s;
  if (span <= 0) return out;
  const entries: Entry[] = [
    ...meetings.filter((m) => !m.allDay).map((m): Entry => ({ meeting: m, start: ms(m.start), end: ms(m.end) })),
    ...planned.map((p): Entry => ({ task: p, start: ms(p.start), end: ms(p.start) + SLOT_MS })),
  ]
    .filter((x) => x.end > s && x.start < e)
    .sort((a, b) => a.start - b.start || Number(!a.meeting) - Number(!b.meeting) || a.end - b.end);
  let cluster: Placement[] = [];
  let laneEnds: number[] = [];
  let clusterEnd = -Infinity;
  const close = () => {
    for (const b of cluster) b.lanes = laneEnds.length;
    cluster = [];
    laneEnds = [];
  };
  for (const x of entries) {
    const a = Math.max(x.start, s);
    const b = Math.min(x.end, e);
    if (a >= clusterEnd) close();
    let lane = laneEnds.findIndex((t) => t <= a);
    if (lane < 0) {
      lane = laneEnds.length;
      laneEnds.push(b);
    } else {
      laneEnds[lane] = b;
    }
    clusterEnd = Math.max(clusterEnd, b);
    const place: Placement = { top: (a - s) / span, height: (b - a) / span, lane, lanes: 1 };
    if (x.meeting) {
      const block: Block = Object.assign(place, { meeting: x.meeting });
      out.meetings.push(block);
      cluster.push(block);
    } else {
      const block: PlannedBlock = Object.assign(place, { task: x.task! });
      out.planned.push(block);
      cluster.push(block);
    }
  }
  close();
  return out;
}

/** Places the timed meetings alone on a rail (see layoutTimeline). */
export function layoutMeetings(meetings: Meeting[], start: Date, end: Date): Block[] {
  return layoutTimeline(meetings, [], start, end).meetings;
}

/** Where now sits on the rail (0..1), or null outside it. */
export function nowFraction(now: Date, start: Date, end: Date): number | null {
  const span = end.getTime() - start.getTime();
  const at = now.getTime() - start.getTime();
  if (span <= 0 || at < 0 || at > span) return null;
  return at / span;
}

/** The meeting in progress or next: the first timed one not yet ended. */
export function nextMeeting(meetings: Meeting[], now: Date): Meeting | null {
  const t = now.getTime();
  return (
    meetings
      .filter((m) => !m.allDay && ms(m.end) > t)
      .sort((a, b) => ms(a.start) - ms(b.start))[0] ?? null
  );
}

/** A line shown when the calendar can't show (all of) today's meetings. */
export interface CalendarNote {
  text: string;
  sub?: string;
  /** Offer a Settings link (the calendar is switched off). */
  settings?: boolean;
}

/** What the timeline says about the calendar (ruling 2 of the plan); null when the meetings speak for themselves. */
export function calendarNote(state: CalendarState, hasMeetings: boolean): CalendarNote | null {
  switch (state) {
    case "ok":
      return hasMeetings ? null : { text: "No meetings today" };
    case "outlookClosed":
      return hasMeetings
        ? { text: "Saved earlier today", sub: "Open classic Outlook to see changes." }
        : { text: "Open classic Outlook to see your meetings" };
    case "off":
      return { text: "Calendar is off", settings: true };
    default:
      return { text: "Calendar is off", sub: "Your Outlook meetings will show here." };
  }
}

/** Whether a meeting has a link Join can open (OpenURL allows http and https). */
export function joinable(m: Meeting, now: Date): boolean {
  return /^https?:\/\//i.test(m.joinUrl ?? "") && ms(m.end) > now.getTime();
}

/** d rounded up to the next quarter hour of the clock (10:12 → 10:15, 10:15 stays). */
export function roundUp15(d: Date): Date {
  const r = new Date(d.getTime());
  r.setSeconds(0, 0);
  if (r.getTime() < d.getTime()) r.setMinutes(r.getMinutes() + 1);
  const m = r.getMinutes() % 15;
  if (m) r.setMinutes(r.getMinutes() + 15 - m);
  return r;
}

function floor15(d: Date): Date {
  const r = new Date(d.getTime());
  r.setSeconds(0, 0);
  r.setMinutes(r.getMinutes() - (r.getMinutes() % 15));
  return r;
}

/**
 * Where a task planned into gap starts: the gap's start, or now rounded up
 * once the gap has begun. Null when the gap is past or that leaves under a slot.
 */
export function planStart(gap: Gap, now: Date): Date | null {
  if (gap.past) return null;
  const s = Math.max(ms(gap.start), roundUp15(now).getTime());
  return ms(gap.end) - s >= SLOT_MS ? new Date(s) : null;
}

/** The first gap that can still take a task, with the time it would start (P). */
export function nextPlanGap(gaps: Gap[], now: Date): { gap: Gap; at: Date } | null {
  for (const gap of gaps) {
    const at = planStart(gap, now);
    if (at) return { gap, at };
  }
  return null;
}

/**
 * Where a task dropped on gap starts (ruling 17): its plan start, or, over a
 * gap longer than an hour, the quarter hour under the pointer (pointerFrac,
 * 0..1 down the gap), kept so the slot fits and never before now.
 */
export function dropTime(gap: Gap, pointerFrac: number, now: Date): Date | null {
  const first = planStart(gap, now);
  if (!first) return null;
  const a = ms(gap.start);
  const b = ms(gap.end);
  if (b - a <= HOUR) return first;
  const frac = Math.min(Math.max(Number.isFinite(pointerFrac) ? pointerFrac : 0, 0), 1);
  const t = floor15(new Date(a + frac * (b - a))).getTime();
  return new Date(Math.min(Math.max(t, first.getTime()), b - SLOT_MS));
}

export interface TimelineActions {
  join: (m: Meeting) => void;
  settings: () => void;
  /** A gap's Plan button: open the plan popover at anchor. */
  plan: (gap: Gap, anchor: HTMLElement) => void;
  /** A planned block: open the item in the panel. */
  open: (id: string) => void;
  /** A task dragged onto a gap, at the time it lands. */
  drop: (id: string, at: Date) => void;
}

function setVar(node: HTMLElement, name: string, value: number): void {
  node.style.setProperty(name, String(value));
}

/** Draws the timeline column: the calendar note, all-day events and the rail with meetings, free gaps, planned tasks and the now-line. */
export function renderTimeline(box: HTMLElement, day: MyDay, now: Date, act: TimelineActions): void {
  const parts: HTMLElement[] = [el("h2", "myday-col-head", "Today")];
  const timed = day.meetings.filter((m) => !m.allDay);
  const note = calendarNote(day.calendar, day.meetings.length > 0);
  if (note) {
    const n = el("div", "myday-note");
    n.setAttribute("role", "status");
    const icon = el("span", "myday-note-icon");
    icon.innerHTML = icons.calendarDay;
    icon.setAttribute("aria-hidden", "true");
    const body = el("div", "myday-note-body");
    body.append(el("p", "myday-note-text", note.text));
    if (note.sub) body.append(el("p", "myday-note-sub", note.sub));
    if (note.settings) {
      const link = el("button", "btn btn-ghost myday-note-btn", "Settings");
      link.type = "button";
      link.addEventListener("click", act.settings);
      body.append(link);
    }
    n.append(icon, body);
    parts.push(n);
  }
  for (const m of day.meetings.filter((x) => x.allDay)) {
    const a = el("div", "myday-allday");
    a.append(el("span", "myday-allday-label", "All day"), el("span", "myday-allday-text", m.subject));
    parts.push(a);
  }
  if (timed.length || day.gaps.length || day.planned.length) parts.push(rail(day, timed, now, act));
  box.replaceChildren(...parts);
}

function rail(day: MyDay, timed: Meeting[], now: Date, act: TimelineActions): HTMLElement {
  const start = new Date(day.dayStart);
  const end = new Date(day.dayEnd);
  const span = end.getTime() - start.getTime();
  const r = el("div", "myday-rail");
  setVar(r, "--hours", span / HOUR);
  const frac = (t: number) => (t - start.getTime()) / span;

  for (let t = start.getTime(); t <= end.getTime(); t += HOUR) {
    const h = el("span", "myday-hour", clock(new Date(t)));
    h.setAttribute("aria-hidden", "true");
    setVar(h, "--top", frac(t));
    r.append(h);
  }
  for (const g of day.gaps) {
    const a = Math.max(ms(g.start), start.getTime());
    const b = Math.min(ms(g.end), end.getTime());
    if (b <= a) continue;
    r.append(gapBlock(g, now, act, frac(a), (b - a) / span));
  }
  const next = nextMeeting(timed, now);
  const list = el("ul", "myday-meetings");
  list.setAttribute("aria-label", "Meetings");
  const laid = layoutTimeline(timed, day.planned, start, end);
  for (const b of laid.meetings) {
    const m = b.meeting;
    const s = new Date(m.start);
    const e = new Date(m.end);
    const li = el("li", "myday-meeting");
    li.dataset.key = m.key;
    li.classList.toggle("is-past", e.getTime() <= now.getTime());
    li.classList.toggle("is-next", m === next);
    li.classList.toggle("is-split", b.lanes > 1); // side by side: time, subject and a bare Join icon
    setVar(li, "--top", b.top);
    setVar(li, "--height", b.height);
    setVar(li, "--lane", b.lane);
    setVar(li, "--lanes", b.lanes);
    const t = el("time", "myday-meeting-time", clock(s));
    t.dateTime = s.toISOString();
    const subject = el("span", "myday-meeting-subject", m.subject || "(no subject)");
    subject.title = [m.subject, m.location].filter(Boolean).join(" · ");
    li.append(t, subject, el("span", "myday-meeting-dur", durationLabel(e.getTime() - s.getTime())));
    if (m === next) li.append(el("span", "sr-only", " (next)"));
    if (joinable(m, now)) {
      const join = el("button", "btn myday-join");
      join.type = "button";
      join.innerHTML = icons.video;
      join.append(el("span", undefined, "Join"));
      join.setAttribute("aria-label", `Join ${m.subject || "meeting"}`);
      join.classList.add(m === next ? "btn-primary" : "btn-ghost");
      join.addEventListener("click", () => act.join(m));
      li.append(join);
    }
    list.append(li);
  }
  r.append(list);
  if (laid.planned.length) r.append(plannedList(laid.planned, act));
  const at = nowFraction(now, start, end);
  if (at !== null) {
    const line = el("div", "myday-now");
    setVar(line, "--top", at);
    line.append(el("span", "myday-now-label", `now ${clock(now)}`));
    r.append(line);
  }
  return r;
}

/** A free gap: its label, and while it can still take a task a Plan button and a drop target. */
function gapBlock(g: Gap, now: Date, act: TimelineActions, top: number, height: number): HTMLElement {
  const range = clockRange(new Date(g.start), new Date(g.end));
  const gap = el("div", "myday-gap");
  gap.dataset.start = g.start; // the list finds the same gap's Plan button after a redraw
  gap.append(el("span", "myday-gap-label", `Free ${range}`));
  setVar(gap, "--top", top);
  setVar(gap, "--height", height);
  const open = planStart(g, now) !== null;
  gap.classList.toggle("is-past", !open);
  if (!open) return gap;

  const plan = el("button", "btn btn-ghost myday-gap-plan", "Plan");
  plan.type = "button";
  plan.setAttribute("aria-label", `Plan a task into ${range}`);
  plan.addEventListener("click", () => act.plan(g, plan));
  gap.append(plan);

  const carries = (e: DragEvent) => Array.from(e.dataTransfer?.types ?? []).includes(DRAG_ITEM_TYPE);
  gap.addEventListener("dragover", (e) => {
    if (!carries(e)) return;
    e.preventDefault();
    if (e.dataTransfer) e.dataTransfer.dropEffect = "move";
    gap.classList.add("is-drop");
  });
  gap.addEventListener("dragleave", (e) => {
    if (!gap.contains(e.relatedTarget as Node | null)) gap.classList.remove("is-drop");
  });
  gap.addEventListener("drop", (e) => {
    gap.classList.remove("is-drop");
    const id = e.dataTransfer?.getData(DRAG_ITEM_TYPE) ?? "";
    if (!id) return;
    e.preventDefault();
    const box = gap.getBoundingClientRect();
    const at = dropTime(g, box.height > 0 ? (e.clientY - box.top) / box.height : 0, now);
    if (at) act.drop(id, at);
  });
  return gap;
}

/** Planned tasks as 30-minute blocks, in lanes with the meetings; done ones struck through. */
function plannedList(blocks: PlannedBlock[], act: TimelineActions): HTMLElement {
  const list = el("ul", "myday-planned-list");
  list.setAttribute("aria-label", "Planned");
  for (const b of blocks) {
    const p = b.task;
    const it = p.item;
    const done = it.status === "done";
    const li = el("li", "myday-planned");
    li.dataset.id = it.id;
    li.classList.toggle("is-done", done);
    li.classList.toggle("is-split", b.lanes > 1);
    setVar(li, "--top", b.top);
    setVar(li, "--height", b.height);
    setVar(li, "--lane", b.lane);
    setVar(li, "--lanes", b.lanes);
    const btn = el("button", "myday-planned-btn");
    btn.type = "button";
    btn.title = it.text;
    const icon = el("span", "myday-planned-icon");
    icon.innerHTML = icons.check;
    icon.setAttribute("aria-hidden", "true");
    btn.append(el("span", "sr-only", `${clock(new Date(p.start))} `), icon, el("span", "myday-planned-text", it.text));
    if (done) btn.append(el("span", "sr-only", " (done)"));
    btn.addEventListener("click", () => act.open(it.id));
    btn.addEventListener("keydown", (e) => {
      if (e.key !== "Enter" || e.isComposing) return;
      e.preventDefault(); // no click as well
      act.open(it.id);
    });
    li.append(btn);
    list.append(li);
  }
  return list;
}
