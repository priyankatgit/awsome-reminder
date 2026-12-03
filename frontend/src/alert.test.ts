import { beforeEach, describe, expect, it, vi } from "vitest";
import type { AlertCard, Prep, Wrap } from "./api";

const h = vi.hoisted(() => {
  window.matchMedia = ((q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} })) as never;
  (window as unknown as { ResizeObserver: unknown }).ResizeObserver = class {
    observe(): void {}
    disconnect(): void {}
  };
  return { queue: [] as unknown[], show: (_q: unknown) => {} };
});

const api = vi.hoisted(() => ({
  pendingAlerts: async () => h.queue,
  done: vi.fn(async (_id: string) => {}),
  snooze: vi.fn(async (_id: string, _preset: string) => {}),
  snoozeReplies: vi.fn(async () => {}),
  moveToTomorrow: vi.fn(async (ids: string[]) => ids.map((id) => ({ id }))),
  restoreTimes: vi.fn(async (_ts: unknown[]) => {}),
  openList: vi.fn(async (_id: string) => {}),
  openMyDay: vi.fn(async () => {}),
  dismissAlert: vi.fn(async (_key: string) => {}),
  dismissAlerts: vi.fn(async () => {}),
  resizeAlerts: vi.fn(async () => {}),
  getSettings: async () => ({}),
  openURL: vi.fn(async (_url: string) => {}),
  chaseTomorrow: vi.fn(async (_id: string) => {}),
  mail: { openInOutlook: vi.fn(async (_id: string) => {}) },
  calendar: { openMeeting: vi.fn(async (_id: string) => {}) },
  meeting: {
    answer: vi.fn(async (_session: string, _answer: string) => {}),
    stop: vi.fn(async () => {}),
  },
}));

vi.mock("./api", () => ({
  api,
  errorText: (e: unknown) => (e instanceof Error ? e.message : String(e)),
  events: { alertsShow: "alerts:show" },
  on: (name: string, cb: (q: unknown) => void) => {
    if (name === "alerts:show") h.show = cb;
    return () => {};
  },
}));

import { mountAlert, peopleLine, whenLabel, wrapLines } from "./alert";
import { icons } from "./icons";

const HOUR = 3_600_000;

function card(p: Partial<AlertCard>): AlertCard {
  return {
    joinUrl: "",
    location: "",
    entryId: "",
    wrap: null,
    key: "k",
    itemId: "i",
    text: "a card",
    dueAt: new Date().toISOString(),
    lead: 0,
    missed: false,
    tags: [],
    recurring: false,
    snoozed: false,
    kind: "",
    person: "",
    source: "",
    waitingSince: "0001-01-01T00:00:00Z",
    people: [],
    ...p,
  };
}

const tick = () => new Promise((r) => window.setTimeout(r, 0));

async function mount(queue: AlertCard[]): Promise<HTMLElement> {
  h.queue = queue;
  document.body.innerHTML = '<div id="app"></div>';
  const root = document.querySelector<HTMLElement>("#app")!;
  mountAlert(root);
  await tick();
  return root;
}

const buttons = (node: Element) => Array.from(node.querySelectorAll<HTMLButtonElement>(".alert-actions button"));

describe("nudge card", () => {
  beforeEach(() => vi.clearAllMocks());

  it("reads waiting <age> · <person>", () => {
    const now = new Date();
    const c = card({ kind: "nudge", person: "Priya", waitingSince: new Date(now.getTime() - 2 * HOUR).toISOString() });
    expect(whenLabel(c, now).text).toBe("waiting 2 h · Priya");
    expect(whenLabel({ ...c, person: "" }, now).text).toBe("waiting 2 h · Someone");
  });

  it("offers Replied, which completes the item", async () => {
    const root = await mount([card({ key: "n1", itemId: "r1", text: "Reply to Priya", kind: "nudge", person: "Priya", waitingSince: new Date(Date.now() - 2 * HOUR).toISOString() })]);
    const node = root.querySelector<HTMLElement>(".alert-card")!;
    expect(node.querySelector(".alert-when")!.textContent).toBe("waiting 2 h · Priya");
    const [primary] = buttons(node);
    expect(primary.textContent).toBe("Replied");
    primary.click();
    await tick();
    expect(api.done).toHaveBeenCalledWith("r1");
  });
});

