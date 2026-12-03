// Alert popup (#alert): the reminder cards of the one alert window, newest
// first. Layout and behaviour follow the "Alert popup" section of the UI
// guide. Go owns the queue (internal/app/alerts.go): the page pulls it on
// load and gets the whole queue again with every alerts:show event. Besides
// reminders it shows reply nudges (kind "nudge": Replied instead of Done)
// and the end-of-day sweep (kind "sweep": Open list and Tomorrow).
import { api, errorText, events, on, type AlertCard, type Prep, type PrepKind, type PrepLine, type SnoozePreset, type Wrap } from "./api";
import { el, motionMs, tagChip } from "./dom";
import { icons } from "./icons";
import { agoLabel, timeLabel } from "./item-row";
import { canAnimate, easing, glide, measure, stopGlide } from "./motion";
import { personLabel } from "./reply-mode";
import { ageLabel, noReplyLabel } from "./waiting";

/** Cards shown before "+N more". */
const MAX_VISIBLE = 3;
const MINUTE = 60_000;
const HOUR = 60 * MINUTE;
const DAY = 24 * HOUR;
/** An at-time alert reads "now" until this long after the due time. */
const NOW_WINDOW = 2 * MINUTE;
const TICK_MS = 30_000;

const SNOOZES: { preset: SnoozePreset; label: string }[] = [
  { preset: "10m", label: "10 min" },
  { preset: "1h", label: "1 hour" },
  { preset: "tomorrow", label: "Tomorrow" },
];

export type WhenState = "soon" | "now" | "missed" | "snoozed" | "overdue" | "nudge" | "sweep" | "brief" | "meeting";

/** "10 min", "1 h 30 min", "2 d": a time span rounded to minutes. */
export function spanLabel(ms: number): string {
  const min = Math.max(1, Math.round(ms / MINUTE));
  if (min < 60) return `${min} min`;
  if (min < 24 * 60) {
    const h = Math.floor(min / 60);
    const m = min % 60;
    return m ? `${h} h ${m} min` : `${h} h`;
  }
  return `${Math.round(ms / DAY)} d`;
}

/** The sweep card's body: "3 people are still waiting on you — Priya, Sam, Ops channel". */
export function sweepText(people: string[]): string {
  const n = people.length;
  return `${n} ${n === 1 ? "person is" : "people are"} still waiting on you — ${people.join(", ")}`;
}

/** How long the wrap card stays, with Undo, after Move to tomorrow. */
const WRAP_UNDO_MS = 6000;

/** The wrap card's lines: done count, leftovers, "+N more", who waits, tomorrow. */
export function wrapLines(w: Wrap): string[] {
  const lines = [`Done today: ${w.done}`, ...(w.left ?? []).map((l) => l.text)];
  if (w.leftMore > 0) lines.push(`+${w.leftMore} more`);
  const people = w.people ?? [];
  if (people.length) lines.push(`Still waiting on you: ${people.join(", ")}`);
  if (w.tomorrow) lines.push(w.tomorrow);
  return lines;
}

/**
 * A meeting card's line, saying what really happens: "Transcribe this meeting? · Teams call",
 * "Recording · Teams call", "Live transcript · Teams call" or, after the call, "Transcribing · Teams call".
 */
export function meetingText(c: AlertCard): string {
  if (c.kind === "meeting-ask") return `Transcribe this meeting? · ${c.text}`;
  if (c.kind === "meeting-done") return `Transcribing · ${c.text}`;
  return c.phase === "live" ? `Live transcript · ${c.text}` : `Recording · ${c.text}`;
}

/** A meeting card kind. */
export function isMeetingCard(c: AlertCard): boolean {
  return c.kind === "meeting-ask" || c.kind === "meeting-live" || c.kind === "meeting-done";
}

