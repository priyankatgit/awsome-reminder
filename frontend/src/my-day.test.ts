import { describe, expect, it, vi } from "vitest";
import type { Gap, Item, Meeting, MyDay } from "./api";

// jsdom has no matchMedia (dom.ts reads it at load).
vi.hoisted(() => {
  window.matchMedia = ((q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} })) as never;
});
vi.mock("./api", () => ({}));
import {
  SLOT_MS,
  calendarNote,
  clockRange,
  dropTime,
  durationLabel,
  headerLine,
  layoutMeetings,
  layoutTimeline,
  nextMeeting,
  nextPlanGap,
  nowFraction,
  planStart,
  renderTimeline,
  roundUp15,
  shouldOpenMyDay,
} from "./my-day";

// Monday 30 Nov 2026, local time. Names are made up.
const at = (h: number, m = 0) => new Date(2026, 10, 30, h, m);
const WORK = ["monday", "tuesday", "wednesday", "thursday", "friday"];

function meeting(key: string, start: Date, end: Date, extra: Partial<Meeting> = {}): Meeting {
  return { key, subject: `Meeting ${key}`, start: start.toISOString(), end: end.toISOString(), location: "", joinUrl: "", allDay: false, solo: false, entryId: "", ...extra };
}

function gap(start: Date, end: Date, past = false): Gap {
  return { start: start.toISOString(), end: end.toISOString(), past, fits: [] };
}

function task(id: string, text: string, extra: Partial<Item> = {}): Item {
  return {
    id,
    kind: "todo",
    text,
    tags: ["acme"],
    dueAt: null,
    tz: "Local",
    rrule: "",
    leadTimes: null,
    status: "open",
    doneAt: null,
    snoozeUntil: null,
    createdAt: at(8).toISOString(),
    updatedAt: at(8).toISOString(),
    updatedBy: "test",
    priority: "",
    description: "",
    reply: false,
    owedTo: "",
    source: "",
    replyOutcome: "",
    ...extra,
  } as Item;
}

function day(extra: Partial<MyDay> = {}): MyDay {
  return {
    date: "2026-11-30",
    workDay: true,
    due: [],
    waiting: [],
    awaiting: [],
    meetings: [],
    calendar: "ok",
    gaps: [],
    counts: { meetings: 0, due: 0, waiting: 0, promises: 0, awaiting: 0 },
    dayStart: at(9).toISOString(),
    dayEnd: at(18).toISOString(),
    planned: [],
    plannable: [],
    ...extra,
  };
}

describe("headerLine", () => {
  it("joins the non-zero counts", () => {
    expect(headerLine({ meetings: 4, due: 3, waiting: 2, promises: 1, awaiting: 0 })).toBe("4 meetings · 3 due · 2 waiting · 1 promise");
    expect(headerLine({ meetings: 1, due: 0, waiting: 0, promises: 2, awaiting: 0 })).toBe("1 meeting · 2 promises");
    expect(headerLine({ meetings: 0, due: 0, waiting: 0, promises: 0, awaiting: 0 })).toBe("Nothing due today");
  });
});

describe("shouldOpenMyDay", () => {
  it("is true on a working day before noon only", () => {
    expect(shouldOpenMyDay(at(11, 59), WORK)).toBe(true);
    expect(shouldOpenMyDay(at(12, 0), WORK)).toBe(false);
    expect(shouldOpenMyDay(new Date(2026, 11, 5, 9), WORK)).toBe(false); // Saturday
  });
});

describe("labels", () => {
  it("formats ranges and durations", () => {
    expect(clockRange(at(13, 30), at(16))).toBe("13:30–16:00");
    expect(durationLabel(15 * 60_000)).toBe("15m");
    expect(durationLabel(60 * 60_000)).toBe("1h");
    expect(durationLabel(90 * 60_000)).toBe("1h 30m");
  });
});

describe("layoutMeetings", () => {
  it("puts overlapping meetings side by side and lets later ones take the full width", () => {
    const a = meeting("a", at(10), at(11));
    const b = meeting("b", at(10, 30), at(11, 30));
    const c = meeting("c", at(12), at(13));
    const blocks = layoutMeetings([c, b, a], at(9), at(18));
    expect(blocks.map((x) => [x.meeting.key, x.lane, x.lanes])).toEqual([
      ["a", 0, 2],
      ["b", 1, 2],
      ["c", 0, 1],
    ]);
    expect(blocks[0].top).toBeCloseTo(1 / 9);
    expect(blocks[0].height).toBeCloseTo(1 / 9);
  });

  it("reuses a lane freed inside a cluster", () => {
    const long = meeting("long", at(10), at(13));
    const x = meeting("x", at(10), at(11));
    const y = meeting("y", at(11), at(12));
    const blocks = layoutMeetings([long, x, y], at(9), at(18));
    expect(blocks.map((b) => [b.meeting.key, b.lane, b.lanes])).toEqual([
      ["x", 0, 2],
      ["long", 1, 2],
      ["y", 0, 2],
    ]);
  });

  it("clips to the rail and skips all-day events", () => {
    const early = meeting("early", at(7), at(9, 30));
    const allDay = meeting("all", at(0), at(24), { allDay: true });
    const [b, ...rest] = layoutMeetings([early, allDay], at(9), at(18));
    expect(rest).toEqual([]);
    expect(b.top).toBe(0);
    expect(b.height).toBeCloseTo(0.5 / 9);
  });
});

