import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Gap, Item, MyDay, View } from "./api";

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
  planAt: vi.fn(async (id: string, _at: Date) => ({ id, dueAt: null as string | null, snoozeUntil: null as string | null })),
  restoreTimes: vi.fn(async (_ts: unknown[]) => {}),
  // The panel (a planned block opens it): loads, never gets its item.
  ai: { status: async () => ({ state: "off" }), summarizeItem: async () => [] },
  itemDetail: () => new Promise(() => {}),
  widenList: async () => {},
  restoreListWidth: async () => {},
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
    planned: [],
    plannable: [],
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

  it("opens on My day on a working-day morning when Settings › Calendar asks for it", async () => {
    vi.setSystemTime(at(10));
    h.calendar = { myDayMorning: true };
    const root = await mount();
    h.calendar = undefined;
    expect(pressed(root)).toBe("true");
    expect(keys(root)).toEqual(["myday-due", "myday-waiting"]);
  });

  it("opens on the list in the morning by default", async () => {
    vi.setSystemTime(at(10));
    const root = await mount();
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

describe("Planning from My day", () => {
  // Lists mounted by earlier tests keep their document listeners and act on
  // their own rows, so each test plans its own item and checks its own root.
  const task = (id: string, text: string) => item(id, text, { kind: "todo" as Item["kind"], dueAt: null });
  const gap = (a: Date, b: Date, fits: string[] = [], past = false): Gap => ({ start: a.toISOString(), end: b.toISOString(), past, fits });

  beforeEach(() => {
    vi.clearAllMocks();
    vi.useFakeTimers({ toFake: ["Date"] });
    vi.setSystemTime(at(14)); // Monday 14:00
    h.view = view();
    h.focus = "";
  });
  afterEach(() => {
    vi.useRealTimers();
    api.planAt.mockReset();
    document.querySelectorAll(".plan-popover").forEach((n) => n.remove());
  });

  async function openDay(d: MyDay): Promise<HTMLElement> {
    h.day = d;
    const root = await mount();
    ctrlD();
    for (let i = 0; i < 4; i++) await tick();
    return root;
  }

  const press = (key: string) => document.body.dispatchEvent(new KeyboardEvent("keydown", { key, bubbles: true }));
  const toastText = (root: HTMLElement) => root.querySelector("#list-toast-text")!.textContent;

  it("the Plan button opens the popover with the gap's suggestions; a pick plans it at the gap's start", async () => {
    const a = task("pa", "File expenses");
    const b = task("pb", "Review the board deck");
    const c = task("pc", "Book the venue");
    const root = await openDay(myDay({ gaps: [gap(at(15), at(16, 30), ["pb", "pa"])], plannable: [b, a, c] }));
    root.querySelector<HTMLButtonElement>(".myday-gap-plan")!.click();
    const pop = document.querySelector<HTMLElement>(".plan-popover")!;
    expect(pop).not.toBeNull();
    const opts = Array.from(pop.querySelectorAll<HTMLElement>(".plan-option"));
    expect(opts.map((o) => o.querySelector(".plan-option-text")!.textContent)).toEqual(["Review the board deck", "File expenses"]);
    opts[1].click();
    for (let i = 0; i < 3; i++) await tick();
    expect(api.planAt).toHaveBeenCalledWith("pa", at(15));
    expect(document.querySelector(".plan-popover")).toBeNull();
    expect(toastText(root)).toBe("Planned 15:00");
  });

  it("the timeline holds still under the open popover across a minute tick, and catches up once it closes", async () => {
    const a = task("pt", "File expenses");
    const root = await openDay(myDay({ gaps: [gap(at(15), at(16, 30), ["pt"])], plannable: [a] }));
    const btn = root.querySelector<HTMLButtonElement>(".myday-gap-plan")!;
    btn.click();
    expect(document.querySelector(".plan-popover")).not.toBeNull();
    vi.setSystemTime(at(14, 1));
    root.querySelector<HTMLInputElement>("#list-search")!.dispatchEvent(new Event("input")); // a render
    expect(root.querySelector(".myday-gap-plan")).toBe(btn);
    expect(btn.isConnected).toBe(true);
    expect(root.querySelector(".myday-now-label")!.textContent).toBe("now 14:00");

    document.querySelector<HTMLElement>(".plan-popover")!.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
    for (let i = 0; i < 2; i++) await tick();
    expect(document.querySelector(".plan-popover")).toBeNull();
    expect(root.querySelector(".myday-now-label")!.textContent).toBe("now 14:01");
    // The Plan button was redrawn: focus goes to the same gap's new one.
    const again = root.querySelector<HTMLButtonElement>(".myday-gap-plan")!;
    expect(again).not.toBe(btn);
    expect(document.activeElement).toBe(again);
  });

  it("a pick after the chosen gap has passed plans into the next gap", async () => {
    const a = task("pf", "File expenses");
    const root = await openDay(myDay({ gaps: [gap(at(14), at(14, 30), ["pf"]), gap(at(15), at(16), ["pf"])], plannable: [a] }));
    root.querySelector<HTMLButtonElement>(".myday-gap-plan")!.click();
    vi.setSystemTime(at(14, 10)); // 14:15–14:30 no longer holds a slot
    document.querySelector<HTMLElement>(".plan-popover .plan-option")!.click();
    for (let i = 0; i < 3; i++) await tick();
    expect(api.planAt).toHaveBeenCalledWith("pf", at(15));
    expect(toastText(root)).toBe("Planned 15:00");
  });

  it("a late pick with no gap left says so", async () => {
    const a = task("pz", "File expenses");
    const root = await openDay(myDay({ gaps: [gap(at(14), at(14, 30), ["pz"])], plannable: [a] }));
    root.querySelector<HTMLButtonElement>(".myday-gap-plan")!.click();
    vi.setSystemTime(at(14, 10));
    document.querySelector<HTMLElement>(".plan-popover .plan-option")!.click();
    for (let i = 0; i < 3; i++) await tick();
    expect(api.planAt).not.toHaveBeenCalledWith("pz", expect.anything());
    expect(toastText(root)).toBe("No free time left today");
  });

  it("P plans the selected Due row into the next gap, from now rounded up; Undo restores it", async () => {
    vi.setSystemTime(at(14, 5));
    const d = item("pd", "Send the draft", { dueAt: at(13).toISOString() });
    const before = { id: "pd", dueAt: at(13).toISOString(), snoozeUntil: null };
    api.planAt.mockImplementation(async (id: string) => (id === "pd" ? before : { id, dueAt: null, snoozeUntil: null }));
    const root = await openDay(myDay({ due: [d], gaps: [gap(at(12), at(13), [], true), gap(at(13, 30), at(16))], plannable: [d] }));
    press("ArrowDown"); // selects the first row
    press("p");
    for (let i = 0; i < 3; i++) await tick();
    expect(api.planAt).toHaveBeenCalledWith("pd", at(14, 15));
    expect(toastText(root)).toBe("Planned 14:15");
    root.querySelector<HTMLButtonElement>("#list-toast-action")!.click();
    expect(api.restoreTimes).toHaveBeenCalledWith([before]);
  });

  it("P with no gap left says so and plans nothing", async () => {
    vi.setSystemTime(at(17, 10));
    const d = item("pn", "Send the notes", { dueAt: at(13).toISOString() });
    const root = await openDay(myDay({ due: [d], gaps: [gap(at(15), at(16), [], true), gap(at(17), at(17, 30), [], true)], plannable: [d] }));
    press("ArrowDown");
    press("P");
    for (let i = 0; i < 3; i++) await tick();
    expect(api.planAt).not.toHaveBeenCalledWith("pn", expect.anything());
    expect(toastText(root)).toBe("No free time left today");
  });

  it("P on a reply says replies can't be planned", async () => {
    const reply = item("pr", "Reply to Sam", { reply: true, owedTo: "Sam", dueAt: at(13).toISOString() });
    const root = await openDay(myDay({ due: [reply], waiting: [], gaps: [gap(at(15), at(16))] }));
    press("ArrowDown");
    press("p");
    for (let i = 0; i < 3; i++) await tick();
    expect(api.planAt).not.toHaveBeenCalledWith("pr", expect.anything());
    expect(toastText(root)).toBe("Replies can't be planned");
  });

  it("P does nothing in the list view", async () => {
    h.day = myDay();
    const t = task("pl", "Read the spec");
    h.view = view({ tags: [{ tag: "inbox", items: [t] }] });
    const root = await mount();
    press("ArrowDown");
    press("p");
    for (let i = 0; i < 3; i++) await tick();
    expect(api.planAt).not.toHaveBeenCalledWith("pl", expect.anything());
    expect(toastText(root)).toBe("");
  });

  it("Due rows drag their item; a drop on a gap plans it there", async () => {
    const d = item("pg", "Draft the brief", { dueAt: at(13).toISOString() });
    const reply = item("pq", "Reply to Priya", { reply: true, owedTo: "Priya", dueAt: at(13).toISOString() });
    const root = await openDay(myDay({ due: [d, reply], waiting: [], gaps: [gap(at(15), at(16))], plannable: [d] }));
    const row = root.querySelector<HTMLElement>('.sec[data-key="myday-due"] .row[data-id="pg"]')!;
    expect(row.getAttribute("draggable")).toBe("true");
    expect(root.querySelector<HTMLElement>('.row[data-id="pq"]')!.getAttribute("draggable")).not.toBe("true");

    const setData = vi.fn();
    const start = new Event("dragstart", { bubbles: true, cancelable: true });
    Object.defineProperty(start, "dataTransfer", { value: { setData, effectAllowed: "" } });
    row.dispatchEvent(start);
    expect(setData).toHaveBeenCalledWith("text/x-item-id", "pg");

    const drop = new Event("drop", { bubbles: true, cancelable: true });
    Object.defineProperty(drop, "dataTransfer", { value: { types: ["text/x-item-id"], getData: (t: string) => (t === "text/x-item-id" ? "pg" : "") } });
    root.querySelector<HTMLElement>(".myday-gap")!.dispatchEvent(drop);
    for (let i = 0; i < 3; i++) await tick();
    expect(api.planAt).toHaveBeenCalledWith("pg", at(15));
    expect(toastText(root)).toBe("Planned 15:00");
  });

  it("a planned block opens its item in the panel", async () => {
    const d = item("pp", "Write the summary", { dueAt: at(15).toISOString() });
    const root = await openDay(myDay({ due: [d], planned: [{ item: d, start: at(15).toISOString() }], plannable: [d] }));
    root.querySelector<HTMLButtonElement>('.myday-planned[data-id="pp"] .myday-planned-btn')!.click();
    for (let i = 0; i < 4; i++) await tick();
    expect(root.querySelector('.row[data-id="pp"]')!.classList.contains("is-selected")).toBe(true);
  });
});