/** What the card says: the item's text, or for the sweep, who is waiting. */
function cardText(c: AlertCard): string {
  if (isMeetingCard(c)) return meetingText(c);
  if (c.kind === "sweep") return c.wrap ? "Wrap up the day" : sweepText(c.people);
  return c.text;
}

/**
 * The card's time line: "in 10 min · 17:00", "now · 17:00",
 * "missed · was due 14:00", "snoozed · was due 14:00" or
 * "overdue 5m · 14:00"; a nudge reads "waiting 2 h · Priya" and the sweep
 * "end of day". It is recomputed every tick, so it stays true while the card
 * waits.
 */
/** A meeting heads-up's time line: "starts in 5 min · Room 4", "starting now · Teams". */
export function meetingWhen(c: AlertCard, now: Date): string {
  const diff = new Date(c.dueAt).getTime() - now.getTime();
  const when = diff >= MINUTE / 2 ? `starts in ${spanLabel(diff)}` : diff > -MINUTE ? "starting now" : "started";
  const where = (c.location ?? "").trim() || (c.joinUrl ? "online" : "");
  return where ? `${when} · ${where}` : when;
}

export function whenLabel(c: AlertCard, now: Date): { text: string; state: WhenState } {
  if (c.kind === "nudge") {
    return { text: `waiting ${ageLabel(new Date(c.waitingSince), now)} · ${personLabel(c.person)}`, state: "nudge" };
  }
  if (c.kind === "chase") return { text: noReplyLabel(new Date(c.waitingSince), now), state: "nudge" };
  if (c.kind === "sweep") return { text: "end of day", state: "sweep" };
  if (c.kind === "mail") return { text: "from Outlook", state: "sweep" };
  if (c.kind === "brief") return { text: "your day", state: "brief" };
  if (c.kind === "heads-up") return { text: meetingWhen(c, now), state: "soon" };
  if (c.kind === "meeting-ask") return { text: `meeting · ${timeLabel(new Date(c.dueAt), now)}`, state: "meeting" };
  if (c.kind === "meeting-live") return { text: `● recording · ${spanLabel(now.getTime() - new Date(c.dueAt).getTime())}`, state: "meeting" };
  if (c.kind === "meeting-done") return { text: `transcribing… ${c.progress ?? 0}%`, state: "meeting" };
  const due = new Date(c.dueAt);
  const at = timeLabel(due, now);
  const diff = due.getTime() - now.getTime();
  if (diff >= MINUTE / 2) return { text: `in ${spanLabel(diff)} · ${at}`, state: "soon" };
  if (c.missed) return { text: `missed · was due ${at}`, state: "missed" };
  if (-diff <= NOW_WINDOW) return { text: `now · ${at}`, state: "now" };
  if (c.snoozed) return { text: `snoozed · was due ${at}`, state: "snoozed" };
  return { text: `overdue ${agoLabel(due, now)} · ${at}`, state: "overdue" };
}

/** A meeting prep's people line: "With Priya, Sam, Ana +2"; "" with nobody. */
export function peopleLine(p: Prep): string {
  const people = p.people ?? [];
  if (!people.length) return "";
  return `With ${people.join(", ")}${p.more > 0 ? ` +${p.more}` : ""}`;
}

/** The 14 px icon of an open row, by what the item is. */
const PREP_ICONS: Record<PrepKind, string> = {
  promise: icons.hand,
  reply: icons.reply,
  waiting: icons.hourglass,
  task: icons.checkSquare,
};

/**
 * The heads-up card's prep block, under the subject: who is coming, the
 * invite's agenda lines, and "Open with them" rows that open their item.
 * Every line is one line with an ellipsis. Null when there is nothing to
 * show, so the card stays the plain heads-up.
 */
