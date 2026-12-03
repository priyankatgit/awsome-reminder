// Thin wrapper over the generated Wails bindings and events, so views never
// import generated paths directly.
import { Clipboard, Dialogs, Events, System, Window } from "@wailsio/runtime";
import "../bindings/events/index.js"; // registers typed event data
import { AIService, CalendarService, MailService, MeetingService, Service, SetupService, VoiceService } from "../bindings/awesome-reminder/internal/app/index.js";
import type { Status as GenCalendarStatus } from "../bindings/awesome-reminder/internal/meetwatch/models.js";
import type { Calendar as GenCalendarSettings } from "../bindings/awesome-reminder/internal/settings/models.js";
import type { Config as MeetingConfig, Line as GenMeetingLine, Status as GenMeetingStatus } from "../bindings/awesome-reminder/internal/meeting/models.js";
import type { LiveStatus as LiveModelStatus } from "../bindings/awesome-reminder/internal/voice/models.js";
import type { Status as AIStatus } from "../bindings/awesome-reminder/internal/ai/models.js";
import type { Excluded as MailExcluded, Status as GenMailStatus } from "../bindings/awesome-reminder/internal/mailwatch/models.js";
import type { Mail as GenMailSettings, MailProject, MailRule } from "../bindings/awesome-reminder/internal/settings/models.js";
import type { ModelInfo as VoiceModel, Status as VoiceStatus, WakeStatus } from "../bindings/awesome-reminder/internal/voice/models.js";
import type { Detail, NoteGroup as GenNoteGroup, PersonGroup, Prep as GenPrep, PrepLine as GenPrepLine, Preview, TagGroup, Times, View, Wrap, WrapLine } from "../bindings/awesome-reminder/internal/core/models.js";
import type { Attachment, Item } from "../bindings/awesome-reminder/internal/model/models.js";
import type { AlertCard as GenAlertCard, DataFolderInfo, FolderOption, PushInfo as GenPushInfo, ReplyPrefill, SetupDone, SetupInfo as GenSetupInfo, Status, SyncInfo } from "../bindings/awesome-reminder/internal/app/models.js";
import type { Check as SetupCheck, Progress as SetupProgress } from "../bindings/awesome-reminder/internal/datamove/models.js";
import type { Status as GenSyncStatus } from "../bindings/awesome-reminder/internal/cloudsync/models.js";
import type { Status as GenPushStatus } from "../bindings/awesome-reminder/internal/push/models.js";
import type { Meta as ReplyMeta } from "../bindings/awesome-reminder/internal/reply/models.js";
import type { Attendee, Counts as MyDayCounts, Day as GenDay, Gap as GenGap, Meeting as GenMeeting, PlannedTask } from "../bindings/awesome-reminder/internal/myday/models.js";

export type { MeetingConfig };
export type { AIStatus, Attachment, DataFolderInfo, Detail, FolderOption, PersonGroup, Preview, Item, ReplyMeta, ReplyPrefill, SetupCheck, SetupDone, SetupProgress, Status, SyncInfo, TagGroup, View, VoiceModel, VoiceStatus, WakeStatus };

/** What the setup page shows (internal/app/setup_service.go); options never null. */
export type SetupInfo = Omit<GenSetupInfo, "options"> & { options: FolderOption[] };

function setupInfo(i: GenSetupInfo): SetupInfo {
  return { ...i, options: i.options ?? [] };
}

/**
 * The open notes carrying one tag (internal/core NoteGroup); notes never null.
 * A note is an Item whose kind is "note" (model.KindNote in the generated Kind).
 */
export type NoteGroup = Omit<GenNoteGroup, "notes"> & { notes: Item[] };

function noteGroups(gs: GenNoteGroup[] | null): NoteGroup[] {
  return (gs ?? []).map((g) => ({ tag: g.tag, notes: g.notes ?? [] }));
}

/** A binding call that can be cancelled (Esc while transcribing). */
export type Cancellable<T> = Promise<T> & { cancel(): void };

/** Base64 of 16-bit PCM in little-endian byte order (every platform we run on). */
function pcmBase64(pcm: Int16Array): string {
  const bytes = new Uint8Array(pcm.buffer, pcm.byteOffset, pcm.byteLength);
  let bin = "";
  for (let i = 0; i < bytes.length; i += 0x8000) {
    bin += String.fromCharCode(...bytes.subarray(i, i + 0x8000));
  }
  return btoa(bin);
}

