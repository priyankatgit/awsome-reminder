// The details panel's Transcript section (meeting notes): a collapsible,
// searchable view of a #meeting task's transcript.md attachment, with Copy.
// The file is loaded the first time the section opens. While a meeting is
// recording (or just recorded), it shows the live transcript instead.
import { api, errorText, events, on, type Attachment } from "../api";
import { el } from "../dom";
import { icons } from "../icons";

/** One line of a transcript: "[11:32] Me: …". */
export interface TranscriptLine {
  time: string;
  who: string;
  text: string;
}

const LINE = /^\[(\d{1,2}:\d{2})\] ([^:]+): (.*)$/;

/** The script lines of a transcript.md (its title and blank lines skipped). */
export function parseTranscript(md: string): TranscriptLine[] {
  const out: TranscriptLine[] = [];
  for (const raw of md.split(/\r?\n/)) {
    const m = LINE.exec(raw.trim());
    if (m) out.push({ time: m[1], who: m[2], text: m[3] });
  }
  return out;
}

/** Lines whose text or speaker contains every word of query (case-insensitive). */
export function filterLines(lines: TranscriptLine[], query: string): TranscriptLine[] {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean);
  if (words.length === 0) return lines;
  return lines.filter((l) => {
    const hay = `${l.who} ${l.text}`.toLowerCase();
    return words.every((w) => hay.includes(w));
  });
}

/** The transcript attachment of an item: its newest Markdown attachment. */
export function transcriptOf(atts: Attachment[]): Attachment | null {
  const md = atts.filter((a) => a.mime === "text/markdown" && !a.deleted);
  return md.length ? md[md.length - 1] : null;
}

/** Appends text to parent with each match of words wrapped in <mark>. */
function highlight(parent: HTMLElement, text: string, words: string[]): void {
  if (words.length === 0) {
    parent.append(text);
    return;
  }
  const re = new RegExp(`(${words.map((w) => w.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")).join("|")})`, "gi");
  for (const part of text.split(re)) {
    if (!part) continue;
    if (words.some((w) => w.toLowerCase() === part.toLowerCase())) parent.append(el("mark", undefined, part));
    else parent.append(part);
  }
}

/** A line's time in ms, for ordering (Go writes RFC 3339 with trimmed fractions, so strings do not sort). */
const when = (l: { at?: string }) => (l.at ? Date.parse(l.at) : 0);

/** "23:53" for a live line's time. */
export function clockLabel(iso: string): string {
  const d = new Date(iso);
  return `${String(d.getHours()).padStart(2, "0")}:${String(d.getMinutes()).padStart(2, "0")}`;
}

/** A live line (internal/meeting Line) as the section shows it. */
export function liveLine(l: { at: string; who: string; text: string }): TranscriptLine & { at: string } {
  return { at: l.at, time: clockLabel(l.at), who: l.who, text: l.text };
}

/** The lines as plain text, as the transcript file writes them. */
export function linesText(lines: TranscriptLine[]): string {
  return lines.map((l) => `[${l.time}] ${l.who}: ${l.text}`).join("\n\n") + "\n";
}

/** Within this many pixels of the bottom counts as "reading the newest". */
const NEAR_END = 24;

export interface TranscriptSection {
  root: HTMLElement;
  /** Shows the section for an attachment (null hides it, unless live). */
  show(attId: string | null): void;
  /**
   * Shows the live transcript of a meeting (its task ID) instead: open, and
   * kept scrolled to the newest line. recording is false once the call is over.
   */
  showLive(session: string, recording: boolean): void;
  /** Opens the section (a description link, or the card's Open) and scrolls to it. */
  open(attId?: string): void;
}

type Source = { kind: "file"; att: string } | { kind: "live"; session: string } | null;