function prepBlock(p: Prep, id: string, open: (line: PrepLine) => void): HTMLElement | null {
  const people = peopleLine(p);
  const agenda = p.agenda ?? [];
  const rows = p.open ?? [];
  if (!people && !agenda.length && !rows.length) return null;
  const block = el("div", "alert-prep");
  if (people) block.append(el("p", "alert-prep-people", people));
  if (agenda.length) {
    const list = el("ul", "alert-prep-agenda");
    list.setAttribute("aria-label", "Agenda");
    for (const line of agenda) {
      const li = el("li", undefined, line);
      li.title = line;
      list.append(li);
    }
    block.append(list);
  }
  if (rows.length) {
    const label = el("p", "alert-prep-label", "Open with them");
    label.id = `${id}-label`;
    const group = el("div", "alert-prep-open");
    group.setAttribute("role", "group");
    group.setAttribute("aria-labelledby", label.id);
    for (const line of rows) {
      const row = el("button", "alert-prep-row");
      row.type = "button";
      row.title = line.text;
      row.setAttribute("aria-label", `Open: ${line.text}`);
      row.innerHTML = PREP_ICONS[line.kind] ?? icons.checkSquare;
      row.append(el("span", "alert-prep-row-text", line.text));
      row.addEventListener("click", () => open(line));
      group.append(row);
    }
    block.append(label, group);
  }
  return block;
}

const TEMPLATE = `
<main class="alert-app" id="alert-app" aria-label="Reminders">
  <div class="alert-content" id="alert-content">
    <div class="alert-stack" id="alert-stack" aria-live="polite"></div>
    <div class="alert-foot" id="alert-foot" hidden>
      <button class="btn btn-ghost alert-more" id="alert-more" type="button" aria-expanded="false" aria-controls="alert-stack"></button>
      <button class="btn btn-ghost alert-clear" id="alert-clear" type="button">Dismiss all</button>
    </div>
  </div>
</main>`;

interface CardView {
  card: AlertCard;
  node: HTMLElement;
  text: HTMLElement;
  close: HTMLButtonElement;
  when: HTMLElement;
  error: HTMLElement;
  snoozeBtn: HTMLButtonElement;
  snoozeRow: HTMLElement;
  leaving: boolean;
}

let seq = 0;

