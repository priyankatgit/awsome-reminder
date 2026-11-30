// Settings › Calendar: Outlook meetings in My day, the heads-up before each
// one, the morning brief and "Open My day in the morning"
// (internal/app/calendar.go). Every control saves at once; the section sits
// outside the form's save flow, like the email one. The meeting controls are
// Windows only; the two "how your day starts" switches work everywhere.
import { api, calendarStatus, errorText, events, on, type CalendarSettings, type CalendarStatus } from "./api";
import { agoText } from "./email-settings";

const MINUTE = 60_000_000_000; // a Go time.Duration minute, in nanoseconds
export const HEADS_UP_MINUTES = [0, 1, 5, 10, 15];

export const MEETINGS_HELP =
  "While classic Outlook is open, today's and tomorrow's meetings show in My day, with a Join button for online ones. " +
  "Declined and cancelled meetings are left out. Your calendar stays on this computer.";
export const SOLO_HELP = "Appointments with no one else invited, like a focus block, show in My day without a heads-up.";
export const BRIEF_HELP = "On working days at your default time, a card says how your day looks, with Open My day.";
export const MORNING_HELP = "Before noon on working days, the list opens on My day.";

/** "5 min before", "Off". */
export function headsUpLabel(min: number): string {
  return min === 0 ? "Off" : `${min} min before`;
}

/** The status line, or null when the calendar is off. */
export function calendarLine(s: CalendarStatus | null, now: Date): { text: string; error: boolean } | null {
  if (!s || s.state === "off" || s.state === "unsupported") return null;
  if (s.state === "waiting") return { text: "Waiting for Outlook (classic) to open", error: false };
  if (s.state === "error") return { text: s.error || "Couldn't read the Outlook calendar", error: true };
  const checked = s.checkedAt && !s.checkedAt.startsWith("0001") ? agoText(new Date(s.checkedAt), now) : "not yet";
  const today = s.today === 1 ? "1 meeting today" : `${s.today} meetings today`;
  return { text: `Reading your calendar · checked ${checked} · ${today}`, error: false };
}

const TEMPLATE = `
<div class="field" id="cal-meetings-field">
  <div class="field-row field-switch">
    <label class="field-label" for="cal-on">Show my Outlook meetings</label>
    <input class="switch" id="cal-on" type="checkbox" role="switch" aria-describedby="cal-on-help" />
  </div>
  <p class="field-help" id="cal-on-help"></p>
  <div class="voice-status" id="cal-status" role="status" aria-live="polite" hidden>
    <p class="voice-status-text" id="cal-status-text"></p>
  </div>
</div>
<div class="email-sub-field" id="cal-meeting-fields">
  <div class="field">
    <label class="field-label" for="cal-heads-up">Heads-up before a meeting</label>
    <div class="field-row">
      <select class="input input-select" id="cal-heads-up" aria-describedby="cal-heads-up-help"></select>
    </div>
    <p class="field-help" id="cal-heads-up-help">A card with Join and Open in Outlook, once per meeting.</p>
  </div>
  <div class="field">
    <div class="field-row field-switch">
      <label class="field-label" for="cal-solo">Skip meetings where I'm the only attendee</label>
      <input class="switch" id="cal-solo" type="checkbox" role="switch" aria-describedby="cal-solo-help" />
    </div>
    <p class="field-help" id="cal-solo-help"></p>
  </div>
</div>
<div class="field">
  <div class="field-row field-switch">
    <label class="field-label" for="cal-brief">Morning brief</label>
    <input class="switch" id="cal-brief" type="checkbox" role="switch" aria-describedby="cal-brief-help" />
  </div>
  <p class="field-help" id="cal-brief-help"></p>
</div>
<div class="field">
  <div class="field-row field-switch">
    <label class="field-label" for="cal-morning">Open My day in the morning</label>
    <input class="switch" id="cal-morning" type="checkbox" role="switch" aria-describedby="cal-morning-help" />
  </div>
  <p class="field-help" id="cal-morning-help"></p>
</div>
<p class="field-error" id="cal-error" role="alert" hidden></p>`;

/** Mounts the section into host (#calendar-section in Settings › Calendar). */
export function mountCalendarSection(host: HTMLElement): void {
  host.innerHTML = TEMPLATE;
  const $ = <T extends HTMLElement>(id: string) => host.querySelector<T>(`#${id}`)!;
  $("cal-on-help").textContent = MEETINGS_HELP;
  $("cal-solo-help").textContent = SOLO_HELP;
  $("cal-brief-help").textContent = BRIEF_HELP;
  $("cal-morning-help").textContent = MORNING_HELP;
  const meetingsField = $("cal-meetings-field");
  const meetingFields = $("cal-meeting-fields");
  const onSwitch = $<HTMLInputElement>("cal-on");
  const headsUp = $<HTMLSelectElement>("cal-heads-up");
  const solo = $<HTMLInputElement>("cal-solo");
  const brief = $<HTMLInputElement>("cal-brief");
  const morning = $<HTMLInputElement>("cal-morning");
  const statusBox = $("cal-status");
  const statusP = $("cal-status-text");
  const errBox = $("cal-error");
  for (const m of HEADS_UP_MINUTES) headsUp.append(new Option(headsUpLabel(m), String(m * MINUTE)));

  let c: CalendarSettings | null = null;
  let status: CalendarStatus | null = null;
  let supported = false;
  let queue: Promise<unknown> = Promise.resolve();

  function render(): void {
    meetingsField.hidden = meetingFields.hidden = !supported;
    const line = calendarLine(status, new Date());
    statusBox.hidden = !line;
    statusP.textContent = line?.text ?? "";
    statusP.classList.toggle("is-error", !!line?.error);
    if (!c) return;
    onSwitch.checked = c.on;
    meetingFields.hidden = !supported || !c.on;
    headsUp.value = String(c.headsUp);
    solo.checked = c.skipSolo;
    brief.checked = c.morningBrief;
    morning.checked = c.myDayMorning;
  }

  /** Applies change to the stored settings (read again first) and saves; saves run in order. */
  function save(change: (next: CalendarSettings) => void): void {
    const run = async () => {
      try {
        const next = { ...(await api.calendar.settings()) };
        change(next);
        c = await api.calendar.saveSettings(next);
        errBox.hidden = true;
      } catch (err) {
        errBox.textContent = errorText(err);
        errBox.hidden = false;
      }
      render();
    };
    queue = queue.then(run);
  }

  // Each change captures its value now: a queued save runs after an earlier one redrew the controls.
  onSwitch.addEventListener("change", () => {
    const v = onSwitch.checked;
    save((n) => (n.on = v));
  });
  headsUp.addEventListener("change", () => {
    const v = Number(headsUp.value);
    save((n) => (n.headsUp = v));
  });
  solo.addEventListener("change", () => {
    const v = solo.checked;
    save((n) => (n.skipSolo = v));
  });
  brief.addEventListener("change", () => {
    const v = brief.checked;
    save((n) => (n.morningBrief = v));
  });
  morning.addEventListener("change", () => {
    const v = morning.checked;
    save((n) => (n.myDayMorning = v));
  });

  on(events.calendarStatus, (s) => {
    status = calendarStatus(s as Parameters<typeof calendarStatus>[0]);
    render();
  });
  window.setInterval(() => {
    if (status?.state === "watching") render();
  }, 30_000);

  void (async () => {
    try {
      supported = await api.calendar.supported();
      [c, status] = await Promise.all([api.calendar.settings(), api.calendar.status()]);
    } catch (err) {
      errBox.textContent = errorText(err);
      errBox.hidden = false;
    }
    render();
  })();
}
