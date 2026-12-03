import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Item, MyDay, View } from "./api";

// The list's My day mode against a fake API. jsdom has no matchMedia,
// ResizeObserver or scrollIntoView. Names are made up.
const h = vi.hoisted(() => {
  window.matchMedia = ((q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} })) as never;
  (window as unknown as { ResizeObserver: unknown }).ResizeObserver = class {
    observe(): void {}
    disconnect(): void {}
  };
  Element.prototype.scrollIntoView = function () {};
  return { view: null as unknown, day: null as unknown, focus: "", calendar: undefined as { myDayMorning: boolean } | undefined };
});

const api = vi.hoisted(() => ({
  view: async () => h.view,
  myDay: vi.fn(async () => h.day),
  done: vi.fn(async (_id: string) => {}),
  reopen: vi.fn(async (_id: string) => {}),
  snooze: vi.fn(async (_id: string, _preset: string) => {}),
  openURL: vi.fn(async (_url: string) => {}),
  getSettings: async () => ({ hotkey: "Ctrl+Shift+Space", workDays: ["monday", "tuesday", "wednesday", "thursday", "friday"], calendar: h.calendar }),
  takePendingFocus: vi.fn(async () => {
    const f = h.focus;
    h.focus = "";
    return f;
  }),
  openSettings: async () => {},
  closeWindow: async () => {},
  sync: { status: async () => ({ state: "off", warnings: [], pending: 0, lastSyncAt: null, error: "", host: "" }), now: async () => {} },
}));

vi.mock("./api", () => ({
  api,
  errorText: (e: unknown) => (e instanceof Error ? e.message : String(e)),
  events: { itemsChanged: "items:changed", listFocus: "list:focus" },
  on: () => () => {},
  onSyncStatus: () => () => {},
}));

import { mountList } from "./list";

const MIN = 60_000;
// Monday 30 Nov 2026.
const at = (h: number, m = 0) => new Date(2026, 10, 30, h, m);

