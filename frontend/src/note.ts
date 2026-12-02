// Quick notes (quick notes design): the pure helpers shared by the capture
// box's note mode and the list's Notes view.
import type { Item } from "./api";

/** The largest clipboard text taken as a note body (exclusive). */
export const CLIP_MAX = 20000;

const NOTE_PREFIX = /^\s*note:\s*/i;
const FENCE = "```";
const FENCE_LINE = /^\s*```/;

/** Whether s is a note line: its first non-space characters are "note:", any case. */
export function isNoteLine(s: string): boolean {
  return NOTE_PREFIX.test(s);
}

/** The text after the note: prefix, trimmed (tags included). */
export function noteTitleText(s: string): string {
  return s.replace(NOTE_PREFIX, "").trim();
}

/**
 * A note body from pasted or clipboard text: kept as is when it already has a
 * ``` fence, otherwise one fenced code block. Line endings become \n and
 * trailing blank space is dropped.
 */
export function wrapBody(text: string): string {
  const t = text.replace(/\r\n?/g, "\n");
  if (t.includes(FENCE)) return t;
  return `${FENCE}\n${t.replace(/\s+$/, "")}\n${FENCE}`;
}

/** The clipboard as a body: null when empty or CLIP_MAX characters or more. */
export function clipBody(text: string | null | undefined): string | null {
  if (!text || text.trim() === "" || text.length >= CLIP_MAX) return null;
  return wrapBody(text);
}

/**
 * The content of the first fenced block, without the fences; null when there
 * is none or it is empty. The closing fence is a line starting with ```, so a
 * ``` inside a code line doesn't end the block.
 */
export function firstCode(md: string): string | null {
  const m = /^[ \t]*```[^\n]*\n([\s\S]*?)^[ \t]*```/m.exec(md.replace(/\r\n?/g, "\n"));
  if (!m) return null;
  const code = m[1].replace(/\n$/, "");
  return code.trim() === "" ? null : code;
}

/** What Copy copies: the first code block, else the whole body, else the title. */
export function copyText(it: Item): string {
  const description = it.description ?? "";
  return firstCode(description) ?? (description.trim() || it.text);
}

const LINE_MARKERS = /^(?:#{1,6}\s+|>\s?|[-*+]\s+|\d{1,3}[.)]\s+|\[[ xX]\]\s+)+/;

/**
 * One line standing for a body: its first non-empty line with Markdown
 * markers stripped. Fence lines are skipped, so a body starting with a code
 * block shows its first code line.
 */
export function excerpt(md: string): string {
  for (const raw of md.split(/\r\n|\r|\n/)) {
    if (FENCE_LINE.test(raw)) continue;
    const line = raw.trim().replace(LINE_MARKERS, "").replace(/\*\*|__|`/g, "").trim();
    if (line !== "") return line;
  }
  return "";
}

/** The first n lines of a body for the capture preview, fence lines left out. */
export function bodyLines(body: string, n: number): { lines: string[]; more: boolean } {
  const all = body.split("\n").filter((l) => !FENCE_LINE.test(l));
  while (all.length > 0 && all[0].trim() === "") all.shift();
  return { lines: all.slice(0, n), more: all.length > n };
}
