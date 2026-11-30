import { afterEach, describe, expect, it, vi } from "vitest";

vi.hoisted(() => {
  window.matchMedia = ((q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} })) as never;
});

import { SETTINGS_TABS, mountTabs } from "./settings-tabs";

function setup() {
  document.body.innerHTML = "";
  const rail = document.createElement("nav");
  const panels: Record<string, HTMLElement> = {};
  document.body.append(rail);
  for (const t of SETTINGS_TABS) {
    const p = document.createElement("section");
    p.append(document.createElement("input"));
    panels[t.id] = p;
    document.body.append(p);
  }
  const tabs = mountTabs(rail, panels);
  const buttons = [...rail.querySelectorAll<HTMLButtonElement>("[role=tab]")];
  return { rail, panels, tabs, buttons };
}

afterEach(() => {
  vi.restoreAllMocks();
  localStorage.clear();
});

describe("settings tabs", () => {
  it("renders eleven role=tab buttons in order with aria-controls to panels", () => {
    const { rail, buttons, panels } = setup();
    expect(rail.getAttribute("role")).toBe("tablist");
    expect(rail.getAttribute("aria-orientation")).toBe("vertical");
    expect(buttons.map((b) => b.textContent)).toEqual([
      "General",
      "Reminders",
      "Calendar",
      "Replies",
      "Email",
      "Voice",
      "Meetings",
      "Phone push",
      "Sync",
      "Data folder",
      "AI",
    ]);
    for (const [i, t] of SETTINGS_TABS.entries()) {
      expect(buttons[i].getAttribute("aria-controls")).toBe(`panel-${t.id}`);
      expect(panels[t.id].getAttribute("role")).toBe("tabpanel");
      expect(panels[t.id].getAttribute("aria-labelledby")).toBe(buttons[i].id);
    }
  });

  it("click selects: aria-selected, only the chosen panel visible, others hidden", () => {
    const { buttons, panels, tabs } = setup();
    expect(tabs.current()).toBe("general");
    buttons[5].click();
    expect(tabs.current()).toBe("voice");
    expect(buttons[5].getAttribute("aria-selected")).toBe("true");
    expect(buttons[5].tabIndex).toBe(0);
    expect(buttons[0].getAttribute("aria-selected")).toBe("false");
    expect(buttons[0].tabIndex).toBe(-1);
    expect(panels.voice.hidden).toBe(false);
    expect(Object.entries(panels).filter(([, p]) => !p.hidden).map(([id]) => id)).toEqual(["voice"]);
  });

  it("ArrowDown/ArrowUp/Home/End move focus and select, wrapping", () => {
    const { buttons, tabs } = setup();
    const key = (b: HTMLElement, k: string) => b.dispatchEvent(new KeyboardEvent("keydown", { key: k, bubbles: true }));
    key(buttons[0], "ArrowDown");
    expect(tabs.current()).toBe("reminders");
    expect(document.activeElement).toBe(buttons[1]);
    key(buttons[1], "ArrowUp");
    key(buttons[0], "ArrowUp");
    expect(tabs.current()).toBe("ai");
    key(buttons[10], "ArrowDown");
    expect(tabs.current()).toBe("general");
    key(buttons[0], "End");
    expect(tabs.current()).toBe("ai");
    key(buttons[7], "Home");
    expect(tabs.current()).toBe("general");
  });

  it("remembers the tab in localStorage settings.tab and restores it on mount", () => {
    const first = setup();
    first.buttons[7].click();
    expect(localStorage.getItem("settings.tab")).toBe("push");
    const again = setup();
    expect(again.tabs.current()).toBe("push");
    expect(again.panels.push.hidden).toBe(false);
  });

  it("falls back to general when localStorage throws or holds an unknown id", () => {
    localStorage.setItem("settings.tab", "nope");
    expect(setup().tabs.current()).toBe("general");
    vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => {
      throw new Error("blocked");
    });
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new Error("blocked");
    });
    const { tabs, buttons } = setup();
    expect(tabs.current()).toBe("general");
    buttons[3].click();
    expect(tabs.current()).toBe("replies");
  });
});