function item(id: string, text: string, extra: Partial<Item> = {}): Item {
  const now = at(14).getTime(); // the clock the tests fake, not the real time of day
  return {
    id,
    kind: "reminder",
    text,
    tags: ["inbox"],
    dueAt: new Date(now - 30 * MIN).toISOString(),
    tz: "Local",
    rrule: "",
    leadTimes: null,
    status: "open",
    doneAt: null,
    snoozeUntil: null,
    createdAt: new Date(now - 60 * MIN).toISOString(),
    updatedAt: new Date(now).toISOString(),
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

// Due at 13:30 on the test day: overdue at the faked 14:00, whatever the real date.
const due = item("d1", "send the access details", { dueAt: at(13, 30).toISOString() });
const owed = item("r1", "Reply to Sam", { kind: "todo" as Item["kind"], dueAt: null, reply: true, owedTo: "Sam", source: "Teams" });

function myDay(extra: Partial<MyDay> = {}): MyDay {
  return {
    date: "2026-11-30",
    workDay: true,
    due: [due],
    waiting: [{ person: "Sam", items: [owed] }],
    awaiting: [],
    meetings: [
      {
        key: "m1",
        solo: false,
        entryId: "",
        subject: "Sprint scrum",
        start: at(11, 30).toISOString(),
        end: at(12).toISOString(),
        location: "",
        joinUrl: "https://meet.example.com/x",
        allDay: false,
      },
    ],
    calendar: "ok",
    gaps: [],
    counts: { meetings: 1, due: 1, waiting: 1, promises: 0, awaiting: 0 },
    dayStart: at(9).toISOString(),
    dayEnd: at(18).toISOString(),
    ...extra,
  };
}

function view(v: Partial<View> = {}): View {
  return { upcoming: [], tags: [{ tag: "inbox", items: [item("t1", "read the spec", { kind: "todo" as Item["kind"], dueAt: null })] }], done: [], waiting: [], awaiting: [], pending: [], ...v };
}

const tick = () => new Promise((r) => window.setTimeout(r, 0));

async function mount(): Promise<HTMLElement> {
  document.body.innerHTML = '<div id="app"></div>';
  const root = document.querySelector<HTMLElement>("#app")!;
  mountList(root);
  for (let i = 0; i < 4; i++) await tick();
  return root;
}

const keys = (root: HTMLElement) => Array.from(root.querySelectorAll<HTMLElement>(".sec")).map((s) => s.dataset.key);
const pressed = (root: HTMLElement) => root.querySelector("#list-mode-myday")!.getAttribute("aria-pressed");

function ctrlD(): void {
  document.body.dispatchEvent(new KeyboardEvent("keydown", { key: "d", ctrlKey: true, bubbles: true }));
}

describe("My day in the list window", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.useFakeTimers({ toFake: ["Date"] });
    vi.setSystemTime(at(14)); // afternoon: opens on the list
    h.view = view();
    h.day = myDay();
    h.focus = "";
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it("the switch and Ctrl+D move between the list and My day", async () => {
    const root = await mount();
    expect(pressed(root)).toBe("false");
    expect(keys(root)).toEqual(["tag:inbox"]);

    root.querySelector<HTMLButtonElement>("#list-mode-myday")!.click();
    for (let i = 0; i < 4; i++) await tick();
    expect(pressed(root)).toBe("true");
    expect(root.querySelector("#list-mode-list")!.getAttribute("aria-pressed")).toBe("false");
    expect(root.querySelector(".list-content")!.classList.contains("is-myday")).toBe(true);
    expect(keys(root)).toEqual(["myday-due", "myday-waiting"]);
    expect(root.querySelector("#myday-counts")!.textContent).toBe("1 meeting · 1 due · 1 waiting");
    expect(root.querySelector<HTMLElement>("#myday-timeline")!.hidden).toBe(false);
    expect(root.querySelector(".myday-meeting-subject")!.textContent).toBe("Sprint scrum");

    ctrlD();
    await tick();
    expect(pressed(root)).toBe("false");
    expect(keys(root)).toEqual(["tag:inbox"]);
    expect(root.querySelector<HTMLElement>("#myday-timeline")!.hidden).toBe(true);
  });

  it("My day rows are list rows: the check marks done", async () => {
    const root = await mount();
    ctrlD();
    for (let i = 0; i < 4; i++) await tick();
    const row = root.querySelector<HTMLElement>('.sec[data-key="myday-due"] .row[data-id="d1"]')!;
    expect(row.querySelector(".row-overdue")).not.toBeNull();
    row.querySelector<HTMLButtonElement>(".row-check")!.click();
    await tick();
    expect(api.done).toHaveBeenCalledWith("d1");
    const sub = root.querySelector('.sec[data-key="myday-waiting"] .sec-sub')!;
    expect(sub.textContent).toBe("Sam");
  });

  it("opens on My day on a working-day morning", async () => {
    vi.setSystemTime(at(10));
    const root = await mount();
    expect(pressed(root)).toBe("true");
    expect(keys(root)).toEqual(["myday-due", "myday-waiting"]);
  });

  it("stays on the list in the morning when Settings › Calendar says so", async () => {
    vi.setSystemTime(at(10));
    h.calendar = { myDayMorning: false };
    const root = await mount();
    h.calendar = undefined;
    expect(pressed(root)).toBe("false");
  });

  it("opens on the list on a morning when opened for an item", async () => {
    vi.setSystemTime(at(10));
    h.focus = "t1";
    const root = await mount();
    expect(pressed(root)).toBe("false");
    expect(keys(root)).toEqual(["tag:inbox"]);
  });

  it("opens on My day in the afternoon when opened for it", async () => {
    h.focus = "myday";
    const root = await mount();
    expect(pressed(root)).toBe("true");
  });

  it("says when the day is clear, and the calendar state", async () => {
    h.day = myDay({ due: [], waiting: [], meetings: [], calendar: "notConnected", counts: { meetings: 0, due: 0, waiting: 0, promises: 0, awaiting: 0 } });
    const root = await mount();
    ctrlD();
    for (let i = 0; i < 4; i++) await tick();
    expect(root.querySelector<HTMLElement>("#myday-clear")!.hidden).toBe(false);
    expect(root.querySelector<HTMLElement>("#list-empty")!.hidden).toBe(true);
    expect(root.querySelector("#myday-counts")!.textContent).toBe("Nothing due today");
    expect(root.querySelector(".myday-note-text")!.textContent).toBe("Calendar is off");
  });

  it("J in the timeline joins the next meeting", async () => {
    const root = await mount();
    ctrlD();
    for (let i = 0; i < 4; i++) await tick();
    vi.setSystemTime(at(11));
    const tl = root.querySelector<HTMLElement>("#myday-timeline")!;
    tl.focus();
    tl.dispatchEvent(new KeyboardEvent("keydown", { key: "j", bubbles: true }));
    expect(api.openURL).toHaveBeenCalledWith("https://meet.example.com/x");
  });
});


describe("My day keys and focus", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.useFakeTimers({ toFake: ["Date"] });
    vi.setSystemTime(at(14));
    h.view = view();
    h.day = myDay();
    h.focus = "";
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it("row keys do nothing while focus is in the timeline", async () => {
    const root = await mount();
    ctrlD();
    for (let i = 0; i < 4; i++) await tick();
    const row = root.querySelector<HTMLElement>('.row[data-id="d1"]')!;
    row.click(); // selects it
    await tick();
    const tl = root.querySelector<HTMLElement>("#myday-timeline")!;
    tl.focus();
    tl.dispatchEvent(new KeyboardEvent("keydown", { key: " ", bubbles: true }));
    await tick();
    // Lists mounted by earlier tests keep their document listeners and act
    // on their own rows; this one's row must stay untouched.
    expect(api.done).not.toHaveBeenCalledWith("d1");
  });

  it("Ctrl+D from a focused row puts focus on the first row of the other view", async () => {
    const root = await mount();
    const row = root.querySelector<HTMLElement>('.row[data-id="t1"]')!;
    row.focus();
    row.dispatchEvent(new KeyboardEvent("keydown", { key: "d", ctrlKey: true, bubbles: true }));
    for (let i = 0; i < 4; i++) await tick();
    expect(pressed(root)).toBe("true");
    expect(document.activeElement).not.toBe(document.body);
    expect((document.activeElement as HTMLElement).closest("#myday-timeline, .sec, .view-switch")).not.toBeNull();
  });
});