describe("layoutTimeline", () => {
  const planned = (id: string, start: Date, extra: Partial<Item> = {}) => ({ item: task(id, `task ${id}`, extra), start: start.toISOString() });

  it("puts two planned tasks at the same time side by side", () => {
    const { meetings, planned: blocks } = layoutTimeline([], [planned("a", at(10)), planned("b", at(10))], at(9), at(18));
    expect(meetings).toEqual([]);
    expect(blocks.map((b) => [b.task.item.id, b.lane, b.lanes])).toEqual([
      ["a", 0, 2],
      ["b", 1, 2],
    ]);
    expect(blocks[0].top).toBeCloseTo(1 / 9);
    expect(blocks[0].height).toBeCloseTo(0.5 / 9);
  });

  it("shares lanes between a meeting and a task planned at its start; the meeting keeps the first lane", () => {
    const m = meeting("m", at(10), at(11));
    const { meetings, planned: blocks } = layoutTimeline([m], [planned("a", at(10))], at(9), at(18));
    expect(meetings.map((b) => [b.meeting.key, b.lane, b.lanes])).toEqual([["m", 0, 2]]);
    expect(blocks.map((b) => [b.task.item.id, b.lane, b.lanes])).toEqual([["a", 1, 2]]);
  });

  it("leaves a planned task after a meeting full width", () => {
    const { meetings, planned: blocks } = layoutTimeline([meeting("m", at(10), at(11))], [planned("a", at(11))], at(9), at(18));
    expect(meetings[0].lanes).toBe(1);
    expect(blocks[0].lanes).toBe(1);
  });
});

describe("now and next", () => {
  it("places now on the rail, null outside", () => {
    expect(nowFraction(at(13, 30), at(9), at(18))).toBeCloseTo(0.5);
    expect(nowFraction(at(8), at(9), at(18))).toBeNull();
    expect(nowFraction(at(19), at(9), at(18))).toBeNull();
  });

  it("next is the first timed meeting not yet ended", () => {
    const ended = meeting("ended", at(9), at(10));
    const running = meeting("running", at(10), at(11));
    const allDay = meeting("all", at(0), at(24), { allDay: true });
    expect(nextMeeting([allDay, ended, running], at(10, 30))?.key).toBe("running");
    expect(nextMeeting([ended], at(10, 30))).toBeNull();
  });
});

describe("calendarNote", () => {
  it("says why meetings are missing", () => {
    expect(calendarNote("ok", true)).toBeNull();
    expect(calendarNote("ok", false)?.text).toBe("No meetings today");
    expect(calendarNote("outlookClosed", false)?.text).toBe("Open classic Outlook to see your meetings");
    expect(calendarNote("outlookClosed", true)?.sub).toBe("Open classic Outlook to see changes.");
    expect(calendarNote("off", false)).toEqual({ text: "Calendar is off", settings: true });
    expect(calendarNote("notConnected", false)).toEqual({ text: "Calendar is off", sub: "Your Outlook meetings will show here." });
  });
});

describe("planning times", () => {
  it("rounds up to the next 15 minutes", () => {
    expect(roundUp15(at(10, 12))).toEqual(at(10, 15));
    expect(roundUp15(at(10, 15))).toEqual(at(10, 15));
    expect(roundUp15(new Date(2026, 10, 30, 10, 15, 1))).toEqual(at(10, 30));
    expect(roundUp15(at(10, 50))).toEqual(at(11));
    expect(SLOT_MS).toBe(30 * 60_000);
  });

  it("plans from the gap's start or from now rounded up; null when under 30 minutes are left or the gap is past", () => {
    expect(planStart(gap(at(10), at(12)), at(10, 12))).toEqual(at(10, 15));
    expect(planStart(gap(at(11), at(12)), at(10, 12))).toEqual(at(11));
    expect(planStart(gap(at(17), at(17, 30)), at(17, 10))).toBeNull();
    expect(planStart(gap(at(14), at(16), true), at(10))).toBeNull();
  });

  it("finds the next gap that can still take a task", () => {
    const gaps = [gap(at(9), at(10), true), gap(at(17), at(17, 30)), gap(at(11), at(12))];
    expect(nextPlanGap(gaps, at(10, 12))).toEqual({ gap: gaps[1], at: at(17) });
    expect(nextPlanGap(gaps, at(17, 10))).toBeNull();
    expect(nextPlanGap([gap(at(9), at(10), true), gap(at(11), at(12))], at(10, 12))?.at).toEqual(at(11));
  });

  it("drops at the gap's start, or at the 15-minute mark under the pointer in a gap over an hour", () => {
    expect(dropTime(gap(at(11), at(12)), 0.9, at(10))).toEqual(at(11));
    expect(dropTime(gap(at(11), at(13)), 0.5, at(10))).toEqual(at(12));
    expect(dropTime(gap(at(11), at(13)), 0.6, at(10))).toEqual(at(12, 0)); // 12:12 → 12:00
    expect(dropTime(gap(at(11), at(13)), 0.99, at(10))).toEqual(at(12, 30));
    expect(dropTime(gap(at(11), at(13)), 0, at(11, 40))).toEqual(at(11, 45)); // never before now
    expect(dropTime(gap(at(11), at(13), true), 0.5, at(10))).toBeNull();
  });
});