describe("nudge card snooze", () => {
  beforeEach(() => vi.clearAllMocks());

  it("a snoozed reply comes back as a nudge card, never 'was due'", async () => {
    const now = new Date();
    // An undated reply's snooze card: dueAt is the snooze end, an hour ago.
    const c = card({
      key: "r1|snooze|1",
      itemId: "r1",
      text: "Reply to Priya",
      kind: "nudge",
      snoozed: true,
      dueAt: new Date(now.getTime() - HOUR).toISOString(),
      person: "Priya",
      waitingSince: new Date(now.getTime() - 3 * HOUR).toISOString(),
    });
    expect(whenLabel(c, now)).toEqual({ text: "waiting 3 h · Priya", state: "nudge" });
    const root = await mount([c]);
    const node = root.querySelector<HTMLElement>(".alert-card")!;
    expect(node.dataset.kind).toBe("nudge");
    expect(node.querySelector(".alert-when")!.textContent).toBe("waiting 3 h · Priya");
    expect(node.textContent).not.toContain("was due");
    expect(buttons(node)[0].textContent).toBe("Replied");
  });

  it("Priya's 2 h nudge: Snooze, then 1 hour, snoozes the reply", async () => {
    const root = await mount([card({ key: "n1", itemId: "r1", text: "Reply to Priya", kind: "nudge", person: "Priya", waitingSince: new Date(Date.now() - 2 * HOUR).toISOString() })]);
    const node = root.querySelector<HTMLElement>(".alert-card")!;
    buttons(node).find((b) => b.textContent === "Snooze")!.click();
    const hour = Array.from(node.querySelectorAll<HTMLButtonElement>(".alert-snooze button")).find((b) => b.textContent === "1 hour")!;
    hour.click();
    await tick();
    expect(api.snooze).toHaveBeenCalledWith("r1", "1h");
    expect(node.querySelector<HTMLElement>(".alert-error")!.hidden).toBe(true);
  });
});

describe("sweep card", () => {
  beforeEach(() => vi.clearAllMocks());
  const sweep = (people: string[]) => card({ key: "sweep|2026-12-02", itemId: "", text: "", kind: "sweep", people });

  it("lists who is still waiting", async () => {
    const root = await mount([sweep(["Priya", "Sam", "Ops channel"])]);
    expect(root.querySelector(".alert-text")!.textContent).toBe("3 people are still waiting on you — Priya, Sam, Ops channel");
    const one = await mount([sweep(["Priya"])]);
    expect(one.querySelector(".alert-text")!.textContent).toBe("1 person is still waiting on you — Priya");
    expect(buttons(one.querySelector(".alert-card")!).map((b) => b.textContent)).toEqual(["Open list"]);
  });

  it("Open list opens the list unfocused and dismisses the card", async () => {
    const root = await mount([sweep(["Priya"])]);
    const open = buttons(root.querySelector(".alert-card")!).find((b) => b.textContent === "Open list")!;
    open.click();
    await tick();
    await tick();
    expect(api.openList).toHaveBeenCalledWith("");
    expect(api.dismissAlert).toHaveBeenCalledWith("sweep|2026-12-02");
    expect(root.querySelector(".alert-card")).toBeNull();
  });
});