/**
 * Alert card kinds (internal/scheduler Kind*): "" a normal alert, "nudge" an owed reply, "sweep" the end-of-day sweep,
 * "brief" the morning brief, "mail" the client email summary ("5 client emails are waiting on you", internal/app/mail.go),
 * "meeting-ask" / "meeting-live" a meeting card (internal/app/meeting.go), "chase" an awaiting item's one chase card
 * (a reply a client owes, "Waiting on them").
 */
export type AlertKind = "" | "nudge" | "sweep" | "brief" | "mail" | "heads-up" | "chase" | "meeting-ask" | "meeting-live" | "meeting-done";

/** Settings › Calendar (internal/settings Calendar); headsUp in nanoseconds, 0 = off. */
export type CalendarSettings = Omit<GenCalendarSettings, "headsUp"> & { headsUp: number };

/** Calendar watcher states (internal/meetwatch State*). */
export type CalendarWatchState = "off" | "waiting" | "watching" | "error" | "unsupported";

/** The calendar watcher's status (internal/meetwatch Status). */
export type CalendarStatus = Omit<GenCalendarStatus, "state"> & { state: CalendarWatchState };

function calendarSettings(c: GenCalendarSettings): CalendarSettings {
  return { ...c, headsUp: Number(c.headsUp) };
}

export function calendarStatus(s: GenCalendarStatus): CalendarStatus {
  return { ...s, state: s.state as CalendarWatchState };
}

export type { MailExcluded, MailProject, MailRule };

/** Client email watch settings (internal/settings Mail); lists never null, grace in nanoseconds. */
export type MailSettings = Omit<GenMailSettings, "companyDomains" | "rules" | "projects" | "grace"> & {
  companyDomains: string[];
  rules: MailRule[];
  projects: MailProject[];
  grace: number;
};

/** Watcher states (internal/mailwatch State*). */
export type MailState = "off" | "waiting" | "watching" | "blocked" | "error" | "unsupported";

/** Client email watch status (internal/mailwatch Status); lists and maps never null. */
export type MailStatus = Omit<GenMailStatus, "state" | "excluded" | "ruleCounts" | "unmapped"> & {
  state: MailState;
  excluded: MailExcluded[];
  ruleCounts: Record<string, number>;
  unmapped: string[];
};

export function mailSettings(m: GenMailSettings): MailSettings {
  return {
    ...m,
    grace: Number(m.grace),
    companyDomains: m.companyDomains ?? [],
    rules: m.rules ?? [],
    projects: m.projects ?? [],
  };
}

export function mailStatus(s: GenMailStatus): MailStatus {
  const counts: Record<string, number> = {};
  for (const [k, v] of Object.entries(s.ruleCounts ?? {})) counts[k] = v ?? 0;
  return { ...s, state: s.state as MailState, excluded: s.excluded ?? [], ruleCounts: counts, unmapped: s.unmapped ?? [] };
}

export type { Attendee, MyDayCounts, PlannedTask, Times, Wrap, WrapLine };

/** A free stretch of the working day (internal/myday Gap); fits never null. */
export type Gap = Omit<GenGap, "fits"> & { fits: string[] };

/** A meeting of today (internal/myday Meeting); attendees and agenda may be absent. */
export type Meeting = Omit<GenMeeting, "attendees" | "agenda"> & { attendees?: Attendee[] | null; agenda?: string[] | null };

/** Whether today's meetings could be read (internal/myday CalendarState). */
export type CalendarState = "ok" | "outlookClosed" | "off" | "notConnected";

/** The My day view (internal/myday Day); slices never null. */
export type MyDay = Omit<GenDay, "due" | "waiting" | "awaiting" | "meetings" | "gaps" | "calendar" | "planned" | "plannable"> & {
  due: Item[];
  waiting: PersonGroup[];
  awaiting: PersonGroup[];
  meetings: Meeting[];
  gaps: Gap[];
  calendar: CalendarState;
  planned: PlannedTask[];
  plannable: Item[];
};

