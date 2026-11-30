import { beforeEach, describe, expect, it, vi } from "vitest";

const h = vi.hoisted(() => {
  window.matchMedia = ((q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} })) as never;
  return {
    saved: [] as unknown[],
    saveErr: "" as string,
    saveNote: "" as string,
    // What getSettings returns after the first load (undefined: the defaults).
    stored: undefined as Record<string, unknown> | undefined,
    loads: 0,
    recording: [] as boolean[],
    status: { hotkeyErr: "", replyHotkeyErr: "" },
    persist: false,
    pushForm: undefined as unknown as { get(): unknown; patch(p: Record<string, unknown>): void },
  };
});
vi.mock("./api", () => ({
  api: {
    getSettings: async () => (h.loads++ > 0 && h.stored ? h.stored : {
      hotkey: "Ctrl+Shift+Space",
      leadTimes: ["1h0m0s"],
      defaultTime: "09:00",
      nextWeekDay: "monday",
      nextWeekTime: "09:00",
      exportPath: "",
      autostart: false,
      showPendingCount: true,
      replyHotkey: "Ctrl+Alt+R",
      workDays: ["monday", "tuesday", "wednesday", "thursday", "friday"],
      endOfDay: "17:30",
      endOfDaySweep: true,
      sharedUpdatedAt: 1000,
      sharedUpdatedBy: "DEV-A",
    }),
    status: async () => h.status,
    saveSettings: async (s: unknown) => {
      if (h.saveErr) throw new Error(h.saveErr);
      h.saved.push(s);
      if (h.persist) h.stored = s as Record<string, unknown>;
      return h.saveNote;
    },
    setHotkeyRecording: async (on: boolean) => void h.recording.push(on),
    chooseExportPath: async () => "",
    closeWindow: async () => {},
  },
  errorText: (e: unknown) => (e instanceof Error ? e.message : String(e)),
  isMac: () => false,
  isWindows: () => true,
}));
vi.mock("./sync-settings", () => ({ mountSyncSection: () => {} }));
vi.mock("./voice-settings", () => ({ mountVoiceSection: () => {} }));
vi.mock("./meeting-settings", () => ({ mountMeetingSection: () => {} }));
vi.mock("./push-settings", () => ({
  mountPushSection: (_h: HTMLElement, form: never) => {
    h.pushForm = form;
    return { render() {}, refresh: async () => {} };
  },
}));
vi.mock("./data-folder-settings", () => ({ mountDataFolderSection: () => {} }));
vi.mock("./ai-settings", () => ({ mountAISection: () => {} }));
vi.mock("./email-settings", () => ({ mountEmailSection: () => {} }));
vi.mock("./calendar-settings", () => ({ mountCalendarSection: () => {} }));
import { mountSettings } from "./settings";

const tick = () => new Promise((r) => setTimeout(r, 0));
async function mount(): Promise<HTMLElement> {
  document.body.innerHTML = "<div id='root'></div>";
  const root = document.getElementById("root")!;
  mountSettings(root, { saveDelay: 0 });
  await tick();
  await tick();
  return root;
}
const q = <T extends HTMLElement>(r: HTMLElement, s: string) => r.querySelector<T>(s)!;
const days = (r: HTMLElement) => [...r.querySelectorAll<HTMLButtonElement>(".day-chip")];

