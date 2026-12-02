import { beforeEach, describe, expect, it, vi } from "vitest";

vi.hoisted(() => {
  window.matchMedia = ((q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} })) as never;
});

const state = vi.hoisted(() => ({ item: null as unknown }));
const api = vi.hoisted(() => ({
  itemDetail: vi.fn(async () => ({ item: state.item, attachments: [] })),
  widenList: vi.fn(async () => {}),
  restoreListWidth: vi.fn(async () => {}),
  setPriority: vi.fn(),
  setDue: vi.fn(),
  setRepeat: vi.fn(),
  done: vi.fn(),
  snooze: vi.fn(),
  meeting: { recording: vi.fn(async () => ""), liveTranscript: vi.fn(async () => []) },
  ai: { status: vi.fn(async () => ({})), summarizeItem: vi.fn() },
}));

vi.mock("../api", () => ({
  api,
  events: { itemsChanged: "items:changed", aiStatus: "ai:status", meetingLive: "meeting:live" },
  on: () => () => {},
  errorText: (e: unknown) => (e instanceof Error ? e.message : String(e)),
}));
vi.mock("./markdown", async (orig) => {
  const m = await orig<typeof import("./markdown")>();
  return { ...m, renderMarkdown: async (md: string) => `<pre><code>${md.replace(/```\n?/g, "").trim()}</code></pre>` };
});

import { closePanel, descriptionHost, initPanel, openPanel } from "./panel";

const base = {
  id: "A", text: "wifi", description: "", status: "open", kind: "task", priority: "med", dueAt: null, rrule: "",
  tags: [], createdAt: "2026-12-01T10:00:00Z", updatedAt: "2026-12-01T10:00:00Z",
};
const tick = () => new Promise((r) => window.setTimeout(r, 0));
const q = (sel: string) => document.querySelector<HTMLElement>(sel);
const visible = (sel: string) => {
  const e = q(sel);
  return !!e && !e.hidden;
};
const buttonByText = (t: string) => Array.from(document.querySelectorAll<HTMLButtonElement>(".panel-actions .btn")).find((b) => b.textContent?.includes(t));

async function open(item: Record<string, unknown>) {
  state.item = { ...base, ...item };
  await openPanel(item.id as string);
  await tick();
  await tick();
}

describe("details panel", () => {
  beforeEach(async () => {
    await closePanel();
    if (!q(".panel")) initPanel(document.body, { remove() {}, closed() {} });
  });

  it("hides task-only fields and actions for a note but keeps Delete", async () => {
    await open({ id: "N1", kind: "note", description: "" });
    expect(q(".panel-actions .panel-delete")?.hidden).toBe(false);
    expect(buttonByText("Mark done")?.hidden).toBe(true);
    expect(buttonByText("Snooze")?.hidden).toBe(true);
    expect(buttonByText("No reply needed")?.hidden).toBe(true);
    const hiddenRows = Array.from(document.querySelectorAll<HTMLElement>(".panel-body .pf")).filter((r) => r.hidden).length;
    const rows = document.querySelectorAll(".panel-body .pf").length;
    expect(rows - hiddenRows).toBeLessThanOrEqual(2); // title and tags only
    for (const label of ["Priority", "Due", "Repeat"]) {
      const row = Array.from(document.querySelectorAll<HTMLElement>(".panel-body .pf")).find((r) => r.textContent?.startsWith(label));
      expect(row?.hidden).toBe(true);
    }
    expect(api.setPriority).not.toHaveBeenCalled();
  });

  it("keeps a task panel unchanged", async () => {
    await open({ id: "T1", kind: "task", description: "x" });
    expect(buttonByText("Mark done")?.hidden).toBe(false);
    expect(q(".panel-body")?.textContent).toMatch(/Priority/);
    expect(q(".md-text")?.hidden).toBe(false); // a task still opens in Edit
  });

  it("opens a note with a body in Preview and an empty one in Edit", async () => {
    await open({ id: "N2", kind: "note", description: "```\nls -la\n```" });
    expect(descriptionHost.querySelector<HTMLElement>(".md-preview")?.hidden).toBe(false);
    expect(descriptionHost.querySelector<HTMLElement>(".md-text")?.hidden).toBe(true);
    await open({ id: "N3", kind: "note", description: "" });
    expect(descriptionHost.querySelector<HTMLElement>(".md-text")?.hidden).toBe(false);
  });

  it("returns to Edit for a task opened after a note with a body", async () => {
    await open({ id: "N4", kind: "note", description: "```\nls\n```" });
    expect(descriptionHost.querySelector<HTMLElement>(".md-preview")?.hidden).toBe(false);
    await open({ id: "T2", kind: "task", description: "" });
    expect(descriptionHost.querySelector<HTMLElement>(".md-text")?.hidden).toBe(false);
    expect(descriptionHost.querySelector<HTMLElement>(".md-preview")?.hidden).toBe(true);
  });

  it("keeps the mode the user chose for tasks across a note", async () => {
    await open({ id: "T3", kind: "task", description: "x" });
    Array.from(descriptionHost.querySelectorAll<HTMLButtonElement>(".md-mode")).find((b) => b.textContent === "Preview")?.click();
    await open({ id: "N5", kind: "note", description: "" });
    expect(descriptionHost.querySelector<HTMLElement>(".md-text")?.hidden).toBe(false);
    await open({ id: "T4", kind: "task", description: "y" });
    expect(descriptionHost.querySelector<HTMLElement>(".md-preview")?.hidden).toBe(false);
  });

  it("copies the second of two code blocks", async () => {
    const writeText = vi.fn(async () => {});
    Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
    const { addCopyButtons } = await import("./markdown");
    const div = document.createElement("div");
    div.innerHTML = "<pre><code>one</code></pre><pre><code>two</code></pre>";
    addCopyButtons(div);
    const btns = div.querySelectorAll<HTMLButtonElement>('button[aria-label="Copy code"]');
    expect(btns).toHaveLength(2);
    btns[1].click();
    await tick();
    expect(writeText).toHaveBeenCalledWith("two");
    expect(visible("body")).toBe(true);
  });
});