function myDay(d: GenDay): MyDay {
  return {
    ...d,
    due: d.due ?? [],
    waiting: (d.waiting ?? []).map((g) => ({ person: g.person, items: g.items ?? [] })),
    awaiting: (d.awaiting ?? []).map((g) => ({ person: g.person, items: g.items ?? [] })),
    meetings: d.meetings ?? [],
    gaps: (d.gaps ?? []).map((g) => ({ ...g, fits: g.fits ?? [] })),
    calendar: d.calendar as string as CalendarState,
    planned: d.planned ?? [],
    plannable: d.plannable ?? [],
  };
}

/**
 * One card of the alert window (internal/app/alerts.go); tags and people
 * never null. A sweep card has itemId "" and lists the people replies are
 * owed to.
 */
export type AlertCard = Omit<GenAlertCard, "tags" | "people" | "kind" | "meeting" | "phase" | "progress" | "prep"> & {
  tags: string[];
  people: string[];
  kind: AlertKind;
  /** A meeting card's session ID (also its task's ID). */
  meeting?: string;
  /** A meeting card's phase: "recording", "live" or "transcribing". */
  phase?: string;
  /** After the call: the transcription's percent. */
  progress?: number;
  /** A meeting heads-up's prep; absent when there is nothing to show. */
  prep?: Prep | null;
};

/** What a heads-up prep row is (internal/core PrepLine Kind). */
export type PrepKind = "promise" | "reply" | "waiting" | "task";

/** One open item on a heads-up card (internal/core PrepLine). */
export type PrepLine = Omit<GenPrepLine, "kind"> & { kind: PrepKind };

/** Who is coming and what is open with them (internal/core Prep). */
export type Prep = Omit<GenPrep, "open"> & { open: PrepLine[] | null };

/** Machine sync state (internal/cloudsync State). */
export type SyncState = "off" | "syncing" | "synced" | "offline" | "error";

/** Sync status (internal/cloudsync Status); warnings never null. */
export type SyncStatus = Omit<GenSyncStatus, "state" | "warnings"> & { state: SyncState; warnings: string[] };

function syncStatus(s: GenSyncStatus): SyncStatus {
  return { ...s, state: s.state as string as SyncState, warnings: s.warnings ?? [] };
}

/** Phone push state (internal/push State). */
export type PushState = "off" | "ok" | "offline" | "auth" | "quota" | "error";

/** Phone push status (internal/push Status). */
export type PushStatus = Omit<GenPushStatus, "state"> & { state: PushState };

/** What Settings › Phone push shows (internal/app PushInfo). */
export type PushInfo = Omit<GenPushInfo, "status"> & { status: PushStatus };

function pushStatus(s: GenPushStatus): PushStatus {
  return { ...s, state: s.state as string as PushState };
}

function pushInfo(i: GenPushInfo): PushInfo {
  return { ...i, status: pushStatus(i.status) };
}

/** Base64 of a blob's bytes (a Go []byte argument travels as base64). */
async function blobBase64(b: Blob): Promise<string> {
  const url = await new Promise<string>((resolve, reject) => {
    const r = new FileReader();
    r.onload = () => resolve(r.result as string);
    r.onerror = () => reject(r.error);
    r.readAsDataURL(b);
  });
  return url.slice(url.indexOf(",") + 1);
}

/** Snooze presets understood by Service.Snooze. */
export type SnoozePreset = "10m" | "1h" | "tomorrow";

/** Settings as sent by Go (lead times are Go duration strings). */
export interface Settings {
  /** Settings › Calendar; saved by CalendarService, passed back unchanged by the form. */
  calendar?: { myDayMorning?: boolean };
  hotkey: string;
  leadTimes: string[];
  defaultTime: string; // "HH:MM"
  nextWeekDay: string;
  nextWeekTime: string;
  exportPath: string;
  autostart: boolean;
  showPendingCount: boolean;
  replyHotkey: string;
  /** Lowercase weekday names, Monday..Sunday order. */
  workDays: string[];
  endOfDay: string; // "HH:MM"
  endOfDaySweep: boolean;
  /** Stamp of the last shared-settings change (unix ms, device id). Set by Go; passed back unchanged. */
  sharedUpdatedAt?: number;
  sharedUpdatedBy?: string;
  /** Phone push (synced). pushGrace is a Go duration string such as "2m0s". */
  pushEnabled: boolean;
  pushServer: string;
  pushTopic: string;
  pushReplies: boolean;
  pushHideText: boolean;
  pushGrace: string;
}

