import { beforeEach, describe, expect, it, vi } from "vitest";
import type { VoiceControl, VoiceHost } from "./voice";

// Quick notes in the capture box (quick notes design, "Capture box"): a
// note: line saves a note, with the clipboard (or a paste) as its body.
// Same harness as capture-multi.test.ts.
const h = vi.hoisted(() => {
  window.matchMedia = ((q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} })) as never;
  (window as unknown as { ResizeObserver: unknown }).ResizeObserver = class {
    observe(): void {}
    disconnect(): void {}
  };
  return {
    handlers: new Map<string, (data: unknown) => void>(),
    log: [] as string[],
    clip: "",
    clipReads: 0,
  };
});
vi.mock("./api", () => ({
  api: {
    preview: async (input: string) => ({
      kind: /^\s*note:/i.test(input) ? "note" : "todo",
      text: input,
      tags: ["inbox"],
      dueAt: null,
      rrule: "",
      priority: "",
      human: "",
      alerts: null,
      warnings: null,
    }),
    capture: async (input: string) => {
      h.log.push(`capture:${input}`);
      return { id: `id-${input}`, text: input };
    },
    captureNote: async (input: string, body: string) => {
      if (input.replace(/^\s*note:/i, "").trim() === "") throw new Error("empty input");
      h.log.push(`note:${input}|${body}`);
      return { id: "n1", text: input, kind: "note" };
    },
    clipboardText: async () => {
      h.clipReads++;
      return h.clip;
    },
    captureReply: async (input: string) => {
      h.log.push(`reply:${input}`);
      return { id: "r", text: input };
    },
    getSettings: async () => ({ defaultTime: "09:00", workDays: ["monday"] }),
    hideCapture: async () => {},
    openList: async (id: string) => {
      h.log.push(`open:${id}`);
    },
    resizeCapture: async () => {},
    withDue: async (input: string) => input,
    deleteItem: async (id: string) => {
      h.log.push(`delete:${id}`);
    },
    voice: { wakeStatus: async () => ({ state: "off", enabled: false, chime: true }) },
  },
  errorText: (e: unknown) => (e instanceof Error ? e.message : String(e)),
  events: { captureOpen: "capture:open", replyOpen: "reply:open", captureWake: "capture:wake", wakeStatus: "voice:wake-status" },
  on: (name: string, fn: (data: unknown) => void) => {
    h.handlers.set(name, fn);
    return () => {};
  },
}));
vi.mock("./voice", () => ({
  mountVoice: (_root: HTMLElement, _host: VoiceHost): VoiceControl => ({
    toggle() {},
    escape: () => false,
    cancel() {},
    state: () => "idle",
    startSession() {},
    focusGained() {},
    finish: async () => {},
  }),
}));

import { mountCapture } from "./capture";

const settle = () => new Promise((r) => setTimeout(r, 0));
const input = () => document.querySelector<HTMLTextAreaElement>("#cap-input")!;
const body = () => document.querySelector<HTMLElement>("#cap-body")!;
const rows = () => [...document.querySelectorAll(".rv-row .rv-text")].map((n) => n.textContent);
const notes = () => h.log.filter((l) => l.startsWith("note:"));
const key = (k: string, init: KeyboardEventInit = {}) =>
  input().dispatchEvent(new KeyboardEvent("keydown", { key: k, bubbles: true, cancelable: true, ...init }));
const type = (text: string) => {
  input().value = text;
  input().dispatchEvent(new Event("input", { bubbles: true }));
};
function paste(text: string): Event {
  const e = new Event("paste", { bubbles: true, cancelable: true }) as Event & { clipboardData: unknown };
  e.clipboardData = { getData: (t: string) => (t === "text/plain" ? text : "") };
  input().dispatchEvent(e);
  return e;
}

