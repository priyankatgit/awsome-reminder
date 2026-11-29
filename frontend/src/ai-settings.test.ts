import { beforeEach, describe, expect, it, vi } from "vitest";

const h = vi.hoisted(() => {
  window.matchMedia = ((q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} })) as never;
  return {
    status: undefined as unknown as Record<string, unknown>,
    calls: [] as string[],
    fail: "" as string,
    emit: (() => {}) as (s: unknown) => void,
  };
});
vi.mock("./api", () => ({
  api: {
    ai: {
      status: async () => h.status,
      install: async () => {
        h.calls.push("install");
        if (h.fail) throw new Error(h.fail);
      },
      cancelInstall: async () => void h.calls.push("cancel"),
      remove: async () => void h.calls.push("remove"),
      setCheckPromises: async (on: boolean) => void h.calls.push(`promises:${on}`),
      setSummaries: async (on: boolean) => void h.calls.push(`summaries:${on}`),
    },
  },
  errorText: (e: unknown) => (e instanceof Error ? e.message : String(e)),
  events: { aiStatus: "ai:status" },
  on: (_name: string, cb: (s: unknown) => void) => {
    h.emit = cb;
    return () => {};
  },
}));

import { aboutText, consentText, mountAISection, progressText, readyText, sizeText } from "./ai-settings";

const GB = 1e9;
const st = (state: string, extra: Record<string, unknown> = {}) => ({
  state,
  phase: "",
  done: 0,
  total: 0,
  download: 1_170_000_000,
  error: "",
  hint: "",
  model: "Qwen2.5 1.5B Instruct",
  disk: 1_170_000_000,
  memory: 1_680_000_000,
  checkPromises: true,
  summaries: true,
  ...extra,
});

const tick = () => new Promise((r) => setTimeout(r, 0));
async function mount(status: Record<string, unknown>): Promise<HTMLElement> {
  h.status = status;
  document.body.innerHTML = "<section id='host'></section>";
  const host = document.getElementById("host")!;
  mountAISection(host);
  await tick();
  await tick();
  return host;
}
const q = <T extends HTMLElement>(r: HTMLElement, s: string) => r.querySelector<T>(s)!;
const buttons = (r: HTMLElement, s: string) => [...r.querySelectorAll<HTMLButtonElement>(`${s} button`)].filter((b) => !b.hidden);

describe("text helpers", () => {
  it("formats sizes in decimal units", () => {
    expect(sizeText(1.17 * GB)).toBe("1.2 GB");
    expect(sizeText(330e6)).toBe("330 MB");
    expect(sizeText(5.3e6)).toBe("5.3 MB");
  });
  it("explains it runs here, with memory and disk", () => {
    const t = aboutText(st("ready") as never);
    expect(t).toContain("Everything runs on this computer");
    expect(t).toContain("about 1.7 GB of memory");
    expect(t).toContain("1.2 GB of disk");
    expect(aboutText(null)).not.toContain("memory");
  });
  it("names the size and the model in the consent", () => {
    expect(consentText(st("absent") as never)).toBe(
      "Local AI needs a one-time download of 1.2 GB (the AI engine and the Qwen2.5 1.5B Instruct model). After that it works offline.",
    );
  });
  it("says which part is downloading", () => {
    expect(progressText(st("installing", { phase: "engine", done: 12e6, total: 1.2 * GB }) as never)).toBe(
      "Downloading the AI engine… 12 MB of 1.2 GB",
    );
    expect(progressText(st("installing", { phase: "model", done: 600e6, total: 1.2 * GB }) as never)).toBe(
      "Downloading the AI model… 600 MB of 1.2 GB",
    );
  });
  it("says ready with the model and disk", () => {
    expect(readyText(st("ready") as never)).toBe("Ready · Qwen2.5 1.5B Instruct · 1.2 GB on disk");
  });
});

describe("AI section", () => {
  beforeEach(() => {
    h.calls = [];
    h.fail = "";
  });

  it("absent: offers the download with its size; switches are disabled", async () => {
    const r = await mount(st("absent"));
    expect(q(r, "#ai-setup").hidden).toBe(false);
    expect(q(r, "#ai-status").hidden).toBe(true);
    const [dl] = buttons(r, "#ai-actions");
    expect(dl.textContent).toBe("Download 1.2 GB");
    expect(q<HTMLInputElement>(r, "#ai-promises").disabled).toBe(true);
    expect(q<HTMLInputElement>(r, "#ai-summaries").disabled).toBe(true);
    dl.click();
    await tick();
    expect(h.calls).toEqual(["install"]);
  });

  it("installing: progress, then Cancel", async () => {
    const r = await mount(st("absent"));
    h.emit(st("installing", { phase: "model", done: 600e6, total: 1.2 * GB }));
    expect(q(r, "#ai-progress").hidden).toBe(false);
    expect(q(r, "#ai-progress").getAttribute("aria-valuenow")).toBe("50");
    expect(q(r, "#ai-meta").textContent).toBe("Downloading the AI model… 600 MB of 1.2 GB");
    const [cancel] = buttons(r, "#ai-actions");
    expect(cancel.textContent).toBe("Cancel");
    h.emit(st("installing", { phase: "model", done: 700e6, total: 1.2 * GB }));
    expect(buttons(r, "#ai-actions")[0]).toBe(cancel); // the same node: a click mid-progress still lands
    cancel.click();
    await tick();
    expect(h.calls).toEqual(["cancel"]);
  });

  it("a failed download shows the error and Try again", async () => {
    const r = await mount(st("absent", { error: "The download did not match its checksum and was discarded. Try again." }));
    expect(q(r, "#ai-error").textContent).toContain("checksum");
    expect(buttons(r, "#ai-actions")[0].textContent).toBe("Try again");
  });

  it("ready: status, switches save at once, Remove asks first", async () => {
    const r = await mount(st("ready"));
    expect(q(r, "#ai-setup").hidden).toBe(true);
    expect(q(r, "#ai-status-text").textContent).toBe("Ready · Qwen2.5 1.5B Instruct · 1.2 GB on disk");
    const promises = q<HTMLInputElement>(r, "#ai-promises");
    expect(promises.disabled).toBe(false);
    expect(promises.checked).toBe(true);
    promises.checked = false;
    promises.dispatchEvent(new Event("change"));
    await tick();
    expect(h.calls).toEqual(["promises:false"]);

    const removeBtn = buttons(r, "#ai-status-actions")[0];
    removeBtn.focus();
    removeBtn.click(); // Remove
    expect(h.calls).toEqual(["promises:false"]);
    expect(document.activeElement?.textContent).toBe("Keep"); // focus follows the swap
    expect(q(r, "#ai-status-text").textContent).toContain("Remove the AI files (1.2 GB)?");
    const [keep, remove] = buttons(r, "#ai-status-actions");
    expect(keep.textContent).toBe("Keep");
    remove.click();
    await tick();
    expect(h.calls).toEqual(["promises:false", "remove"]);
  });

  it("unsupported: shows the hint and no download", async () => {
    const r = await mount(st("unsupported", { hint: "Local AI is available on Windows (64-bit) only." }));
    expect(q(r, "#ai-hint").textContent).toContain("Windows");
    expect(q(r, "#ai-setup").hidden).toBe(true);
    expect(q(r, "#ai-status").hidden).toBe(true);
  });

  it("an install call that fails shows its error", async () => {
    h.fail = "ai: nothing to install (ready)";
    const r = await mount(st("absent"));
    buttons(r, "#ai-actions")[0].click();
    await tick();
    await tick();
    expect(q(r, "#ai-error").textContent).toBe("ai: nothing to install (ready)");
  });
});
