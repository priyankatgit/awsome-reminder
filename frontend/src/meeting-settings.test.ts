import { beforeEach, describe, expect, it, vi } from "vitest";
import type { MeetingConfig, MeetingStatus } from "./api";

const h = vi.hoisted(() => ({
  cfg: { enabled: false, mode: "ask", keepAudio: false, syncTranscripts: false, live: false } as MeetingConfig,
  saved: [] as MeetingConfig[],
  supported: true,
  fail: "",
  listener: null as ((s: MeetingStatus) => void) | null,
  model: null as ((s: unknown) => void) | null,
}));

const api = vi.hoisted(() => ({
  meeting: {
    supported: async () => h.supported,
    config: async () => h.cfg,
    status: async () => status({}),
    setConfig: vi.fn(async (c: MeetingConfig) => {
      if (h.fail) throw new Error(h.fail);
      h.saved.push(c);
    }),
    stop: vi.fn(async () => {}),
    liveModel: async () => ({ state: "absent", download: 148e6, done: 0, total: 0, error: "" }),
  },
}));

vi.mock("./api", () => ({
  api,
  errorText: (e: unknown) => (e instanceof Error ? e.message : String(e)),
  events: { meetingLiveModel: "meeting:live-model" },
  on: (_name: string, fn: (s: unknown) => void) => {
    h.model = fn;
    return () => {};
  },
  onMeetingStatus: (fn: (s: MeetingStatus) => void) => {
    h.listener = fn;
    return () => {};
  },
}));

import { mountMeetingSection, statusText } from "./meeting-settings";

function status(p: Partial<MeetingStatus>): MeetingStatus {
  return {
    supported: true,
    state: "idle",
    session: { id: "", subject: "", start: "" },
    queue: { pending: 0, current: "", progress: 0, paused: "" },
    error: "",
    ...p,
  } as MeetingStatus;
}

const tick = () => new Promise((r) => window.setTimeout(r, 0));

async function mount(): Promise<HTMLElement> {
  document.body.innerHTML = '<section id="s"></section>';
  const host = document.querySelector<HTMLElement>("#s")!;
  mountMeetingSection(host);
  await tick();
  await tick();
  await tick();
  return host;
}

describe("meeting settings", () => {
  beforeEach(() => {
    h.cfg = { enabled: false, mode: "ask", keepAudio: false, syncTranscripts: false, live: false };
    h.saved = [];
    h.supported = true;
    h.fail = "";
    vi.clearAllMocks();
  });

  it("is off by default, says what is recorded and to tell attendees", async () => {
    const host = await mount();
    const on = host.querySelector<HTMLInputElement>("#meeting-on")!;
    expect(on.checked).toBe(false);
    expect(host.querySelector<HTMLInputElement>("#meeting-nosync")!.checked).toBe(true);
    expect(host.querySelector<HTMLSelectElement>("#meeting-mode")!.disabled).toBe(true);
    expect(host.textContent).toContain("never leave this computer");
    expect(host.textContent).toContain("tell the attendees");
  });

  it("saves each change at once", async () => {
    const host = await mount();
    const on = host.querySelector<HTMLInputElement>("#meeting-on")!;
    on.checked = true;
    on.dispatchEvent(new Event("change"));
    await tick();
    const mode = host.querySelector<HTMLSelectElement>("#meeting-mode")!;
    expect(mode.disabled).toBe(false);
    mode.value = "always";
    mode.dispatchEvent(new Event("change"));
    await tick();
    const nosync = host.querySelector<HTMLInputElement>("#meeting-nosync")!;
    nosync.checked = false;
    nosync.dispatchEvent(new Event("change"));
    await tick();
    expect(h.saved).toEqual([
      { enabled: true, mode: "ask", keepAudio: false, syncTranscripts: false, live: false },
      { enabled: true, mode: "always", keepAudio: false, syncTranscripts: false, live: false },
      { enabled: true, mode: "always", keepAudio: false, syncTranscripts: true, live: false },
    ]);
  });

  it("a failed save puts the switch back and says why", async () => {
    h.fail = "disk full";
    const host = await mount();
    const on = host.querySelector<HTMLInputElement>("#meeting-on")!;
    on.checked = true;
    on.dispatchEvent(new Event("change"));
    await tick();
    expect(on.checked).toBe(false);
    expect(host.querySelector("#meeting-error")!.textContent).toBe("Not saved: disk full");
  });

  it("shows Stop now while recording", async () => {
    h.cfg = { ...h.cfg, enabled: true };
    const host = await mount();
    h.listener!(status({ state: "recording", session: { id: "S1", subject: "Teams call", start: "" } as MeetingStatus["session"] }));
    const stop = host.querySelector<HTMLButtonElement>("#meeting-stop")!;
    expect(stop.hidden).toBe(false);
    expect(host.querySelector("#meeting-status-text")!.textContent).toBe("Recording · Teams call");
    stop.click();
    expect(api.meeting.stop).toHaveBeenCalled();
  });

  it("is disabled where unsupported", async () => {
    h.supported = false;
    const host = await mount();
    expect(host.querySelector<HTMLInputElement>("#meeting-on")!.disabled).toBe(true);
    expect(host.textContent).toContain("need Windows");
  });
});