describe("wrap card", () => {
  beforeEach(() => vi.clearAllMocks());
  const wrap = (p: Partial<Wrap> = {}): Wrap => ({
    done: 6,
    left: [
      { id: "a", text: "Send invoice" },
      { id: "b", text: "Book flights" },
    ],
    leftMore: 0,
    people: null,
    tomorrow: "",
    nextDay: "0001-01-01T00:00:00Z",
    nextDue: 0,
    leftIds: ["a", "b"],
    ...p,
  });
  const wrapCard = (w: Wrap) => card({ key: "sweep|2026-12-03", itemId: "", text: "", kind: "sweep", wrap: w });

  it("wrapLines lists done, leftovers, more, people and tomorrow", () => {
    expect(wrapLines(wrap({ leftMore: 2, people: ["Priya", "Sam"], tomorrow: "Tomorrow: 3 tasks due" }))).toEqual([
      "Done today: 6",
      "Send invoice",
      "Book flights",
      "+2 more",
      "Still waiting on you: Priya, Sam",
      "Tomorrow: 3 tasks due",
    ]);
    expect(wrapLines(wrap({ left: null }))).toEqual(["Done today: 6"]);
  });

  it("renders the title, when-line, lines and buttons", async () => {
    const root = await mount([wrapCard(wrap({ people: ["Priya"] }))]);
    const node = root.querySelector<HTMLElement>(".alert-card")!;
    expect(node.querySelector(".alert-text")!.textContent).toBe("Wrap up the day");
    expect(node.querySelector(".alert-when")!.textContent).toBe("end of day");
    expect(Array.from(node.querySelectorAll(".alert-wrap li")).map((li) => li.textContent)).toEqual([
      "Done today: 6",
      "Send invoice",
      "Book flights",
      "Still waiting on you: Priya",
    ]);
    expect(buttons(node).map((b) => b.textContent)).toEqual(["Move to tomorrow", "Open My day", "Open list"]);
  });

  it("has no Move button without leftovers; Open My day is primary", async () => {
    const root = await mount([wrapCard(wrap({ left: [], people: ["Priya"] }))]);
    const bs = buttons(root.querySelector(".alert-card")!);
    expect(bs.map((b) => b.textContent)).toEqual(["Open My day", "Open list"]);
    expect(bs[0].classList.contains("btn-primary")).toBe(true);
  });

  it("clicking a leftover opens it and dismisses the card", async () => {
    const root = await mount([wrapCard(wrap())]);
    root.querySelector<HTMLButtonElement>(".alert-wrap-item")!.click();
    await tick();
    expect(api.openList).toHaveBeenCalledWith("a");
    expect(api.dismissAlert).toHaveBeenCalledWith("sweep|2026-12-03");
  });

  it("Move to tomorrow sends every leftover, not just the listed ones", async () => {
    const ids = ["a", "b", "c", "d", "e", "f", "g"];
    const left = ids.slice(0, 5).map((id) => ({ id, text: id }));
    const root = await mount([wrapCard(wrap({ left, leftMore: 2, leftIds: ids }))]);
    const node = root.querySelector<HTMLElement>(".alert-card")!;
    buttons(node).find((b) => b.textContent === "Move to tomorrow")!.click();
    await tick();
    expect(api.moveToTomorrow).toHaveBeenCalledWith(ids);
  });

  it("Move to tomorrow moves the leftovers and offers Undo", async () => {
    const root = await mount([wrapCard(wrap())]);
    const node = root.querySelector<HTMLElement>(".alert-card")!;
    buttons(node).find((b) => b.textContent === "Move to tomorrow")!.click();
    await tick();
    expect(api.moveToTomorrow).toHaveBeenCalledWith(["a", "b"]);
    expect(node.querySelector(".alert-text")!.textContent).toBe("Moved 2 to tomorrow");
    expect(buttons(node).map((b) => b.textContent)).toEqual(["Undo"]);
    buttons(node)[0].click();
    await tick();
    await tick();
    expect(api.restoreTimes).toHaveBeenCalledWith([{ id: "a" }, { id: "b" }]);
    expect(api.dismissAlert).toHaveBeenCalledWith("sweep|2026-12-03");
  });

  it("dismisses itself 6 s after Move, unless Undo came first", async () => {
    const root = await mount([wrapCard(wrap())]);
    const node = root.querySelector<HTMLElement>(".alert-card")!;
    vi.useFakeTimers();
    try {
      buttons(node).find((b) => b.textContent === "Move to tomorrow")!.click();
      await vi.advanceTimersByTimeAsync(5000);
      expect(api.dismissAlert).not.toHaveBeenCalled();
      await vi.advanceTimersByTimeAsync(1500);
      expect(api.dismissAlert).toHaveBeenCalledWith("sweep|2026-12-03");
    } finally {
      vi.useRealTimers();
    }
  });

  it("a retried Move that succeeds hides the old error", async () => {
    api.moveToTomorrow.mockRejectedValueOnce(new Error("boom"));
    const root = await mount([wrapCard(wrap())]);
    const node = root.querySelector<HTMLElement>(".alert-card")!;
    const move = () => buttons(node).find((b) => b.textContent === "Move to tomorrow")!;
    move().click();
    await tick();
    expect(node.querySelector<HTMLElement>(".alert-error")!.hidden).toBe(false);
    move().click();
    await tick();
    expect(node.querySelector<HTMLElement>(".alert-error")!.hidden).toBe(true);
    expect(node.querySelector(".alert-text")!.textContent).toBe("Moved 2 to tomorrow");
  });

  it("says so, with no Undo, when nothing was moved, then dismisses", async () => {
    api.moveToTomorrow.mockResolvedValueOnce([]);
    const root = await mount([wrapCard(wrap())]);
    const node = root.querySelector<HTMLElement>(".alert-card")!;
    vi.useFakeTimers();
    try {
      buttons(node).find((b) => b.textContent === "Move to tomorrow")!.click();
      await vi.advanceTimersByTimeAsync(10);
      expect(node.querySelector(".alert-text")!.textContent).toBe("Nothing left to move");
      expect(buttons(node)).toEqual([]);
      await vi.advanceTimersByTimeAsync(6500);
      expect(api.dismissAlert).toHaveBeenCalledWith("sweep|2026-12-03");
    } finally {
      vi.useRealTimers();
    }
  });

  it("auto-dismisses even when the card sits in the overflow", async () => {
    const more = (n: number) => card({ key: `x${n}`, itemId: `x${n}` });
    const root = await mount([wrapCard(wrap())]);
    const node = root.querySelector<HTMLElement>(".alert-card")!;
    vi.useFakeTimers();
    try {
      buttons(node).find((b) => b.textContent === "Move to tomorrow")!.click();
      await vi.advanceTimersByTimeAsync(10);
      h.show([wrapCard(wrap()), more(1), more(2), more(3)]); // newer cards push the wrap into "+N more"
      await vi.advanceTimersByTimeAsync(7000);
      expect(api.dismissAlert).toHaveBeenCalledWith("sweep|2026-12-03");
    } finally {
      vi.useRealTimers();
    }
  });
});