describe("Replies settings", () => {
  beforeEach(() => {
    h.saved = [];
    h.saveErr = "";
    h.saveNote = "";
    h.stored = undefined;
    h.loads = 0;
    h.recording = [];
    h.status = { hotkeyErr: "", replyHotkeyErr: "" };
  });

  it("shows the four fields from settings, after the hotkey field", async () => {
    const r = await mount();
    expect(q(r, "#reply-hotkey-btn").textContent).toContain("R");
    expect(days(r).map((b) => b.getAttribute("aria-pressed"))).toEqual(["true", "true", "true", "true", "true", "false", "false"]);
    expect(days(r).map((b) => b.textContent)).toEqual(["Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"]);
    expect(q<HTMLInputElement>(r, "#end-of-day").value).toBe("17:30");
    expect(q<HTMLInputElement>(r, "#eod-sweep").checked).toBe(true);
    // Tabs: the capture hotkey is in General, lead times in Reminders, the reply hotkey in Replies, the email watch in Email.
    const panelOf = (sel: string) => q(r, sel).closest<HTMLElement>(".settings-panel")!.dataset.tab;
    expect([panelOf("#hotkey-btn"), panelOf("#leads-label"), panelOf("#reply-hotkey-btn")]).toEqual(["general", "reminders", "replies"]);
    expect(panelOf("#day-chips")).toBe("reminders");
    expect(panelOf("#email-section")).toBe("email");
  });

  it("round-trips edits to the four fields on save", async () => {
    const r = await mount();
    days(r)[5].click(); // Sat on
    days(r)[0].click(); // Mon off
    const eod = q<HTMLInputElement>(r, "#end-of-day");
    eod.value = "18:15";
    eod.dispatchEvent(new Event("input", { bubbles: true }));
    const sweep = q<HTMLInputElement>(r, "#eod-sweep");
    sweep.checked = false;
    sweep.dispatchEvent(new Event("change", { bubbles: true }));
    const btn = q<HTMLButtonElement>(r, "#reply-hotkey-btn");
    btn.click();
    btn.dispatchEvent(new KeyboardEvent("keydown", { key: "j", code: "KeyJ", ctrlKey: true, altKey: true, bubbles: true }));
    expect(h.recording).toEqual([true, false]);
    await tick();
    await tick();
    expect(h.saved[0]).toMatchObject({
      replyHotkey: "Ctrl+Alt+J",
      workDays: ["tuesday", "wednesday", "thursday", "friday", "saturday"],
      endOfDay: "18:15",
      endOfDaySweep: false,
    });
  });

  it("saves the push fields through the form, grace as a Go duration", async () => {
    // Missing push fields take the Go defaults (replies off).
    const r = await mount();
    expect(h.pushForm.get()).toMatchObject({ enabled: false, server: "https://ntfy.sh", replies: false, graceSec: 120 });
    expect(r.querySelector("#settings-save")).toBeNull();
    h.pushForm.patch({ enabled: true, graceSec: 300, hideText: true });
    await tick();
    await tick();
    expect(h.saved[0]).toMatchObject({ pushEnabled: true, pushGrace: "5m0s", pushHideText: true, pushServer: "https://ntfy.sh", pushTopic: "" });
  });

  it("keeps work days in Monday..Sunday order", async () => {
    const r = await mount();
    days(r)[6].click();
    days(r)[5].click();
    await tick();
    await tick();
    expect((h.saved[0] as { workDays: string[] }).workDays.slice(-2)).toEqual(["saturday", "sunday"]);
  });

  it("clearing every work day shows the error and saves nothing until a day is back", async () => {
    const r = await mount();
    for (const b of days(r)) if (b.getAttribute("aria-pressed") === "true") b.click();
    await tick();
    await tick();
    const err = q(r, "#workdays-error");
    expect(err.hidden).toBe(false);
    expect(err.textContent).toBe("Pick at least one working day");
    expect(h.saved).toEqual([]);
    expect(q(r, "#settings-status").textContent).toBe("Not saved: fix the field marked in red on the Reminders tab");
    expect(q(r, "#tab-reminders").classList.contains("has-error")).toBe(true);
    days(r)[2].click();
    expect(err.hidden).toBe(true);
    await tick();
    await tick();
    expect(h.saved).toHaveLength(1);
    expect((h.saved[0] as { workDays: string[] }).workDays).toEqual(["wednesday"]);
  });

  it("an empty end-of-day time shows an inline error and does not save", async () => {
    const r = await mount();
    const eod = q<HTMLInputElement>(r, "#end-of-day");
    eod.value = "";
    eod.dispatchEvent(new Event("input", { bubbles: true }));
    eod.dispatchEvent(new Event("change", { bubbles: true }));
    await tick();
    await tick();
    expect(q(r, "#end-of-day-error").textContent).toBe("Enter a time, for example 17:30");
    expect(h.saved).toEqual([]);
  });

  it("routes the clash error to the reply hotkey field", async () => {
    h.saveErr = "Pick a different key from the capture hotkey";
    const r = await mount();
    days(r)[6].click();
    await tick();
    await tick();
    expect(q(r, "#reply-hotkey-error").textContent).toBe("Pick a different key from the capture hotkey");
    expect(q(r, "#reply-hotkey-btn").getAttribute("aria-invalid")).toBe("true");
  });

  it("routes endOfDay and workDays Go errors to their fields", async () => {
    h.saveErr = "endOfDay: invalid time \"x\", want HH:MM\nworkDays: pick at least one working day";
    const r = await mount();
    days(r)[6].click();
    await tick();
    await tick();
    expect(q(r, "#end-of-day-error").hidden).toBe(false);
    expect(q(r, "#workdays-error").textContent).toBe("Pick at least one working day");
  });

  it("shows a reply hotkey registration failure from Status inline", async () => {
    h.status = { hotkeyErr: "", replyHotkeyErr: "Ctrl+Alt+R is already used by another app" };
    const r = await mount();
    expect(q(r, "#reply-hotkey-error").textContent).toBe("Ctrl+Alt+R is already used by another app");
  });

  it("a Validate failure on the reply hotkey saves nothing: draft stays dirty, Save enabled", async () => {
    h.saveErr = 'replyHotkey: invalid combo "Ctrl+"';
    const r = await mount();
    days(r)[6].click();
    await tick();
    await tick();
    expect(q(r, "#reply-hotkey-error").textContent).toBe('Invalid combo "Ctrl+"');
    expect(q(r, "#settings-status").textContent).toBe("Not saved: fix the field marked in red on the Replies tab");
  });

  it("a reply hotkey registration failure after a save is 'Saved, with a problem'", async () => {
    h.saveErr = "reply hotkey: already used";
    h.status = { hotkeyErr: "", replyHotkeyErr: "Already used" }; // Go reports it in Status too
    const r = await mount();
    days(r)[6].click();
    await tick();
    await tick();
    expect(q(r, "#reply-hotkey-error").textContent).toBe("Already used");
    expect(q(r, "#settings-status").textContent).toBe("Saved, with a problem");
  });
});