describe("statusText", () => {
  const on: MeetingConfig = { enabled: true, mode: "ask", keepAudio: false, syncTranscripts: false, live: false };
  it("reports the queue", () => {
    expect(statusText(status({ queue: { pending: 1, current: "S1", progress: 40, paused: "" } }), on)).toBe("Transcribing 1 meeting… 40%");
    expect(statusText(status({ queue: { pending: 2, current: "S1", progress: 0, paused: "set up Voice in Settings to transcribe" } }), on)).toBe(
      "Transcribing 2 meetings · paused: set up Voice in Settings to transcribe",
    );
    expect(statusText(status({}), on)).toBe("Listening for Teams meetings.");
    expect(statusText(status({}), { ...on, enabled: false })).toBe("");
    expect(statusText(null, on)).toBe("");
  });
});

describe("meeting settings follow the card", () => {
  it("Always for Teams chosen on a card is not undone by the next change here", async () => {
    h.cfg = { enabled: true, mode: "ask", keepAudio: false, syncTranscripts: false, live: false };
    h.saved = [];
    h.fail = "";
    document.body.innerHTML = '<section id="s"></section>';
    const host = document.querySelector<HTMLElement>("#s")!;
    mountMeetingSection(host);
    await tick();
    await tick();
    h.listener!(status({ config: { enabled: true, mode: "always", keepAudio: false, syncTranscripts: false, live: false } }));
    expect(host.querySelector<HTMLSelectElement>("#meeting-mode")!.value).toBe("always");
    const keep = host.querySelector<HTMLInputElement>("#meeting-keep")!;
    keep.checked = true;
    keep.dispatchEvent(new Event("change"));
    await tick();
    expect(h.saved.at(-1)).toEqual({ enabled: true, mode: "always", keepAudio: true, syncTranscripts: false, live: false });
  });
});

describe("live transcript switch", () => {
  it("turning it on saves live and shows the download", async () => {
    h.supported = true;
    h.cfg = { enabled: true, mode: "ask", keepAudio: false, syncTranscripts: false, live: false };
    h.saved = [];
    h.fail = "";
    document.body.innerHTML = '<section id="s"></section>';
    const host = document.querySelector<HTMLElement>("#s")!;
    mountMeetingSection(host);
    await tick();
    await tick();
    await tick();
    const live = host.querySelector<HTMLInputElement>("#meeting-live")!;
    expect(host.querySelector("#meeting-error")!.textContent).toBe("");
    expect(host.querySelector<HTMLInputElement>("#meeting-on")!.checked).toBe(true);
    expect(live.checked).toBe(false);
    expect(host.querySelector<HTMLElement>("#meeting-live-model")!.hidden).toBe(true);
    live.checked = true;
    live.dispatchEvent(new Event("change"));
    await tick();
    expect(h.saved.at(-1)).toEqual({ enabled: true, mode: "ask", keepAudio: false, syncTranscripts: false, live: true });
    h.model!({ state: "installing", download: 0, done: 74e6, total: 148e6, error: "" });
    expect(host.querySelector("#meeting-live-model")!.textContent).toBe("Downloading the live speech model… 74 MB of 148 MB");
    h.model!({ state: "ready", download: 0, done: 0, total: 0, error: "" });
    expect(host.querySelector<HTMLElement>("#meeting-live-model")!.hidden).toBe(true);
  });
});