export const api = {
  preview: (input: string): Promise<Preview> => Service.Preview(input),
  withDue: (input: string, due: Date): Promise<string> => Service.WithDue(input, due.toISOString()),
  capture: (input: string): Promise<Item> => Service.Capture(input),
  /** Saves a note from input (with or without "note:"; #tags split off) and a Markdown body ("" for none). */
  captureNote: (input: string, body: string): Promise<Item> => Service.CaptureNote(input, body),
  /** Open notes grouped by tag: inbox first, then tag A→Z; notes A→Z by title. */
  notes: async (): Promise<NoteGroup[]> => noteGroups(await Service.Notes()),
  /** The system clipboard's text ("" when it holds none). */
  clipboardText: (): Promise<string> => Clipboard.Text(),
  /** Saves a reply owed: who it is owed to, where it came from, the quoted message. */
  captureReply: (input: string, meta: ReplyMeta): Promise<Item> => Service.CaptureReply(input, meta),
  /** Closes a reply without answering it. */
  dropReply: (id: string): Promise<void> => Service.DropReply(id),
  /** The sweep's Tomorrow: snoozes every open reply to the next working day at the default time. */
  snoozeReplies: (): Promise<void> => Service.SnoozeReplies(),
  getSettings: (): Promise<Settings> => Service.GetSettings() as Promise<Settings>,
  status: (): Promise<Status> => Service.Status(),
  hideCapture: (): Promise<void> => Service.HideCapture(),
  resizeCapture: (height: number): Promise<void> => Service.ResizeCapture(height),
  view: (): Promise<View> => Service.View(),
  /** Today: due and overdue work, replies owed, meetings, free gaps and counts. */
  myDay: async (): Promise<MyDay> => myDay(await Service.MyDay()),
  /** Plans a task at a time today (Plan, P, drag); resolves to its previous times for Undo. */
  planAt: (id: string, at: Date): Promise<Times> => Service.PlanAt(id, at.toISOString()),
  /** Undo for planAt and moveToTomorrow: puts the items back to these times. */
  restoreTimes: (ts: Times[]): Promise<void> => Service.RestoreTimes(ts),
  /** The wrap's Move to tomorrow; resolves to the items' previous times for Undo. */
  moveToTomorrow: async (ids: string[]): Promise<Times[]> => (await Service.MoveToTomorrow(ids)) ?? [],
  /** Opens the list window on My day (the morning brief's button). */
  openMyDay: (): Promise<void> => Service.OpenMyDay(),
  done: (id: string): Promise<void> => Service.Done(id),
  /** Moves an awaiting item's chase to tomorrow's default time. */
  chaseTomorrow: (id: string): Promise<void> => Service.ChaseTomorrow(id),
  reopen: (id: string): Promise<void> => Service.Reopen(id),
  snooze: (id: string, preset: SnoozePreset): Promise<void> => Service.Snooze(id, preset),
  deleteItem: (id: string): Promise<void> => Service.Delete(id),
  /** Undoes deleteItem, restoring the item's status and snooze. */
  undelete: (id: string): Promise<void> => Service.Undelete(id),
  editText: (id: string): Promise<string> => Service.EditText(id),
  update: (id: string, input: string): Promise<Item> => Service.Update(id, input),
  stopRepeating: (id: string): Promise<void> => Service.StopRepeating(id),
  takePendingFocus: (): Promise<string> => Service.TakePendingFocus(),
  openSettings: (): Promise<void> => Service.OpenSettings(),
  openList: (focusItemId: string): Promise<void> => Service.OpenList(focusItemId),
  /** Saves the settings; resolves to a note for the user ("" when none). */
  saveSettings: async (s: Settings): Promise<string> => (await Service.SaveSettings(s as never)) ?? "",
  setHotkeyRecording: (on: boolean): Promise<void> => Service.SetHotkeyRecording(on),
  pendingAlerts: async (): Promise<AlertCard[]> => ((await Service.PendingAlerts()) ?? []) as AlertCard[],
  dismissAlert: (key: string): Promise<void> => Service.DismissAlert(key),
  dismissAlerts: (): Promise<void> => Service.DismissAlerts(),
  resizeAlerts: (height: number): Promise<void> => Service.ResizeAlerts(height),
  /** Save-file dialog for the Markdown export; "" when cancelled. */
  chooseExportPath: (current: string): Promise<string> => {
    const cut = Math.max(current.lastIndexOf("/"), current.lastIndexOf("\\"));
    return Dialogs.SaveFile({
      Title: "Export to Markdown",
      Filename: current.slice(cut + 1) || "todo.md",
      Directory: cut > 0 ? current.slice(0, cut) : "",
      CanCreateDirectories: true,
      Filters: [{ DisplayName: "Markdown (*.md)", Pattern: "*.md" }],
    });
  },
  /** Voice dictation (internal/app/voice.go). */
  voice: {
    status: (): Promise<VoiceStatus> => VoiceService.Status(),
    install: (): Promise<void> => VoiceService.Install(),
    cancelInstall: (): Promise<void> => VoiceService.CancelInstall(),
    warm: (): Cancellable<void> => VoiceService.Warm(),
    transcribe: (pcm: Int16Array): Cancellable<string> => VoiceService.Transcribe(pcmBase64(pcm)),
    /** One piece of a continuous dictation; prompt is the recent text, speechMs the speech in the piece. */
    transcribeSegment: (pcm: Int16Array, prompt: string, speechMs: number): Cancellable<string> =>
      VoiceService.TranscribeSegment(pcmBase64(pcm), prompt, speechMs),
    /** Speech models for Settings (internal/voice/models.go). */
    models: async (): Promise<VoiceModel[]> => (await VoiceService.Models()) ?? [],
    /** Records the choice, or downloads it in the background (progress: events.voiceStatus, status.target). */
    setModel: (id: string): Promise<void> => VoiceService.SetModel(id),
    cancelModelSwitch: (): Promise<void> => VoiceService.CancelModelSwitch(),
    /** "Words I use": names and terms that bias the speech engine. */
    words: (): Promise<string> => VoiceService.Words(),
    setWords: (words: string): Promise<void> => VoiceService.SetWords(words),
    /** "Hey Awesome" wake word (internal/app/wake.go). */
    wakeStatus: (): Promise<WakeStatus> => VoiceService.WakeStatus(),
    /** Turning it on needs the files installed (installWake); rejects otherwise. */
    setWakeEnabled: (on: boolean): Promise<void> => VoiceService.SetWakeEnabled(on),
    setWakeChime: (on: boolean): Promise<void> => VoiceService.SetWakeChime(on),
    /** Starts the consented download; progress arrives as events.wakeStatus, and success switches it on. */
    installWake: (): Promise<void> => VoiceService.InstallWake(),
    cancelWakeInstall: (): Promise<void> => VoiceService.CancelWakeInstall(),
    /** A dictation session just ended: its echo must not wake the box again. */
    sessionEnded: (): Promise<void> => VoiceService.SessionEnded(),
  },
  /** Local AI: summaries and promise checks (internal/app/ai.go). Runs on this computer. */
  ai: {
    status: (): Promise<AIStatus> => AIService.Status(),
    /** Starts the consented download; progress arrives as events.aiStatus. */
    install: (): Promise<void> => AIService.Install(),
    cancelInstall: (): Promise<void> => AIService.CancelInstall(),
    /** Deletes the AI engine and model (the switches stay). */
    remove: (): Promise<void> => AIService.Remove(),
    setCheckPromises: (on: boolean): Promise<void> => AIService.SetCheckPromises(on),
    setSummaries: (on: boolean): Promise<void> => AIService.SetSummaries(on),
    /** The My day brief; Go builds the day's lines (myday.Lines), as for the morning brief. */
    summarizeMyDay: (): Promise<string> => AIService.SummarizeMyDay(),
    /** 2–4 bullets for an Outlook item's email. */
    summarizeItem: async (id: string): Promise<string[]> => (await AIService.SummarizeItem(id)) ?? [],
  },
  /** First-run / unavailable data folder screen (internal/app/setup_service.go). */
  setup: {
    info: async (): Promise<SetupInfo> => setupInfo(await SetupService.Info()),
    check: (picked: string): Promise<SetupCheck> => SetupService.Check(picked),
    /** Rejects "confirm-adopt" / "confirm-fresh" when the user must confirm; call again with confirm. */
    choose: (kind: string, path: string, confirm: boolean): Promise<void> => SetupService.Choose(kind, path, confirm),
    runPendingMove: (): Promise<void> => SetupService.RunPendingMove(),
    cancelMove: (): Promise<void> => SetupService.CancelMove(),
    /** Drops a pending move that cannot run and restarts into the current folder. */
    abandonMove: (): Promise<void> => SetupService.AbandonMove(),
    retry: async (): Promise<SetupInfo> => setupInfo(await SetupService.Retry()),
    quit: (): Promise<void> => SetupService.Quit(),
    onProgress: (cb: (p: SetupProgress) => void): (() => void) => on<SetupProgress>(events.setupProgress, cb),
    onDone: (cb: (d: SetupDone) => void): (() => void) => on<SetupDone>(events.setupDone, cb),
  },
  /** Settings "Data folder" section (internal/app/datafolder.go). */
  dataFolder: {
    info: (): Promise<DataFolderInfo> => Service.DataFolder(),
    check: (picked: string): Promise<SetupCheck> => Service.CheckDataFolder(picked),
    /** Rejects "confirm-adopt" when the folder holds data and needs confirming; success restarts the app. */
    change: (picked: string, confirm: boolean): Promise<void> => Service.ChangeDataFolder(picked, confirm),
    removeOldCopy: (): Promise<void> => Service.RemoveOldCopy(),
    open: (): Promise<void> => Service.OpenDataFolder(),
  },
  /** Folder picker; "" when cancelled. */
  chooseFolder: async (title: string): Promise<string> => {
    const picked = await Dialogs.OpenFile({ Title: title, CanChooseDirectories: true, CanChooseFiles: false, CanCreateDirectories: true });
    return (Array.isArray(picked) ? picked[0] : picked) ?? "";
  },
  /** Closes the window this page runs in. */
  closeWindow: (): Promise<void> => Window.Close(),
  /** Detail panel (Phase 1.6). */
  itemDetail: (id: string): Promise<Detail> => Service.ItemDetail(id),
  setText: (id: string, text: string): Promise<Item> => Service.SetText(id, text),
  setPriority: (id: string, p: string): Promise<Item> => Service.SetPriority(id, p),
  /** null turns the item into a to-do. */
  setDue: (id: string, due: Date | null): Promise<Item> => Service.SetDue(id, due ? due.toISOString() : null),
  setRepeat: (id: string, repeat: string): Promise<Item> => Service.SetRepeat(id, repeat),
  setTags: (id: string, tags: string[]): Promise<Item> => Service.SetTags(id, tags),
  /** A drag in the list: the item leaves fromTag's section for toTag's; order is that section's IDs top to bottom after the drop. */
  moveInTag: (id: string, fromTag: string, toTag: string, order: string[]): Promise<void> => Service.MoveInTag(id, fromTag, toTag, order),
  /** Who a reply is owed to; "" is nobody. */
  setOwedTo: (id: string, person: string): Promise<Item> => Service.SetOwedTo(id, person),
  setDescription: (id: string, md: string): Promise<Item> => Service.SetDescription(id, md),
  /** Stores a compressed WebP image for an item (Go accepts WebP up to 2 MB). */
  addAttachment: async (itemId: string, webp: Blob): Promise<Attachment> => Service.AddAttachment(itemId, await blobBase64(webp)),
  /** Opens an http, https or mailto link in the system browser. */
  openURL: (url: string): Promise<void> => Service.OpenURL(url),
  widenList: (minWidth: number): Promise<void> => Service.WidenList(minWidth),
  restoreListWidth: (): Promise<void> => Service.RestoreListWidth(),
  /** Sync through the user's Atlas cluster (internal/app/syncctl.go). */
  sync: {
    /** Checks, saves and starts syncing; rejects with user-facing text. Returns before the first sync. */
    connect: async (uri: string): Promise<SyncStatus> => syncStatus(await Service.SyncConnect(uri)),
    /** Stops syncing and forgets the connection string; local data stays. */
    disconnect: (): Promise<void> => Service.SyncDisconnect(),
    status: async (): Promise<SyncStatus> => syncStatus(await Service.SyncStatus()),
    /** "Sync now": runs at once and resets the backoff. */
    now: (): Promise<void> => Service.SyncNow(),
    /** attachmentBytes is -1 when unknown (offline or not connected). */
    info: (): Promise<SyncInfo> => Service.SyncInfo(),
  },
  /** Phone push through ntfy (internal/app push.go). */
  push: {
    info: async (): Promise<PushInfo> => pushInfo(await Service.PushInfo()),
    /** Saves the access token for this computer. */
    setToken: (token: string): Promise<void> => Service.PushSetToken(token),
    forgetToken: (): Promise<void> => Service.PushForgetToken(),
    /** Sends an immediate test push with the saved settings. */
    test: (): Promise<void> => Service.PushTest(),
    /** Saves a fresh secret topic; resolves to the saved settings. */
    newTopic: async (): Promise<Settings> => (await Service.PushNewTopic()) as unknown as Settings,
  },
  /** Settings › Calendar and meeting heads-ups (internal/app/calendar.go). */
  calendar: {
    supported: (): Promise<boolean> => CalendarService.Supported(),
    status: async (): Promise<CalendarStatus> => calendarStatus(await CalendarService.Status()),
    settings: async (): Promise<CalendarSettings> => calendarSettings(await CalendarService.Settings()),
    saveSettings: async (c: CalendarSettings): Promise<CalendarSettings> =>
      calendarSettings(await CalendarService.SaveSettings(c as unknown as GenCalendarSettings)),
    /** Shows a meeting in Outlook (the heads-up's Open in Outlook). */
    openMeeting: (entryId: string): Promise<void> => CalendarService.OpenMeeting(entryId),
  },
  meeting: {
    supported: (): Promise<boolean> => MeetingService.Supported(),
    config: (): Promise<MeetingConfig> => MeetingService.Config(),
    /** Saves the Meetings settings; they apply at once. */
    setConfig: (c: MeetingConfig): Promise<void> => MeetingService.SetConfig(c),
    status: async (): Promise<MeetingStatus> => meetingStatus(await MeetingService.Status()),
    /** Answers a meeting's ask card. */
    answer: (session: string, answer: MeetingAnswer): Promise<void> => MeetingService.Answer(session, answer),
    /** Stops the recording in flight. */
    stop: (): Promise<void> => MeetingService.Stop(),
    /** A transcript attachment's Markdown. */
    transcript: (attId: string): Promise<string> => MeetingService.Transcript(attId),
    /** The live transcript of a meeting so far (its task ID), in time order. */
    liveTranscript: async (session: string): Promise<MeetingLine[]> => (await MeetingService.LiveTranscript(session)) ?? [],
    /** The meeting being recorded now ("" if none). */
    recording: (): Promise<string> => MeetingService.Recording(),
    /** The live transcript model's download state. */
    liveModel: (): Promise<LiveModelStatus> => MeetingService.LiveModel(),
    cancelLiveModel: (): Promise<void> => MeetingService.CancelLiveModel(),
  },
  /** Client email watch, classic Outlook (internal/app/mail.go). */
  mail: {
    supported: (): Promise<boolean> => MailService.Supported(),
    status: async (): Promise<MailStatus> => mailStatus(await MailService.Status()),
    settings: async (): Promise<MailSettings> => mailSettings(await MailService.Settings()),
    /** Saves the whole block (normalized and validated by Go); resolves to what was saved. */
    saveSettings: async (m: MailSettings): Promise<MailSettings> =>
      mailSettings(await MailService.SaveSettings(m as unknown as GenMailSettings)),
    restoreDefaultRules: async (): Promise<MailSettings> => mailSettings(await MailService.RestoreDefaultRules()),
    setProject: (key: string, tag: string): Promise<void> => MailService.SetProject(key, tag),
    /** Set project…: maps the item's sender (domain, or address at a public mail domain) to tag. */
    setItemProject: (id: string, tag: string): Promise<void> => MailService.SetItemProject(id, tag),
    /** Adds a sender rule for the item's sender and closes it as No reply needed. */
    excludeSender: (id: string): Promise<void> => MailService.ExcludeSender(id),
    /** Shows the item's email in Outlook (the only thing that brings Outlook forward). */
    openInOutlook: (id: string): Promise<void> => MailService.OpenInOutlook(id),
  },
};

