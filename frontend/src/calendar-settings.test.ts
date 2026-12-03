import { beforeEach, describe, expect, it, vi } from "vitest";

const MINUTE = 60_000_000_000;

const h = vi.hoisted(() => {
  window.matchMedia = ((q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} })) as never;
  return {
    supported: true,
    settings: null as unknown as Record<string, unknown>,
    saved: [] as Record<string, unknown>[],
    push: (() => {}) as (s: unknown) => void,
  };
});

vi.mock("./api", () => ({
  api: {
    calendar: {
      supported: async () => h.supported,
      settings: async () => ({ ...h.settings }),
      status: async () => ({ state: "watching", error: "", checkedAt: new Date(Date.now() - 60_000).toISOString(), today: 3 }),
      saveSettings: async (c: Record<string, unknown>) => {
        h.saved.push({ ...c });
        h.settings = { ...c };
        return { ...c };
      },
    },
  },
  calendarStatus: (s: unknown) => s,
  errorText: String,
  events: { calendarStatus: "calendar:status" },
  on: (_: string, cb: (s: unknown) => void) => {
    h.push = cb;
    return () => {};
  },
}));
vi.mock("./email-settings", () => ({ agoText: () => "1 min ago" }));

import { calendarLine, headsUpLabel, mountCalendarSection } from "./calendar-settings";
import type { CalendarStatus } from "./api";

const flush = () => new Promise((r) => setTimeout(r, 0));

async function mount(): Promise<HTMLElement> {
  document.body.innerHTML = `<section id="calendar-section"></section>`;
  const host = document.getElementById("calendar-section")!;
  mountCalendarSection(host);
  await flush();
  await flush();
  return host;
}

describe("helpers", () => {
  it("labels the heads-up choices", () => {
    expect(headsUpLabel(0)).toBe("Off");
    expect(headsUpLabel(5)).toBe("5 min before");
  });
  it("writes the status line", () => {
    const s = (extra: Partial<CalendarStatus>) => ({ state: "watching", error: "", checkedAt: "", today: 1, ...extra }) as CalendarStatus;
    expect(calendarLine(s({ state: "off" }), new Date())).toBeNull();
    expect(calendarLine(s({ state: "waiting" }), new Date())?.text).toBe("Waiting for Outlook (classic) to open");
    expect(calendarLine(s({ checkedAt: "0001-01-01T00:00:00Z" }), new Date())?.text).toBe("Reading your calendar · checked not yet · 1 meeting today");
    expect(calendarLine(s({ state: "error", error: "x" }), new Date())).toEqual({ text: "x", error: true });
  });
});

describe("mountCalendarSection", () => {
  beforeEach(() => {
    h.supported = true;
    h.saved = [];
    h.settings = { on: false, headsUp: 5 * MINUTE, skipSolo: true, morningBrief: true, myDayMorning: true };
  });

  it("shows the switches, meeting fields only when on", async () => {
    const host = await mount();
    expect(host.querySelector<HTMLInputElement>("#cal-on")!.checked).toBe(false);
    expect(host.querySelector<HTMLElement>("#cal-meeting-fields")!.hidden).toBe(true);
    expect(host.querySelector<HTMLInputElement>("#cal-brief")!.checked).toBe(true);
    expect(host.querySelector<HTMLSelectElement>("#cal-heads-up")!.options.length).toBe(5);
  });

  it("saves each control, quick changes in order", async () => {
    const host = await mount();
    const onSw = host.querySelector<HTMLInputElement>("#cal-on")!;
    const brief = host.querySelector<HTMLInputElement>("#cal-brief")!;
    onSw.checked = true;
    onSw.dispatchEvent(new Event("change"));
    brief.checked = false;
    brief.dispatchEvent(new Event("change"));
    for (let i = 0; i < 6; i++) await flush();
    expect(h.saved).toHaveLength(2);
    expect(h.saved.at(-1)).toMatchObject({ on: true, morningBrief: false });
    expect(host.querySelector<HTMLElement>("#cal-meeting-fields")!.hidden).toBe(false);
    const sel = host.querySelector<HTMLSelectElement>("#cal-heads-up")!;
    sel.value = String(10 * MINUTE);
    sel.dispatchEvent(new Event("change"));
    for (let i = 0; i < 4; i++) await flush();
    expect(h.saved.at(-1)).toMatchObject({ headsUp: 10 * MINUTE });
  });

  it("keeps only the day switches off Windows", async () => {
    h.supported = false;
    const host = await mount();
    expect(host.querySelector<HTMLElement>("#cal-meetings-field")!.hidden).toBe(true);
    expect(host.querySelector<HTMLInputElement>("#cal-brief")!.closest<HTMLElement>(".field")!.hidden).toBe(false);
    expect(host.querySelector("#cal-morning")).toBeNull(); // the list always opens on List
  });
});
