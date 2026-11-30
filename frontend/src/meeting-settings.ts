// Settings › Meetings: meeting notes (internal/meeting). Like Voice, every
// control saves at once through MeetingService. The pure helpers are tested;
// mountMeetingSection draws them.
import { api, errorText, events, on as onEvent, onMeetingStatus, type LiveModelStatus, type MeetingConfig, type MeetingStatus } from "./api";

export const MEETING_HELP =
  "Notices when a Teams meeting starts and, with your OK, records your microphone and the meeting's sound on this computer, " +
  "then transcribes it into a #meeting task. Audio and transcripts never leave this computer. " +
  "Recording people needs their knowledge: tell the attendees you are taking notes.";
export const MODE_HELP = {
  ask: "A card asks before each meeting. Nothing is recorded until you choose Transcribe.",
  always: "Starts by itself in every Teams meeting and shows \"Transcribing\" with a Stop button while it records.",
} as const;
export const KEEP_HELP = "Off: the recording is deleted as soon as its transcript is saved.";
export const LIVE_HELP =
  "Shows what is said while the meeting goes on, from a small, fast speech model (Base). The first time, it downloads 148 MB unless Base is already your speech model. The full transcript is still made after the call with your chosen model.";

/** The live model's line under the switch, or "" when ready (or off). */
export function liveModelText(s: LiveModelStatus | null, on: boolean): string {
  if (!s || !on) return "";
  const mb = (n: number) => `${Math.round(n / 1e6)} MB`;
  switch (s.state) {
    case "installing":
      return `Downloading the live speech model… ${mb(s.done)} of ${mb(s.total)}`;
    case "absent":
      return s.error ? `Download failed: ${s.error} Turn it off and on to try again.` : `Needs a one-time download of ${mb(s.download)}.`;
    case "unavailable":
      return "Set up dictation in Settings › Voice first.";
  }
  return "";
}
export const NOSYNC_HELP = "The meeting task syncs like any other; its transcript stays on this computer.";
export const UNSUPPORTED = "Meeting notes need Windows: they listen for Teams' audio there.";

/** The status line under the switches, or "" for none. */
export function statusText(s: MeetingStatus | null, cfg: MeetingConfig): string {
  if (!s) return "";
  const q = s.queue;
  if (s.state === "recording") return `Recording · ${s.session.subject}`;
  if (q.pending > 0) {
    const n = q.pending === 1 ? "1 meeting" : `${q.pending} meetings`;
    if (q.paused) return `Transcribing ${n} · paused: ${q.paused}`;
    return q.current ? `Transcribing ${n}… ${q.progress}%` : `${n} waiting to be transcribed`;
  }
  if (s.error) return `Last attempt failed: ${s.error}`;
  if (!cfg.enabled) return "";
  return s.state === "asking" ? "A meeting is on: answer the card to transcribe it." : "Listening for Teams meetings.";
}

const TEMPLATE = `
<h2 class="sync-title" id="meeting-title">Meeting notes</h2>
<p class="field-help" id="meeting-unsupported" hidden></p>
<div class="field">
  <div class="field-row field-switch">
    <label class="field-label" for="meeting-on">Transcribe Teams meetings</label>
    <input class="switch" id="meeting-on" type="checkbox" role="switch" aria-describedby="meeting-help" />
  </div>
  <p class="field-help" id="meeting-help"></p>
</div>
<div class="field">
  <label class="field-label" for="meeting-mode">When a meeting starts</label>
  <div class="field-row">
    <select class="input input-select" id="meeting-mode" aria-describedby="meeting-mode-help">
      <option value="ask">Ask every time</option>
      <option value="always">Always for Teams</option>
    </select>
  </div>
  <p class="field-help" id="meeting-mode-help"></p>
</div>
<div class="field">
  <div class="field-row field-switch">
    <label class="field-label" for="meeting-live">Live transcript during the call</label>
    <input class="switch" id="meeting-live" type="checkbox" role="switch" aria-describedby="meeting-live-help meeting-live-model" />
  </div>
  <p class="field-help" id="meeting-live-help"></p>
  <p class="field-help" id="meeting-live-model" role="status" hidden></p>
</div>
<div class="field">
  <div class="field-row field-switch">
    <label class="field-label" for="meeting-keep">Keep audio for 7 days</label>
    <input class="switch" id="meeting-keep" type="checkbox" role="switch" aria-describedby="meeting-keep-help" />
  </div>
  <p class="field-help" id="meeting-keep-help"></p>
</div>
<div class="field">
  <div class="field-row field-switch">
    <label class="field-label" for="meeting-nosync">Don't sync transcripts</label>
    <input class="switch" id="meeting-nosync" type="checkbox" role="switch" aria-describedby="meeting-nosync-help" />
  </div>
  <p class="field-help" id="meeting-nosync-help"></p>
</div>
<div class="voice-status" id="meeting-status" role="status" aria-live="polite" hidden>
  <p class="voice-status-text" id="meeting-status-text"></p>
  <button class="btn btn-ghost" id="meeting-stop" type="button" hidden>Stop now</button>
</div>
<p class="field-error" id="meeting-error" role="alert" hidden></p>`;