/** Event names emitted by Go (internal/app/events.go). */
export const events = {
  itemsChanged: "items:changed",
  alertsShow: "alerts:show",
  listFocus: "list:focus",
  captureOpen: "capture:open",
  /**
   * ReplyPrefill: open the capture box in reply mode (the reply hotkey or --reply).
   * With keepText the box was already open: switch it to reply mode and keep its text (the other fields are empty).
   */
  replyOpen: "reply:open",
  voiceStatus: "voice:status",
  /** WakeStatus, whenever it changes (install progress included). */
  wakeStatus: "voice:wake-status",
  /** The capture box was opened by "Hey Awesome", shown without focus: start a wake-mode dictation. */
  captureWake: "capture:wake",
  syncStatus: "sync:status",
  /** push.Status, whenever it changes. */
  pushStatus: "push:status",
  /** ai.Status, whenever it changes (install progress, switches, Remove). */
  aiStatus: "ai:status",
  /** mailwatch.Status, whenever it changes. */
  mailStatus: "mail:status",
  /** meetwatch.Status, whenever it changes. */
  calendarStatus: "calendar:status",
  /** MeetingStatus, whenever the recorder or the transcription queue changes. */
  meetingStatus: "meeting:status",
  /** MeetingLiveLine: a new live transcript line ({ session, line }). */
  meetingLive: "meeting:live",
  /** voice.LiveStatus: the live transcript model's download. */
  meetingLiveModel: "meeting:live-model",
  setupProgress: "setup:progress",
  setupDone: "setup:done",
} as const;

