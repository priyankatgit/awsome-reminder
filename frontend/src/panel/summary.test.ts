import { describe, expect, it, vi } from "vitest";

vi.hoisted(() => {
  window.matchMedia = ((q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} })) as never;
});

import { canSummarize, emailSummary } from "./summary";

const ready = { state: "ready", summaries: true } as never;
const item = (id: string, source = "Outlook") => ({ id, source }) as never;
const tick = () => new Promise((r) => setTimeout(r, 0));

function rig(summarize: (id: string) => Promise<string[]>, status = ready) {
  let emit: (s: unknown) => void = () => {};
  const s = emailSummary(
    {
      status: async () => status,
      summarize,
      onStatus: (cb) => {
        emit = cb as (s: unknown) => void;
        return () => {};
      },
    },
    (e) => (e instanceof Error ? e.message : String(e)),
  );
  document.body.replaceChildren(s.root);
  const btn = () => s.root.querySelector<HTMLButtonElement>("button")!;
  return { s, btn, emit: (x: unknown) => emit(x) };
}

describe("canSummarize", () => {
  it("needs an Outlook item and AI ready with summaries on", () => {
    expect(canSummarize(item("a"), ready)).toBe(true);
    expect(canSummarize(item("a", "Teams"), ready)).toBe(false);
    expect(canSummarize(item("a"), { state: "absent", summaries: true } as never)).toBe(false);
    expect(canSummarize(item("a"), { state: "ready", summaries: false } as never)).toBe(false);
    expect(canSummarize(null, ready)).toBe(false);
  });
});

describe("Summarize this email", () => {
  it("hidden for other items, shown for Outlook ones", async () => {
    const { s } = rig(async () => []);
    await tick();
    s.show(item("a", ""));
    expect(s.root.hidden).toBe(true);
    s.show(item("b"));
    expect(s.root.hidden).toBe(false);
  });

  it("generating, then the bullets; kept per item", async () => {
    let resolve!: (b: string[]) => void;
    const { s, btn } = rig(() => new Promise((r) => (resolve = r)));
    await tick();
    s.show(item("a"));
    expect(btn().textContent).toBe("Summarize this email");
    btn().click();
    expect(btn().textContent).toBe("Summarizing…");
    expect(btn().getAttribute("aria-disabled")).toBe("true");
    expect(s.root.querySelector(".panel-summary-shimmer")).not.toBeNull();
    resolve(["They want the quote.", "You promised it by Friday."]);
    await tick();
    expect([...s.root.querySelectorAll("li")].map((l) => l.textContent)).toEqual(["They want the quote.", "You promised it by Friday."]);
    expect(btn().textContent).toBe("Summarize again");
    s.show(item("b"));
    expect(s.root.querySelectorAll("li").length).toBe(0);
    s.show(item("a"));
    expect(s.root.querySelectorAll("li").length).toBe(2);
  });

  it("shows the error and lets you try again", async () => {
    let n = 0;
    const { s, btn } = rig(async () => {
      if (n++ === 0) throw new Error("the AI engine stopped");
      return ["ok"];
    });
    await tick();
    s.show(item("a"));
    btn().click();
    await tick();
    expect(s.root.querySelector("[role=alert]")!.textContent).toBe("the AI engine stopped");
    btn().click();
    await tick();
    expect(s.root.querySelector("li")!.textContent).toBe("ok");
  });

  it("appears when AI becomes ready", async () => {
    const { s, emit } = rig(async () => [], { state: "absent", summaries: true } as never);
    await tick();
    s.show(item("a"));
    expect(s.root.hidden).toBe(true);
    emit(ready);
    expect(s.root.hidden).toBe(false);
  });
});
