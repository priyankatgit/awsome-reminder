// Settings › "AI": the consented download of the local AI engine and model,
// and the two switches ("Use AI to check promises", "Summaries"). Every
// control acts at once. The pure helpers are tested; mountAISection draws
// them.
import { api, errorText, events, on, type AIStatus } from "./api";
import { el } from "./dom";
import { icons } from "./icons";

/** "1.2 GB", "330 MB", "5.3 MB": decimal units, as the voice downloads write them. */
export function sizeText(bytes: number): string {
  if (bytes >= 1e9) return `${(bytes / 1e9).toFixed(1)} GB`;
  const mb = bytes / 1e6;
  return mb >= 10 ? `${Math.round(mb)} MB` : `${mb.toFixed(1)} MB`;
}

/** The explanation under the title: where it runs, and what it costs. */
export function aboutText(s: AIStatus | null): string {
  const mem = s ? ` It uses about ${sizeText(s.memory)} of memory while it works and frees it after a minute idle;` : "";
  const disk = s ? ` its files take ${sizeText(s.disk)} of disk.` : "";
  return (
    "A small AI model checks the promises found in your sent email and writes the summaries. " +
    "Everything runs on this computer: nothing you write is sent to any AI service." +
    mem +
    disk +
    " It never runs while you dictate."
  );
}

export function consentText(s: AIStatus): string {
  return (
    `Local AI needs a one-time download of ${sizeText(s.download)} (the AI engine and the ${s.model} model). ` +
    "After that it works offline."
  );
}

/** The progress line while installing. */
export function progressText(s: AIStatus): string {
  const what = s.phase === "engine" ? "Downloading the AI engine" : "Downloading the AI model";
  return `${what}… ${sizeText(s.done)} of ${sizeText(s.total)}`;
}

export function percent(s: AIStatus): number {
  return s.total > 0 ? Math.min(100, Math.round((s.done / s.total) * 100)) : 0;
}

/** The status line once installed. */
export function readyText(s: AIStatus): string {
  return `Ready · ${s.model} · ${sizeText(s.disk)} on disk`;
}

export const PROMISES_HELP =
  "Checks each possible promise found in your sent email (\"I'll get back to you by Friday\"), so polite phrases aren't tracked. " +
  "Without it, only promises that name a day or time are kept.";
export const SUMMARIES_HELP = 'Shows "Summarize my day" in My day, and "Summarize this email" on items from Outlook.';

const TEMPLATE = `
<h2 class="sync-title" id="ai-title">Local AI</h2>
<p class="field-help" id="ai-about"></p>

<div class="voice-consent" id="ai-setup" role="group" aria-labelledby="ai-setup-title" hidden>
  <h3 class="cap-voice-title" id="ai-setup-title">Set up local AI</h3>
  <p class="cap-voice-body" id="ai-setup-body"></p>
  <div class="cap-progress" id="ai-progress" role="progressbar" aria-label="AI download"
       aria-valuemin="0" aria-valuemax="100" aria-valuenow="0" hidden><span class="cap-progress-bar" id="ai-progress-bar"></span></div>
  <p class="cap-voice-meta" id="ai-meta"></p>
  <div class="cap-voice-actions" id="ai-actions"></div>
</div>

<div class="voice-status" id="ai-status" role="status" aria-live="polite" hidden>
  <p class="voice-status-text" id="ai-status-text"></p>
  <div class="cap-voice-actions" id="ai-status-actions"></div>
</div>
<p class="field-help" id="ai-hint" hidden></p>
<p class="field-error" id="ai-error" role="alert" hidden></p>

<div class="field">
  <div class="field-row field-switch">
    <label class="field-label" for="ai-promises">Use AI to check promises</label>
    <input class="switch" id="ai-promises" type="checkbox" role="switch" aria-describedby="ai-promises-help" />
  </div>
  <p class="field-help" id="ai-promises-help"></p>
</div>

<div class="field">
  <div class="field-row field-switch">
    <label class="field-label" for="ai-summaries">Summaries</label>
    <input class="switch" id="ai-summaries" type="checkbox" role="switch" aria-describedby="ai-summaries-help" />
  </div>
  <p class="field-help" id="ai-summaries-help"></p>
</div>`;

