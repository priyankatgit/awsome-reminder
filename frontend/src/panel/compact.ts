// The one-line summary of a task's fields that the expanded panel shows in
// place of the Priority, Due, Repeat and Tags rows.
import type { Item } from "../api";
import { timeLabel } from "../item-row";
import { priorityLabel, type Priority } from "../priority";

/** "High · Fri 23:31 · repeats · #pmx #ops"; a to-do with nothing set is "To-do". */
export function compactSummary(it: Item, now: Date): string {
  const parts: string[] = [];
  if (it.priority) parts.push(priorityLabel(it.priority as Priority));
  parts.push(it.dueAt ? timeLabel(new Date(it.dueAt), now) : "To-do");
  if (it.rrule) parts.push("repeats");
  const tags = (it.tags ?? []).filter((t) => t !== "inbox");
  if (tags.length) parts.push(tags.map((t) => `#${t}`).join(" "));
  return parts.join(" · ");
}
