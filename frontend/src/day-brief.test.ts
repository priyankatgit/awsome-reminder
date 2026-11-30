import { describe, expect, it, vi } from "vitest";

vi.hoisted(() => {
  window.matchMedia = ((q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} })) as never;
});

import { briefMode, dayBrief, dayKey, dayLines } from "./day-brief";

const at = (hm: string) => new Date(`2026-11-29T${hm}:00`);
const iso = (hm: string) => at(hm).toISOString();
const item = (id: string, text: string, extra: Record<string, unknown> = {}) =>
  ({ id, text, dueAt: null, reply: false, owedTo: "", createdAt: iso("08:00"), updatedAt: iso("08:00"), ...extra }) as never;

const DAY = {
  date: "2026-11-29",
  meetings: [
    { key: "m1", subject: "Standup", start: iso("09:30"), end: iso("09:45"), allDay: false },
    { key: "m2", subject: "Offsite", start: iso("00:00"), end: iso("23:59"), allDay: true },
  ],
  gaps: [{ start: iso("13:30"), end: iso("16:00") }],
  due: [
    item("a", "Fix the scroll bug", { dueAt: iso("09:00") }),
    item("b", "Send the access details", { dueAt: iso("17:30"), reply: true, owedTo: "Alex" }),
  ],
  waiting: [{ person: "Sam", items: [item("c", "Request for access", { createdAt: new Date(at("10:00").getTime() - 2 * 86_400_000).toISOString() })] }],
} as never;

const ready = { state: "ready", summaries: true } as never;
const tick = () => new Promise((r) => setTimeout(r, 0));

describe("dayLines", () => {
  it("is one compact fact per line", () => {
    expect(dayLines(DAY, at("10:00"))).toEqual([
      "now 10:00",
      "09:30–09:45 meeting: Standup",
      "all day: Offsite",
      "free: 13:30–16:00",
      "overdue since 09:00: Fix the scroll bug",
      "due 17:30: Send the access details (promise to Alex)",
      "waiting on you: Sam, re: Request for access, 2 days",
    ]);
  });

  it("the cache key ignores the clock", () => {
    expect(dayKey(DAY)).toBe(dayKey(JSON.parse(JSON.stringify(DAY))));
    const changed = { ...(DAY as object), due: [] } as never;
    expect(dayKey(changed)).not.toBe(dayKey(DAY));
  });
});

describe("briefMode", () => {
  it("summarize when ready with summaries on; set up when absent; hidden otherwise", () => {
    expect(briefMode(ready)).toBe("ready");
    expect(briefMode({ state: "absent", summaries: true } as never)).toBe("setup");
    expect(briefMode({ state: "installing", summaries: true } as never)).toBe("setup");
    expect(briefMode({ state: "ready", summaries: false } as never)).toBe("hidden");
    expect(briefMode({ state: "unsupported", summaries: true } as never)).toBe("hidden");
    expect(briefMode(null)).toBe("hidden");
  });
});

function rig(summarize: (lines: string[]) => Promise<string>, status = ready) {
  let emit: (s: unknown) => void = () => {};
  const setups: number[] = [];
  const b = dayBrief({
    status: async () => status,
    summarize,
    onStatus: (cb) => {
      emit = cb as (s: unknown) => void;
      return () => {};
    },
    setup: () => void setups.push(1),
    errorText: (e) => (e instanceof Error ? e.message : String(e)),
  });
  document.body.replaceChildren(b.button, b.card);
  return { b, emit: (s: unknown) => emit(s), setups };
}

describe("dayBrief", () => {
  it("generates, shows the brief, keeps it until the day changes", async () => {
    let resolve!: (s: string) => void;
    let sent: string[] = [];
    const { b } = rig((lines) => {
      sent = lines;
      return new Promise((r) => (resolve = r));
    });
    await tick();
    b.update(DAY, at("10:00"));
    expect(b.button.hidden).toBe(false);
    expect(b.button.textContent).toBe("Summarize");
    expect(b.card.hidden).toBe(true);
    b.button.click();
    expect(b.button.textContent).toBe("Summarizing…");
    expect(b.card.querySelectorAll(".myday-brief-shimmer").length).toBe(2);
    expect(sent[1]).toBe("09:30–09:45 meeting: Standup");
    resolve("You have one meeting.");
    await tick();
    expect(b.card.querySelector(".myday-brief-text")!.textContent).toBe("You have one meeting.");
    expect(b.card.querySelector("button")!.textContent).toBe("Regenerate");

    b.update(DAY, at("10:05")); // a minute later, same data: kept
    expect(b.card.hidden).toBe(false);
    b.update({ ...(DAY as object), due: [] } as never, at("10:06")); // changed: dropped
    expect(b.card.hidden).toBe(true);
  });

  it("shows an error with Try again", async () => {
    let n = 0;
    const { b } = rig(async () => {
      if (n++ === 0) throw new Error("the AI engine stopped");
      return "ok";
    });
    await tick();
    b.update(DAY, at("10:00"));
    b.button.click();
    await tick();
    expect(b.card.querySelector("[role=alert]")!.textContent).toBe("the AI engine stopped");
    b.card.querySelector("button")!.click();
    await tick();
    expect(b.card.querySelector(".myday-brief-text")!.textContent).toBe("ok");
  });

  it("without local AI the button opens the setup", async () => {
    const { b, setups, emit } = rig(async () => "x", { state: "absent", summaries: true } as never);
    await tick();
    b.update(DAY, at("10:00"));
    expect(b.button.textContent).toBe("Set up summaries");
    b.button.click();
    expect(setups.length).toBe(1);
    emit(ready);
    expect(b.button.textContent).toBe("Summarize");
  });

  it("a reply that lands after the day changed is dropped", async () => {
    let resolve!: (s: string) => void;
    const { b } = rig(() => new Promise((r) => (resolve = r)));
    await tick();
    b.update(DAY, at("10:00"));
    b.button.click();
    b.update({ ...(DAY as object), due: [] } as never, at("10:01"));
    resolve("stale");
    await tick();
    expect(b.card.hidden).toBe(true);
  });
});
