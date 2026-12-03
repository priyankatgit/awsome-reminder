import { afterEach, describe, expect, it, vi } from "vitest";
import type { Item } from "./api";

// jsdom has no matchMedia (dom.ts reads it at load).
vi.hoisted(() => {
  window.matchMedia = ((q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} })) as never;
});
vi.mock("./api", () => ({}));
import { closePlanPopover, isPlanPopoverOpen, openPlanPopover } from "./plan-popover";

// Names are made up.
function task(id: string, text: string, tags: string[] = ["inbox"], dueAt: string | null = null): Item {
  return {
    id,
    kind: dueAt ? "reminder" : "todo",
    text,
    tags,
    dueAt,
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
  } as Item;
}

const sow = task("a", "Send Acme the revised SOW", ["acme", "sales"], new Date(2026, 10, 30, 9).toISOString());
const expenses = task("b", "File expenses");
const deck = task("c", "Review the board deck", ["board"]);
const all = [sow, expenses, deck];

function setup(suggestions: Item[] = [sow, expenses], items: Item[] = all) {
  const anchor = document.createElement("button");
  const back = document.createElement("button");
  document.body.append(anchor, back);
  const pick = vi.fn();
  openPlanPopover(anchor, { suggestions, all: items, label: "Plan a task into 11:00–12:30", pick, returnFocus: back });
  const pop = document.querySelector<HTMLElement>(".plan-popover")!;
  const input = pop.querySelector<HTMLInputElement>("input")!;
  const rows = () => Array.from(pop.querySelectorAll<HTMLElement>('[role="option"]'));
  const texts = () => rows().map((r) => r.querySelector(".plan-option-text")!.textContent);
  const type = (v: string) => {
    input.value = v;
    input.dispatchEvent(new Event("input", { bubbles: true }));
  };
  const key = (k: string) => input.dispatchEvent(new KeyboardEvent("keydown", { key: k, bubbles: true, cancelable: true }));
  return { pop, input, rows, texts, type, key, pick, back };
}

afterEach(() => {
  closePlanPopover(false);
  document.body.replaceChildren();
});

describe("plan popover", () => {
  it("lists the suggestions with tag and due chips, the search focused", () => {
    const { pop, input, rows, texts } = setup();
    expect(isPlanPopoverOpen()).toBe(true);
    expect(pop.classList.contains("menu")).toBe(true);
    expect(pop.getAttribute("aria-label")).toBe("Plan a task into 11:00–12:30");
    expect(input.placeholder).toBe("Search tasks");
    expect(input.getAttribute("aria-label")).toBe("Search tasks");
    expect(document.activeElement).toBe(input);
    expect(pop.querySelector('[role="listbox"]')).not.toBeNull();
    expect(texts()).toEqual(["Send Acme the revised SOW", "File expenses"]);
    expect(rows()[0].querySelector(".chip-tag")!.textContent).toBe("#acme");
    expect(rows()[0].querySelector(".chip-time")).not.toBeNull();
    expect(rows()[1].querySelector(".chip-time")).toBeNull();
  });

  it("typing filters every task by text and #tag", () => {
    const { texts, type } = setup();
    type("BOARD");
    expect(texts()).toEqual(["Review the board deck"]);
    type("#sales");
    expect(texts()).toEqual(["Send Acme the revised SOW"]);
    type("");
    expect(texts()).toEqual(["Send Acme the revised SOW", "File expenses"]);
  });

  it("shows at most 8 rows", () => {
    const many = Array.from({ length: 12 }, (_, i) => task(`t${i}`, `task ${i}`));
    const { texts, type } = setup([], many);
    type("task");
    expect(texts().length).toBe(8);
  });

  it("clicking a row picks it and closes", () => {
    const { rows, pick } = setup();
    rows()[1].click();
    expect(pick).toHaveBeenCalledWith(expenses);
    expect(isPlanPopoverOpen()).toBe(false);
    expect(document.querySelector(".plan-popover")).toBeNull();
  });

  it("arrow keys move the active row and Enter picks it", () => {
    const { input, rows, key, pick } = setup();
    expect(rows()[0].getAttribute("aria-selected")).toBe("true");
    key("ArrowDown");
    expect(rows()[1].getAttribute("aria-selected")).toBe("true");
    expect(input.getAttribute("aria-activedescendant")).toBe(rows()[1].id);
    key("ArrowDown");
    expect(rows()[0].getAttribute("aria-selected")).toBe("true");
    key("ArrowUp");
    key("Enter");
    expect(pick).toHaveBeenCalledWith(expenses);
    expect(isPlanPopoverOpen()).toBe(false);
  });

  it("Esc closes and returns focus", () => {
    const { key, pick, back } = setup();
    key("Escape");
    expect(isPlanPopoverOpen()).toBe(false);
    expect(document.activeElement).toBe(back);
    expect(pick).not.toHaveBeenCalled();
  });

  it("calls onClose once when it closes: on Esc, on a pick, and before the next opens", () => {
    const anchor = document.createElement("button");
    document.body.append(anchor);
    const onClose = vi.fn();
    const pick = vi.fn();
    const open = () => openPlanPopover(anchor, { suggestions: [sow], all, label: "Plan", pick, returnFocus: anchor, onClose });
    const key = (k: string) =>
      document.querySelector(".plan-popover input")!.dispatchEvent(new KeyboardEvent("keydown", { key: k, bubbles: true, cancelable: true }));

    open();
    key("Escape");
    expect(onClose).toHaveBeenCalledTimes(1);
    closePlanPopover(); // already closed: no second call
    expect(onClose).toHaveBeenCalledTimes(1);

    open();
    document.querySelector<HTMLElement>('.plan-popover [role="option"]')!.click();
    expect(onClose).toHaveBeenCalledTimes(2);
    expect(pick).toHaveBeenCalledWith(sow);

    open();
    open(); // replaces the first
    expect(onClose).toHaveBeenCalledTimes(3);
  });

  it("says No tasks to plan when nothing matches", () => {
    const { pop, input, rows, type, key, pick } = setup([], all);
    expect(rows()).toEqual([]);
    expect(input.getAttribute("aria-expanded")).toBe("false");
    const status = pop.querySelector(".plan-popover-status")!;
    expect(status.getAttribute("aria-live")).toBe("polite");
    expect(status.textContent).toBe("No tasks to plan");
    expect(pop.querySelector(".plan-popover-empty")!.textContent).toBe("No tasks to plan");
    type("board");
    expect(input.getAttribute("aria-expanded")).toBe("true");
    expect(status.textContent).toBe("");
    type("zzz");
    expect(pop.querySelector(".plan-popover-empty")!.textContent).toBe("No tasks to plan");
    key("Enter");
    expect(pick).not.toHaveBeenCalled();
  });
});

