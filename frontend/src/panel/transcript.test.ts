import { beforeEach, describe, expect, it, vi } from "vitest";

vi.hoisted(() => {
  window.matchMedia = ((q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} })) as never;
});

const liveHandler = vi.hoisted(() => ({ fn: null as ((d: unknown) => void) | null }));

const api = vi.hoisted(() => ({
  meeting: {
    liveTranscript: vi.fn(async (_s: string) => [{ at: "2026-12-01T18:23:10Z", who: "Others", text: "Shall we start?" }]),
    transcript: vi.fn(async (_id: string) => "# Meeting: Teams call (Tue 1 Dec, 11:30)\n\n[11:30] Others: Can you send the deck?\n\n[11:32] Me: I'll send the deck by Friday.\n") },
}));

vi.mock("../api", () => ({
  api,
  events: { meetingLive: "meeting:live" },
  on: (_n: string, fn: (d: unknown) => void) => {
    liveHandler.fn = fn;
    return () => {};
  },
  errorText: (e: unknown) => (e instanceof Error ? e.message : String(e)),
}));

import { filterLines, mountTranscript, parseTranscript, transcriptOf } from "./transcript";
import type { Attachment } from "../api";

const tick = () => new Promise((r) => window.setTimeout(r, 0));

describe("transcript helpers", () => {
  it("parses script lines and skips the title", () => {
    const lines = parseTranscript("# Title\r\n\r\n[11:30] Others: Hi.\n\n[9:05] Me: Hello: all.\n");
    expect(lines).toEqual([
      { time: "11:30", who: "Others", text: "Hi." },
      { time: "9:05", who: "Me", text: "Hello: all." },
    ]);
  });

  it("filters on every word, speaker included", () => {
    const lines = parseTranscript("[1:00] Me: send the deck\n[1:01] Others: the deck is late\n");
    expect(filterLines(lines, "deck").length).toBe(2);
    expect(filterLines(lines, "me DECK").map((l) => l.who)).toEqual(["Me"]);
    expect(filterLines(lines, "  ").length).toBe(2);
  });

  it("finds the newest Markdown attachment", () => {
    const a = (id: string, mime: string) => ({ id, mime, deleted: false }) as Attachment;
    expect(transcriptOf([a("I", "image/webp")])).toBeNull();
    expect(transcriptOf([a("T1", "text/markdown"), a("I", "image/webp"), a("T2", "text/markdown")])!.id).toBe("T2");
  });
});

describe("transcript section", () => {
  beforeEach(() => vi.clearAllMocks());

  it("is hidden without a transcript and loads when opened", async () => {
    const t = mountTranscript();
    document.body.replaceChildren(t.root);
    t.show(null);
    expect(t.root.hidden).toBe(true);
    t.show("ATT");
    expect(t.root.hidden).toBe(false);
    expect(api.meeting.transcript).not.toHaveBeenCalled();
    t.open("ATT");
    await tick();
    expect(api.meeting.transcript).toHaveBeenCalledWith("ATT");
    const items = Array.from(t.root.querySelectorAll(".panel-transcript-line"));
    expect(items.map((li) => li.textContent)).toEqual(["11:30OthersCan you send the deck?", "11:32MeI'll send the deck by Friday."]);
    expect(t.root.querySelector(".panel-transcript-count")!.textContent).toBe("2 lines");
  });

  it("search filters and highlights; Copy copies the whole file", async () => {
    const writeText = vi.fn(async () => {});
    Object.assign(navigator, { clipboard: { writeText } });
    const t = mountTranscript();
    document.body.replaceChildren(t.root);
    t.open("ATT");
    await tick();
    const search = t.root.querySelector<HTMLInputElement>(".panel-transcript-search")!;
    search.value = "friday";
    search.dispatchEvent(new Event("input"));
    const items = t.root.querySelectorAll(".panel-transcript-line");
    expect(items.length).toBe(1);
    expect(items[0].querySelector("mark")!.textContent).toBe("Friday");
    expect(t.root.querySelector(".panel-transcript-note")!.textContent).toBe("1 of 2 lines");
    t.root.querySelector<HTMLButtonElement>(".panel-transcript-tools button")!.click();
    await tick();
    expect(writeText).toHaveBeenCalledWith(expect.stringContaining("[11:32] Me: I'll send the deck by Friday."));
  });
});