const local = new Map<string, Set<(data: unknown) => void>>();

/** Subscribes to a Go event; returns the unsubscribe function. */
export function on<T = unknown>(name: string, fn: (data: T) => void): () => void {
  const cb = fn as (data: unknown) => void;
  if (!local.has(name)) local.set(name, new Set());
  local.get(name)!.add(cb);
  const off = Events.On(name, (ev) => fn(ev.data as T));
  return () => {
    local.get(name)?.delete(cb);
    off();
  };
}

/** Subscribes to sync status changes; returns the unsubscribe function. */
export function onSyncStatus(cb: (s: SyncStatus) => void): () => void {
  return on<GenSyncStatus>(events.syncStatus, (s) => cb(syncStatus(s)));
}

/** Subscribes to phone push status changes; returns the unsubscribe function. */
export function onPushStatus(cb: (s: PushStatus) => void): () => void {
  return on<GenPushStatus>(events.pushStatus, (s) => cb(pushStatus(s)));
}

/** Delivers an event to this page's own listeners only (dev preview data). */
export function emitLocal(name: string, data?: unknown): void {
  local.get(name)?.forEach((fn) => fn(data));
}

/** Whether the OS draws a translucent backdrop behind our floating windows. */
export function hasNativeBackdrop(): boolean {
  return System.IsWindows() || System.IsMac();
}