describe("plan popover across a timeline redraw", () => {
  // The list redraws the timeline every minute, detaching the Plan button.
  function mount(fallback?: HTMLElement) {
    const section = document.createElement("section");
    section.id = "myday-timeline";
    section.tabIndex = 0;
    const anchor = document.createElement("button");
    section.append(anchor);
    document.body.append(section);
    anchor.getBoundingClientRect = () =>
      (anchor.isConnected ? { top: 100, bottom: 120, left: 250, right: 300, width: 50, height: 20, x: 250, y: 100 } : { top: 0, bottom: 0, left: 0, right: 0, width: 0, height: 0, x: 0, y: 0 }) as DOMRect;
    const pick = vi.fn();
    openPlanPopover(anchor, {
      suggestions: [sow],
      all,
      label: "Plan a task into 11:00–12:30",
      pick,
      returnFocus: anchor,
      ...(fallback ? { fallbackFocus: () => fallback } : {}),
    });
    const pop = document.querySelector<HTMLElement>(".plan-popover")!;
    const input = pop.querySelector<HTMLInputElement>("input")!;
    const type = (v: string) => {
      input.value = v;
      input.dispatchEvent(new Event("input", { bubbles: true }));
    };
    const key = (k: string) => input.dispatchEvent(new KeyboardEvent("keydown", { key: k, bubbles: true, cancelable: true }));
    return { section, anchor, pop, type, key, pick };
  }

  it("keeps its position once the anchor is gone", () => {
    const { anchor, pop, type } = mount();
    const where = [pop.style.left, pop.style.top];
    expect(where).not.toEqual(["0px", "0px"]);
    anchor.remove();
    type("board");
    expect([pop.style.left, pop.style.top]).toEqual(where);
  });

  it("Esc focuses the timeline section, not the detached button", () => {
    const { section, anchor, key } = mount();
    anchor.remove();
    key("Escape");
    expect(isPlanPopoverOpen()).toBe(false);
    expect(document.activeElement).toBe(section);
    expect((document.activeElement as HTMLElement).isConnected).toBe(true);
  });

  it("uses the caller's fallback focus when given", () => {
    const other = document.createElement("button");
    document.body.append(other);
    const { anchor, key, pick } = mount(other);
    anchor.remove();
    key("Enter");
    expect(pick).toHaveBeenCalledWith(sow);
    expect(document.activeElement).toBe(other);
  });

  it("ignores Enter while composing", () => {
    const { pop, pick } = mount();
    const input = pop.querySelector("input")!;
    input.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", isComposing: true, bubbles: true, cancelable: true }));
    expect(pick).not.toHaveBeenCalled();
    expect(isPlanPopoverOpen()).toBe(true);
  });
});