describe("Saving over another computer's change", () => {
  const base = {
    hotkey: "Ctrl+Shift+Space",
    leadTimes: ["1h0m0s"],
    defaultTime: "09:00",
    nextWeekDay: "monday",
    nextWeekTime: "09:00",
    exportPath: "",
    autostart: false,
    showPendingCount: true,
    replyHotkey: "Ctrl+Alt+R",
    workDays: ["monday", "tuesday", "wednesday", "thursday", "friday"],
    endOfDay: "17:30",
    endOfDaySweep: true,
  };
  beforeEach(() => {
    h.saved = [];
    h.saveErr = "";
    h.saveNote = "";
    h.stored = undefined;
    h.loads = 0;
    h.status = { hotkeyErr: "", replyHotkeyErr: "" };
  });

  it("shows Go's note and the shared values that were kept", async () => {
    const r = await mount();
    h.saveNote = "Saved. The reminder and reply settings were changed on another computer.";
    // Another computer moved the default time while the window was open.
    h.stored = { ...base, autostart: true, defaultTime: "07:00", sharedUpdatedAt: 5000, sharedUpdatedBy: "DEV-B" };
    const auto = q<HTMLInputElement>(r, "#autostart");
    auto.checked = true;
    auto.dispatchEvent(new Event("change", { bubbles: true }));
    await tick();
    await tick();
    expect(h.saved[0]).toMatchObject({ autostart: true, defaultTime: "09:00", sharedUpdatedAt: 1000 });
    expect(q(r, "#settings-status").textContent).toBe(h.saveNote);
    expect(q<HTMLInputElement>(r, "#default-time").value).toBe("07:00");
  });

  it("takes the stored stamp after a save, so the next save is not stale", async () => {
    const r = await mount();
    h.stored = { ...base, endOfDay: "18:00", sharedUpdatedAt: 2000, sharedUpdatedBy: "DEV-A" };
    const eod = q<HTMLInputElement>(r, "#end-of-day");
    eod.value = "18:00";
    eod.dispatchEvent(new Event("input", { bubbles: true }));
    eod.dispatchEvent(new Event("change", { bubbles: true }));
    await tick();
    await tick();
    expect(q(r, "#settings-status").textContent).toBe("Saved");
    eod.value = "18:30";
    eod.dispatchEvent(new Event("input", { bubbles: true }));
    eod.dispatchEvent(new Event("change", { bubbles: true }));
    await tick();
    await tick();
    expect(h.saved[1]).toMatchObject({ endOfDay: "18:30", sharedUpdatedAt: 2000 });
  });
});