describe("client email summary card", () => {
  beforeEach(() => vi.clearAllMocks());
  const summary = () => card({ key: "mail|1", itemId: "", text: "5 client emails are waiting on you", kind: "mail" });

  it("says how many and offers only Open list", async () => {
    const root = await mount([summary()]);
    expect(root.querySelector(".alert-text")!.textContent).toBe("5 client emails are waiting on you");
    expect(root.querySelector(".alert-when")!.textContent).toBe("from Outlook");
    expect(buttons(root.querySelector(".alert-card")!).map((b) => b.textContent)).toEqual(["Open list"]);
  });

  it("Open list opens the list and dismisses the card", async () => {
    const root = await mount([summary()]);
    buttons(root.querySelector(".alert-card")!).find((b) => b.textContent === "Open list")!.click();
    await tick();
    await tick();
    expect(api.openList).toHaveBeenCalledWith("");
    expect(api.dismissAlert).toHaveBeenCalledWith("mail|1");
    expect(api.done).not.toHaveBeenCalled();
  });
});

describe("morning brief card", () => {
  beforeEach(() => vi.clearAllMocks());

  it("reads your day, with today's counts as the body", () => {
    const c = card({ key: "brief|2026-11-30", itemId: "", kind: "brief", text: "Your day: 3 due, 2 waiting" });
    expect(whenLabel(c, new Date())).toEqual({ text: "your day", state: "brief" });
  });

  it("shows a summary that replaces the counts while the card is up", async () => {
    const counts = card({ key: "brief|2026-11-30", itemId: "", kind: "brief", text: "Your day: 3 due, 2 waiting" });
    const root = await mount([counts]);
    const node = root.querySelector<HTMLElement>(".alert-card")!;
    h.show([{ ...counts, text: "You have three tasks due and two people waiting." }]);
    await tick();
    expect(root.querySelector(".alert-card")).toBe(node); // the same card, not a new one
    const text = node.querySelector<HTMLElement>(".alert-text")!;
    expect(text.textContent).toBe("You have three tasks due and two people waiting.");
    expect(text.title).toBe("You have three tasks due and two people waiting.");
    expect(node.querySelector(".alert-close")!.getAttribute("aria-label")).toBe("Dismiss: You have three tasks due and two people waiting.");
  });

  it("offers only Open My day, which opens it and dismisses the card", async () => {
    const root = await mount([card({ key: "brief|2026-11-30", itemId: "", kind: "brief", text: "Your day: 3 due, 2 waiting" })]);
    const node = root.querySelector<HTMLElement>(".alert-card")!;
    expect(node.querySelector(".alert-text")!.textContent).toBe("Your day: 3 due, 2 waiting");
    expect(node.querySelector(".alert-text")!.classList.contains("alert-text-brief")).toBe(true); // room for an AI summary
    expect(node.querySelector(".alert-snooze")).toBeNull();
    const bs = buttons(node);
    expect(bs.map((b) => b.textContent)).toEqual(["Open My day"]);
    bs[0].click();
    await tick();
    expect(api.openMyDay).toHaveBeenCalled();
    expect(api.dismissAlert).toHaveBeenCalledWith("brief|2026-11-30");
    expect(api.done).not.toHaveBeenCalled();
  });
});

