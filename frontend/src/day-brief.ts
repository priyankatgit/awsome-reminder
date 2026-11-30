// My day › "Summarize": a 3–5 sentence brief of the day written by the local
// AI model (AIService.SummarizeMyDay). Go turns My day into compact lines,
// one fact each (myday.Lines), so the model sees only what My day shows. The brief is kept
// until the day's data changes; Regenerate writes it again. Without local AI
// the button reads "Set up summaries" and opens Settings on the AI tab.
import type { AIStatus, Item, MyDay } from "./api";
import { el } from "./dom";
import { icons } from "./icons";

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
  summarize(): Promise<string>;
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
      next = { kind: "done", text: await deps.summarize() };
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
    update(d: MyDay | null): void {
      day = d;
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
