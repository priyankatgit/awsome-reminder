// My day › "Summarize": a 3–5 sentence brief of the day written by the local
// AI model (internal/ai SummarizeDay). The day is passed as compact lines,
// one fact each, so the model sees only what My day shows. The brief is kept
// until the day's data changes; Regenerate writes it again. Without local AI
// the button reads "Set up summaries" and opens Settings on the AI tab.
import type { AIStatus, Item, MyDay } from "./api";
import { el } from "./dom";
import { icons } from "./icons";
import { clock, clockRange } from "./my-day";

const MINUTE = 60_000;
const HOUR = 60 * MINUTE;
const DAY = 24 * HOUR;

/** How long ago, coarsely: "5 hours", "2 days". */
function ago(ms: number): string {
  if (ms >= DAY) {
    const d = Math.floor(ms / DAY);
    return `${d} day${d === 1 ? "" : "s"}`;
  }
  const h = Math.max(1, Math.floor(ms / HOUR));
  return `${h} hour${h === 1 ? "" : "s"}`;
}

function dueLine(it: Item, now: Date): string {
  const text = it.text.trim();
  const kind = it.reply ? (it.owedTo ? ` (promise to ${it.owedTo})` : " (promise)") : "";
  if (!it.dueAt) return `to do: ${text}${kind}`;
  const due = new Date(it.dueAt);
  if (due.getTime() < now.getTime()) {
    const sameDay = due.toDateString() === now.toDateString();
    return `${sameDay ? `overdue since ${clock(due)}` : `overdue since ${ago(now.getTime() - due.getTime())}`}: ${text}${kind}`;
  }
  return `due ${clock(due)}: ${text}${kind}`;
}

/**
 * The day as compact lines for the model. The first line ("now 08:40")
 * changes every minute; dayKey leaves it out.
 */
export function dayLines(day: MyDay, now: Date): string[] {
  const lines = [`now ${clock(now)}`];
  for (const m of day.meetings ?? []) {
    if (m.allDay) lines.push(`all day: ${m.subject || "(no subject)"}`);
    else lines.push(`${clockRange(new Date(m.start), new Date(m.end))} meeting: ${m.subject || "(no subject)"}`);
  }
  for (const g of day.gaps ?? []) lines.push(`free: ${clockRange(new Date(g.start), new Date(g.end))}`);
  for (const it of day.due ?? []) lines.push(dueLine(it, now));
  for (const g of day.waiting ?? []) {
    for (const it of g.items ?? []) {
      const since = now.getTime() - new Date(it.createdAt).getTime();
      lines.push(`waiting on you: ${g.person || "someone"}, re: ${it.text.trim()}, ${ago(since)}`);
    }
  }
  return lines;
}

/** What the cached brief depends on: the day's data, not the clock. */
export function dayKey(day: MyDay): string {
  const item = (i: Item) => [i.id, i.updatedAt];
  return JSON.stringify([
    day.date,
    (day.meetings ?? []).map((m) => [m.key, m.start, m.end, m.subject]),
    (day.due ?? []).map(item),
    (day.waiting ?? []).map((g) => [g.person, (g.items ?? []).map(item)]),
  ]);
}

export type BriefMode = "hidden" | "setup" | "ready";

/** Whether to show the button, and which: local AI ready with summaries on, or a "Set up" link. */
export function briefMode(s: AIStatus | null): BriefMode {
  if (!s || s.state === "unsupported") return "hidden";
  if (s.state !== "ready") return "setup";
  return s.summaries ? "ready" : "hidden";
}

export interface BriefDeps {
  status(): Promise<AIStatus>;
  summarize(lines: string[]): Promise<string>;
  onStatus(cb: (s: AIStatus) => void): () => void;
  /** Opens Settings on the AI tab. */
  setup(): void;
  errorText(e: unknown): string;
}

type State = { kind: "idle" } | { kind: "busy" } | { kind: "done"; text: string } | { kind: "error"; message: string };

/** The ✨ button (for the My day header) and the brief card (under it). */
export function dayBrief(deps: BriefDeps) {
  const button = el("button", "btn btn-ghost myday-brief-btn");
  button.type = "button";
  const card = el("section", "myday-brief");
  card.setAttribute("aria-label", "Summary of your day");
  card.setAttribute("aria-live", "polite");
  card.hidden = true;

  let ai: AIStatus | null = null;
  let day: MyDay | null = null;
  let now = new Date();
  let key = "";
  let state: State = { kind: "idle" };
  let seq = 0;
  let drawn = ""; // what render last drew: redraw only on a change (no re-announcing)
  let refocus = false; // Regenerate / Try again had focus when it was clicked

  function render(): void {
    const mode = briefMode(ai);
    const sig = JSON.stringify([mode, !!day, state]);
    if (sig === drawn) return;
    drawn = sig;
    button.hidden = mode === "hidden" || !day;
    button.innerHTML = icons.sparkles;
    button.append(mode === "setup" ? "Set up summaries" : state.kind === "busy" ? "Summarizing…" : "Summarize");
    button.setAttribute("aria-disabled", String(mode === "ready" && state.kind === "busy")); // stays focusable
    button.setAttribute("aria-busy", String(state.kind === "busy"));
    card.hidden = mode !== "ready" || state.kind === "idle" || !day;
    card.classList.toggle("is-busy", state.kind === "busy");
    if (card.hidden) return;
    if (state.kind === "busy") {
      card.replaceChildren(el("div", "myday-brief-shimmer"), el("div", "myday-brief-shimmer is-short"));
      return;
    }
    const again = el("button", "btn btn-ghost myday-brief-again");
    again.type = "button";
    again.innerHTML = icons.refresh;
    again.append(state.kind === "error" ? "Try again" : "Regenerate");
    again.addEventListener("click", () => void run());
    const text = state.kind === "done" ? el("p", "myday-brief-text", state.text) : el("p", "field-error", state.kind === "error" ? state.message : "");
    if (state.kind === "error") text.setAttribute("role", "alert");
    card.replaceChildren(text, again);
    if (refocus) {
      refocus = false;
      again.focus({ preventScroll: true });
    }
  }

  async function run(): Promise<void> {
    if (!day || state.kind === "busy") return;
    refocus = card.contains(document.activeElement);
    const my = ++seq;
    state = { kind: "busy" };
    render();
    let next: State;
    try {
      next = { kind: "done", text: await deps.summarize(dayLines(day, now)) };
    } catch (e) {
      next = { kind: "error", message: deps.errorText(e) };
    }
    if (my !== seq) return; // the day changed meanwhile
    state = next;
    render();
  }

  button.addEventListener("click", () => {
    if (briefMode(ai) === "setup") deps.setup();
    else void run();
  });
  try {
    deps.onStatus((s) => {
      ai = s;
      render();
    });
  } catch {
    // no backend (plain-browser preview): the button stays hidden
  }
  void Promise.resolve()
    .then(() => deps.status())
    .then((s) => {
      ai = s;
      render();
    })
    .catch(() => undefined);

  return {
    button,
    card,
    /** The day My day shows; a changed day drops the brief. */
    update(d: MyDay | null, at: Date): void {
      day = d;
      now = at;
      const k = d ? dayKey(d) : "";
      if (k !== key) {
        key = k;
        seq++;
        state = { kind: "idle" };
      }
      render();
    },
  };
}