/** Mounts the section into host (an empty element in the AI tab's panel). */
export function mountAISection(host: HTMLElement): void {
  host.setAttribute("aria-labelledby", "ai-title");
  host.innerHTML = TEMPLATE;
  const $ = <T extends HTMLElement>(id: string) => host.querySelector<T>(`#${id}`)!;
  const about = $("ai-about");
  const setup = $("ai-setup");
  const setupBody = $("ai-setup-body");
  const progress = $("ai-progress");
  const bar = $("ai-progress-bar");
  const meta = $("ai-meta");
  const actions = $("ai-actions");
  const statusBox = $("ai-status");
  const statusText = $("ai-status-text");
  const statusActions = $("ai-status-actions");
  const hint = $("ai-hint");
  const errBox = $("ai-error");
  const promises = $<HTMLInputElement>("ai-promises");
  const summaries = $<HTMLInputElement>("ai-summaries");
  $("ai-promises-help").textContent = PROMISES_HELP;
  $("ai-summaries-help").textContent = SUMMARIES_HELP;

  let s: AIStatus | null = null;
  let confirmRemove = false;
  let busy = false;
  let actionError = ""; // from a call this section made

  const show = (box: HTMLElement, text: string) => {
    box.textContent = text;
    box.hidden = text === "";
  };

  /** A button made once; render only changes its label and visibility, so a click never lands on a replaced node. */
  function button(cls: string, onClick: () => void, icon?: string): { b: HTMLButtonElement; label(text: string): void } {
    const b = el("button", `btn ${cls}`);
    b.type = "button";
    if (icon) b.innerHTML = icon;
    const text = el("span");
    b.append(text);
    b.addEventListener("click", () => {
      if (!busy) onClick();
    });
    return { b, label: (t: string) => (text.textContent = t) };
  }

  const download = button("btn-primary", () => void install(), icons.download);
  const cancelBtn = button("btn-ghost", () => void cancel());
  cancelBtn.label("Cancel");
  actions.append(download.b, cancelBtn.b);
  const removeBtn = button("btn-ghost", () => ((confirmRemove = true), render()), icons.trash);
  removeBtn.label("Remove");
  const keepBtn = button("btn-ghost", () => ((confirmRemove = false), render()));
  keepBtn.label("Keep");
  const confirmBtn = button("btn-danger", () => void remove(), icons.trash);
  confirmBtn.label("Remove");
  statusActions.append(removeBtn.b, keepBtn.b, confirmBtn.b);

  // When the focused button is hidden by a state change, focus moves to the
  // button that took its place rather than falling to the page.
  let lastFocus: HTMLElement | null = null;
  host.addEventListener("focusin", (e) => (lastFocus = e.target as HTMLElement));
  function keepFocus(): void {
    if (!lastFocus || !(lastFocus instanceof HTMLButtonElement) || !lastFocus.hidden) return;
    const next = [download.b, cancelBtn.b, keepBtn.b, removeBtn.b].find((b) => !b.hidden && !b.closest("[hidden]"));
    next?.focus();
  }

  function render(): void {
    about.textContent = aboutText(s);
    const state = s?.state ?? "";
    show(hint, state === "unsupported" ? s!.hint : "");
    show(errBox, actionError || (state === "absent" ? (s?.error ?? "") : ""));

    setup.hidden = state !== "absent" && state !== "installing";
    download.b.hidden = state !== "absent";
    cancelBtn.b.hidden = state !== "installing";
    if (s && state === "absent") {
      setupBody.textContent = consentText(s);
      progress.hidden = true;
      meta.textContent = "";
      download.label(s.error ? "Try again" : `Download ${sizeText(s.download)}`);
    } else if (s && state === "installing") {
      setupBody.textContent = `The AI engine and the ${s.model} model.`;
      const pct = percent(s);
      progress.hidden = false;
      progress.setAttribute("aria-valuenow", String(pct));
      progress.setAttribute("aria-valuetext", `${pct}%`);
      bar.style.transform = `scaleX(${pct / 100})`;
      meta.textContent = progressText(s);
    }

    statusBox.hidden = state !== "ready";
    removeBtn.b.hidden = confirmRemove;
    keepBtn.b.hidden = confirmBtn.b.hidden = !confirmRemove;
    if (s && state === "ready") {
      statusText.textContent = confirmRemove
        ? `Remove the AI files (${sizeText(s.disk)})? Summaries and AI promise checks stop until you download them again.`
        : readyText(s);
    }
    for (const b of [download.b, cancelBtn.b, removeBtn.b, keepBtn.b, confirmBtn.b]) b.setAttribute("aria-disabled", String(busy));

    const ready = state === "ready";
    promises.checked = !!s?.checkPromises;
    summaries.checked = !!s?.summaries;
    promises.disabled = summaries.disabled = !ready;
    keepFocus();
  }

  async function refresh(): Promise<void> {
    try {
      s = await api.ai.status();
    } catch (e) {
      actionError = errorText(e);
    }
    render();
  }

  async function act(fn: () => Promise<void>): Promise<void> {
    busy = true;
    actionError = "";
    render();
    try {
      await fn();
    } catch (e) {
      actionError = errorText(e);
    } finally {
      busy = false;
    }
    await refresh();
  }

  const install = () => act(() => api.ai.install());
  const cancel = () => act(() => api.ai.cancelInstall());
  const remove = () =>
    act(async () => {
      confirmRemove = false;
      await api.ai.remove();
    });

  // A switch flipped while another call runs waits for it, so each change is saved in order.
  let queue: Promise<void> = Promise.resolve();
  promises.addEventListener("change", () => {
    const want = promises.checked;
    queue = queue.then(() => act(() => api.ai.setCheckPromises(want)));
  });
  summaries.addEventListener("change", () => {
    const want = summaries.checked;
    queue = queue.then(() => act(() => api.ai.setSummaries(want)));
  });

  on<AIStatus>(events.aiStatus, (next) => {
    s = next;
    if (next.state !== "ready") confirmRemove = false;
    render();
  });
  render();
  void refresh();
}
