# Meeting Prep Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The meeting heads-up card shows who is in the meeting, up to 3 agenda lines, and up to 4 open items tied to those people or this meeting.

**Architecture:** The Outlook calendar reader adds attendees and agenda lines to `myday.Meeting`. `core.MeetingPrep` matches open items to the attendees and the meeting's task title, with no model call. `Service.showMeeting` puts the result on the `AlertCard`, and `alert.ts` renders it in the heads-up card.

**Tech Stack:** Go 1.x, Wails v3 (bindings via `wails3 generate bindings -clean=true -ts -i`), go-ole COM, vanilla TypeScript + vitest, Lucide icons.

**Spec:** `docs/superpowers/specs/2026-12-03-meeting-prep-design.md`

## Global Constraints

- No model call anywhere in the prep path; the card must never wait.
- Never log subjects, bodies, agenda lines, names or addresses (the user's mail data stays private). Errors may be logged without that content.
- People: at most 4 first names, then `More` (+N). Agenda: at most 3 lines, each at most 120 characters. Open: at most 4 rows, each text at most 80 characters.
- Attendees are read only for timed meetings that are not solo, at most 12 recipients per meeting; rooms and equipment (`Type == 3`, olResource) and the user's own addresses are skipped.
- When the prep is empty (no people, no agenda, no open rows) the card is exactly today's card.
- UI: follow `docs/superpowers/specs/2026-11-27-ui-design-guide.md`; tokens only (`frontend/src/tokens.css`), no new colours. Every prep line is one line with an ellipsis.
- `alert.ts`: change only the heads-up card's code (other sessions edit the sweep card in parallel).
- The "awaiting" MailKind may not exist yet: compare the string `"awaiting"`.
- Kinds on a `PrepLine`: exactly `"promise"`, `"reply"`, `"waiting"`, `"task"`. Icons: promise `hand`, reply `reply`, waiting `hourglass`, task `check-square` (Lucide `SquareCheck`).

## Rulings (decided by the builder; the spec left them open or had a slip)

- **R1** `PrepLine.ID` is a `string`: item IDs are ULID strings, not `int64`.
- **R2** `MeetingPrep` reads the store, so it is `func (c *Core) MeetingPrep(m myday.Meeting) (Prep, error)`; the matching is a pure `buildPrep(m myday.Meeting, open []model.Item) Prep` tested directly.
- **R3** The user is excluded in the reader (only it knows the profile's accounts, via `Session.Me()`, read once per calendar read). Core uses `Attendees` as given.
- **R4** The organizer: Outlook's appointment `Recipients` include the organizer (type 0, olOrganizer), so the same walk covers it; no separate `Organizer` read (that property is a display name only and could be the user).
- **R5** First name: a "Last, First" display name gives "First"; otherwise the first word. A name that is empty or contains "@" falls back to the address's local part, cut at the first `.`, `_` or `-`, capitalised ("priya.shah@x.com" → "Priya"). Attendees are de-duplicated by address (by name when there is no address), case-insensitive.
- **R6** A solo meeting gets an empty prep (the plain card), even if older tasks match.
- **R7** Match rules: promise = open, `ReplyOutcome == ""`, `MailKind == "promise"`, MailTo ∩ attendees. Reply = open, `Reply`, `ReplyOutcome == ""`, `MailKind == ""`, `MailFrom` ∈ attendees. Waiting = open, `MailKind == "awaiting"`, MailTo ∩ attendees (no Reply flag: the awaiting design sets none). Task = open, tag `meeting`, text has prefix `meeting.TaskPrefix(subject)`. Within a group, store order (oldest first). Addresses compare lowercase-trimmed; attendees with `Addr == ""` never match by address.
- **R8** `meeting.TaskPrefix(subject) string` is added next to `TaskText` ("Meeting: <normalised subject> (") and `TaskText` uses it, so the two cannot drift.
- **R9** `AlertCard.Prep` is nil when the prep is empty, so the JSON omits it.
- **R10** The alert window's `alertMaxHeight` goes from 420 to 560 DIPs: a full heads-up card (about 360) plus one plain card fit without scrolling; more still scrolls as today.
- **R11** Agenda: greeting lines are lines of at most 40 characters that start with "hi", "hello", "hey", "dear" or "good morning/afternoon/evening" as a word. URL-only lines: the trimmed line, with any `<>` removed, starts with `http://`, `https://` or `www.` and has no spaces. Whitespace inside a line is collapsed. Over-long lines are cut to 120 runes with a trailing "…" counted inside the 120.
- **R12** Clicking an open row calls `api.openList(id)` (the list window's panel opens on that item) and dismisses the heads-up, like the reminder card's Open.
- **R13** (during build) `myday` imports `core`, so `core.MeetingPrep` takes `core.PrepMeeting{Subject, Solo, Agenda, People []PrepPerson}`; `internal/app` converts `myday.Meeting` to it.
- **R14** (during build) `api.ts` marks `Meeting.attendees`/`agenda` optional, so My day fixtures in other sessions' files need no change.
- **R15** (final review) A meeting with no subject shows no "task" rows (it would match every untitled Teams call), overriding Review Focus 4; "Priya Shah, PhD" gives "Priya" (the "Last, First" form needs one word before the comma).

## Review Focus

1. **A Teams invite with text after the join block** (e.g. notes pasted below the Teams footer) — only lines above the first join-block marker show; nothing after. Test in Task 1.
2. **An attendee known only by an Exchange address (Addr "")** — shows as a name, never matches items by address, and is not dropped. Test in Task 3 (`buildPrep`) and Task 2 (`addAttendee`).
3. **The same item matching two groups** (a promise to Priya whose MailTo also matches, plus a reply) — each item at most once, in the first group it qualifies for. Test in Task 3.
4. **A meeting subject with extra spaces or no subject** — task prefix normalises like `TaskText`, an empty subject uses "Teams call". Test in Task 3.
5. **A heads-up with prep and a store failure** — card still shows, without prep, and the log line carries no subject. Test in Task 4.

---

### Task 1: Meeting fields and `AgendaLines`

**Files:**
- Modify: `internal/myday/meetings.go` (Meeting struct)
- Create: `internal/myday/agenda.go`
- Test: `internal/myday/agenda_test.go`

**Interfaces:**
- Produces: `type Attendee struct { Name string \`json:"name"\`; Addr string \`json:"addr"\` }`; `Meeting.Attendees []Attendee \`json:"attendees"\``; `Meeting.Agenda []string \`json:"agenda"\``; `func AgendaLines(body string) []string` (never nil; empty slice when nothing).

- [ ] **Step 1: Write the failing tests** in `agenda_test.go`:
  - `TestAgendaTeamsInvite`: body `"Hi all,\r\n\r\nReview Q3 numbers\r\nAgree the   January rollout plan\r\n\r\n________________________________________________________________________________\r\nMicrosoft Teams meeting\r\nJoin on your computer, mobile app or room device\r\nClick here to join the meeting\r\nMeeting ID: 123 456\r\nPasscode: abc\r\nNotes after footer"` → `[]string{"Review Q3 numbers", "Agree the January rollout plan"}`.
  - `TestAgendaOnlyBoilerplate`: `"Microsoft Teams meeting\nJoin on your computer\nMeeting ID: 1"` → empty (len 0, not nil); `""` → empty.
  - `TestAgendaCaps`: 5 text lines → first 3; a 200-rune line → 120 runes ending in "…".
  - `TestAgendaDropsUrlsAndGreetings`: lines `"https://acme.com/doc"`, `"<https://x.y/z>"`, `"www.acme.com"`, `"Hello team"`, `"Dear Priya,"`, `"Hi Sam, please bring the Q3 deck and the numbers from finance for review"` (long: kept), `"Bring the deck"` → `["Hi Sam, please bring …", "Bring the deck"]` (first kept line verbatim, under 120).
  - `TestAgendaStopsAtRule`: `"Topic one\n-----\nTopic two"` → `["Topic one"]`; same with `=====` and `_____`; `"a - b"` is not a rule.
  - `TestAgendaZoom`: `"Sync on launch\nJoin Zoom Meeting\nhttps://zoom.us/j/1\nDial in: +1"` → `["Sync on launch"]`.
- [ ] **Step 2:** `go test ./internal/myday/ -run Agenda` → FAIL (undefined `AgendaLines`).
- [ ] **Step 3:** Add the struct fields and `Attendee`; implement `AgendaLines` per the spec's Agenda bullets and R11. Join markers (case-insensitive substring): "microsoft teams", "join the meeting", "join zoom", "join on your computer", "meeting id", "passcode", "dial in", "click here to join". Rule line: trimmed line of ≥5 runes all `_`, or all `-`, or all `=`.
- [ ] **Step 4:** `go test ./internal/myday/ && go vet ./internal/myday/` → PASS.
- [ ] **Step 5:** Commit `feat(myday): meeting attendees and agenda lines`.

### Task 2: Reader fills attendees and agenda

**Files:**
- Create: `internal/mailwatch/outlook/attendees.go` (no build tag: pure helper)
- Test: `internal/mailwatch/outlook/attendees_test.go`
- Modify: `internal/mailwatch/outlook/calendar_windows.go`

**Interfaces:**
- Consumes: Task 1's `myday.Attendee`, `myday.AgendaLines`.
- Produces: `const olResource = 3`, `const maxAttendees = 12`; `func addAttendee(list []myday.Attendee, me []string, typ int32, name, addr string) []myday.Attendee` — skips `typ == olResource`; lowercases/trims addr, sets `""` unless it contains "@"; skips when addr ∈ me; skips duplicates (R5 key); trims the name.

- [ ] **Step 1: Write the failing test** `TestAddAttendee`: start empty, me `["me@co.com"]`; add (1,"Priya Shah","Priya@Client.com") → kept with addr `priya@client.com`; (3,"Room 4","room4@co.com") → skipped; (1,"Me","ME@co.com") → skipped; (2,"Priya Shah","priya@client.com") → duplicate skipped; (1,"Sam Lee","/o=ExchangeLabs/cn=sam") → kept with Addr ""; (1,"Sam Lee","") → duplicate by name skipped. Final len 2.
- [ ] **Step 2:** `go test ./internal/mailwatch/outlook/ -run AddAttendee` → FAIL.
- [ ] **Step 3:** Implement `addAttendee`. In `calendar_windows.go`: `Session.Meetings` calls `ss.Me()` once (on error use nil) and passes `me` to `meeting(s, appt, to, me)`. In `meeting`, for `!m.AllDay && !m.Solo`: walk `Recipients` items 1..min(Count, maxAttendees), reading `Type`, `Name`, and the address exactly as `SentDetails` does (`propString(s, rc, propSMTPAddress)`, else `Address`), feeding `addAttendee`; read `Body` once (same `ErrBlocked` return as now), use it for `JoinURL` when Location had none and for `m.Agenda = myday.AgendaLines(...)`. Always set `m.Attendees`/`m.Agenda` to non-nil empty slices when not filled. Recipient read failures are skipped, never fatal.
- [ ] **Step 4:** `go build ./internal/... && go vet ./internal/mailwatch/... && go test ./internal/mailwatch/outlook/` → PASS (the dry-run test is skipped without Outlook as today).
- [ ] **Step 5:** Commit `feat(outlook): read meeting attendees and invite text`.

### Task 3: `core.MeetingPrep`

**Files:**
- Modify: `internal/meeting/transcript.go` (add `TaskPrefix`, `TaskText` uses it)
- Create: `internal/core/prep.go`
- Test: `internal/core/prep_test.go`, `internal/meeting/transcript_test.go` (one TaskPrefix case if a test file exists there; else in prep_test)

**Interfaces:**
- Consumes: Task 1's `myday.Meeting` fields.
- Produces (spec types, R1):
  ```go
  type PrepLine struct { ID string `json:"id"`; Text string `json:"text"`; Kind string `json:"kind"` }
  type Prep struct {
      People []string   `json:"people"` // never nil
      More   int        `json:"more"`
      Agenda []string   `json:"agenda"` // never nil
      Open   []PrepLine `json:"open"`   // never nil
  }
  func (p Prep) Empty() bool
  func (c *Core) MeetingPrep(m myday.Meeting) (Prep, error) // c.OpenItems() then buildPrep
  func buildPrep(m myday.Meeting, open []model.Item) Prep
  func firstName(name, addr string) string
  func TaskPrefix(subject string) string // in package meeting
  ```

- [ ] **Step 1: Write the failing tests** (items built as `model.Item` literals; `MeetingPrep` tests use `newEnv` and `e.st.Put`):
  - `TestPrepOrderAndCap`: attendees Priya `priya@client.com`, Sam `sam@client.com`; items in store order: reply from sam, task "Meeting: Quarterly review (Mon 1 Dec, 11:00)" tagged meeting, promise to priya, awaiting to SAM@client.com, a second promise to priya → Open kinds `["promise","promise","reply","waiting"]` (cap 4, task dropped).
  - `TestPrepCaseInsensitive`: attendee `Priya@Client.COM`, promise MailTo `[" priya@client.com"]` → matched.
  - `TestPrepSkipsClosed`: done promise, deleted reply, reply with `ReplyOutcome: "replied"` → Open empty (use `MeetingPrep` via the store for done/deleted, since `ListOpen` filters them).
  - `TestPrepTaskPrefix`: subject `"  Quarterly   review "`; task "Meeting: Quarterly review (Mon 1 Dec, 11:00)" tagged `meeting` → kind task; same text without the tag → not; "Meeting: Quarterly review 2 (…)" → not; empty subject matches "Meeting: Teams call (…)".
  - `TestPrepPeople`: attendees `{"Shah, Priya","p@x.com"}`, `{"Sam Lee","s@x.com"}`, `{"","ana.ruiz@x.com"}`, `{"ana.ruiz@x.com","ANA.RUIZ@x.com"}` (duplicate address), `{"Bo","b@x.com"}`, `{"Cy","c@x.com"}` → People `["Priya","Sam","Ana","Bo"]`, More 1. (`buildPrep` de-duplicates by the R5 key too.)
  - `TestPrepExchangeOnly`: attendee `{Name:"Sam Lee", Addr:""}` → People `["Sam"]`; a reply with `MailFrom: ""` does not match.
  - `TestPrepOnceOnly`: one promise item that also has `MailFrom` an attendee and `Reply` true → appears once, kind promise.
  - `TestPrepSoloAndEmpty`: `Solo: true` with matching items → `Empty()`; a meeting with no attendees, no agenda, no tasks → `Empty()`.
  - `TestPrepClips`: item text of 100 runes → 81 runes ("…" appended by `cutRunes`); agenda copied as given.
- [ ] **Step 2:** `go test ./internal/core/ -run Prep` → FAIL.
- [ ] **Step 3:** Implement per R5–R8 and the spec's Open order. Text clip: `cutRunes(text, 80)`.
- [ ] **Step 4:** `go test ./internal/core/ ./internal/meeting/ && go vet ./internal/core/ ./internal/meeting/` → PASS.
- [ ] **Step 5:** Commit `feat(core): meeting prep from attendees and open items`.

### Task 4: Prep on the heads-up card (Go) and bindings

**Files:**
- Modify: `internal/app/alerts.go` (AlertCard), `internal/app/calendar.go` (`showMeeting`), `internal/app/windows.go` (`alertMaxHeight` 560, R10)
- Test: `internal/app/calendar_test.go`
- Regenerate: `frontend/bindings/**` via `wails3 generate bindings -clean=true -ts -i`

**Interfaces:**
- Consumes: Task 3's `(*core.Core).MeetingPrep`, `core.Prep.Empty`.
- Produces: `AlertCard.Prep *core.Prep \`json:"prep,omitempty"\``; generated TS model `AlertCard.prep?: core.Prep | null`.

- [ ] **Step 1: Write the failing tests**:
  - `TestMeetingHeadsUpPrep`: put an open promise (MailKind "promise", MailTo `["priya@client.com"]`, Reply true) via `h.st.Put`; heads-up with attendees `[{Priya Shah, priya@client.com}]`, agenda `["Review Q3"]` → card.Prep non-nil, People `["Priya"]`, Agenda `["Review Q3"]`, Open[0].ID == the item's ID, Kind "promise".
  - `TestMeetingHeadsUpNoPrep`: a meeting with no attendees/agenda → `Prep == nil`.
  - `TestMeetingHeadsUpPrepStoreError`: `h.st.Close()` first, then `showMeeting` with attendees → one card, `Prep == nil`.
- [ ] **Step 2:** `go test ./internal/app/ -run MeetingHeadsUp` → FAIL.
- [ ] **Step 3:** In `showMeeting`, before taking the queue lock: `p, err := s.d.Core.MeetingPrep(m)`; on error `log.Printf("heads-up: meeting prep: %v", err)` (no subject); attach `&p` only when `!p.Empty()`. Raise `alertMaxHeight` to 560. Regenerate bindings; confirm `git diff --stat frontend/bindings` only touches the app/core models.
- [ ] **Step 4:** `go test ./internal/... && go vet ./internal/...` → PASS.
- [ ] **Step 5:** Commit `feat(app): meeting prep on the heads-up card`.

### Task 5: Heads-up card UI, docs

**Files:**
- Modify: `frontend/src/api.ts` (AlertCard type: `prep?: Prep | null` with `Prep`/`PrepLine` exported types, kind typed as `PrepKind = "promise" | "reply" | "waiting" | "task"`), `frontend/src/icons.ts` (add `hand: Hand`, `hourglass: Hourglass`, `checkSquare: SquareCheck`), `frontend/src/alert.ts` (heads-up branch only), `frontend/src/style.css` (prep classes, tokens only)
- Test: `frontend/src/alert.test.ts` (inside the existing `describe("meeting heads-up card")`)
- Docs: `docs/superpowers/specs/2026-11-27-ui-design-guide.md` ("Meeting prep" under Alert popup, with the spec's text sketch), `docs/manual-test-checklist.md` (MP1–MP3 under a new "## Meeting prep" section, rows as in the spec's Manual bullets, same table format as CA rows)

**Interfaces:**
- Consumes: Task 4's `AlertCard.prep`; `api.openList(id)`, `api.dismissAlert(key)`.
- Produces: exported `export function peopleLine(p: Prep): string` in `alert.ts` → `"With Priya, Sam, Ana +2"` ("" when no people; no "+N" when more is 0).

- [ ] **Step 1: Write the failing tests**:
  - `peopleLine` → `"With Priya, Sam, Ana +2"` for `{people:["Priya","Sam","Ana"], more:2}`, `"With Priya"` for one, `""` for none.
  - heads-up with prep (people 2, agenda 2, open 2: promise + waiting) → `.alert-prep-people` text "With Priya, Sam"; 2 `.alert-prep-agenda li`; section label "Open with them"; 2 `.alert-prep-row` buttons each with an svg icon and the item text, and `title` = full text.
  - clicking the first row calls `api.openList("ID1")` and `api.dismissAlert(card.key)`.
  - heads-up with `prep` absent, and with an empty prep (`{people:[],more:0,agenda:[],open:[]}`) → no `.alert-prep` element.
  - agenda empty but open present → no `.alert-prep-agenda`, rows still render.
- [ ] **Step 2:** `npx vitest run src/alert.test.ts` → FAIL.
- [ ] **Step 3:** Build `.alert-prep` (a `div`) inserted after the `.alert-text` node in the heads-up branch, only when the prep has people, agenda or open rows: people line (`p.alert-prep-people`, `--fg-muted`), agenda (`ul.alert-prep-agenda`, items `--fg-muted`), label (`p.alert-prep-label`, small caps style like existing section labels, text "Open with them"), rows (`button.alert-prep-row` with the 14 px kind icon then `span` text). Every line: `white-space: nowrap; overflow: hidden; text-overflow: ellipsis`. Rows are focusable buttons with a visible focus ring (existing focus token). Spacing, type sizes and colours from tokens only; reuse existing type tokens for the 12 px muted text.
- [ ] **Step 4:** `npx tsc --noEmit -p . && npx vitest run` (in `frontend/`) → PASS.
- [ ] **Step 5:** Update the UI guide and the checklist. Commit `feat(alert): meeting prep in the heads-up card`.

### Task 6: Full verification

- [ ] `wails3 build` (creates `frontend/dist`), then `go build ./... && go vet ./... && go test ./...`, `npx tsc --noEmit -p .` and `npx vitest run` in `frontend/` → all green. Record counts in the report.