export function mountTranscript(): TranscriptSection {
  const root = el("details", "panel-transcript");
  root.hidden = true;
  const summary = el("summary", "panel-transcript-summary");
  const label = el("span", "pf-label", "Transcript");
  const badge = el("span", "panel-transcript-live", "● Live");
  badge.hidden = true;
  const count = el("span", "panel-transcript-count");
  summary.append(label, badge, count);
  const tools = el("div", "panel-transcript-tools");
  const search = el("input", "input panel-transcript-search");
  search.type = "search";
  search.placeholder = "Search the transcript";
  search.setAttribute("aria-label", "Search the transcript");
  const copy = el("button", "btn btn-ghost");
  copy.type = "button";
  copy.innerHTML = `${icons.copy}<span>Copy</span>`;
  tools.append(search, copy);
  const list = el("ol", "panel-transcript-lines");
  list.setAttribute("aria-label", "Transcript lines");
  const note = el("p", "field-help panel-transcript-note");
  note.setAttribute("role", "status");
  root.append(summary, tools, note, list);

  let src: Source = null;
  let text = "";
  let lines: (TranscriptLine & { at?: string })[] = [];
  let loaded = ""; // the source key whose lines are on show
  let recording = false;
  let seq = 0;
  const keyOf = (s: Source) => (s ? `${s.kind}:${s.kind === "file" ? s.att : s.session}` : "");

  const liveNote = () =>
    recording ? "Live: updates as people speak. The full transcript is made after the call." : "Live preview: the full transcript is on its way.";

  const atEnd = () => list.scrollHeight - list.scrollTop - list.clientHeight <= NEAR_END;
  // Like the capture box's keepEndInView: the newest line stays in view.
  const keepEndInView = () => {
    list.scrollTop = list.scrollHeight;
    requestAnimationFrame(() => {
      list.scrollTop = list.scrollHeight;
    });
  };

  const render = (follow = false) => {
    const words = search.value.toLowerCase().split(/\s+/).filter(Boolean);
    const shown = filterLines(lines, search.value);
    list.replaceChildren(
      ...shown.map((l) => {
        const li = el("li", "panel-transcript-line");
        li.dataset.who = l.who === "Me" ? "me" : "others";
        li.append(el("span", "panel-transcript-time", l.time), el("span", "panel-transcript-who", l.who));
        const t = el("span", "panel-transcript-text");
        highlight(t, l.text, words);
        li.append(t);
        return li;
      }),
    );
    count.textContent = loaded ? `${lines.length} ${lines.length === 1 ? "line" : "lines"}` : "";
    const live = src?.kind === "live";
    if (loaded && words.length && shown.length === 0) note.textContent = "No line matches.";
    else if (loaded && words.length) note.textContent = `${shown.length} of ${lines.length} lines`;
    else if (live && loaded) note.textContent = lines.length ? liveNote() : `${liveNote()} Nothing yet.`;
    else if (loaded) note.textContent = "";
    if (follow) keepEndInView();
  };

  const load = async () => {
    const s = src;
    if (!s || loaded === keyOf(s)) return;
    const my = ++seq;
    note.textContent = "Loading…";
    try {
      if (s.kind === "file") {
        const md = await api.meeting.transcript(s.att);
        if (my !== seq) return;
        text = md;
        lines = parseTranscript(md);
      } else {
        const got = await api.meeting.liveTranscript(s.session);
        if (my !== seq) return;
        // Lines that arrived while this loaded are kept.
        const seen = new Set(lines.map((l) => `${l.at}|${l.who}|${l.text}`));
        lines = [...got.map(liveLine).filter((l) => !seen.has(`${l.at}|${l.who}|${l.text}`)), ...lines];
        lines.sort((a, b) => when(a) - when(b));
      }
      loaded = keyOf(s);
      render(s.kind === "live");
    } catch (err) {
      if (my === seq) note.textContent = errorText(err);
    }
  };

  // New live lines, for whichever meeting is on show.
  on<{ session: string; line: { at: string; who: string; text: string } }>(events.meetingLive, (e) => {
    if (src?.kind !== "live" || e.session !== src.session) return;
    const follow = atEnd();
    const l = liveLine(e.line);
    const i = lines.findIndex((x) => when(x) > when(l)); // Others' lines can land just before Me's
    if (i < 0) lines.push(l);
    else lines.splice(i, 0, l);
    if (loaded) render(follow);
  });

  root.addEventListener("toggle", () => {
    if (root.open) void load();
  });
  search.addEventListener("input", () => render());
  search.addEventListener("keydown", (e) => {
    if (e.key === "Escape" && search.value) {
      e.stopPropagation(); // clear the search, don't close the panel
      search.value = "";
      render();
    }
  });
  copy.addEventListener("click", async () => {
    await load();
    if (!src || loaded !== keyOf(src)) return; // the load failed: its message stays
    try {
      await navigator.clipboard.writeText(src.kind === "file" ? text : linesText(lines));
      note.textContent = "Copied the transcript.";
    } catch (err) {
      note.textContent = `Couldn't copy: ${errorText(err)}`;
    }
  });

  const reset = (next: Source) => {
    src = next;
    seq++;
    loaded = "";
    text = "";
    lines = [];
    list.replaceChildren();
    search.value = "";
    note.textContent = "";
    count.textContent = "";
    badge.hidden = next?.kind !== "live" || !recording;
    root.hidden = next === null;
  };

  return {
    root,
    show(id) {
      if (src?.kind === "file" && src.att === id) return;
      if (id === null && src === null) return;
      recording = false;
      // The file replacing the live view the user is reading stays open.
      const keepOpen = src?.kind === "live" && root.open && id !== null;
      reset(id === null ? null : { kind: "file", att: id });
      root.open = keepOpen;
      if (keepOpen) void load();
    },
    showLive(session, rec) {
      const same = src?.kind === "live" && src.session === session;
      recording = rec;
      badge.hidden = !rec;
      if (same) {
        if (loaded) render();
        return;
      }
      reset({ kind: "live", session });
      root.open = true; // a meeting going on: show it at once
      void load();
    },
    open(id) {
      if (id) this.show(id);
      root.open = true;
      void load();
      root.scrollIntoView?.({ block: "nearest" });
    },
  };
}