describe("transcript section errors", () => {
  it("Copy after a failed load keeps the message and copies nothing", async () => {
    const writeText = vi.fn(async () => {});
    Object.assign(navigator, { clipboard: { writeText } });
    api.meeting.transcript.mockRejectedValueOnce(new Error("this transcript is kept on the computer that recorded the meeting"));
    const t = mountTranscript();
    document.body.replaceChildren(t.root);
    t.show("ELSEWHERE");
    t.root.querySelector<HTMLButtonElement>(".panel-transcript-tools button")!.click();
    await tick();
    await tick();
    expect(writeText).not.toHaveBeenCalled();
    expect(t.root.querySelector(".panel-transcript-note")!.textContent).toContain("kept on the computer");
  });
});

describe("live transcript", () => {
  it("opens by itself, adds lines as they come, and follows the newest", async () => {
    const t = mountTranscript();
    document.body.replaceChildren(t.root);
    const list = t.root.querySelector<HTMLElement>(".panel-transcript-lines")!;
    t.showLive("S1", true);
    await tick();
    expect((t.root as HTMLDetailsElement).open).toBe(true);
    expect(t.root.querySelector<HTMLElement>(".panel-transcript-live")!.hidden).toBe(false);
    expect(t.root.querySelectorAll(".panel-transcript-line").length).toBe(1);
    expect(t.root.querySelector(".panel-transcript-note")!.textContent).toContain("updates as people speak");
    // Pretend the list overflows and the reader is at the end: a new line keeps the end in view.
    Object.defineProperty(list, "scrollHeight", { configurable: true, get: () => 500 });
    Object.defineProperty(list, "clientHeight", { configurable: true, get: () => 100 });
    list.scrollTop = 400;
    liveHandler.fn!({ session: "S1", line: { at: "2026-12-01T18:23:20Z", who: "Me", text: "Yes, let's." } });
    liveHandler.fn!({ session: "OTHER", line: { at: "2026-12-01T18:23:30Z", who: "Me", text: "not this meeting" } });
    const lines = Array.from(t.root.querySelectorAll(".panel-transcript-line")).map((li) => li.querySelector(".panel-transcript-text")!.textContent);
    expect(lines).toEqual(["Shall we start?", "Yes, let's."]);
    expect(list.scrollTop).toBe(500);
    // Scrolled up to read: a new line leaves the reader where they are.
    list.scrollTop = 100;
    liveHandler.fn!({ session: "S1", line: { at: "2026-12-01T18:23:40Z", who: "Others", text: "Great." } });
    expect(list.scrollTop).toBe(100);
    // The call ends: no "● Live" badge, the preview note.
    t.showLive("S1", false);
    expect(t.root.querySelector<HTMLElement>(".panel-transcript-live")!.hidden).toBe(true);
    expect(t.root.querySelector(".panel-transcript-note")!.textContent).toContain("full transcript is on its way");
  });
});

describe("live transcript order and handover", () => {
  it("orders by time, not by Go's trimmed timestamps, and stays open when the file arrives", async () => {
    const t = mountTranscript();
    document.body.replaceChildren(t.root);
    t.showLive("S2", true);
    await tick();
    // As text "…:11Z" sorts after "…:11.1Z" ("Z" > "."), though it is earlier.
    liveHandler.fn!({ session: "S2", line: { at: "2026-12-01T18:23:11.1Z", who: "Me", text: "second" } });
    liveHandler.fn!({ session: "S2", line: { at: "2026-12-01T18:23:11Z", who: "Others", text: "first" } });
    const texts = () => Array.from(t.root.querySelectorAll(".panel-transcript-text")).map((e) => e.textContent);
    expect(texts()).toEqual(["Shall we start?", "first", "second"]);
    // The call ends and the file is attached while the user reads: still open.
    t.show("ATT");
    await tick();
    expect((t.root as HTMLDetailsElement).open).toBe(true);
    expect(api.meeting.transcript).toHaveBeenCalledWith("ATT");
  });
});
