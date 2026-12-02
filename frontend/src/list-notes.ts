// The list window's Notes view (quick notes design, "List window: the Notes
// view" and "Search"): the pure parts list.ts uses for its third view and for
// the NOTES section of a List search.
import type { Item, NoteGroup } from "./api";
import { el, keycaps } from "./dom";

/** A list focus that opens the Notes view on a note: "note:<id>" (the capture box's Ctrl+Enter). */
export const NOTE_FOCUS = "note:";

/** The title "+ New note" and the n key give a new note. */
export const NEW_NOTE_TITLE = "Untitled note";

/** How long the "Copied" toast stays. */
export const COPY_TOAST_MS = 1500;

/** Whether every term occurs in the note's title, body or "#tags". */
export function noteMatches(it: Item, terms: string[]): boolean {
  if (terms.length === 0) return true;
  const hay = `${it.text} ${it.description ?? ""} ${(it.tags ?? []).map((t) => `#${t}`).join(" ")}`.toLowerCase();
  return terms.every((t) => hay.includes(t));
}

/** The notes matching terms, each once (a note sits under every tag it has), A→Z by title. */
export function searchNotes(groups: NoteGroup[], terms: string[]): Item[] {
  const seen = new Set<string>();
  const out: Item[] = [];
  for (const g of groups) {
    for (const it of g.notes) {
      if (seen.has(it.id) || !noteMatches(it, terms)) continue;
      seen.add(it.id);
      out.push(it);
    }
  }
  return out.sort((a, b) => a.text.toLowerCase().localeCompare(b.text.toLowerCase()));
}

/** The capture line of a new note: tagged with the project searched for, when the search is exactly one #tag. */
export function newNoteTitle(query: string): string {
  const m = /^#([^\s#]+)$/.exec(query.trim());
  return m ? `${NEW_NOTE_TITLE} #${m[1]}` : NEW_NOTE_TITLE;
}

/** The Notes view's empty state, with the capture hotkey as keycaps. */
export function notesEmptyText(hotkey: string): (string | Node)[] {
  return ["No notes yet. Type ", el("code", undefined, "note:"), " in the capture box (", keycaps(hotkey), "), or press ", el("kbd", undefined, "N"), "."];
}
