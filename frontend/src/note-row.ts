// One quick note in the list window (the Notes view, and the NOTES section of
// a List search): a file-text icon where a task has its checkbox, the title,
// a one-line excerpt of the body in --fg-muted (code in mono), then Copy and
// the ⋯ button. list.ts keys and reuses the element like a task row.
import type { Item } from "./api";
import { el } from "./dom";
import { icons } from "./icons";
import { excerpt } from "./note";

/** The row's one-line excerpt: the body's first non-empty line, and whether it is code. */
export function noteExcerpt(md: string): { text: string; code: boolean } {
  let inFence = false;
  for (const raw of md.split(/\r\n|\r|\n/)) {
    if (/^\s*```/.test(raw)) {
      inFence = !inFence;
      continue;
    }
    if (raw.trim() === "") continue;
    return inFence ? { text: raw.trim(), code: true } : { text: excerpt(raw), code: false };
  }
  return { text: "", code: false };
}

/** Everything a note row's content depends on; equal signatures need no refill. */
export function noteSignature(it: Item): string {
  return JSON.stringify(["note", it.text, it.description ?? "", it.tags]);
}

/** Creates an empty note row; fillNoteRow renders its content. */
export function createNoteRow(it: Item): HTMLElement {
  const row = el("div", "row");
  row.setAttribute("role", "listitem");
  row.tabIndex = -1;
  row.dataset.id = it.id;
  row.dataset.kind = "note";
  return row;
}

/** (Re)renders the note row's content from it. */
export function fillNoteRow(row: HTMLElement, it: Item): void {
  row.dataset.id = it.id;
  row.dataset.kind = "note";
  row.classList.remove("is-editing", "is-completing");

  const icon = el("span", "row-icon");
  icon.innerHTML = icons.fileText;

  const main = el("span", "row-main");
  const text = el("span", "row-text", it.text);
  text.title = it.text;
  main.append(text);
  const ex = noteExcerpt(it.description ?? "");
  if (ex.text) {
    const span = el("span", "row-excerpt", ex.text);
    span.classList.toggle("is-code", ex.code);
    span.title = ex.text;
    main.append(span);
  }

  const copy = el("button", "row-copy");
  copy.type = "button";
  copy.tabIndex = -1;
  copy.setAttribute("aria-label", `Copy ${it.text}`);
  copy.title = "Copy (C)";
  copy.innerHTML = icons.copy;

  const more = el("button", "row-more");
  more.type = "button";
  more.tabIndex = -1;
  more.setAttribute("aria-label", `Actions for ${it.text}`);
  more.setAttribute("aria-haspopup", "menu");
  more.setAttribute("aria-expanded", "false");
  more.innerHTML = icons.more;

  row.replaceChildren(icon, main, copy, more);
}