describe("meeting heads-up card", () => {
  beforeEach(() => vi.clearAllMocks());
  const meeting = (extra: Partial<AlertCard> = {}) =>
    card({
      key: "meet|abc|1", itemId: "", kind: "heads-up", text: "Sprint review",
      dueAt: new Date(Date.now() + 5 * 60_000).toISOString(), location: "Room 4",
      joinUrl: "https://teams.microsoft.com/l/meetup-join/x", entryId: "EID1", ...extra,
    });

  it("says when and where, and offers Join and Open in Outlook", async () => {
    const root = await mount([meeting()]);
    expect(root.querySelector(".alert-when")!.textContent).toMatch(/^starts in 5 min · Room 4$/);
    expect(buttons(root.querySelector(".alert-card")!).map((b) => b.textContent)).toEqual(["Join", "Open in Outlook"]);
    expect(root.querySelector(".alert-snooze")).toBeNull();
  });

  it("Join opens the link and dismisses the card", async () => {
    const root = await mount([meeting()]);
    buttons(root.querySelector(".alert-card")!).find((b) => b.textContent === "Join")!.click();
    await tick();
    expect(api.openURL).toHaveBeenCalledWith("https://teams.microsoft.com/l/meetup-join/x");
    expect(api.dismissAlert).toHaveBeenCalledWith("meet|abc|1");
  });

  it("without a link it offers only Open in Outlook", async () => {
    const root = await mount([meeting({ joinUrl: "", location: "" })]);
    expect(buttons(root.querySelector(".alert-card")!).map((b) => b.textContent)).toEqual(["Open in Outlook"]);
    expect(root.querySelector(".alert-when")!.textContent).toBe("starts in 5 min");
  });

  // Names are made up.
  const prep = (extra: Partial<Prep> = {}): Prep => ({
    people: ["Priya", "Sam"],
    more: 0,
    agenda: ["Review Q3 numbers", "Agree the January rollout plan"],
    open: [
      { id: "ID1", text: "Promised Priya: send the revised SOW", kind: "promise" },
      { id: "ID2", text: "Waiting on Sam: confirm the go-live date", kind: "waiting" },
    ],
    ...extra,
  });

  it("peopleLine names up to the first names, then +N", () => {
    expect(peopleLine(prep({ people: ["Priya", "Sam", "Ana"], more: 2 }))).toBe("With Priya, Sam, Ana +2");
    expect(peopleLine(prep({ people: ["Priya"], more: 0 }))).toBe("With Priya");
    expect(peopleLine(prep({ people: [], more: 0 }))).toBe("");
    expect(peopleLine(prep({ people: null, more: 0 }))).toBe("");
  });

  it("shows who is coming, the agenda and what is open with them, under the subject", async () => {
    const root = await mount([meeting({ prep: prep() })]);
    const node = root.querySelector<HTMLElement>(".alert-card")!;
    const block = node.querySelector<HTMLElement>(".alert-prep")!;
    expect(node.querySelector(".alert-text")!.nextElementSibling).toBe(block);
    expect(block.querySelector(".alert-prep-people")!.textContent).toBe("With Priya, Sam");
    const agenda = Array.from(block.querySelectorAll(".alert-prep-agenda li"));
    expect(agenda.map((li) => li.textContent)).toEqual(["Review Q3 numbers", "Agree the January rollout plan"]);
    expect(block.querySelector(".alert-prep-label")!.textContent).toBe("Open with them");
    const rows = Array.from(block.querySelectorAll<HTMLButtonElement>("button.alert-prep-row"));
    expect(rows).toHaveLength(2);
    rows.forEach((r) => {
      expect(r.type).toBe("button");
      expect(r.querySelector("svg")).not.toBeNull();
    });
    expect(rows.map((r) => r.textContent)).toEqual(["Promised Priya: send the revised SOW", "Waiting on Sam: confirm the go-live date"]);
    expect(rows[0].title).toBe("Promised Priya: send the revised SOW");
    expect(rows[1].getAttribute("aria-label")).toBe("Open: Waiting on Sam: confirm the go-live date");
    // The actions stay the meeting's own.
    expect(buttons(node).map((b) => b.textContent)).toEqual(["Join", "Open in Outlook"]);
  });

  it("a row opens that item in the list and dismisses the card", async () => {
    const root = await mount([meeting({ prep: prep() })]);
    root.querySelector<HTMLButtonElement>(".alert-prep-row")!.click();
    await tick();
    await tick();
    expect(api.openList).toHaveBeenCalledWith("ID1");
    expect(api.dismissAlert).toHaveBeenCalledWith("meet|abc|1");
    expect(api.done).not.toHaveBeenCalled();
  });

  it("without a prep, or with an empty one, the card is the plain heads-up", async () => {
    let root = await mount([meeting()]);
    expect(root.querySelector(".alert-prep")).toBeNull();
    root = await mount([meeting({ prep: null })]);
    expect(root.querySelector(".alert-prep")).toBeNull();
    root = await mount([meeting({ prep: { people: [], more: 0, agenda: [], open: [] } })]);
    expect(root.querySelector(".alert-prep")).toBeNull();
  });

  it("leaves out the parts that are empty", async () => {
    const root = await mount([meeting({ prep: prep({ people: null, agenda: [] }) })]);
    const block = root.querySelector<HTMLElement>(".alert-prep")!;
    expect(block.querySelector(".alert-prep-people")).toBeNull();
    expect(block.querySelector(".alert-prep-agenda")).toBeNull();
    expect(block.querySelectorAll(".alert-prep-row")).toHaveLength(2);
    const noOpen = await mount([meeting({ prep: prep({ open: null }) })]);
    expect(noOpen.querySelector(".alert-prep-label")).toBeNull();
    expect(noOpen.querySelectorAll(".alert-prep-agenda li")).toHaveLength(2);
  });

  it("a prep on another kind of card is ignored", async () => {
    const root = await mount([card({ key: "r1", prep: prep() })]);
    expect(root.querySelector(".alert-prep")).toBeNull();
  });
});

