# Quick notes: design

Status: draft for the user's approval, 2026-12-02.

## Intent

The user's words: "Sometime I need to add quick notes, snippet code, terminal command etc project wise. can we develop one section for those notes, its not todo but quick notes to refer any information so you dont need to put in main screen. At the same time you need to develop that its easy to access from listing screen."

So: a place for things the user **looks up**, not things they **do**. A deploy command, a SQL snippet, a server address, a login URL, kept under the #project it belongs to. Notes stay out of the task list and everything that nags (alerts, badge, My day, the brief), but they are one key away from the list window and findable by search.

## Goals

- Many small notes per project. One note is a title plus a Markdown body (code blocks, images, attachments, the same editor as task details).
- A **Notes** view in the list window: `List | My day | Notes`, with Ctrl+E as its shortcut.
- Copying a command or snippet takes one click, without opening the note.
- Capture from anywhere: the capture box makes a note when the line starts with `note:`, and the clipboard can drop in as the body.
- Search finds notes by title, body and #tag, both in the Notes view and from the List view.
- Notes sync through Atlas like items do.

## Non-goals (v1)

- Turning a task into a note or back again.
- Pinning, folders inside a project, manual ordering.
- Due times, reminders, priority, done/checkbox on notes.
- Notes in My day, the morning brief, phone push, or the tray badge count.
- Voice capture of notes ("Hey Awesome, new note"). Dictating a terminal command is not a real use.

## Anti-goals

- Notes leaking into anything that nags: an alert, the pending count, Today/Upcoming, Waiting on you, My day or the AI brief. That would make notes worse than a text file.
- Capture getting slower or more complicated for ordinary tasks. A line without `note:` behaves exactly as today.
- A dated text like `note: deploy tomorrow 9am` getting parsed into a reminder. A note is never scheduled.
- Pasting something from the clipboard into a note without the user seeing it first.

## Approaches considered

1. **A note is a new kind of item (picked by the user).** It lives in the `items` table with `kind = "note"`. Sync, attachments, the details panel, autosave and Delete/Undo all carry over. The one store query that every open-item reader goes through (`Store.ListOpen`) leaves notes out, and a new query lists them. The cost: an older build rejects a pulled note (`validRemoteItem` knows only todo/reminder), so another computer on an older build simply doesn't see notes until it is updated, and this build re-pulls once on upgrade to catch any it skipped (see Sync below).
2. **A separate notes table and Atlas collection.** Fully isolated, but it needs a second copy of sync, the outbox, attachments (keyed by item ID today) and panel saving. Roughly twice the work and twice the code to keep in step.
3. **Markdown files in a folder per project.** Easy to grep in an editor, but no Atlas sync, and images and search live outside the app.

## Design

### Data

- `model.KindNote Kind = "note"`. A note is an `Item` with `Kind = KindNote`, `Status = open` (or `deleted` once deleted), `Text` = title, `Description` = body (Markdown), `Tags` = projects (`#inbox` if none, the same `withInbox` rule as tasks). `DueAt`, `RRule`, `LeadTimes`, `SnoozeUntil`, `Priority` and every reply and mail field stay empty. `UpdatedAt` moves on every edit, as with items.
- No schema change: `kind` is already a text column.
- `Store.ListOpen` gets `AND kind != 'note'`. Every reader of open items goes through it (`core.View`, `AdvanceRecurring`, snooze-all-replies, `OpenItems` for My day and the brief, `PendingCount` for the badge, the scheduler at `app.go` and push), so notes are out of Today/Upcoming, Waiting, alerts, nudges, sweeps, push, the badge, My day and the brief in one place. Mail reads `ListOpenMail`, and notes have no `mail_key`. A test asserts that a note never reaches `ListOpen`, `View`, `PendingCount` or the scheduler plan.
- New `Store.ListNotes()`: open notes, ordered as below. `ListDone` is untouched (notes are never done).
- **Sync.** Notes ride the existing items outbox and collection. `validRemoteItem` (`internal/core/sync.go`) today accepts only todo/reminder, and requires a reminder ⇔ DueAt. Extend it to accept `note`, rejecting a note that has a DueAt or RRule. Older builds skip pulled notes and move the items watermark past them, so **this build resets the items pull watermark once** (a meta flag `notes_repull_done`) to re-pull everything after upgrade. Pull is last-writer-wins and idempotent, so a full re-pull is safe. *My call:* a second computer or a temp test copy may have pulled and skipped notes before updating.
- **Export.** `internal/export` builds `todo.md` from `core.View`, which won't carry notes. Write notes to a separate `notes.md` beside `todo.md`: one `## #project` heading per tag, then `### Title` and the body as is (fences kept). *My call:* `todo.md` stays the same checklist, and `notes.md` is a readable backup of the notes.