/** Mounts the section into host (the Meetings tab's section). */
export function mountMeetingSection(host: HTMLElement): void {
  host.setAttribute("aria-labelledby", "meeting-title");
  host.innerHTML = TEMPLATE;
  const $ = <T extends HTMLElement>(id: string) => host.querySelector<T>(`#${id}`)!;
  const on = $<HTMLInputElement>("meeting-on");
  const mode = $<HTMLSelectElement>("meeting-mode");
  const keep = $<HTMLInputElement>("meeting-keep");
  const live = $<HTMLInputElement>("meeting-live");
  const liveModel = $("meeting-live-model");
  const nosync = $<HTMLInputElement>("meeting-nosync");
  const modeHelp = $("meeting-mode-help");
  const status = $("meeting-status");
  const statusLine = $("meeting-status-text");
  const stop = $<HTMLButtonElement>("meeting-stop");
  const error = $("meeting-error");
  $("meeting-help").textContent = MEETING_HELP;
  $("meeting-keep-help").textContent = KEEP_HELP;
  $("meeting-live-help").textContent = LIVE_HELP;
  let model: LiveModelStatus | null = null;
  $("meeting-nosync-help").textContent = NOSYNC_HELP;

  let cfg: MeetingConfig = { enabled: false, mode: "ask", keepAudio: false, syncTranscripts: false, live: false };
  let last: MeetingStatus | null = null;

  const showError = (msg: string) => {
    error.textContent = msg;
    error.hidden = msg === "";
  };
  const draw = () => {
    on.checked = cfg.enabled;
    mode.value = cfg.mode === "always" ? "always" : "ask";
    modeHelp.textContent = MODE_HELP[mode.value as "ask" | "always"];
    keep.checked = cfg.keepAudio;
    live.checked = cfg.live;
    const lm = liveModelText(model, cfg.live);
    liveModel.textContent = lm;
    liveModel.hidden = lm === "";
    nosync.checked = !cfg.syncTranscripts;
    for (const c of [mode, keep, nosync, live]) c.disabled = !cfg.enabled;
    const text = statusText(last, cfg);
    statusLine.textContent = text;
    status.hidden = text === "";
    stop.hidden = last?.state !== "recording";
  };
  const save = async (next: MeetingConfig) => {
    const prev = cfg;
    cfg = next;
    draw();
    try {
      await api.meeting.setConfig(next);
      showError("");
    } catch (err) {
      cfg = prev;
      draw();
      showError(`Not saved: ${errorText(err)}`);
    }
  };

  on.addEventListener("change", () => void save({ ...cfg, enabled: on.checked }));
  mode.addEventListener("change", () => void save({ ...cfg, mode: mode.value }));
  keep.addEventListener("change", () => void save({ ...cfg, keepAudio: keep.checked }));
  live.addEventListener("change", () => void save({ ...cfg, live: live.checked }));
  nosync.addEventListener("change", () => void save({ ...cfg, syncTranscripts: !nosync.checked }));
  stop.addEventListener("click", () => {
    api.meeting.stop().catch((err) => showError(errorText(err)));
  });

  draw();
  void (async () => {
    try {
      if (!(await api.meeting.supported())) {
        const u = $("meeting-unsupported");
        u.textContent = UNSUPPORTED;
        u.hidden = false;
        for (const c of [on, mode, keep, nosync, live]) c.disabled = true;
        return;
      }
      cfg = await api.meeting.config();
      model = await api.meeting.liveModel();
      last = await api.meeting.status();
      draw();
    } catch (err) {
      showError(errorText(err));
    }
  })();
  onEvent<LiveModelStatus>(events.meetingLiveModel, (s) => {
    model = s;
    draw();
  });
  onMeetingStatus((s) => {
    last = s;
    // "Always for Teams" on a card changes the mode: follow it, so the next
    // change here does not put it back.
    if (s.config) cfg = { ...s.config, mode: s.config.mode === "always" ? "always" : "ask" };
    draw();
  });
}
