// The details panel's Transcript section (meeting notes): a collapsible,
// searchable view of a #meeting task's transcript.md attachment, with Copy.
// The file is loaded the first time the section opens.
import { api, errorText, type Attachment } from "../api";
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

export interface TranscriptSection {
  root: HTMLElement;
  /** Shows the section for an attachment (null hides it). */
  show(attId: string | null): void;
  /** Opens the section (a description link) and scrolls to it. */
  open(attId: string): void;
}

export function mountTranscript(): TranscriptSection {
  const root = el("details", "panel-transcript");
  root.hidden = true;
  const summary = el("summary", "panel-transcript-summary");
  const label = el("span", "pf-label", "Transcript");
  const count = el("span", "panel-transcript-count");
  summary.append(label, count);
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

  let att: string | null = null;
  let text = "";
  let lines: TranscriptLine[] = [];
  let loaded: string | null = null; // the attachment whose text is on show
  let seq = 0;

  const render = () => {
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
    if (loaded && words.length && shown.length === 0) note.textContent = "No line matches.";
    else if (loaded && words.length) note.textContent = `${shown.length} of ${lines.length} lines`;
    else if (loaded) note.textContent = "";
  };

  const load = async () => {
    if (!att || loaded === att) return;
    const my = ++seq;
    const id = att;
    note.textContent = "Loading…";
    try {
      const md = await api.meeting.transcript(id);
      if (my !== seq) return;
      text = md;
      lines = parseTranscript(md);
      loaded = id;
      count.textContent = `${lines.length} ${lines.length === 1 ? "line" : "lines"}`;
      note.textContent = "";
      render();
    } catch (err) {
      if (my === seq) note.textContent = errorText(err);
    }
  };

  root.addEventListener("toggle", () => {
    if (root.open) void load();
  });
  search.addEventListener("input", render);
  search.addEventListener("keydown", (e) => {
    if (e.key === "Escape" && search.value) {
      e.stopPropagation(); // clear the search, don't close the panel
      search.value = "";
      render();
    }
  });
  copy.addEventListener("click", async () => {
    await load();
    if (!att || loaded !== att) return; // the load failed: its message stays
    try {
      await navigator.clipboard.writeText(text);
      note.textContent = "Copied the transcript.";
    } catch (err) {
      note.textContent = `Couldn't copy: ${errorText(err)}`;
    }
  });

  return {
    root,
    show(id) {
      if (id === att) return;
      att = id;
      seq++;
      loaded = null;
      text = "";
      lines = [];
      list.replaceChildren();
      search.value = "";
      note.textContent = "";
      count.textContent = "";
      root.hidden = id === null;
      root.open = false;
    },
    open(id) {
      this.show(id);
      root.open = true;
      void load();
      root.scrollIntoView?.({ block: "nearest" });
    },
  };
}