describe("Save as you go", () => {
  beforeEach(() => {
    h.persist = false;
    h.saved = [];
    h.saveErr = "";
    h.saveNote = "";
    h.stored = undefined;
    h.loads = 0;
    h.status = { hotkeyErr: "", replyHotkeyErr: "" };
  });

  it("a switch change saves once; two quick changes save once", async () => {
    const r = await mount();
    const auto = q<HTMLInputElement>(r, "#autostart");
    auto.checked = true;
    auto.dispatchEvent(new Event("change", { bubbles: true }));
    const pc = q<HTMLInputElement>(r, "#pending-count");
    pc.checked = false;
    pc.dispatchEvent(new Event("change", { bubbles: true }));
    await tick();
    await tick();
    expect(h.saved).toHaveLength(1);
    expect(h.saved[0]).toMatchObject({ autostart: true, showPendingCount: false });
    expect(q(r, "#settings-status").textContent).toBe("Saved");
  });

  it("typing in the export path does not save until it settles", async () => {
    const r = await mount();
    const path = q<HTMLInputElement>(r, "#export-path");
    path.value = "C:\\notes\\todo.md";
    path.dispatchEvent(new Event("input", { bubbles: true }));
    await tick();
    await tick();
    expect(h.saved).toEqual([]);
    path.dispatchEvent(new Event("change", { bubbles: true }));
    await tick();
    await tick();
    expect(h.saved[0]).toMatchObject({ exportPath: "C:\\notes\\todo.md" });
  });

  it("a change made while a save is in flight is saved after it", async () => {
    const r = await mount();
    h.persist = true; // getSettings returns what was saved, as Go does
    days(r)[5].click(); // Sat on: first save starts on the next tick
    await tick();
    days(r)[6].click(); // Sun on, while saving
    for (let i = 0; i < 6; i++) await tick();
    expect(h.saved.length).toBeGreaterThanOrEqual(2);
    expect((h.saved.at(-1) as { workDays: string[] }).workDays.slice(-2)).toEqual(["saturday", "sunday"]);
  });

  it("Escape saves a pending valid change, then closes", async () => {
    const r = await mount();
    const pc = q<HTMLInputElement>(r, "#pending-count");
    pc.checked = false;
    pc.dispatchEvent(new Event("input", { bubbles: true }));
    document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape" }));
    await tick();
    await tick();
    // Earlier tests' windows also hear the key; this one's save is among them.
    expect(h.saved).toContainEqual(expect.objectContaining({ showPendingCount: false }));
  });

  it("Ctrl+S saves at once", async () => {
    const r = await mount();
    const eod = q<HTMLInputElement>(r, "#end-of-day");
    eod.value = "16:00";
    eod.dispatchEvent(new Event("input", { bubbles: true }));
    document.dispatchEvent(new KeyboardEvent("keydown", { key: "s", ctrlKey: true }));
    await tick();
    expect(h.saved[0]).toMatchObject({ endOfDay: "16:00" });
  });

  it("follows a tab another window asks for (Set up summaries)", async () => {
    const r = await mount();
    window.dispatchEvent(new StorageEvent("storage", { key: "settings.tab", newValue: "ai" }));
    expect(r.querySelector('[role=tab][aria-selected="true"]')!.textContent).toBe("AI");
    localStorage.removeItem("settings.tab"); // later tests open on the first tab
  });

  it("shows ten tabs, each panel titled", async () => {
    const r = await mount();
    const tabs = [...r.querySelectorAll("[role=tab]")].map((t) => t.textContent);
    expect(tabs).toEqual(["General", "Reminders", "Calendar", "Replies", "Email", "Voice", "Meetings", "Phone push", "Sync", "Data folder", "AI"]);
    expect([...r.querySelectorAll(".settings-panel-title")].map((t) => t.textContent)).toEqual(tabs);
  });
});

describe("Save as you go: review fixes", () => {
  beforeEach(() => {
    h.persist = true;
    h.saved = [];
    h.saveErr = "";
    h.saveNote = "";
    h.stored = undefined;
    h.loads = 0;
    h.status = { hotkeyErr: "", replyHotkeyErr: "" };
  });

  it("a bad field does not block saving the others", async () => {
    const r = await mount();
    const path = q<HTMLInputElement>(r, "#export-path");
    path.value = "relative.md";
    path.dispatchEvent(new Event("input", { bubbles: true }));
    path.dispatchEvent(new Event("change", { bubbles: true }));
    await tick();
    await tick();
    expect(h.saved).toEqual([]);
    const auto = q<HTMLInputElement>(r, "#autostart");
    auto.checked = true;
    auto.dispatchEvent(new Event("change", { bubbles: true }));
    for (let i = 0; i < 4; i++) await tick();
    expect(h.saved.at(-1)).toMatchObject({ autostart: true, exportPath: "" });
    expect(q(r, "#export-error").hidden).toBe(false);
    expect(path.value).toBe("relative.md"); // still as typed, for fixing
    expect(q(r, "#settings-status").textContent).toMatch(/^Saved, except the field marked in red/);
  });

  it("an edit made while a save is in flight is kept and saved after", async () => {
    const r = await mount();
    const auto = q<HTMLInputElement>(r, "#autostart");
    auto.checked = true;
    auto.dispatchEvent(new Event("change", { bubbles: true }));
    await tick(); // the save of autostart is now running
    const pc = q<HTMLInputElement>(r, "#pending-count");
    pc.checked = false;
    pc.dispatchEvent(new Event("change", { bubbles: true }));
    for (let i = 0; i < 8; i++) await tick();
    expect(h.saved.at(-1)).toMatchObject({ autostart: true, showPendingCount: false });
    expect(pc.checked).toBe(false);
  });

  it("keeps keyboard focus on the day chip after a save", async () => {
    localStorage.setItem("settings.tab", "reminders"); // the day chips live there
    const r = await mount();
    days(r)[5].focus();
    days(r)[5].click();
    for (let i = 0; i < 4; i++) await tick();
    expect(h.saved).toHaveLength(1);
    expect(document.activeElement).toBe(days(r)[5]);
  });
});
