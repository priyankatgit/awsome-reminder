import { describe, expect, it, vi } from "vitest";

vi.hoisted(() => {
  window.matchMedia = ((q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} })) as never;
});

import type { Item } from "../api";
import { compactSummary } from "./compact";

const base = { priority: "", dueAt: null, rrule: "", tags: ["inbox"] } as unknown as Item;

describe("compactSummary", () => {
  it("says To-do for a plain inbox task", () => {
    expect(compactSummary(base, new Date())).toBe("To-do");
  });
  it("lists priority, due, repeat and tags", () => {
    const now = new Date(2026, 11, 3, 9, 0);
    const due = new Date(2026, 11, 3, 17, 0).toISOString();
    const it2 = { ...base, priority: "high", dueAt: due, rrule: "FREQ=DAILY", tags: ["pmx", "ops"] } as unknown as Item;
    expect(compactSummary(it2, now)).toBe("High · 17:00 · repeats · #pmx #ops");
  });
});
