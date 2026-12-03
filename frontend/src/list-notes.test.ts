import { beforeEach, describe, expect, it, vi } from "vitest";
import type { Item, NoteGroup, View } from "./api";

// The list's Notes view against a fake API. jsdom has no matchMedia,
// ResizeObserver or scrollIntoView. Names are made up.
const h = vi.hoisted(() => {
  window.matchMedia = ((q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} })) as never;
  (window as unknown as { ResizeObserver: unknown }).ResizeObserver = class {
    observe(): void {}
    disconnect(): void {}
  };
  Element.prototype.scrollIntoView = function () {};
  return { view: null as unknown, notes: [] as unknown, focus: "", handlers: {} as Record<string, () => void> };
});

const api = vi.hoisted(() => ({
  view: async () => h.view,
  notes: vi.fn(async () => h.notes),
  myDay: async () => ({
    date: "2026-12-02",
    workDay: true,
    due: [],
    waiting: [],
    meetings: [],
    calendar: "ok",
    gaps: [],
    counts: { meetings: 0, due: 0, waiting: 0, promises: 0 },
    dayStart: new Date().toISOString(),
    dayEnd: new Date().toISOString(),
    planned: [],
    plannable: [],
  }),
  captureNote: vi.fn(async (_input: string, _body: string) => ({ id: "new1" })),
  deleteItem: vi.fn(async (_id: string) => {}),
  undelete: vi.fn(async (_id: string) => {}),
  done: vi.fn(async (_id: string) => {}),
  editText: vi.fn(async (_id: string) => "read the spec"),
  update: vi.fn(async (_id: string, _text: string) => {}),
  getSettings: async () => ({ hotkey: "Ctrl+Shift+Space", workDays: [] }),
  takePendingFocus: async () => {
    const f = h.focus;
    h.focus = "";
    return f;
  },
  openSettings: async () => {},
  closeWindow: async () => {},
  sync: { status: async () => ({ state: "off", warnings: [], pending: 0, lastSyncAt: null, error: "", host: "" }), now: async () => {} },
}));

vi.mock("./api", () => ({
  api,
  errorText: (e: unknown) => (e instanceof Error ? e.message : String(e)),
  events: { itemsChanged: "items:changed", listFocus: "list:focus" },
  on: (name: string, cb: () => void) => {
    h.handlers[name] = cb;
    return () => {};
  },
  onSyncStatus: () => () => {},
}));

const panel = vi.hoisted(() => {
  const title = document.createElement("input");
  return {
    title,
    initPanel: () => {},
    openPanel: vi.fn(async (_id: string, _focus?: string) => {}),
    closePanel: async () => {},
    isPanelOpen: () => false,
    panelIdle: () => true,
    panelItemId: () => null,
    panelTitle: () => title,
    widenForPanel: async () => {},
    slideIn: () => {},
    openTranscript: () => {},
  };
});
vi.mock("./panel/panel", () => panel);

import { mountList } from "./list";

const writeText = vi.fn(async (_s: string) => {});
Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });

function item(id: string, text: string, extra: Partial<Item> = {}): Item {
  const now = Date.now();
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
    createdAt: new Date(now).toISOString(),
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

const note = (id: string, text: string, description: string, tag: string) =>
  item(id, text, { kind: "note" as Item["kind"], description, tags: [tag] });

const wifi = note("n1", "wifi password office", "guest network · ask IT", "inbox");
const replica = note("n2", "prod db read replica", "```\npsql -h replica-1.pmx\n```", "pmx");
const worker = note("n3", "restart queue worker", "Restart it:\n```bash\nsudo systemctl restart redis-worker\n```", "pmx");

function groups(): NoteGroup[] {
  return [
    { tag: "inbox", notes: [wifi] },
    { tag: "pmx", notes: [replica, worker] },
  ];
}

function view(): View {
  return { upcoming: [], tags: [{ tag: "inbox", items: [item("t1", "read the spec")] }], done: [], waiting: [], awaiting: [], pending: [] };
}

const tick = () => new Promise((r) => window.setTimeout(r, 0));
const settle = async (n = 6) => {
  for (let i = 0; i < n; i++) await tick();
};
const wait = (ms: number) => new Promise((r) => window.setTimeout(r, ms));

async function mount(): Promise<HTMLElement> {
  document.body.innerHTML = '<div id="app"></div>';
  const root = document.querySelector<HTMLElement>("#app")!;
  mountList(root);
  await settle();
  return root;
}

const keys = (root: HTMLElement) => Array.from(root.querySelectorAll<HTMLElement>(".sec")).map((s) => s.dataset.key);
const titles = (root: HTMLElement) => Array.from(root.querySelectorAll<HTMLElement>(".sec-title")).map((s) => s.textContent);
const pressed = (root: HTMLElement) => root.querySelector("#list-mode-notes")!.getAttribute("aria-pressed");
const row = (root: HTMLElement, id: string) => root.querySelector<HTMLElement>(`.row[data-id="${id}"]`);

function key(k: string, opts: KeyboardEventInit = {}, target: EventTarget = document.body): void {
  target.dispatchEvent(new KeyboardEvent("keydown", { key: k, bubbles: true, ...opts }));
}

function searchFor(root: HTMLElement, q: string): void {
  const s = root.querySelector<HTMLInputElement>("#list-search")!;
  s.value = q;
  s.dispatchEvent(new Event("input", { bubbles: true }));
}

async function openNotes(root: HTMLElement): Promise<void> {
  key("e", { ctrlKey: true });
  await settle();
  expect(pressed(root)).toBe("true");
}

describe("Notes view in the list window", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    h.view = view();
    h.notes = groups();
    h.focus = "";
  });

  it("the Notes button shows and Ctrl+E switches to and from Notes", async () => {
    const root = await mount();
    const btn = root.querySelector<HTMLButtonElement>("#list-mode-notes")!;
    expect(btn.textContent).toBe("Notes");
    expect(btn.title).toBe("Notes (Ctrl+E)");
    expect(btn.getAttribute("aria-keyshortcuts")).toBe("Control+E");
    expect(pressed(root)).toBe("false");
    expect(keys(root)).toEqual(["tag:inbox"]);

    await openNotes(root);
    expect(root.querySelector("#list-mode-list")!.getAttribute("aria-pressed")).toBe("false");
    expect(root.querySelector<HTMLElement>("#myday-head")!.hidden).toBe(true);
    expect(root.querySelector<HTMLElement>("#notes-bar")!.hidden).toBe(false);

    key("e", { ctrlKey: true });
    await settle();
    expect(pressed(root)).toBe("false");
    expect(keys(root)).toEqual(["tag:inbox"]);
    expect(root.querySelector<HTMLElement>("#notes-bar")!.hidden).toBe(true);
  });

  it("groups render #inbox (1) then #pmx (2), in order", async () => {
    const root = await mount();
    await openNotes(root);
    expect(keys(root)).toEqual(["note-tag:inbox", "note-tag:pmx"]);
    expect(titles(root)).toEqual(["#inbox (1)", "#pmx (2)"]);
    const ids = Array.from(root.querySelectorAll<HTMLElement>(".row")).map((r) => r.dataset.id);
    expect(ids).toEqual(["n1", "n2", "n3"]);
    expect(row(root, "n1")!.dataset.kind).toBe("note");
    expect(row(root, "n1")!.querySelector(".row-check")).toBeNull();
  });

  it("a row shows the excerpt, code in mono", async () => {
    const root = await mount();
    await openNotes(root);
    expect(row(root, "n1")!.querySelector(".row-excerpt")!.textContent).toBe("guest network · ask IT");
    const code = row(root, "n2")!.querySelector(".row-excerpt")!;
    expect(code.textContent).toBe("psql -h replica-1.pmx");
    expect(code.classList.contains("is-code")).toBe(true);
    expect(row(root, "n3")!.querySelector(".row-excerpt")!.classList.contains("is-code")).toBe(false);
  });

  it("the Copy button copies the first code block and says Copied", async () => {
    const root = await mount();
    await openNotes(root);
    row(root, "n3")!.querySelector<HTMLButtonElement>(".row-copy")!.click();
    await settle();
    expect(writeText).toHaveBeenCalledWith("sudo systemctl restart redis-worker");
    expect(root.querySelector("#list-toast-text")!.textContent).toBe("Copied");
    expect(root.querySelector<HTMLElement>("#list-toast-action")!.hidden).toBe(true);
  });

  it("c on the selected row copies", async () => {
    const root = await mount();
    await openNotes(root);
    const r = row(root, "n2")!;
    r.click();
    await settle();
    key("c", {}, r);
    await settle();
    expect(writeText).toHaveBeenCalledWith("psql -h replica-1.pmx");
  });

  it("Del then Undo calls deleteItem then undelete, and the row comes back", async () => {
    const root = await mount();
    await openNotes(root);
    const r = row(root, "n1")!;
    r.click();
    await settle();
    key("Delete", {}, r);
    await settle();
    expect(api.deleteItem).toHaveBeenCalledWith("n1");
    expect(root.querySelector("#list-toast-text")!.textContent).toBe("Deleted");

    h.notes = [{ tag: "pmx", notes: [replica, worker] }];
    h.handlers["items:changed"]();
    await wait(80);
    await settle();
    expect(row(root, "n1")).toBeNull();

    root.querySelector<HTMLButtonElement>("#list-toast-action")!.click();
    await settle();
    expect(api.undelete).toHaveBeenCalledWith("n1");
    h.notes = groups();
    h.handlers["items:changed"]();
    await wait(80);
    await settle();
    expect(row(root, "n1")).not.toBeNull();
  });

  it("n with the search #pmx creates a note tagged #pmx and opens it", async () => {
    const root = await mount();
    await openNotes(root);
    searchFor(root, "#pmx");
    await settle();
    expect(keys(root)).toEqual(["note-tag:pmx"]);
    key("n");
    await settle();
    expect(api.captureNote).toHaveBeenCalledWith("Untitled note #pmx", "");
    expect(panel.openPanel).toHaveBeenCalledWith("new1", "title");
  });

  it("+ New note without a search creates an untagged note", async () => {
    const root = await mount();
    await openNotes(root);
    root.querySelector<HTMLButtonElement>("#notes-new")!.click();
    await settle();
    expect(api.captureNote).toHaveBeenCalledWith("Untitled note", "");
  });

  it("search in Notes covers title, body and #tags", async () => {
    const root = await mount();
    await openNotes(root);
    searchFor(root, "psql");
    await settle();
    expect(Array.from(root.querySelectorAll<HTMLElement>(".row")).map((r) => r.dataset.id)).toEqual(["n2"]);
    searchFor(root, "#inbox guest");
    await settle();
    expect(Array.from(root.querySelectorAll<HTMLElement>(".row")).map((r) => r.dataset.id)).toEqual(["n1"]);
  });

  it("List search shows a NOTES section; no search and My day show none", async () => {
    const root = await mount();
    expect(keys(root)).toEqual(["tag:inbox"]);
    searchFor(root, "redis");
    await wait(80);
    await settle();
    expect(keys(root)).toEqual(["notes"]);
    expect(titles(root)).toEqual(["Notes (1)"]);
    expect(row(root, "n3")).not.toBeNull();

    searchFor(root, "");
    await settle();
    expect(keys(root)).not.toContain("notes");

    key("d", { ctrlKey: true });
    await settle();
    searchFor(root, "redis");
    await wait(80);
    await settle();
    expect(keys(root)).not.toContain("notes");
    expect(row(root, "n3")).toBeNull();
  });

  it("focus note:<id> lands in Notes with that row selected and the panel open", async () => {
    h.focus = "note:n3";
    const root = await mount();
    expect(pressed(root)).toBe("true");
    expect(row(root, "n3")!.classList.contains("is-selected")).toBe(true);
    expect(panel.openPanel).toHaveBeenCalledWith("n3", undefined);
  });

  it("a note focus that could not reach Notes is dropped", async () => {
    const root = await mount();
    key("ArrowDown");
    key("F2");
    await settle();
    const input = root.querySelector<HTMLInputElement>(".row input, .row textarea")!;
    input.value = "read the spec again";
    api.update.mockRejectedValueOnce(new Error("disk full"));
    h.focus = "note:n3";
    h.handlers["list:focus"]();
    await settle();
    expect(pressed(root)).toBe("false"); // the failed save kept the edit and the List
    input.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
    await openNotes(root);
    await settle();
    expect(panel.openPanel).not.toHaveBeenCalledWith("n3", undefined);
  });

  it("shows the empty state", async () => {
    h.notes = [];
    const root = await mount();
    await openNotes(root);
    const empty = root.querySelector<HTMLElement>("#list-empty")!;
    expect(empty.hidden).toBe(false);
    expect(root.querySelector("#list-empty-text")!.textContent).toBe(
      "No notes yet. Type note: in the capture box (Ctrl+Shift+Space), or press N.",
    );
    expect(empty.querySelectorAll("kbd").length).toBeGreaterThan(0);
  });
});
