// Planning a task into today's free time (My day): the one action behind the
// gap's popover, a drag onto a gap and P. Follows
// docs/superpowers/specs/2026-12-03-plan-gaps-and-wrap-design.md.
import { api, type Item, type Times } from "./api";
import { clock, dayLabel } from "./my-day";

export interface PlanUI {
  toast: (msg: string, action?: { label: string; run: () => void }) => void;
  fail: (err: unknown) => void;
}

/** Whether it can be planned (internal/myday Plannable): open, not a note, a reply or a mail item. */
export function plannable(it: Item): boolean {
  return it.status === "open" && it.kind !== "note" && !it.reply && !it.mailKind;
}

function sameDay(a: Date, b: Date): boolean {
  return a.getFullYear() === b.getFullYear() && a.getMonth() === b.getMonth() && a.getDate() === b.getDate();
}

/**
 * Plans item at at: a task due later on another day keeps its deadline and
 * is left alone (ruling 16); otherwise PlanAt, then "Planned 11:00" with
 * Undo. True when it was planned.
 */
export async function planTask(item: Item, at: Date, now: Date, ui: PlanUI): Promise<boolean> {
  if (item.dueAt) {
    const due = new Date(item.dueAt);
    if (due.getTime() > at.getTime() && !sameDay(due, now)) {
      ui.toast(`Due ${dayLabel(due).split(" ")[0]} ${clock(due)} — kept`);
      return false;
    }
  }
  let before: Times;
  try {
    before = await api.planAt(item.id, at);
  } catch (err) {
    ui.fail(err);
    return false;
  }
  ui.toast(`Planned ${clock(at)}`, { label: "Undo", run: () => void api.restoreTimes([before]).catch(ui.fail) });
  return true;
}
