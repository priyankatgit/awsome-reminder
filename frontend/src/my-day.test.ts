import { describe, expect, it, vi } from "vitest";
import type { Meeting, MyDay } from "./api";

// jsdom has no matchMedia (dom.ts reads it at load).
vi.hoisted(() => {
  window.matchMedia = ((q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} })) as never;
});
vi.mock("./api", () => ({}));
import { calendarNote, clockRange, durationLabel, headerLine, layoutMeetings, nextMeeting, nowFraction, renderTimeline, shouldOpenMyDay } from "./my-day";

// Monday 30 Nov 2026, local time. Names are made up.
const at = (h: number, m = 0) => new Date(2026, 10, 30, h, m);
const WORK = ["monday", "tuesday", "wednesday", "thursday", "friday"];

function meeting(key: string, start: Date, end: Date, extra: Partial<Meeting> = {}): Meeting {
  return { key, subject: `Meeting ${key}`, start: start.toISOString(), end: end.toISOString(), location: "", joinUrl: "", allDay: false, solo: false, entryId: "", ...extra };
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

describe("renderTimeline", () => {
  const actions = () => ({ join: vi.fn(), settings: vi.fn() });

  it("draws meetings, free gaps and the now-line; Join on meetings not yet ended", () => {
    const box = document.createElement("div");
    const past = meeting("past", at(9, 30), at(9, 45), { joinUrl: "https://meet.example.com/a" });
    const next = meeting("next", at(11, 30), at(12, 30), { joinUrl: "https://meet.example.com/b" });
    const noLink = meeting("room", at(16), at(17));
    const act = actions();
    renderTimeline(
      box,
      day({ meetings: [past, next, noLink], gaps: [{ start: at(12, 30).toISOString(), end: at(16).toISOString() }], counts: { meetings: 3, due: 0, waiting: 0, promises: 0, awaiting: 0 } }),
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
    expect(box.querySelector(".myday-gap")!.textContent).toBe("Free 12:30–16:00");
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