/** Whether we run on macOS (the Cmd modifier is offered only there). */
export function isMac(): boolean {
  return System.IsMac();
}

/** Whether we run on Windows (drive-letter paths). */
export function isWindows(): boolean {
  return System.IsWindows();
}

/** Message text of a rejected binding call. */
export function errorText(err: unknown): string {
  if (err instanceof Error) return err.message;
  if (typeof err === "object" && err !== null && "message" in err) return String((err as { message: unknown }).message);
  return String(err);
}

/** An answer to a meeting's ask card (internal/meeting Answer*). */
export type MeetingAnswer = "transcribe" | "skip" | "always";

/** Recorder state (internal/meeting State). */
export type MeetingState = "idle" | "asking" | "recording" | "holding";

/** Meeting notes status (internal/meeting Status). */
export type MeetingStatus = Omit<GenMeetingStatus, "state"> & { state: MeetingState };

function meetingStatus(s: GenMeetingStatus): MeetingStatus {
  return { ...s, state: s.state as string as MeetingState };
}

/** Subscribes to meeting notes status changes; returns the unsubscribe function. */
export function onMeetingStatus(cb: (s: MeetingStatus) => void): () => void {
  return on<GenMeetingStatus>(events.meetingStatus, (s) => cb(meetingStatus(s)));
}

/** One line of a meeting's live transcript (internal/meeting Line). */
export type MeetingLine = Omit<GenMeetingLine, "at"> & { at: string };

export type { LiveModelStatus };
