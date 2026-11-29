// Details panel › "Summarize this email": 2–4 bullets from the local AI
// model for an item made from Outlook mail. Hidden unless local AI is ready
// with Summaries on. Results are kept per item while the window is open.
import type { AIStatus, Item } from "../api";
import { el } from "../dom";
import { icons } from "../icons";

export const SOURCE_OUTLOOK = "Outlook";

export interface SummaryDeps {
  status(): Promise<AIStatus>;
  summarize(id: string): Promise<string[]>;
  /** Subscribes to AI status changes; returns the unsubscribe function. */
  onStatus(cb: (s: AIStatus) => void): () => void;
}

type State = { kind: "idle" } | { kind: "busy" } | { kind: "done"; bullets: string[] } | { kind: "error"; message: string };

/** Whether the panel offers a summary for it with AI in state s. */
export function canSummarize(it: Item | null, s: AIStatus | null): boolean {
  return !!it && it.source === SOURCE_OUTLOOK && s?.state === "ready" && s.summaries;
}

export function emailSummary(deps: SummaryDeps, errorText: (e: unknown) => string = String) {
  const root = el("div", "panel-summary");
  root.hidden = true;
  const btn = el("button", "btn btn-ghost panel-summary-btn");
  btn.type = "button";
  const out = el("div", "panel-summary-out");
  out.setAttribute("aria-live", "polite");
  root.append(btn, out);

  let ai: AIStatus | null = null;
  let item: Item | null = null;
  const states = new Map<string, State>();
  let drawn = ""; // what render last drew: the panel refills often, redraw only on a change

  function state(): State {
    return (item && states.get(item.id)) || { kind: "idle" };
  }

  function render(): void {
    root.hidden = !canSummarize(item, ai);
    const st = state();
    const sig = JSON.stringify([root.hidden, item?.id, st]);
    if (sig === drawn) return;
    drawn = sig;
    if (root.hidden) return;
    const label = st.kind === "busy" ? "Summarizing…" : st.kind === "done" ? "Summarize again" : "Summarize this email";
    btn.innerHTML = icons.sparkles;
    btn.append(label);
    btn.setAttribute("aria-disabled", String(st.kind === "busy")); // stays focusable; run() ignores clicks while busy
    btn.setAttribute("aria-busy", String(st.kind === "busy"));
    root.classList.toggle("is-busy", st.kind === "busy");
    if (st.kind === "done") {
      const ul = el("ul", "panel-summary-list");
      for (const b of st.bullets) ul.append(el("li", "", b));
      out.replaceChildren(ul);
    } else if (st.kind === "error") {
      const p = el("p", "field-error", st.message);
      p.setAttribute("role", "alert");
      out.replaceChildren(p);
    } else if (st.kind === "busy") {
      out.replaceChildren(el("div", "panel-summary-shimmer"));
    } else {
      out.replaceChildren();
    }
  }

  async function run(): Promise<void> {
    const it = item;
    if (!it || state().kind === "busy") return;
    states.set(it.id, { kind: "busy" });
    render();
    try {
      states.set(it.id, { kind: "done", bullets: await deps.summarize(it.id) });
    } catch (e) {
      states.set(it.id, { kind: "error", message: errorText(e) });
    }
    render();
  }

  btn.addEventListener("click", () => void run());
  deps.onStatus((s) => {
    ai = s;
    render();
  });
  void deps
    .status()
    .then((s) => {
      ai = s;
      render();
    })
    .catch(() => undefined);

  return {
    root,
    /** Shows the panel's current item (null when closed). */
    show(it: Item | null): void {
      item = it;
      render();
    },
  };
}
