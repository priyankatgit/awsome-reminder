import { beforeEach, describe, expect, it, vi } from "vitest";

// Made-up fixtures only.
const h = vi.hoisted(() => {
  window.matchMedia = ((q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} })) as never;
  return { calls: [] as string[], fail: "" };
});

vi.mock("../api", () => ({
  api: {
    mail: {
      openInOutlook: async (id: string) => {
        if (h.fail) throw new Error(h.fail);
        h.calls.push(`open ${id}`);
      },
      setItemProject: async (id: string, tag: string) => void h.calls.push(`project ${id} ${tag}`),
      excludeSender: async (id: string) => void h.calls.push(`exclude ${id}`),
    },
  },
  errorText: (e: unknown) => (e instanceof Error ? e.message : String(e)),
  events: {},
  on: () => () => {},
  mailStatus: (s: unknown) => s,
}));

import { mailActions } from "./mail-actions";
import type { Item } from "../api";

const item = (extra: Partial<Item> = {}): Item =>
  ({
    id: "A", kind: "todo", text: "Reply to Ana Diaz: Question", tags: ["inbox"], status: "open", reply: true, replyOutcome: "",
    mailKey: "<a@client-a.com>", mailFrom: "ana@client-a.com", ...extra,
  }) as Item;

const flush = () => new Promise((r) => setTimeout(r, 0));
const btn = (root: HTMLElement, text: string) =>
  [...root.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent === text)!;

describe("mailActions", () => {
  let closed: string[];
  beforeEach(() => {
    h.calls = [];
    h.fail = "";
    closed = [];
  });
  const make = () => {
    const a = mailActions({ closed: (id) => closed.push(id) });
    document.body.replaceChildren(a.root);
    return a;
  };

  it("is hidden for items that did not come from Outlook", () => {
    const a = make();
    a.fill(item({ mailKey: "" }));
    expect(a.root.hidden).toBe(true);
    a.fill(item());
    expect(a.root.hidden).toBe(false);
  });

  it("opens the email in Outlook and shows a failure", async () => {
    const a = make();
    a.fill(item());
    btn(a.root, "Open in Outlook").click();
    await flush();
    expect(h.calls).toEqual(["open A"]);
    h.fail = "Open Outlook (classic) first";
    btn(a.root, "Open in Outlook").click();
    await flush();
    expect(a.root.querySelector(".field-error")!.textContent).toBe("Open Outlook (classic) first");
  });

  it("sets a project from the inline form", async () => {
    const a = make();
    a.fill(item());
    btn(a.root, "Set project…").click();
    const input = a.root.querySelector<HTMLInputElement>("input")!;
    expect(input.ownerDocument.activeElement).toBe(input);
    expect(a.root.textContent).toContain("Replies from client-a.com get this tag.");
    input.value = "9x";
    btn(a.root, "Save").click();
    await flush();
    expect(h.calls).toEqual([]);
    input.value = "#Alpha";
    input.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter" }));
    await flush();
    expect(h.calls).toEqual(["project A alpha"]);
  });

  it("excludes the sender and closes the panel; only for an open reply", async () => {
    const a = make();
    a.fill(item());
    btn(a.root, "Exclude this sender").click();
    await flush();
    expect(h.calls).toEqual(["exclude A"]);
    expect(closed).toEqual(["A"]);
    a.fill(item({ id: "P", mailKind: "promise" } as Partial<Item>));
    expect(btn(a.root, "Exclude this sender").hidden).toBe(true);
    a.fill(item({ status: "done", replyOutcome: "replied" } as Partial<Item>));
    expect(btn(a.root, "Exclude this sender").hidden).toBe(true);
  });
});