describe("renderTimeline", () => {
  const actions = () => ({ join: vi.fn(), settings: vi.fn(), plan: vi.fn(), open: vi.fn(), drop: vi.fn() });

  it("draws the rail for gaps without meetings, with a Plan button on gaps still ahead", () => {
    const box = document.createElement("div");
    const act = actions();
    const g = gap(at(10, 15), at(17, 30));
    renderTimeline(box, day({ calendar: "ok", gaps: [gap(at(9), at(10), true), g] }), at(10, 12), act);
    expect(box.querySelector(".myday-rail")).not.toBeNull();
    const gaps = Array.from(box.querySelectorAll<HTMLElement>(".myday-gap"));
    expect(gaps.map((x) => x.querySelector(".myday-gap-label")!.textContent)).toEqual(["Free 09:00–10:00", "Free 10:15–17:30"]);
    expect(gaps[0].classList.contains("is-past")).toBe(true);
    expect(gaps[0].querySelector(".myday-gap-plan")).toBeNull();
    const plan = gaps[1].querySelector<HTMLButtonElement>(".myday-gap-plan")!;
    expect(plan.textContent).toBe("Plan");
    expect(plan.getAttribute("aria-label")).toBe("Plan a task into 10:15–17:30");
    plan.click();
    expect(act.plan).toHaveBeenCalledWith(g, plan);
  });

  it("draws planned blocks; done ones struck through; click and Enter open the item", () => {
    const box = document.createElement("div");
    const act = actions();
    const planned = [
      { item: task("a", "Send Acme the revised SOW"), start: at(11).toISOString() },
      { item: task("b", "File expenses", { status: "done" as Item["status"] }), start: at(9, 30).toISOString() },
    ];
    renderTimeline(box, day({ planned }), at(10), act);
    const list = box.querySelector(".myday-planned-list")!;
    expect(list.getAttribute("aria-label")).toBe("Planned");
    const blocks = Array.from(list.querySelectorAll<HTMLElement>("li.myday-planned"));
    // In time order.
    expect(blocks.map((b) => b.querySelector(".myday-planned-text")!.textContent)).toEqual(["File expenses", "Send Acme the revised SOW"]);
    const [done, open] = blocks;
    expect(done.classList.contains("is-done")).toBe(true);
    expect(open.classList.contains("is-done")).toBe(false);
    expect(open.style.getPropertyValue("--top")).toBe(String(2 / 9));
    expect(Number(open.style.getPropertyValue("--height"))).toBeCloseTo(0.5 / 9);
    expect(open.style.getPropertyValue("--lanes")).toBe("1");
    expect(open.querySelector(".icon, svg")).not.toBeNull();
    open.querySelector<HTMLButtonElement>("button")!.click();
    expect(act.open).toHaveBeenCalledWith("a");
    act.open.mockClear();
    const enter = new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true });
    done.querySelector<HTMLButtonElement>("button")!.dispatchEvent(enter);
    expect(enter.defaultPrevented).toBe(true);
    expect(act.open).toHaveBeenCalledTimes(1);
    expect(act.open).toHaveBeenCalledWith("b");
  });

  it("lays planned blocks out in lanes with meetings, so neither hides the other's Join", () => {
    const box = document.createElement("div");
    const act = actions();
    const m = meeting("m", at(10), at(11), { joinUrl: "https://meet.example.com/m" });
    const planned = [
      { item: task("a", "Send Acme the revised SOW"), start: at(10).toISOString() },
      { item: task("b", "File expenses"), start: at(14).toISOString() },
      { item: task("c", "Review the board deck"), start: at(14).toISOString() },
    ];
    renderTimeline(box, day({ meetings: [m], planned }), at(9, 30), act);
    const li = box.querySelector<HTMLElement>(".myday-meeting")!;
    expect(li.style.getPropertyValue("--lanes")).toBe("2");
    expect(li.style.getPropertyValue("--lane")).toBe("0");
    expect(li.classList.contains("is-split")).toBe(true);
    expect(li.querySelector(".myday-join")).not.toBeNull();
    const blocks = Array.from(box.querySelectorAll<HTMLElement>("li.myday-planned"));
    expect(blocks.map((b) => [b.dataset.id, b.style.getPropertyValue("--lane"), b.style.getPropertyValue("--lanes")])).toEqual([
      ["a", "1", "2"],
      ["b", "0", "2"],
      ["c", "1", "2"],
    ]);
  });

  it("drops a dragged task on a gap at the time under the pointer", () => {
    const box = document.createElement("div");
    const act = actions();
    renderTimeline(box, day({ gaps: [gap(at(11), at(12))] }), at(10), act);
    const g = box.querySelector<HTMLElement>(".myday-gap")!;
    const ev = (type: string) => {
      const e = new Event(type, { bubbles: true, cancelable: true });
      Object.defineProperty(e, "dataTransfer", { value: { types: ["text/x-item-id"], getData: (t: string) => (t === "text/x-item-id" ? "a" : ""), dropEffect: "" } });
      Object.defineProperty(e, "clientY", { value: 0 });
      return e;
    };
    const over = ev("dragover");
    g.dispatchEvent(over);
    expect(over.defaultPrevented).toBe(true);
    expect(g.classList.contains("is-drop")).toBe(true);
    g.dispatchEvent(ev("drop"));
    expect(act.drop).toHaveBeenCalledWith("a", at(11));
    expect(g.classList.contains("is-drop")).toBe(false);
  });

  it("draws meetings, free gaps and the now-line; Join on meetings not yet ended", () => {
    const box = document.createElement("div");
    const past = meeting("past", at(9, 30), at(9, 45), { joinUrl: "https://meet.example.com/a" });
    const next = meeting("next", at(11, 30), at(12, 30), { joinUrl: "https://meet.example.com/b" });
    const noLink = meeting("room", at(16), at(17));
    const act = actions();
    renderTimeline(
      box,
      day({ meetings: [past, next, noLink], gaps: [gap(at(12, 30), at(16))], counts: { meetings: 3, due: 0, waiting: 0, promises: 0, awaiting: 0 } }),
      at(10, 12),
      act,
    );
    const items = Array.from(box.querySelectorAll<HTMLElement>(".myday-meeting"));
    expect(items.map((i) => i.dataset.key)).toEqual(["past", "next", "room"]);
    expect(items[0].classList.contains("is-past")).toBe(true);
    expect(items[1].classList.contains("is-next")).toBe(true);
    expect(items[0].querySelector(".myday-join")).toBeNull();
    expect(items[2].querySelector(".myday-join")).toBeNull();
    const join = items[1].querySelector<HTMLButtonElement>(".myday-join")!;
    expect(join.getAttribute("aria-label")).toBe("Join Meeting next");
    join.click();
    expect(act.join).toHaveBeenCalledWith(next);
    expect(box.querySelector(".myday-gap-label")!.textContent).toBe("Free 12:30–16:00");
    expect(box.querySelector(".myday-now")!.textContent).toBe("now 10:12");
    expect(box.querySelector(".myday-note")).toBeNull();
  });

  it("shows the calendar note and no rail without meetings", () => {
    const box = document.createElement("div");
    const act = actions();
    renderTimeline(box, day({ calendar: "notConnected" }), at(10), act);
    expect(box.querySelector(".myday-rail")).toBeNull();
    expect(box.querySelector(".myday-note-text")!.textContent).toBe("Calendar is off");
    expect(box.querySelector(".myday-note-sub")!.textContent).toBe("Your Outlook meetings will show here.");
    expect(box.querySelector(".myday-note-btn")).toBeNull();

    renderTimeline(box, day({ calendar: "off" }), at(10), act);
    box.querySelector<HTMLButtonElement>(".myday-note-btn")!.click();
    expect(act.settings).toHaveBeenCalled();

    renderTimeline(box, day({ calendar: "outlookClosed" }), at(10), act);
    expect(box.querySelector(".myday-note-text")!.textContent).toBe("Open classic Outlook to see your meetings");
  });

  it("lists all-day events above the rail", () => {
    const box = document.createElement("div");
    renderTimeline(box, day({ meetings: [meeting("h", at(0), at(24), { allDay: true, subject: "Team offsite" })] }), at(10), actions());
    expect(box.querySelector(".myday-allday")!.textContent).toBe("All dayTeam offsite");
    expect(box.querySelector(".myday-rail")).toBeNull();
  });
});
