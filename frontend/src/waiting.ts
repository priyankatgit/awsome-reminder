// Replies owed as the list and the alert cards show them: how long someone
// has been waiting. Pure helpers, no DOM.

const MINUTE = 60_000;
const HOUR = 60 * MINUTE;
const DAY = 24 * HOUR;

function startOfDay(d: Date): number {
  return new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime();
}

/**
 * How long a reply has waited: "5 min" (at least 1), "2 h" under a day, then
 * by calendar date "yesterday" or "3 days".
 */
export function ageLabel(created: Date, now: Date): string {
  const ms = now.getTime() - created.getTime();
  if (ms < HOUR) return `${Math.max(1, Math.floor(ms / MINUTE))} min`;
  if (ms < DAY) return `${Math.floor(ms / HOUR)} h`;
  const days = Math.max(1, Math.round((startOfDay(now) - startOfDay(created)) / DAY)); // DST-safe
  return days === 1 ? "yesterday" : `${days} days`;
}

/**
 * How long a client has not answered: "no reply yet" under 24 hours, then by
 * calendar date "no reply in 1 day" or "no reply in 3 days".
 */
export function noReplyLabel(since: Date, now: Date): string {
  if (now.getTime() - since.getTime() < DAY) return "no reply yet";
  const days = Math.max(1, Math.round((startOfDay(now) - startOfDay(since)) / DAY)); // DST-safe
  return `no reply in ${days} ${days === 1 ? "day" : "days"}`;
}

/** Whether a reply has waited more than 24 hours (its age reads in --time-text). */
export function isStale(created: Date, now: Date): boolean {
  return now.getTime() - created.getTime() > DAY;
}

const weekday = new Intl.DateTimeFormat("en-GB", { weekday: "short" });
const dayMonth = new Intl.DateTimeFormat("en-GB", { day: "numeric", month: "short" });

/**
 * When to chase a reply a client owes: before the chase time "chase today",
 * "chase tomorrow", "chase Thu" within six days, else "chase 2 Jan"; at or
 * after it "chase now" (now: the row reads it in the overdue accent).
 */
export function chaseLabel(due: Date, now: Date): { text: string; now: boolean } {
  if (due.getTime() <= now.getTime()) return { text: "chase now", now: true };
  const days = Math.round((startOfDay(due) - startOfDay(now)) / DAY); // DST-safe
  if (days === 0) return { text: "chase today", now: false };
  if (days === 1) return { text: "chase tomorrow", now: false };
  if (days < 7) return { text: `chase ${weekday.format(due)}`, now: false };
  return { text: `chase ${dayMonth.format(due)}`, now: false };
}
