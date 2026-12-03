import { beforeEach, describe, expect, it, vi } from "vitest";
import type { Item, Times } from "./api";

// jsdom has no matchMedia (dom.ts reads it at load).
vi.hoisted(() => {
  window.matchMedia = ((q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} })) as never;
});

const api = vi.hoisted(() => ({
  planAt: vi.fn(async (id: string, _at: Date): Promise<Times> => ({ id, dueAt: null, snoozeUntil: null })),
  restoreTimes: vi.fn(async (_ts: Times[]) => {}),
}));
vi.mock("./api", () => ({ api }));

import { plannable, planTask } from "./plan";

// Monday 30 Nov 2026. Names are made up.
const at = (d: number, h: number, m = 0) => new Date(2026, 10, d, h, m);
const now = at(30, 10);

function task(extra: Partial<Item> = {}): Item {
  return {
    id: "a",
    kind: "todo",
    text: "File expenses",
    tags: ["inbox"],
    dueAt: null,
    tz: "Local",
    rrule: "",
    leadTimes: null,
    status: "open",
    doneAt: null,
    snoozeUntil: null,
    createdAt: "2026-11-30T08:00:00Z",
    updatedAt: "2026-11-30T08:00:00Z",
    updatedBy: "test",
    priority: "",
    description: "",
    reply: false,
    owedTo: "",
    source: "",
    replyOutcome: "",
    mailKind: "",
    ...extra,
  } as Item;
}

function ui() {
  return { toast: vi.fn((_msg: string, _action?: { label: string; run: () => void }) => {}), fail: vi.fn((_err: unknown) => {}) };
}

describe("planTask", () => {
  beforeEach(() => vi.clearAllMocks());

  it("keeps a later deadline on another day: no call, says so", async () => {
    const u = ui();
    const it = task({ kind: "reminder" as Item["kind"], dueAt: new Date(2026, 11, 4, 17).toISOString() }); // Friday 4 Dec, 17:00
    expect(await planTask(it, at(30, 11), now, u)).toBe(false);
    expect(api.planAt).not.toHaveBeenCalled();
    expect(u.toast).toHaveBeenCalledWith("Due Fri 17:00 — kept");
  });

  it("plans a task due later today (the deadline is kept by the backend)", async () => {
    const u = ui();
    const it = task({ kind: "reminder" as Item["kind"], dueAt: at(30, 17).toISOString() });
    expect(await planTask(it, at(30, 11), now, u)).toBe(true);
    expect(api.planAt).toHaveBeenCalledWith("a", at(30, 11));
  });

  it("plans and offers Undo, which restores the returned times", async () => {
    const u = ui();
    const before: Times = { id: "a", dueAt: "2026-11-29T09:00:00Z", snoozeUntil: null };
    api.planAt.mockResolvedValueOnce(before);
    expect(await planTask(task(), at(30, 11), now, u)).toBe(true);
    expect(api.planAt).toHaveBeenCalledWith("a", at(30, 11));
    expect(u.toast).toHaveBeenCalledTimes(1);
    const [msg, action] = u.toast.mock.calls[0];
    expect(msg).toBe("Planned 11:00");
    expect(action?.label).toBe("Undo");
    action!.run();
    expect(api.restoreTimes).toHaveBeenCalledWith([before]);
  });

  it("reports a failed plan and shows no toast", async () => {
    const u = ui();
    const err = new Error("Due later — kept");
    api.planAt.mockRejectedValueOnce(err);
    expect(await planTask(task(), at(30, 11), now, u)).toBe(false);
    expect(u.fail).toHaveBeenCalledWith(err);
    expect(u.toast).not.toHaveBeenCalled();
  });

  it("reports a failed Undo", async () => {
    const u = ui();
    const err = new Error("offline");
    api.restoreTimes.mockRejectedValueOnce(err);
    await planTask(task(), at(30, 11), now, u);
    u.toast.mock.calls[0][1]!.run();
    await Promise.resolve();
    await Promise.resolve();
    expect(u.fail).toHaveBeenCalledWith(err);
  });
});

describe("plannable", () => {
  it("open tasks only: not notes, replies, mail items or closed ones", () => {
    expect(plannable(task())).toBe(true);
    expect(plannable(task({ kind: "reminder" as Item["kind"], dueAt: now.toISOString() }))).toBe(true);
    expect(plannable(task({ kind: "note" as Item["kind"] }))).toBe(false);
    expect(plannable(task({ reply: true }))).toBe(false);
    expect(plannable(task({ mailKind: "awaiting" } as Partial<Item>))).toBe(false);
    expect(plannable(task({ status: "done" as Item["status"] }))).toBe(false);
  });
});