describe("meeting cards", () => {
  beforeEach(() => vi.clearAllMocks());

  const ask = () => card({ key: "meeting-ask:S1", itemId: "", kind: "meeting-ask", meeting: "S1", text: "Teams call" });

  it("asks once with Transcribe, Not this one and Always for Teams", async () => {
    const root = await mount([ask()]);
    const node = root.querySelector<HTMLElement>(".alert-card")!;
    expect(node.querySelector(".alert-text")!.textContent).toBe("Transcribe this meeting? · Teams call");
    expect(node.textContent).toContain("Let the others know");
    expect(buttons(node).map((b) => b.textContent)).toEqual(["Transcribe", "Not this one", "Always for Teams"]);
    buttons(node)[0].click();
    await tick();
    expect(api.meeting.answer).toHaveBeenCalledWith("S1", "transcribe");
  });

  it("Always for Teams and the close button answer the card", async () => {
    let root = await mount([ask()]);
    buttons(root.querySelector(".alert-card")!)[2].click();
    await tick();
    expect(api.meeting.answer).toHaveBeenCalledWith("S1", "always");
    root = await mount([ask()]);
    root.querySelector<HTMLButtonElement>(".alert-close")!.click();
    await tick();
    expect(api.meeting.answer).toHaveBeenCalledWith("S1", "skip");
    expect(api.dismissAlert).not.toHaveBeenCalled();
  });

  it("the live card shows the recording time and stops it", async () => {
    const now = new Date();
    const live = card({ key: "meeting-live:S1", itemId: "", kind: "meeting-live", meeting: "S1", text: "Teams call", dueAt: new Date(now.getTime() - 12 * 60_000).toISOString() });
    expect(whenLabel(live, now)).toEqual({ text: "● recording · 12 min", state: "meeting" });
    const root = await mount([live]);
    const node = root.querySelector<HTMLElement>(".alert-card")!;
    expect(node.querySelector(".alert-text")!.textContent).toBe("Recording · Teams call");
    expect(buttons(node).map((b) => b.textContent)).toEqual(["Stop", "Open"]);
    buttons(node)[0].click();
    await tick();
    expect(api.meeting.stop).toHaveBeenCalled();
    // × only hides the live card.
    const again = await mount([live]);
    again.querySelector<HTMLButtonElement>(".alert-close")!.click();
    await tick();
    expect(api.dismissAlert).toHaveBeenCalledWith("meeting-live:S1");
  });
});

