# Meeting prep in the heads-up card: design

Status: decided by Claude on the user's instruction ("you can take best decision"), 2026-12-03.

## Why

The heads-up card that appears 5 minutes before a meeting only says what and when, with Join and Open in Outlook buttons. To prepare, the user has to open Outlook, look at who is invited, and dig through the list for anything open with those people. The card should answer three questions at a glance: **who is in it, what is it about, and what do I owe them or they owe me.**

## Goals

- The heads-up card shows, under the subject:
  1. **People:** the invited people, other than the user, as first names. At most 4 names, then "+N".
  2. **Agenda:** up to 3 lines of the invite's own text, without the Teams or Zoom join block.
  3. **Open with them:** up to 4 open items tied to those people or to this meeting. Each row opens the item in the list window.
- All of it is computed when the card is shown, with no model call, so the card is never late.
- When there is nothing to show (a solo block, an invite without text, nothing open), the card looks exactly as it does today.

## Non-goals

- An AI summary of the meeting or of past emails. It would be slow at the moment it matters, and a 3B model invents things.
- Reading old email threads with the attendees.
- Changing when the heads-up fires (the lead time stays in Settings › Calendar).

## Anti-goals

- A card so tall it covers the screen. The prep block is capped as above and every line is clipped to one line with an ellipsis.
- Boilerplate as agenda: "Microsoft Teams meeting", "Join on your computer…", meeting IDs, passcodes, dial-in numbers, long underscore rules, URLs.
- A slower calendar read that makes Outlook busy. Attendees are read only for timed meetings that are not solo, capped at 12 per meeting.

## Approaches considered

1. **Deterministic prep from Outlook data plus the item store (chosen).** Attendees and invite text come from the appointment the reader already opens. Open items are matched by email address and by the meeting-notes task title. Instant and predictable.
2. **AI prep note.** The model reads the invite and the open items and writes two sentences. It needs 10–30 s and could be wrong in front of a client. Rejected for v1.
3. **A separate "Prep" window opened from the card.** More room, but one more click at the moment the user has least time. Rejected.

## Design

### Reading the meeting (`internal/mailwatch/outlook/calendar_windows.go`)

- `myday.Meeting` gains:
  - `Attendees []Attendee` (`json:"attendees"`), where `Attendee{Name, Addr string}` and Addr is SMTP, lowercase, or "" when Outlook has only an Exchange address;
  - `Agenda []string` (`json:"agenda"`).
- For a timed meeting that is not solo, `meeting()` walks `Recipients` (at most 12). It skips:
  - the user's own addresses;
  - resources (`Type == olResource`, 3), meaning rooms and equipment.
- For the SMTP address it uses the same lookup the mail reader uses for recipients (`PropertyAccessor` `PR_SMTP_ADDRESS`, else `Address` when it contains "@").
- The organizer is included when it is someone else.
- **Agenda:** the `Body` text (already read when there is no join link in Location; now read for every timed meeting that is not solo, with the same `ErrBlocked` handling) goes through `myday.AgendaLines(body) []string`, a pure function with tests. It:
  - stops at the first join-block line. That is a line containing, case-insensitive, "microsoft teams", "join the meeting", "join zoom", "join on your computer", "meeting id", "passcode", "dial in", "click here to join", or a line of 5 or more `_`, `-` or `=`;
  - drops empty lines, URLs-only lines, and lines that are only a greeting ("Hi all,");
  - keeps the first 3 left, each trimmed to 120 characters.

### Building the prep (`internal/core`)

- New `core.MeetingPrep(m myday.Meeting) Prep` in `internal/core/prep.go`:
  ```go
  type PrepLine struct { ID int64; Text string; Kind string } // Kind: "promise", "reply", "waiting", "task"
  type Prep struct {
      People []string   // first names, at most 4
      More   int        // how many more people
      Agenda []string
      Open   []PrepLine // at most 4
  }
  ```
- **People:** the display name's first word (or the address's local part, capitalised, when there is no name), in invite order, duplicates removed.
- **Open**, in this order, each item at most once, up to 4:
  1. Promises the user made to an attendee: open items with `MailKind == promise` whose `MailTo` contains an attendee address. Kind "promise".
  2. Replies owed to an attendee: open reply items whose `MailFrom` is an attendee address. Kind "reply".
  3. Replies an attendee owes the user: open items with `MailKind == "awaiting"` whose `MailTo` contains an attendee address. Kind "waiting". This kind is introduced by the "Waiting on them" design; until that ships, nothing matches and the code still compiles, because it compares strings.
  4. Open tasks from earlier occurrences of this meeting: open items tagged `#meeting` whose text starts with `"Meeting: " + subject + " ("`, following `meeting.TaskText`. Kind "task".
- Each line's Text is the item's text, clipped to 80 characters.

### The card

- `AlertCard` gains `Prep *core.Prep` (`json:"prep,omitempty"`). `Service.showMeeting` fills it from `core.MeetingPrep(h.Meeting)`. If reading the items fails, it logs and shows the card without prep.
- `frontend/src/alert.ts`, heads-up card, under the subject:
  - a muted line: `With Priya, Sam, Ana +2`;
  - an agenda block, only when `agenda` is non-empty: up to 3 lines in `--fg-muted`, each one line with an ellipsis;
  - "Open with them" as a small section label, then up to 4 rows. Each row has a 14 px icon by kind (promise: `hand`, reply: `reply`, waiting: `hourglass`, task: `check-square`; add any missing Lucide icons to `icons.ts`), then the text. Clicking a row opens the list window with that item selected in the panel, the same action the existing "Open list" uses, plus the item ID.
- The card's height grows with the block. The alert window's size rules (`alert.ts` / the alert window sizing) must account for the taller heads-up card.
- Tokens only. Add a "Meeting prep" note to `docs/superpowers/specs/2026-11-27-ui-design-guide.md` with a text sketch:
  ```
  ┌ ● in 5 min · 14:00                                   ✕ ┐
  │ Quarterly review – Acme                                │
  │ With Priya, Sam, Ana +2                                │
  │ Review Q3 numbers; agree the January rollout plan      │
  │ OPEN WITH THEM                                         │
  │  ✋ Promised Priya: send the revised SOW                │
  │  ⌛ Waiting on Sam: confirm the go-live date            │
  │ [Join]  [Open in Outlook]                   [Snooze ▾] │
  └────────────────────────────────────────────────────────┘
  ```

## Testing

- `myday.AgendaLines`: a Teams invite body gives only the lines above the join block. A body that is only boilerplate gives none. The cap is 3 lines of 120 characters.
- `core.MeetingPrep`:
  - the ordering and the cap of 4;
  - address matching is case-insensitive;
  - a done or deleted item is not shown;
  - the meeting-task match uses the subject prefix;
  - people are first names with the +N count, and the user is excluded.
- `app`: `showMeeting` puts the prep on the card; a store error gives a card without prep.
- Frontend (vitest): the heads-up card renders people, agenda and open rows; it renders nothing extra when prep is empty or absent; clicking a row calls the open-item action with the ID.
- Manual: add MP1–MP3 to `docs/manual-test-checklist.md`:
  - a client meeting with an open promise to an attendee shows it on the card;
  - a Teams invite shows no boilerplate;
  - a solo focus block shows a plain card.

## Left to the builder

- Exact Outlook property names for the recipient type and SMTP address, reusing the mail reader's helpers.
- How the alert window resizes, within the existing alert window code.
