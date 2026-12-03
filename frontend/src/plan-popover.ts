// My day's plan popover: a search box over a listbox of tasks (combobox
// pattern). Empty search shows the gap's suggestions; typing filters every
// open plannable task by text and #tag. Arrow keys move the active row,
// Enter or a click picks it, Esc or Tab closes; focus returns to the element
// given as returnFocus. One popover is open at a time. Styled as a .menu.
// The list redraws the timeline every minute, which can detach the anchor
// (the Plan button): the popover then keeps its place, and closing focuses
// fallbackFocus, else the timeline section the anchor sat in. onClose runs
// once, after any close (so the list can redraw what it held still).
import type { Item } from "./api";
import { el, tagChip } from "./dom";
import { timeLabel } from "./item-row";
import { closeMenu, position } from "./menu";

export interface PlanPopoverOptions {
  /** The gap's suggested tasks, shown while the search is empty. */
  suggestions: Item[];
  /** Every open plannable task, searched by text and #tag. */
  all: Item[];
  /** Accessible name of the popover ("Plan a task into 11:00–12:30"). */
  label: string;
  pick: (it: Item) => void;
  returnFocus: HTMLElement;
  /** Focused on close when returnFocus is no longer in the document. */
  fallbackFocus?: () => HTMLElement | null;
  /** Called once the popover has closed, however it closed (after focus moved). */
  onClose?: () => void;
}

const MAX_ROWS = 8;

interface OpenPopover {
  node: HTMLElement;
  /** Where focus goes on close; null when nothing fitting is left. */
  focusTarget: () => HTMLElement | null;
  cleanup: () => void;
  onClose?: () => void;
}

let current: OpenPopover | null = null;
let seq = 0;

export function isPlanPopoverOpen(): boolean {
  return current !== null;
}

/** Closes the popover, if open; returnFocus moves focus back. */
export function closePlanPopover(returnFocus = true): void {
  const p = current;
  if (!p) return;
  current = null;
  p.cleanup();
  p.node.remove();
  if (returnFocus) p.focusTarget()?.focus({ preventScroll: true });
  p.onClose?.();
}

/** The rows for a query: the suggestions when empty, else matches in all; at most 8. */
function matches(query: string, opts: PlanPopoverOptions): Item[] {
  const q = query.trim().toLowerCase();
  if (!q) return opts.suggestions.slice(0, MAX_ROWS);
  return opts.all
    .filter((it) => `${it.text} ${(it.tags ?? []).map((t) => `#${t}`).join(" ")}`.toLowerCase().includes(q))
    .slice(0, MAX_ROWS);
}

export function openPlanPopover(anchor: HTMLElement, opts: PlanPopoverOptions): void {
  closeMenu(false);
  closePlanPopover(false);

  const id = `plan-popover-${++seq}`;
  const node = el("div", "menu plan-popover");
  node.setAttribute("role", "dialog");
  node.setAttribute("aria-label", opts.label);

  const search = el("div", "plan-popover-search");
  const input = el("input", "plan-popover-input");
  input.type = "search";
  input.placeholder = "Search tasks";
  input.setAttribute("aria-label", "Search tasks");
  input.setAttribute("role", "combobox");
  input.setAttribute("aria-autocomplete", "list");
  input.setAttribute("aria-controls", `${id}-list`);
  input.autocomplete = "off";
  input.spellcheck = false;
  search.append(input);

  const list = el("div", "plan-popover-list");
  list.id = `${id}-list`;
  list.setAttribute("role", "listbox");
  list.setAttribute("aria-label", "Tasks");
  // The empty state, also a polite live region (present from the start).
  const empty = el("p", "plan-popover-empty plan-popover-status");
  empty.setAttribute("role", "status");
  empty.setAttribute("aria-live", "polite");
  node.append(search, list, empty);
  const section = anchor.closest<HTMLElement>("#myday-timeline");

  let items: Item[] = [];
  let rows: HTMLElement[] = [];
  let active = -1;

  const setActive = (i: number) => {
    active = rows.length ? (i + rows.length) % rows.length : -1;
    rows.forEach((r, n) => r.setAttribute("aria-selected", String(n === active)));
    if (active >= 0) {
      input.setAttribute("aria-activedescendant", rows[active].id);
      rows[active].scrollIntoView?.({ block: "nearest" });
    } else {
      input.removeAttribute("aria-activedescendant");
    }
  };

  const choose = (it: Item) => {
    closePlanPopover(true);
    opts.pick(it);
  };

  const fill = () => {
    items = matches(input.value, opts);
    rows = items.map((it, n) => {
      const row = el("div", "menu-item plan-option");
      row.id = `${id}-opt-${n}`;
      row.setAttribute("role", "option");
      row.append(el("span", "plan-option-text", it.text));
      const tag = (it.tags ?? [])[0];
      if (tag) row.append(tagChip(tag));
      if (it.dueAt) row.append(el("span", "chip chip-time", timeLabel(new Date(it.dueAt), new Date())));
      row.addEventListener("pointerdown", (e) => e.preventDefault()); // keep focus in the search
      row.addEventListener("pointermove", () => {
        if (active !== n) setActive(n);
      });
      row.addEventListener("click", () => choose(it));
      return row;
    });
    list.replaceChildren(...rows);
    list.hidden = rows.length === 0;
    input.setAttribute("aria-expanded", String(rows.length > 0));
    const note = rows.length ? "" : "No tasks to plan";
    if (empty.textContent !== note) empty.textContent = note;
    setActive(0);
    // Its height changed: place it again, unless a redraw took the anchor away.
    if (node.isConnected && anchor.isConnected) position(node, anchor.getBoundingClientRect());
  };

  input.addEventListener("input", fill);
  node.addEventListener("keydown", (e) => {
    e.stopPropagation(); // the list's own shortcuts stay off while the popover is open
    switch (e.key) {
      case "ArrowDown":
        e.preventDefault();
        setActive(active + 1);
        return;
      case "ArrowUp":
        e.preventDefault();
        setActive(active - 1);
        return;
      case "Enter":
        if (e.isComposing) return;
        e.preventDefault();
        if (active >= 0) choose(items[active]);
        return;
      case "Escape":
      case "Tab":
        e.preventDefault();
        closePlanPopover(true);
        return;
    }
  });

  const outside = (e: PointerEvent) => {
    if (!node.contains(e.target as Node)) closePlanPopover(false);
  };
  const dismiss = () => closePlanPopover(false);
  const scrolled = (e: Event) => {
    if (!node.contains(e.target as Node)) closePlanPopover(false);
  };
  document.addEventListener("pointerdown", outside, true);
  window.addEventListener("blur", dismiss);
  window.addEventListener("resize", dismiss);
  document.addEventListener("scroll", scrolled, true);

  fill();
  document.body.append(node);
  position(node, anchor.getBoundingClientRect());
  current = {
    node,
    onClose: opts.onClose,
    focusTarget: () => {
      if (opts.returnFocus.isConnected) return opts.returnFocus;
      const fallback = opts.fallbackFocus?.();
      if (fallback?.isConnected) return fallback;
      return section?.isConnected ? section : null;
    },
    cleanup: () => {
      document.removeEventListener("pointerdown", outside, true);
      window.removeEventListener("blur", dismiss);
      window.removeEventListener("resize", dismiss);
      document.removeEventListener("scroll", scrolled, true);
    },
  };
  input.focus({ preventScroll: true });
}
