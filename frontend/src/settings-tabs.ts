// Settings › the left rail of tabs (docs/superpowers/specs/2026-11-29-settings-tabs-design.md).
// An accessible vertical tablist over panels that already exist in the page;
// the last tab is remembered per device in localStorage.
import { el } from "./dom";
import { icons } from "./icons";

export interface TabDef {
  id: string;
  label: string;
  icon: string;
  /** One line under the panel title: what the tab is for. */
  blurb: string;
}

export const SETTINGS_TABS: TabDef[] = [
  { id: "general", label: "General", icon: icons.settings, blurb: "How Awesome Reminder starts, looks and opens." },
  {
    id: "reminders",
    label: "Reminders",
    icon: icons.snooze,
    blurb: "When reminders are due and alert, and which days and hours you work.",
  },
  {
    id: "calendar",
    label: "Calendar",
    icon: icons.calendarDay,
    blurb: "Your Outlook meetings in My day, a heads-up before each one, and how your day starts.",
  },
  {
    id: "replies",
    label: "Replies",
    icon: icons.reply,
    blurb: "Messages you owe someone a reply to, and how hard the app nudges you.",
  },
  {
    id: "email",
    label: "Email",
    icon: icons.mail,
    blurb: "Reminders from your Outlook mail: client emails you haven't answered, and promises in the emails you sent. Off until you turn a source on.",
  },
  { id: "voice", label: "Voice", icon: icons.mic, blurb: "Dictation, the speech model and the \"Hey Awesome\" wake word." },
  { id: "meetings", label: "Meetings", icon: icons.video, blurb: "Transcribe Teams meetings on this computer into #meeting tasks." },
  { id: "push", label: "Phone push", icon: icons.smartphone, blurb: "Get reminders on your phone, even when this computer is off." },
  { id: "sync", label: "Sync", icon: icons.cloud, blurb: "Keep your list the same on every computer, through your own MongoDB Atlas." },
  { id: "data", label: "Data folder", icon: icons.folderOpen, blurb: "Where your list, attachments and speech files are kept." },
  {
    id: "ai",
    label: "AI",
    icon: icons.sparkles,
    blurb: "Summaries and promise checks by a small AI model that runs on this computer.",
  },
];

const STORE_KEY = "settings.tab";

function load(): string | null {
  try {
    return localStorage.getItem(STORE_KEY);
  } catch {
    return null;
  }
}

function store(id: string): void {
  try {
    localStorage.setItem(STORE_KEY, id);
  } catch {
    // A private window or blocked storage: the tab just isn't remembered.
  }
}

/**
 * Builds the tab buttons into rail and shows one of panels (keyed by tab id;
 * each panel gets role=tabpanel). Opens on the remembered tab, else the first.
 */
export function mountTabs(
  rail: HTMLElement,
  panels: Record<string, HTMLElement>,
  tabs: TabDef[] = SETTINGS_TABS,
): { select(id: string): void; current(): string } {
  rail.setAttribute("role", "tablist");
  rail.setAttribute("aria-orientation", "vertical");
  rail.setAttribute("aria-label", "Settings sections");
  const buttons = tabs.map((t) => {
    const b = el("button", "settings-tab");
    b.type = "button";
    b.id = `tab-${t.id}`;
    b.setAttribute("role", "tab");
    b.setAttribute("aria-controls", `panel-${t.id}`);
    b.title = t.label;
    b.innerHTML = t.icon;
    b.append(el("span", "settings-tab-label", t.label));
    const p = panels[t.id];
    p.id = `panel-${t.id}`;
    p.setAttribute("role", "tabpanel");
    p.setAttribute("aria-labelledby", b.id);
    p.tabIndex = -1;
    return b;
  });
  rail.replaceChildren(...buttons);

  let cur = "";
  function select(id: string, focus = false): void {
    const i = Math.max(
      0,
      tabs.findIndex((t) => t.id === id),
    );
    cur = tabs[i].id;
    tabs.forEach((t, j) => {
      const on = j === i;
      buttons[j].setAttribute("aria-selected", String(on));
      buttons[j].tabIndex = on ? 0 : -1;
      panels[t.id].hidden = !on;
    });
    if (focus) buttons[i].focus();
    store(cur);
  }

  buttons.forEach((b, i) => {
    b.addEventListener("click", () => select(tabs[i].id));
    b.addEventListener("keydown", (e) => {
      const n = tabs.length;
      let j = -1;
      if (e.key === "ArrowDown" || e.key === "ArrowRight") j = (i + 1) % n;
      else if (e.key === "ArrowUp" || e.key === "ArrowLeft") j = (i - 1 + n) % n;
      else if (e.key === "Home") j = 0;
      else if (e.key === "End") j = n - 1;
      if (j < 0) return;
      e.preventDefault();
      select(tabs[j].id, true);
    });
  });

  select(load() ?? tabs[0].id);
  return { select: (id) => select(id), current: () => cur };
}