describe("meeting card phases", () => {
  beforeEach(() => vi.clearAllMocks());

  it("says Live transcript once lines come, and Open shows the task's transcript without closing the card", async () => {
    const live = card({ key: "meeting-live:S1", itemId: "", kind: "meeting-live", meeting: "S1", text: "Teams call", phase: "live" });
    const root = await mount([live]);
    const node = root.querySelector<HTMLElement>(".alert-card")!;
    expect(node.querySelector(".alert-text")!.textContent).toBe("Live transcript · Teams call");
    buttons(node)[1].click();
    await tick();
    expect(api.openList).toHaveBeenCalledWith("transcript:S1");
    expect(api.dismissAlert).not.toHaveBeenCalled();
    expect(root.querySelector(".alert-card")).not.toBeNull();
  });

  it("after the call reads Transcribing with its progress", () => {
    const done = card({ key: "meeting-done:S1", itemId: "", kind: "meeting-done", meeting: "S1", text: "Teams call", progress: 40 });
    expect(whenLabel(done, new Date()).text).toBe("transcribing… 40%");
  });
});

describe("chase card", () => {
  beforeEach(() => vi.clearAllMocks());
  const chase = (extra: Partial<AlertCard> = {}) =>
    card({
      key: "c|1|0", itemId: "w1", kind: "chase", text: "Chase Priya: the signed contract",
      waitingSince: new Date(Date.now() - 2 * 24 * HOUR).toISOString(), ...extra,
    });

  it("says what is missing and how long it has been", async () => {
    const root = await mount([chase()]);
    expect(root.querySelector(".alert-text")!.textContent).toBe("Chase Priya: the signed contract");
    expect(root.querySelector(".alert-when")!.textContent).toBe("no reply in 2 days");
    expect(buttons(root.querySelector(".alert-card")!).map((b) => b.textContent)).toEqual(["Open in Outlook", "Got it", "Tomorrow"]);
    expect(root.querySelector(".alert-snooze")).toBeNull();
  });

  it("Open in Outlook shows the email and dismisses the card", async () => {
    const root = await mount([chase()]);
    buttons(root.querySelector(".alert-card")!).find((b) => b.textContent === "Open in Outlook")!.click();
    await tick();
    expect(api.mail.openInOutlook).toHaveBeenCalledWith("w1");
    expect(api.dismissAlert).toHaveBeenCalledWith("c|1|0");
  });

  it("Got it completes the item", async () => {
    const root = await mount([chase()]);
    buttons(root.querySelector(".alert-card")!).find((b) => b.textContent === "Got it")!.click();
    await tick();
    expect(api.done).toHaveBeenCalledWith("w1");
  });

  it("Tomorrow moves the chase to tomorrow", async () => {
    const root = await mount([chase()]);
    buttons(root.querySelector(".alert-card")!).find((b) => b.textContent === "Tomorrow")!.click();
    await tick();
    expect(api.chaseTomorrow).toHaveBeenCalledWith("w1");
  });

  it("the close button only dismisses it", async () => {
    const root = await mount([chase()]);
    root.querySelector<HTMLButtonElement>(".alert-close")!.click();
    await tick();
    expect(api.dismissAlert).toHaveBeenCalledWith("c|1|0");
    expect(api.done).not.toHaveBeenCalled();
  });
});

describe("chase card icons", () => {
  beforeEach(() => vi.clearAllMocks());

  it("Open in Outlook carries the external icon, like Join", async () => {
    const root = await mount([
      card({ key: "c|2|0", itemId: "w2", kind: "chase", text: "Chase Priya: the signed contract", waitingSince: new Date().toISOString() }),
    ]);
    const open = buttons(root.querySelector(".alert-card")!).find((b) => b.textContent === "Open in Outlook")!;
    const icon = open.querySelector("svg");
    expect(icon).not.toBeNull();
    expect(icon!.outerHTML).toBe(new DOMParser().parseFromString(icons.external, "text/html").body.querySelector("svg")!.outerHTML);
  });
});