describe("capture box: note: lines", () => {
  beforeEach(() => {
    document.body.innerHTML = "";
    const root = document.createElement("div");
    document.body.append(root);
    h.log = [];
    h.clip = "";
    h.clipReads = 0;
    mountCapture(root);
  });

  it("shows the Note chip in place of the kind", async () => {
    type("note: x");
    await vi.waitFor(() => expect(document.querySelector(".cap-preview .chip-note")?.textContent).toBe("Note"));
    expect(document.querySelector(".cap-preview .cap-kind")).toBeNull();
  });

  it("saves with the clipboard as its body", async () => {
    h.clip = "docker ps";
    type("note: x #pmx");
    await vi.waitFor(() => expect(body().hidden).toBe(false));
    expect(body().textContent).toContain("docker ps");
    expect(body().textContent).toContain("Clipboard → body · Alt+V to drop");
    key("Enter");
    await vi.waitFor(() => expect(notes()).toEqual(["note:note: x #pmx|```\ndocker ps\n```"]));
    expect(h.log.some((l) => l.startsWith("capture:"))).toBe(false);
  });

  it("reads the clipboard once per entry into note mode", async () => {
    h.clip = "docker ps";
    type("note: x");
    type("note: xy");
    type("note: xyz");
    await vi.waitFor(() => expect(body().hidden).toBe(false));
    expect(h.clipReads).toBe(1);
    type("plain task");
    await settle();
    expect(body().hidden).toBe(true);
    type("note: again");
    await vi.waitFor(() => expect(h.clipReads).toBe(2));
  });

  it("Alt+V drops the body, and again brings it back", async () => {
    h.clip = "docker ps";
    type("note: x");
    await vi.waitFor(() => expect(body().hidden).toBe(false));
    key("v", { altKey: true, code: "KeyV" });
    key("Enter");
    await vi.waitFor(() => expect(notes()).toEqual(["note:note: x|"]));
  });

  it("Alt+V twice keeps the body", async () => {
    h.clip = "docker ps";
    type("note: x");
    await vi.waitFor(() => expect(body().hidden).toBe(false));
    key("v", { altKey: true, code: "KeyV" });
    key("v", { altKey: true, code: "KeyV" });
    key("Enter");
    await vi.waitFor(() => expect(notes()).toEqual(["note:note: x|```\ndocker ps\n```"]));
  });

  it("a paste after the title goes to the body", async () => {
    h.clip = "old clip";
    type("note: restart worker");
    await vi.waitFor(() => expect(body().hidden).toBe(false));
    const e = paste("sudo systemctl restart w");
    expect(e.defaultPrevented).toBe(true);
    expect(input().value).toBe("note: restart worker");
    expect(body().textContent).toContain("sudo systemctl restart w");
    key("Enter");
    await vi.waitFor(() => expect(notes()).toEqual(["note:note: restart worker|```\nsudo systemctl restart w\n```"]));
  });

  it("with an empty title a one-line paste fills the input", () => {
    type("note: ");
    expect(paste("restart worker").defaultPrevented).toBe(false);
  });

  it("with an empty title a multi-line paste makes the title and body", async () => {
    type("note: ");
    const e = paste("restart worker\n\nsudo systemctl restart w\njournalctl -u w");
    expect(e.defaultPrevented).toBe(true);
    expect(input().value).toBe("note: restart worker");
    expect(rows()).toEqual([]);
    await settle();
    expect(body().hidden).toBe(false);
    key("Enter");
    await vi.waitFor(() =>
      expect(notes()).toEqual(["note:note: restart worker|```\nsudo systemctl restart w\njournalctl -u w\n```"]),
    );
    expect(h.log.some((l) => l.startsWith("capture:"))).toBe(false);
  });

  it("a pasted note: block in an empty box makes one note", async () => {
    const e = paste("note: t\nline1\nline2");
    expect(e.defaultPrevented).toBe(true);
    expect(input().value).toBe("note: t");
    expect(rows()).toEqual([]);
    await settle();
    expect(body().hidden).toBe(false);
    key("Enter");
    await vi.waitFor(() => expect(notes()).toEqual(["note:note: t|```\nline1\nline2\n```"]));
    expect(h.log.some((l) => l.startsWith("capture:"))).toBe(false);
  });

  it("staged rows save first, then the note, with one Undo", async () => {
    type("one");
    key("Enter", { shiftKey: true });
    type("note: n");
    key("Enter");
    await vi.waitFor(() => expect(document.querySelector("#cap-note")!.hasAttribute("hidden")).toBe(false));
    expect(h.log).toEqual(["capture:one", "note:note: n|"]);
    expect(document.querySelector("#cap-note-text")!.textContent).toBe("Saved 1 task and a note");
    (document.querySelector("#cap-note-undo") as HTMLButtonElement).click();
    await vi.waitFor(() => expect(h.log.filter((l) => l.startsWith("delete:"))).toEqual(["delete:id-one", "delete:n1"]));
  });

  it("an empty note title asks for text and saves nothing", async () => {
    type("note:  ");
    key("Enter");
    await settle();
    const err = document.querySelector<HTMLElement>("#cap-error")!;
    expect(err.hidden).toBe(false);
    expect(err.textContent).toBe("Add some text to save");
    expect(h.log).toEqual([]);
  });

  it("Ctrl+Enter opens the list on the note", async () => {
    type("note: x");
    key("Enter", { ctrlKey: true });
    await vi.waitFor(() => expect(h.log).toContain("open:note:n1"));
  });

  it.each([
    ["empty", ""],
    ["too long", "a".repeat(25000)],
  ])("a clipboard that is %s shows no preview", async (_name, clip) => {
    h.clip = clip;
    type("note: x");
    await vi.waitFor(() => expect(h.clipReads).toBe(1));
    await settle();
    expect(body().hidden).toBe(true);
    key("Enter");
    await vi.waitFor(() => expect(notes()).toEqual(["note:note: x|"]));
  });

  it("reply mode never enters note mode", async () => {
    h.clip = "docker ps";
    h.handlers.get("reply:open")!({ line: "note: x", owedTo: "Priya", source: "Teams", quote: "", keepText: false });
    await settle();
    type("note: x");
    await settle();
    expect(h.clipReads).toBe(0);
    expect(body().hidden).toBe(true);
  });
});