export function mountAlert(root: HTMLElement): void {
  document.documentElement.dataset.view = "alert";
  root.innerHTML = TEMPLATE;
  const content = root.querySelector<HTMLElement>("#alert-content")!;
  const stack = root.querySelector<HTMLElement>("#alert-stack")!;
  const foot = root.querySelector<HTMLElement>("#alert-foot")!;
  const more = root.querySelector<HTMLButtonElement>("#alert-more")!;
  const clear = root.querySelector<HTMLButtonElement>("#alert-clear")!;

  let queue: AlertCard[] = [];
  let expanded = false;
  let loaded = false;
  const views = new Map<string, CardView>();

  let reported = 0; // the height last sent to Go
  let holdShrinkUntil = 0; // performance.now() until which a shrink waits
  let shrinkTimer: number | undefined;

  /**
   * Sends the content height to Go, which resizes the window and keeps it
   * pinned bottom-right (so it grows and shrinks at its top edge). A shrink
   * waits while cards glide into the gap a closed card left; the cards sit
   * at the bottom of the window meanwhile, so the late resize moves nothing.
   */
  const reportHeight = () => {
    if (!loaded) return;
    const h = Math.ceil(content.getBoundingClientRect().height);
    const wait = holdShrinkUntil - performance.now();
    window.clearTimeout(shrinkTimer);
    if (h < reported && wait > 0) {
      shrinkTimer = window.setTimeout(reportHeight, wait);
      return;
    }
    reported = h;
    void api.resizeAlerts(h);
  };

  function buildCard(card: AlertCard): CardView {
    const id = `alert-${++seq}`;
    const label = cardText(card);
    const node = el("article", "alert-card");
    node.dataset.key = card.key;
    if (card.kind) node.dataset.kind = card.kind;
    node.setAttribute("aria-labelledby", `${id}-text`);
    node.setAttribute("aria-describedby", `${id}-when`);

    const head = el("div", "alert-head");
    const bell = el("span", "alert-bell");
    const isMeeting = isMeetingCard(card);
    bell.innerHTML = isMeeting ? icons.video : card.kind === "mail" ? icons.mail : card.kind === "brief" || card.kind === "heads-up" ? icons.calendarDay : card.kind ? icons.reply : icons.bell;
    const when = el("span", "alert-when");
    when.id = `${id}-when`;
    const close = el("button", "icon-btn alert-close");
    close.type = "button";
    close.setAttribute("aria-label", `Dismiss: ${label}`);
    close.innerHTML = icons.close;
    head.append(bell, when, close);

    const text = el("p", "alert-text", label);
    text.id = `${id}-text`;
    text.title = label;

    const meta = el("div", "alert-meta");
    for (const t of card.tags.filter((t) => t !== "inbox")) meta.append(tagChip(t));
    if (card.recurring) {
      const rep = el("span", "alert-repeat");
      rep.innerHTML = icons.repeat;
      rep.append(el("span", undefined, "repeats"));
      meta.append(rep);
    }

    const error = el("p", "alert-error");
    error.setAttribute("role", "alert");
    error.hidden = true;

    const actions = el("div", "alert-actions");
    const done = el("button", "btn btn-primary alert-btn");
    done.type = "button";
    done.innerHTML = icons.check;
    done.append(el("span", undefined, card.kind === "nudge" ? "Replied" : "Done"));
    const snoozeBtn = el("button", "btn btn-ghost alert-btn");
    snoozeBtn.type = "button";
    snoozeBtn.setAttribute("aria-expanded", "false");
    snoozeBtn.setAttribute("aria-controls", `${id}-snooze`);
    snoozeBtn.append(el("span", undefined, "Snooze"));
    snoozeBtn.insertAdjacentHTML("beforeend", icons.chevronDown);
    const open = el("button", "btn btn-ghost alert-btn");
    open.type = "button";
    open.append(el("span", undefined, "Open"));
    actions.append(done, snoozeBtn, open);

    const snoozeRow = el("div", "alert-snooze");
    snoozeRow.id = `${id}-snooze`;
    snoozeRow.setAttribute("role", "group");
    snoozeRow.setAttribute("aria-label", `Snooze ${label}`);
    snoozeRow.hidden = true;
    snoozeRow.append(el("span", "alert-snooze-label", "Snooze for"));
    for (const s of SNOOZES) {
      const b = el("button", "btn btn-ghost alert-btn", s.label);
      b.type = "button";
      b.addEventListener("click", () => void act(v, () => api.snooze(card.itemId, s.preset), true));
      snoozeRow.append(b);
    }

    node.append(head, text);
    if (meta.childElementCount) node.append(meta);
    node.append(error, actions, snoozeRow);

    const v: CardView = { card, node, text, close, when, error, snoozeBtn, snoozeRow, leaving: false };
    if (card.kind === "mail") {
      // The client email summary: the replies were added quietly; Open list
      // shows them (the Waiting section).
      const openList = el("button", "btn btn-primary alert-btn");
      openList.type = "button";
      openList.append(el("span", undefined, "Open list"));
      actions.replaceChildren(openList);
      snoozeRow.remove();
      openList.addEventListener("click", () => {
        void api.openList("").catch(() => undefined);
        void act(v, () => api.dismissAlert(card.key), false);
      });
    }
    if (card.kind === "heads-up") {
      // A meeting heads-up: Join (when there is a link), Open in Outlook;
      // the close button dismisses it.
      const buttons: HTMLButtonElement[] = [];
      if (card.joinUrl) {
        const join = el("button", "btn btn-primary alert-btn");
        join.type = "button";
        join.innerHTML = icons.external;
        join.append(el("span", undefined, "Join"));
        join.addEventListener("click", () => {
          void api.openURL(card.joinUrl).catch(() => undefined);
          void act(v, () => api.dismissAlert(card.key), false);
        });
        buttons.push(join);
      }
      const open = el("button", `btn ${card.joinUrl ? "btn-ghost" : "btn-primary"} alert-btn`);
      open.type = "button";
      open.append(el("span", undefined, "Open in Outlook"));
      open.addEventListener("click", async () => {
        try {
          await api.calendar.openMeeting(card.entryId);
          void act(v, () => api.dismissAlert(card.key), false);
        } catch (err) {
          v.error.textContent = errorText(err);
          v.error.hidden = false;
        }
      });
      buttons.push(open);
      actions.replaceChildren(...buttons);
      snoozeRow.remove();
      // Meeting prep under the subject; a row opens its item in the list
      // window's panel and closes the card, like a reminder's Open.
      const prep = card.prep
        ? prepBlock(card.prep, `${id}-prep`, (line) => {
            void api.openList(line.id).catch(() => undefined);
            void act(v, () => api.dismissAlert(card.key), false);
          })
        : null;
      if (prep) text.after(prep);
    }
    if (card.kind === "chase") {
      // A reply a client owes: the email, Got it (they answered), Tomorrow;
      // the close button dismisses it.
      const openMail = el("button", "btn btn-ghost alert-btn");
      openMail.type = "button";
      openMail.innerHTML = icons.external;
      openMail.append(el("span", undefined, "Open in Outlook"));
      openMail.addEventListener("click", async () => {
        try {
          await api.mail.openInOutlook(card.itemId);
          void act(v, () => api.dismissAlert(card.key), false);
        } catch (err) {
          v.error.textContent = errorText(err);
          v.error.hidden = false;
        }
      });
      const tomorrow = el("button", "btn btn-ghost alert-btn");
      tomorrow.type = "button";
      tomorrow.innerHTML = icons.snooze;
      tomorrow.append(el("span", undefined, "Tomorrow"));
      tomorrow.addEventListener("click", () => void act(v, () => api.chaseTomorrow(card.itemId), true));
      done.querySelector("span")!.textContent = "Got it";
      actions.replaceChildren(openMail, done, tomorrow);
      snoozeRow.remove();
    }
    if (card.kind === "sweep") {
      // The end-of-day wrap: not about one item. Move to tomorrow keeps the
      // card (Go drops only the moved items' cards) and offers Undo.
      const wrap = card.wrap;
      const btn = (label: string, primary: boolean, icon = "") => {
        const b = el("button", `btn ${primary ? "btn-primary" : "btn-ghost"} alert-btn`);
        b.type = "button";
        if (icon) b.innerHTML = icon;
        b.append(el("span", undefined, label));
        return b;
      };
      const openList = btn("Open list", !wrap);
      openList.addEventListener("click", () => {
        void api.openList("").catch(() => undefined);
        void act(v, () => api.dismissAlert(card.key), false);
      });
      snoozeRow.remove();
      if (!wrap) {
        actions.replaceChildren(openList);
      } else {
        const left = wrap.left ?? [];
        const lines = wrapLines(wrap);
        const list = el("ul", "alert-wrap");
        lines.forEach((line, i) => {
          const li = el("li");
          const l = left[i - 1];
          if (l) {
            const item = el("button", "alert-wrap-item", line);
            item.type = "button";
            item.title = line;
            item.addEventListener("click", () => {
              void api.openList(l.id).catch(() => undefined);
              void act(v, () => api.dismissAlert(card.key), false);
            });
            li.append(item);
          } else {
            li.textContent = line;
          }
          list.append(li);
        });
        text.after(list);
        const move = btn("Move to tomorrow", true, icons.snooze);
        const openDay = btn("Open My day", !left.length);
        openDay.addEventListener("click", () => {
          void api.openMyDay().catch(() => undefined);
          void act(v, () => api.dismissAlert(card.key), false);
        });
        actions.replaceChildren(...(left.length ? [move, openDay, openList] : [openDay, openList]));
        let timer = 0;
        close.addEventListener("click", () => window.clearTimeout(timer));
        move.addEventListener("click", async () => {
          move.disabled = true;
          try {
            const moved = await api.moveToTomorrow(wrap.leftIds?.length ? wrap.leftIds : left.map((l) => l.id));
            v.error.hidden = true;
            const msg = moved.length ? `Moved ${moved.length} to tomorrow` : "Nothing left to move";
            text.textContent = msg;
            text.title = msg;
            list.hidden = true;
            if (moved.length) {
              const undo = btn("Undo", true);
              actions.replaceChildren(undo);
              undo.addEventListener("click", () => {
                window.clearTimeout(timer);
                void act(v, async () => {
                  await api.restoreTimes(moved);
                  await api.dismissAlert(card.key);
                }, false);
              });
            } else {
              actions.replaceChildren();
            }
            timer = window.setTimeout(() => {
              // Even when the card sits in the "+N more" overflow; skip only if it already left.
              if (queue.some((c) => c.key === card.key)) void act(v, () => api.dismissAlert(card.key), false);
            }, WRAP_UNDO_MS);
          } catch (err) {
            move.disabled = false;
            v.error.textContent = errorText(err);
            v.error.hidden = false;
          }
        });
      }
    }
    if (card.kind === "brief") {
      // The morning brief: the local AI's summary of the day, or today's
      // counts; Open My day shows the day. A summary gets more lines.
      text.classList.add("alert-text-brief");
      const openDay = el("button", "btn btn-primary alert-btn");
      openDay.type = "button";
      openDay.innerHTML = icons.calendarDay;
      openDay.append(el("span", undefined, "Open My day"));
      actions.replaceChildren(openDay);
      snoozeRow.remove();
      openDay.addEventListener("click", () => {
        void api.openMyDay().catch(() => undefined);
        void act(v, () => api.dismissAlert(card.key), false);
      });
    }
    // × and Esc: "Not this one" on the ask card, otherwise just hide it.
    let dismiss = () => api.dismissAlert(card.key);
    if (isMeeting) {
      // Not about an item: the ask card's answers, or the live card's Stop.
      const session = card.meeting ?? "";
      snoozeRow.remove();
      meta.remove();
      const btn = (label: string, primary: boolean, run: () => Promise<void>, icon = "") => {
        const b = el("button", `btn ${primary ? "btn-primary" : "btn-ghost"} alert-btn`);
        b.type = "button";
        if (icon) b.innerHTML = icon;
        b.append(el("span", undefined, label));
        b.addEventListener("click", () => void act(v, run, false));
        return b;
      };
      if (card.kind === "meeting-ask") {
        dismiss = () => api.meeting.answer(session, "skip");
        const hint = el("p", "alert-meeting-hint", "Recorded and transcribed on this computer only. Let the others know.");
        node.insertBefore(hint, error);
        actions.replaceChildren(
          btn("Transcribe", true, () => api.meeting.answer(session, "transcribe"), icons.mic),
          btn("Not this one", false, () => api.meeting.answer(session, "skip")),
          btn("Always for Teams", false, () => api.meeting.answer(session, "always")),
        );
      } else {
        // Open shows the task with its (live) transcript; the card stays.
        const openBtn = el("button", "btn btn-ghost alert-btn");
        openBtn.type = "button";
        openBtn.append(el("span", undefined, "Open"));
        openBtn.addEventListener("click", () => void api.openList(`transcript:${session}`).catch(() => undefined));
        if (card.kind === "meeting-live") actions.replaceChildren(btn("Stop", true, () => api.meeting.stop(), icons.stop), openBtn);
        else actions.replaceChildren(openBtn);
      }
      close.setAttribute("aria-label", card.kind === "meeting-ask" ? `Not this one: ${label}` : `Hide: ${label}`);
    }
    done.addEventListener("click", () => void act(v, () => api.done(card.itemId), true));
    snoozeBtn.addEventListener("click", () => toggleSnooze(v));
    open.addEventListener("click", () => {
      void api.openList(card.itemId).catch(() => undefined);
      void act(v, () => api.dismissAlert(card.key), false);
    });
    close.addEventListener("click", () => void act(v, dismiss, false));
    node.addEventListener("keydown", (e) => {
      if (e.key !== "Escape") return;
      e.preventDefault();
      if (!v.snoozeRow.hidden) {
        toggleSnooze(v, false);
        v.snoozeBtn.focus();
      } else {
        void act(v, dismiss, false);
      }
    });
    return v;
  }

  function toggleSnooze(v: CardView, show = v.snoozeRow.hidden): void {
    v.snoozeRow.hidden = !show;
    v.snoozeBtn.setAttribute("aria-expanded", String(show));
    if (show) v.snoozeRow.querySelector<HTMLButtonElement>("button")?.focus();
  }

  /**
   * Runs a card action. The card (and, for item actions, every card of the
   * same item) fades out while Go applies it; Go then sends the new queue.
   * On failure the card comes back with the error.
   */
  async function act(v: CardView, call: () => Promise<void>, wholeItem: boolean): Promise<void> {
    if (v.leaving) return;
    const targets = [...views.values()].filter((o) => o === v || (wholeItem && o.card.itemId === v.card.itemId));
    const hadFocus = targets.some((t) => t.node.contains(document.activeElement));
    targets.forEach((t) => {
      t.leaving = true;
      t.node.classList.add("is-leaving");
    });
    const fade = new Promise((r) => window.setTimeout(r, motionMs("--dur-alert-exit")));
    try {
      await call();
      await fade;
      const gone = new Set(targets.map((t) => t.card.key));
      queue = queue.filter((c) => !gone.has(c.key));
      render(hadFocus);
    } catch (err) {
      await fade;
      targets.forEach((t) => {
        t.leaving = false;
        t.node.classList.remove("is-leaving");
      });
      v.error.textContent = errorText(err);
      v.error.hidden = false;
      reportHeight();
    }
  }

  function refreshTimes(): void {
    const now = new Date();
    for (const v of views.values()) {
      const w = whenLabel(v.card, now);
      v.when.textContent = w.text;
      v.node.dataset.when = w.state;
    }
  }

  /** Renders the queue newest first, reusing card nodes by key. */
  function render(restoreFocus = false): void {
    const app = root.querySelector("#alert-app")!;
    const focusWasIn = app.contains(document.activeElement);
    // FLIP: where each card is now, so the others close a gap smoothly.
    const before = canAnimate(stack) ? measure(Array.from(stack.children)) : null;
    let removed = false;
    let entering = 0; // new cards this render: their entrances cascade
    const fresh: HTMLElement[] = [];
    const live = new Set(queue.map((c) => c.key));
    for (const [key, v] of views) {
      if (!live.has(key)) {
        removed ||= v.node.isConnected;
        v.node.remove();
        views.delete(key);
      }
    }
    const ordered = [...queue].reverse();
    if (ordered.length <= MAX_VISIBLE) expanded = false;
    const shown = expanded ? ordered : ordered.slice(0, MAX_VISIBLE);
    let prev: HTMLElement | null = null;
    for (const card of shown) {
      let v = views.get(card.key);
      if (!v) {
        v = buildCard(card);
        views.set(card.key, v);
        const node = v.node;
        node.style.setProperty("--stagger-i", String(entering++));
        fresh.push(node);
        node.classList.add("is-entering");
        // The edge-bar glow (on ::after) outlasts the slide-in; dropping the
        // class when the slide-in ends would cut the glow short.
        const settle = (e: AnimationEvent) => {
          if (e.animationName !== "alert-glow") return;
          node.classList.remove("is-entering");
          node.removeEventListener("animationend", settle);
          node.removeEventListener("animationcancel", settle);
        };
        node.addEventListener("animationend", settle);
        node.addEventListener("animationcancel", settle);
      }
      // A card's text can change while it shows (the morning brief's summary
      // arriving after its counts).
      const label = cardText(card);
      if (label !== cardText(v.card)) {
        v.text.textContent = label;
        v.text.title = label;
        v.close.setAttribute("aria-label", `Dismiss: ${label}`);
      }
      v.card = card;
      v.when.textContent = whenLabel(card, new Date()).text; // a meeting card's progress
      const want: ChildNode | null = prev ? prev.nextSibling : stack.firstChild;
      if (want !== v.node) stack.insertBefore(v.node, want);
      prev = v.node;
    }
    // Cards beyond the visible ones are detached but kept, so expanding
    // doesn't replay their entrance.
    const shownKeys = new Set(shown.map((c) => c.key));
    for (const [key, v] of views) {
      if (!shownKeys.has(key) && v.node.isConnected) {
        removed = true;
        v.node.remove();
      }
    }
    // Only a removal glides: the window keeps its size meanwhile (see
    // reportHeight). An added card grows the window at its top edge, which
    // already keeps the other cards still on screen.
    if (before && removed) {
      const cards = Array.from(stack.children) as HTMLElement[];
      for (const c of cards) stopGlide(c);
      const after = measure(cards);
      let moved = false;
      const timing = { duration: motionMs("--dur-glide"), easing: easing("--ease-spring") };
      for (const c of cards) {
        const first = before.get(c);
        if (!first) continue;
        glide(c, first, after.get(c), timing);
        moved ||= Math.abs(first.top - after.get(c)!.top) >= 0.5;
      }
      if (moved) for (const n of fresh) n.classList.add("is-after-gap");
      holdShrinkUntil = performance.now() + motionMs("--dur-glide");
    }
    const hidden = ordered.length - shown.length;
    foot.hidden = ordered.length < 2;
    more.hidden = ordered.length <= MAX_VISIBLE;
    more.textContent = expanded ? "Show less" : `+${hidden} more`;
    more.setAttribute("aria-expanded", String(expanded));
    refreshTimes();
    // A removed card or the hidden "+N more" took focus with it.
    if (restoreFocus || (focusWasIn && !app.contains(document.activeElement)) || (more.hidden && document.activeElement === more)) {
      const first = stack.querySelector<HTMLButtonElement>(".alert-card .btn-primary");
      (first ?? (foot.hidden ? null : more))?.focus({ preventScroll: true });
    }
    // Report now: while the window is hidden, WebView2 runs no animation
    // frames or ResizeObserver callbacks, and Go shows the window only after
    // this report. getBoundingClientRect forces layout even when hidden.
    // The next frame reports again in case fonts or styles settle late.
    reportHeight();
    requestAnimationFrame(reportHeight);
  }

  function setQueue(q: AlertCard[] | null): void {
    queue = (q ?? []).map((c) => ({ ...c, tags: c.tags ?? [], people: c.people ?? [] }));
    render();
  }

  more.addEventListener("click", () => {
    expanded = !expanded;
    render();
    more.focus({ preventScroll: true });
  });
  clear.addEventListener("click", () => void api.dismissAlerts().catch(() => undefined));

  on<AlertCard[] | null>(events.alertsShow, (q) => {
    loaded = true;
    setQueue(q);
  });
  window.setInterval(refreshTimes, TICK_MS);
  // Expanding, the snooze row, an error or font loading change the height.
  new ResizeObserver(reportHeight).observe(content);

  void api
    .pendingAlerts()
    .then((q) => {
      loaded = true;
      setQueue(q);
    })
    .catch(() => {
      loaded = true;
      setQueue([]);
    });
}