### Core

- `Core.CaptureNote(input, body string) (Item, error)`: input is the capture line with or without `note:`. Its #tags are split off (tags only, no date or priority parsing) and the rest is the title, which is required (`ErrEmpty` otherwise). The body is stored as the description. `Core.Capture` routes a `note:` line here with an empty body, so staged rows that are notes work too.
- `Core.Notes() ([]NoteGroup, error)`: open notes grouped by tag, each note under every tag it carries (the same rule the List uses), `#inbox` first and then A→Z, notes within a group by title A→Z (case-insensitive), ties by creation. *My call:* a reference list should stay where your eye remembers it, so it is alphabetical rather than by recency.
- Done, DoneThrough, DoneOccurrence, Snooze, StopRepeating, Reopen, **SetDue, SetRepeat and SetPriority** refuse a note (`ErrNotATask`). `SetDue` matters most: it sets `Kind = kindFor(d)` and would silently turn a note into a task. Edits go through the existing title/tags/description setters. `Update` (the re-parse used by inline edit) on a note re-parses **only #tags** out of the line, never a time or priority.
- Delete and Undelete work as they do for items (soft delete, so the list's Undo toast works).

### Capture box

- A line whose first non-space characters are `note:` (any case, optional space after the colon) is a note. The capture box shows a small `Note` chip where the parse preview normally shows the due time and kind, and the preview never shows a time or priority for it.
- The rest of the line is the title. Its `#tags` become the note's tags and are removed from the title, as for tasks. Nothing else is parsed: `note: deploy tomorrow 9am` is a note titled "deploy tomorrow 9am".
- **Clipboard as body.** When the box enters note mode, it reads the clipboard text once (through the backend, Wails clipboard). If it is non-empty and under 20 000 characters, a body preview appears under the input: the first 3 lines in mono, `--fg-muted`, with "Clipboard → body · Alt+V to drop" beside it. Enter saves it with the body. Alt+V toggles it off and on again. *My call:* the clipboard may hold something unrelated, so it is shown before saving and dropping it is one key. It is never saved invisibly.
- **Pasting in note mode.** Once the title after `note:` has any text, every paste (one line or many) goes to the body, replacing the clipboard preview, instead of the input or the multi-task split. While the title is still empty, a one-line paste fills the title. *My call:* the main case is typing `note: restart worker` and then pasting the command.
- **A pasted block whose first line starts with `note:`** in an empty box becomes one note: the first line is the title and tags, and the remaining lines are the body. It does not split into tasks.
- **Staged task rows.** If task rows are already staged (Shift+Enter or a multi-line paste) and the input line is a `note:` line, Enter saves the staged tasks and the note in one batch. The confirmation counts both ("Saved 3 tasks and a note · Undo"), and Undo removes them all. Without `note:` the existing multi-task behaviour is unchanged.
- **Ctrl+Enter** on a note saves it, opens the list window on the Notes view with that note selected, and opens it in the panel.
- Body formatting: if the text already contains a ``` fence, it is stored as is. Otherwise it is wrapped in one fenced code block. *My call:* the use case is commands and snippets, and a fence gives it mono text and a Copy button. Prose can be un-fenced in the editor later.
- Saving shows the same confirmation the box shows for a task, worded "Note saved". Voice and reply mode ignore `note:`.

### List window: the Notes view

- The header switch becomes `List | My day | Notes`. The Notes button has a `notebook` (Lucide `notebook-pen` or `sticky-note`) icon plus the label, `title="Notes (Ctrl+E)"` and `aria-keyshortcuts="Control+E"`. Ctrl+E toggles Notes and List, the way Ctrl+D toggles My day. *My call:* Ctrl+N reads as "new" everywhere, and E is free in the list window and the panel editor.
- The view remembers nothing across launches. The window opens on List (or My day by its existing morning rule).
- Layout follows the List: one section per project, `#PMX (4)` headers in the existing section style, 40 px rows. A note row has no checkbox. In its place sits a 20 px `file-text` icon in `--fg-muted`, then the title, then, in `--fg-muted`, a one-line excerpt of the body's first non-empty line (Markdown stripped, code shown in mono), truncated with an ellipsis.
- **Copy** on each row, at the right, revealed on hover and focus like the `⋯` menu, and always visible for the selected row. It copies the first fenced code block's content, or the whole body when there is none (the title when the body is empty). It shows the existing toast, "Copied", for 1.5 s with no Undo. The row's `⋯` menu holds Copy, Open and Delete.
- Keys in the Notes view: `↑/↓` move, `Enter` opens the panel, `c` copies (the same as the Copy button), `F2` renames inline, `Del` deletes (with the Undo toast), and `/` focuses search.
- A **+ New note** ghost button sits at the top of the Notes view, right-aligned on the first line above the sections. It creates "Untitled note" tagged with the project currently being searched for, if the search is exactly one `#tag`, and opens it in the panel with the title selected. Shortcut: `n` while the Notes view has focus and nothing is being typed.
- Empty state, the List's pattern: a `file-text` icon and "No notes yet. Type `note:` in the capture box, or press N." The real capture hotkey is shown as keycaps.

### Details panel for a note

- The same drawer and editor. Hidden for notes: Priority, Due, Repeat, Mark done and Snooze. Shown: Title, Tags, the description editor, created/updated and Saved status, and Delete.
- The body opens in **Preview** when it has content and in **Edit** when it is empty. *My call:* a note is opened to read and copy far more often than to edit.
- In Preview, every `<pre><code>` block gets a small Copy icon button at its top-right (a ghost icon button with `aria-label="Copy code"`), which copies that block's text and briefly swaps to a check icon. This also applies to task descriptions, since it is harmless there and useful.

### Search

- In the Notes view, search filters notes by every term occurring in title + body + `#tags` (the List's `matches` rule, with the body added).
- In the List view, when a search is active, matching notes appear in a final section `NOTES (n)` below the task sections. They use the same note row, with Copy, and Enter opens the panel. With no search, the List shows no notes.
- In My day, search does not show notes.

### Data flow and refresh

- `api.notes()` returns the groups. The list window refetches notes on the same change event that refetches the view, but only while the Notes view is showing or a List search is active.
- `api.captureNote(title, body, tags)` and `api.clipboardText()` (the capture box) are new bindings. The existing setters and Delete/Undelete serve notes.

### UI rules

Everything follows `docs/superpowers/specs/2026-11-27-ui-design-guide.md`: tokens only, no new colours. Any new token (for example a note-row excerpt width) goes in `tokens.css`. Add a "Notes view" section to the guide describing the above, with a text sketch:

```
┌ [⌕ Search /]  [ List | My day | Notes ]                      [⚙] ┐
│                                                   [+ New note]   │
│ #INBOX (1)                                                       │
│  ▤ wifi password office        guest network · ask IT   [⧉] ⋯    │
│ #PMX (3)                                                         │
│  ▤ restart queue worker        sudo systemctl restart …  [⧉] ⋯   │
│  ▤ prod db read replica        psql -h replica-1.pmx …   [⧉] ⋯   │
│  ▤ release checklist           1. bump version 2. tag…   [⧉] ⋯   │
└──────────────────────────────────────────────────────────────────┘
```

## Testing

- Go: `ListOpen`, `View`, `PendingCount`, the scheduler plan and My day never include a note. `ListNotes` ordering. `CaptureNote` validation. Done, Snooze, SetDue, SetRepeat and SetPriority refuse a note. `Update` on a note leaves dates alone. `validRemoteItem` accepts a clean note and rejects one with a due time. The one-time re-pull runs once. Notes round-trip through sync (push and pull). `notes.md` export golden file.
- Frontend (vitest): `note:` detection and title/tag split, no date parse, the clipboard preview with the Alt+V toggle, one-line and multi-line paste going to the body once a title exists, a pasted `note:` block becoming one note, staged tasks plus a note saving as one batch, Ctrl+Enter opening the note, fence wrapping, row Copy choosing the first code block, the Notes view grouping and search, List search showing a NOTES section, Ctrl+E switching, and panel fields hidden for notes.
- Manual checks: add QN1–QN8 to `docs/manual-test-checklist.md`, covering capture with the clipboard, Copy from the row and from a code block, search from List, and a note never alerting or counting in the badge.

## Left to the builder

- The exact Lucide icon names available in `icons.ts`, adding the ones that are missing.
- Excerpt Markdown stripping details.
- Whether the Notes view reuses `item-row.ts` with a variant or gets a small `note-row.ts`.
