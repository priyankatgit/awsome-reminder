// Note mode of the capture box (quick notes design, "Capture box"): a line
// starting with note: saves a note. Entering note mode reads the clipboard
// once; when it fits, it is shown under the input as the body, and Alt+V
// drops it (or brings it back). Pastes go to the body once the title has
// text. capture.ts wires the events; the state and its DOM live here.
import { el } from "./dom";
import { bodyLines, clipBody, isNoteLine, noteTitleText, wrapBody } from "./note";

const PREVIEW_LINES = 3;

export interface NoteModeHost {
  /** Gets data-note while note mode is on (the priority row hides). */
  box: HTMLElement;
  input: HTMLTextAreaElement;
  /** The body preview goes right after this (the input's row). */
  after: HTMLElement;
  /** False in reply mode and while voice runs: they never enter note mode. */
  allowed(): boolean;
  readClipboard(): Promise<string>;
}

export interface NoteMode {
  /** The input is a note line (and note mode is allowed). */
  readonly active: boolean;
  /** Enters or leaves note mode to match the input. */
  sync(): void;
  /** Alt+V: drops the body or brings it back; false when there is none. */
  toggle(): boolean;
  /** Takes a paste for the body or as a whole note; false leaves it to the box. */
  paste(e: ClipboardEvent): boolean;
  /** The body to save: "" when there is none or it was dropped. */
  body(): string;
}

export function createNoteMode(host: NoteModeHost): NoteMode {
  const view = el("div", "cap-body");
  view.id = "cap-body";
  view.hidden = true;
  const lines = el("pre", "cap-body-lines");
  const hint = el("p", "cap-body-hint");
  view.append(lines, hint);
  host.after.after(view);
  const described = host.input.getAttribute("aria-describedby") ?? "";
  host.input.setAttribute("aria-describedby", `${described} cap-body`.trim());

  let active = false;
  let body: string | null = null;
  let on = true; // Alt+V turns it off
  let gen = 0; // a clipboard read still in flight gives up when this moves

  function render(): void {
    host.box.toggleAttribute("data-note", active);
    view.hidden = !active || body === null;
    if (body === null || !active) return;
    const shown = bodyLines(body, PREVIEW_LINES);
    lines.textContent = shown.lines.join("\n") + (shown.more ? "\n…" : "");
    lines.classList.toggle("is-off", !on);
    hint.replaceChildren(
      on ? "Clipboard → body · " : "Body dropped · ",
      el("kbd", undefined, "Alt"),
      el("span", "keycap-plus", "+"),
      el("kbd", undefined, "V"),
      on ? " to drop" : " to add back",
    );
  }

  function setBody(b: string | null): void {
    gen++;
    body = b;
    on = true;
    render();
  }

  async function readClipboard(my: number): Promise<void> {
    let text: string;
    try {
      text = await host.readClipboard();
    } catch {
      return; // no clipboard text: no body
    }
    if (my !== gen || !active) return;
    setBody(clipBody(text));
  }

  return {
    get active() {
      return active;
    },
    sync(): void {
      const want = host.allowed() && isNoteLine(host.input.value);
      if (want === active) return;
      active = want;
      setBody(null);
      if (want) void readClipboard(gen);
    },
    toggle(): boolean {
      if (!active || body === null) return false;
      on = !on;
      render();
      return true;
    },
    paste(e: ClipboardEvent): boolean {
      if (!host.allowed()) return false;
      const text = (e.clipboardData?.getData("text/plain") ?? "").replace(/\r\n?/g, "\n");
      const value = host.input.value;
      if (active && noteTitleText(value) !== "") {
        // Typing the title and then pasting the command is the main case.
        e.preventDefault();
        if (text.trim() !== "") setBody(wrapBody(text));
        return true;
      }
      const all = text.split("\n");
      const first = all.findIndex((l) => l.trim() !== "");
      if (active) {
        // note: with no title yet: a pasted block is one note too. Its first
        // line is the title and the rest the body; a single line is left to
        // the input.
        if (first < 0) return false;
        const rest = all.slice(first + 1).join("\n").replace(/^(?:[ \t]*\n)+/, "");
        if (rest.trim() === "") return false;
        e.preventDefault();
        const title = all[first].trim().replace(/^note:\s*/i, "");
        host.input.value = `${value.trimEnd()} ${title}`;
        host.input.setSelectionRange(host.input.value.length, host.input.value.length);
        setBody(wrapBody(rest));
        return true;
      }
      if (value.trim() !== "") return false;
      // An empty box: a pasted block whose first line is a note line is one note.
      if (first < 0 || !isNoteLine(all[first])) return false;
      const rest = all.slice(first + 1).join("\n").replace(/^(?:[ \t]*\n)+/, "");
      if (rest.trim() === "") return false;
      e.preventDefault();
      host.input.value = all[first].trim();
      host.input.setSelectionRange(host.input.value.length, host.input.value.length);
      active = true;
      setBody(wrapBody(rest));
      return true;
    },
    body(): string {
      return active && on && body !== null ? body : "";
    },
  };
}
