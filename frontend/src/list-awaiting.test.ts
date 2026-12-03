import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Item, MyDay, View } from "./api";

// "Waiting on them" (replies clients owe the user) in the list window and My
// day, against a fake API. jsdom has no matchMedia, ResizeObserver or
// scrollIntoView. Names and addresses are made up.
const h = vi.hoisted(() => {
  window.matchMedia = ((q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} })) as never;
  (window as unknown as { ResizeObserver: unknown }).ResizeObserver = class {
    observe(): void {}
    disconnect(): void {}
  };
  Element.prototype.scrollIntoView = function () {};
  return { view: null as unknown, day: null as unknown };
});

const api = vi.hoisted(() => ({
  view: async () => h.view,
  myDay: vi.fn(async () => h.day),
  done: vi.fn(async (_id: string) => {}),
  reopen: vi.fn(async (_id: string) => {}),
  dropReply: vi.fn(async (_id: string) => {}),
  chaseTomorrow: vi.fn(async (_id: string) => {}),
  mail: { excludeSender: vi.fn(async (_id: string) => {}), openInOutlook: vi.fn(async (_id: string) => {}) },
  deleteItem: vi.fn(async (_id: string) => {}),
  snooze: vi.fn(async (_id: string, _preset: string) => {}),
  openURL: vi.fn(async (_url: string) => {}),
  getSettings: async () => ({ hotkey: "Ctrl+Shift+Space", workDays: ["monday", "tuesday", "wednesday", "thursday", "friday"] }),
  takePendingFocus: async () => "",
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
import { headerLine } from "./my-day";

const MIN = 60_000;
// Monday 30 Nov 2026, 14:00 local: opens on the list, not My day.
const at = (d: number, hh: number, mm = 0) => new Date(2026, 10, d, hh, mm);
const NOW = at(30, 14);

function item(id: string, text: string, extra: Partial<Item> = {}): Item {
  return {
    id,
    kind: "todo",
    text,
    tags: ["inbox"],
    dueAt: null,
    tz: "Local",
    rrule: "",
    leadTimes: null,
    status: "open",
    doneAt: null,
    snoozeUntil: null,
    createdAt: new Date(NOW.getTime() - 60 * MIN).toISOString(),
    updatedAt: NOW.toISOString(),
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

/** An awaiting item: a question in a sent email, chased at due. */
function awaiting(id: string, person: string, what: string, due: Date): Item {
  return item(id, `Waiting on ${person.split(" ")[0]}: ${what}`, {
    kind: "reminder" as Item["kind"],
    dueAt: due.toISOString(),
    owedTo: person,
    source: "Outlook",
    mailKey: `<${id}@mycompany.test>#ask`,
    mailKind: "awaiting",
  } as Partial<Item>);
}

const owed = item("r1", "Reply to Ana", { reply: true, owedTo: "Ana Diaz", source: "Teams" });
// Thursday 3 Dec 09:00: ahead. Saturday 28 Nov 09:00: past.
const ahead = awaiting("a1", "Ana Diaz", "confirm the go-live date", new Date(2026, 11, 3, 9, 0));
const past = awaiting("a2", "Ana Diaz", "send the signed form", at(28, 9));
const ben = awaiting("a3", "Ben Ito", "share the logs", new Date(2026, 11, 3, 9, 0));

function view(v: Partial<View> = {}): View {
  return { upcoming: [], tags: [], done: [], waiting: [], awaiting: [], pending: [], ...v };
}

function myDay(extra: Partial<MyDay> = {}): MyDay {
  return {
    date: "2026-11-30",
    workDay: true,
    due: [],
    waiting: [{ person: "Ana Diaz", items: [owed] }],
    awaiting: [],
    planned: [],
    plannable: [],
    meetings: [],
    calendar: "ok",
    gaps: [],
    counts: { meetings: 0, due: 0, waiting: 1, promises: 0, awaiting: 0 },
    dayStart: at(30, 9).toISOString(),
    dayEnd: at(30, 18).toISOString(),
    ...extra,
  };
}

const tick = () => new Promise((r) => window.setTimeout(r, 0));

async function mount(v: View): Promise<HTMLElement> {
  h.view = v;
  document.body.innerHTML = '<div id="app"></div>';
  const root = document.querySelector<HTMLElement>("#app")!;
  mountList(root);
  for (let i = 0; i < 4; i++) await tick();
  return root;
}

const sections = (root: HTMLElement) => Array.from(root.querySelectorAll<HTMLElement>(".sec"));
const keys = (root: HTMLElement) => sections(root).map((s) => s.dataset.key);
const rowsOf = (root: HTMLElement, id: string) => Array.from(root.querySelectorAll<HTMLElement>(`.row[data-id="${id}"]`));
const menuLabels = () => Array.from(document.querySelectorAll<HTMLElement>('[role="menuitem"]')).map((i) => i.textContent);

async function openMenu(root: HTMLElement, id: string): Promise<void> {
  rowsOf(root, id)[0].querySelector<HTMLElement>(".row-more")!.click();
  await tick();
}

function pick(label: string): void {
  Array.from(document.querySelectorAll<HTMLElement>('[role="menuitem"]'))
    .find((i) => i.textContent === label)!
    .click();
}

describe("Waiting on them in the list", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.useFakeTimers({ toFake: ["Date"] });
    vi.setSystemTime(NOW);
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it("renders right below Waiting on you, titled with its count, a subheading per person", async () => {
    const root = await mount(
      view({
        upcoming: [item("u1", "standup", { kind: "reminder" as Item["kind"], dueAt: at(30, 16).toISOString() })],
        tags: [{ tag: "inbox", items: [item("b", "read RFC")] }],
        waiting: [{ person: "Ana Diaz", items: [owed] }],
        awaiting: [
          { person: "Ana Diaz", items: [past, ahead] },
          { person: "Ben Ito", items: [ben] },
        ],
      }),
    );
    expect(keys(root)).toEqual(["waiting", "awaiting", "upcoming", "tag:inbox"]);
    const sec = sections(root)[1];
    expect(sec.querySelector(".sec-head")!.textContent).toBe("Waiting on them (3)");
    expect(Array.from(sec.querySelectorAll(".sec-sub")).map((s) => s.textContent)).toEqual(["Ana Diaz", "Ben Ito"]);
    const lists = Array.from(sec.querySelectorAll<HTMLElement>('[role="list"]'));
    expect(lists.map((l) => Array.from(l.querySelectorAll<HTMLElement>(".row")).map((r) => r.dataset.id))).toEqual([["a2", "a1"], ["a3"]]);
    // The same person in Waiting on you keeps their own group there.
    expect(Array.from(sections(root)[0].querySelectorAll(".sec-sub")).map((s) => s.textContent)).toEqual(["Ana Diaz"]);
    expect(rowsOf(root, "r1")).toHaveLength(1);
  });

  it("is left out when empty", async () => {
    const root = await mount(view({ waiting: [{ person: "Ana Diaz", items: [owed] }], tags: [{ tag: "inbox", items: [item("b", "read RFC")] }] }));
    expect(keys(root)).toEqual(["waiting", "tag:inbox"]);
  });

  it("an awaiting item shows only there, even if Today or a tag group also lists it", async () => {
    const root = await mount(
      view({
        upcoming: [ahead],
        tags: [{ tag: "inbox", items: [ahead, item("b", "read RFC")] }],
        awaiting: [{ person: "Ana Diaz", items: [ahead] }],
      }),
    );
    expect(rowsOf(root, "a1")).toHaveLength(1);
    expect(rowsOf(root, "a1")[0].closest<HTMLElement>(".sec")!.dataset.key).toBe("awaiting");
    expect(keys(root)).toEqual(["awaiting", "tag:inbox"]);
  });

  it("the due column reads chase Thu before the chase time and chase now (accent) after it", async () => {
    const root = await mount(view({ awaiting: [{ person: "Ana Diaz", items: [past, ahead] }] }));
    const later = rowsOf(root, "a1")[0].querySelector<HTMLElement>(".row-time")!;
    expect(later.textContent).toBe("chase Thu");
    expect(later.classList.contains("row-overdue")).toBe(false);
    const due = rowsOf(root, "a2")[0];
    const t = due.querySelector<HTMLElement>(".row-time")!;
    expect(t.textContent).toBe("chase now");
    expect(t.classList.contains("row-overdue")).toBe(true);
    // The label says it once: no "overdue …" prefix on the text as well.
    expect(due.querySelector(".row-main")!.textContent).toBe("Waiting on Ana: send the signed form");
  });

  it("the row menu holds exactly Got it, No reply needed, Chase tomorrow, Open in Outlook", async () => {
    const root = await mount(view({ awaiting: [{ person: "Ana Diaz", items: [ahead] }] }));
    await openMenu(root, "a1");
    expect(menuLabels()).toEqual(["Got it", "No reply needed", "Chase tomorrow", "Open in Outlook"]);
  });

  it("each menu action calls its binding with the id", async () => {
    const root = await mount(view({ awaiting: [{ person: "Ana Diaz", items: [ahead] }] }));
    await openMenu(root, "a1");
    pick("No reply needed");
    expect(api.dropReply).toHaveBeenCalledWith("a1");
    await openMenu(root, "a1");
    pick("Chase tomorrow");
    expect(api.chaseTomorrow).toHaveBeenCalledWith("a1");
    await openMenu(root, "a1");
    pick("Open in Outlook");
    expect(api.mail.openInOutlook).toHaveBeenCalledWith("a1");
    await openMenu(root, "a1");
    pick("Got it");
    for (let i = 0; i < 4; i++) await tick();
    expect(api.done).toHaveBeenCalledWith("a1");
    expect(api.deleteItem).not.toHaveBeenCalled();
  });

  it("the checkbox is Got it", async () => {
    const root = await mount(view({ awaiting: [{ person: "Ana Diaz", items: [ahead] }] }));
    const check = rowsOf(root, "a1")[0].querySelector<HTMLElement>(".row-check")!;
    expect(check.getAttribute("aria-label")).toBe("Got it: Waiting on Ana: confirm the go-live date");
    check.click();
    for (let i = 0; i < 4; i++) await tick();
    expect(api.done).toHaveBeenCalledWith("a1");
  });

  it("S (the snooze menu) offers Chase tomorrow", async () => {
    const root = await mount(view({ awaiting: [{ person: "Ana Diaz", items: [ahead] }] }));
    const key = (k: string) => document.body.dispatchEvent(new KeyboardEvent("keydown", { key: k, bubbles: true }));
    key("ArrowDown"); // selects the first row
    expect(rowsOf(root, "a1")[0].classList.contains("is-selected")).toBe(true);
    key("s");
    for (let i = 0; i < 2; i++) await tick();
    expect(menuLabels()).toEqual(["Chase tomorrow"]);
  });
});

describe("Waiting on them in My day", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.useFakeTimers({ toFake: ["Date"] });
    vi.setSystemTime(NOW);
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  async function openDay(day: MyDay): Promise<HTMLElement> {
    h.day = day;
    const root = await mount(view({ tags: [{ tag: "inbox", items: [item("b", "read RFC")] }] }));
    root.querySelector<HTMLButtonElement>("#list-mode-myday")!.click();
    for (let i = 0; i < 4; i++) await tick();
    return root;
  }

  it("shows the section right after Waiting on you when it has items", async () => {
    const root = await openDay(
      myDay({ awaiting: [{ person: "Ana Diaz", items: [past] }, { person: "Ben Ito", items: [ben] }], counts: { meetings: 0, due: 0, waiting: 1, promises: 0, awaiting: 1 } }),
    );
    expect(keys(root)).toEqual(["myday-waiting", "myday-awaiting"]);
    const sec = sections(root)[1];
    expect(sec.querySelector(".sec-head")!.textContent).toBe("Waiting on them (2)");
    expect(Array.from(sec.querySelectorAll(".sec-sub")).map((s) => s.textContent)).toEqual(["Ana Diaz", "Ben Ito"]);
    expect(rowsOf(root, "a2")[0].querySelector(".row-time")!.textContent).toBe("chase now");
    expect(root.querySelector("#myday-counts")!.textContent).toBe("1 waiting · 1 to chase");
  });

  it("leaves the section out when empty", async () => {
    const root = await openDay(myDay());
    expect(keys(root)).toEqual(["myday-waiting"]);
  });
});

describe("headerLine", () => {
  it("counts the replies to chase by tonight", () => {
    expect(headerLine({ meetings: 0, due: 0, waiting: 0, promises: 0, awaiting: 2 })).toBe("2 to chase");
    expect(headerLine({ meetings: 1, due: 2, waiting: 0, promises: 1, awaiting: 1 })).toBe("1 meeting · 2 due · 1 promise · 1 to chase");
  });
});
