# Client email watch (Outlook) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Classic Outlook, read locally through COM, turns unanswered client emails into replies owed in "Waiting on you", and clears them when the user deals with the email in Outlook.

**Architecture:** A pure-Go package `internal/mailwatch` holds the decisions (exclude rules, owed-with-grace, closing, backlog) and the poll loop, talking to Outlook through a small `Conn` interface. `internal/mailwatch/outlook` implements that interface with `go-ole` on Windows (one locked STA thread, `GetActiveObject` only) and is a stub elsewhere. Core gains mail-item create/close operations; settings gain a nested `Mail` block (per-device switches plus shared rules); a bound `MailService` exposes status and actions to `frontend/src/email-settings.ts` and the item actions.

**Tech Stack:** Go 1.26, `github.com/go-ole/go-ole` v1.3.0 (already in go.sum), SQLite (modernc), Wails v3, TypeScript + vitest.

**Spec:** `docs/superpowers/specs/2026-11-29-client-email-watch-design.md`

## Global Constraints

- Never start Outlook: attach with `GetActiveObject("Outlook.Application")` only; never open windows or take focus except on the user's **Open in Outlook** click.
- Inbox only, mail received in the last 7 days; Sent Items over the last 7 days.
- Poll every 5 minutes (a constant); nothing polls while both switches are off. A poll is cancelled after 20 s.
- At most 50 items created per poll; a backlog poll fires at most one card.
- Logs: counts and timings only, never subjects, names or addresses.
- Fixtures use made-up domains only (`client-a.com`, `shopname.com`, `mycompany.test`). No real client, company or colleague names anywhere.
- Both switches off by default. Category default `aws-reminder`; grace options 1, 2, 4 (default), 8 working hours.
- Item text `Reply to <Name>: <Subject>` with `"` turned into `”`; `Source: "Outlook"`.
- Settings: do not restyle; `settings.ts` gets one mount line only. CSS: one small block at the end of `style.css`.
- UI: design guide, black glossy tokens, Lucide icons, full keyboard support.

## Rulings (decisions the spec left to the builder)

1. **Packages:** `internal/mailwatch` (pure, all tests) and `internal/mailwatch/outlook` (COM, `//go:build windows`; `outlook_other.go` returns `ErrUnsupported`).
2. **Two-phase read:** the Inbox is read through `Folder.GetTable` (one row per mail, cheap columns). Only candidates that pass the cheap checks and are not already known are opened (`GetItemFromID`) for recipients, transport headers and the preview. This keeps Outlook busy time low and keeps Object Model Guard-sensitive reads to a few items.
3. **Date filter:** `@SQL=%last7days("urn:schemas:httpmail:datereceived")%` (locale-independent); rows are clipped to `now-7d` in Go as well. If the filtered table fails, fall back to an unfiltered table sorted by `[ReceivedTime]` descending, stopping at the first older row.
4. **Working hours:** `DefaultTime`–`EndOfDay` on `WorkDays`, in the local zone. If `EndOfDay <= DefaultTime`, grace counts calendar hours.
5. **Waiting since:** the item's `CreatedAt` is the email's received time, so "waiting 5 h" is honest and the list orders by age.
6. **Nudge at once:** a normal (non-backlog) item is saved with `SnoozeUntil = now`; the scheduler's snooze alert is a nudge card that fires immediately, and later nudges follow the usual rule.
7. **Quiet backlog:** a backlog item is saved and every alert key the scheduler would cover at `now` is marked notified (as `ApplyRemoteItems` does), so the first nudge is the next working morning. One summary card (`Kind "mail"`) reports the count.
8. **Backlog trigger:** no successful poll recorded, a source on now that was off at the last successful poll, or more than one working day of working time (`EndOfDay-DefaultTime`) since the last successful poll. A regular poll that would create more than 3 items is treated as a backlog too (no burst of cards).
9. **Cap:** candidates are processed newest first; past 50, the rest are counted (`Over`), reported in the summary card text and in Settings, not created.
10. **Stable ID:** Crockford base32 of the first 16 bytes of `sha256("mail:"+MailKey)`, through `ulid.ULID.String()` (26 chars, passes the item-ID check).
11. **Rules shape:** `settings.MailRule{Kind, Value string; BuiltIn bool}`. Kinds: `sender`, `name` (sender name part), `domain`, `subject`, `headers`, `display-name`. A nil rule list (settings saved before this feature) means the defaults; an empty list means none.
12. **Projects:** `[]settings.MailProject{Key, Tag}` (not a map: Mongo keys cannot contain dots). `Key` is a lowercase domain, or a full address for public mail domains.
13. **Company domains:** stored empty means "the Outlook account's own domain" (shown pre-filled in Settings from the status).
14. **Mail settings are owned by MailService:** `core.SaveSettings` always keeps the stored `Mail` block, so the Settings form's Save can never revert a change made in the email section. `core.SaveMailSettings` is the only writer.
15. **Older shared docs:** an Atlas settings document without `mail_grace_ms` keeps the local shared mail settings.
16. **Archive:** a folder named `Archive` (any case) counts as archived. `GetItemFromID` failing counts as deleted (spec).
17. **Object Model Guard:** HRESULT `0x80070005` or `0x80004004` from a read marks the watcher blocked for this app run.

## Review Focus

1. A sender address with odd case or a display-name-only Exchange sender (`EX` type) → still compared as lowercase SMTP; an empty sender address is a candidate resolved in details, never a crash. (Task 2, Task 4 tests)
2. An email received outside working hours (Friday 20:00) → grace starts at the next working morning (Monday 09:00 + 4 h = 13:00). (Task 3 test)
3. Two computers create the same email → same item ID; an item closed on one is never recreated on the other. (Task 5 test)
4. The Settings form saved after the email section changed something → the email change survives. (Task 6 test)
5. A subject containing `#tag`, `tomorrow 9am` or `"` → stored literally (no parsing), `"` → `”`. (Task 5 test)

---

### Task 1: Settings — the `Mail` block, defaults, validation, shared sync

**Files:**
- Create: `internal/settings/mail.go`, `internal/settings/mail_test.go`
- Modify: `internal/settings/settings.go` (field, wire, Shared/WithShared/Equal, Defaults, Validate)

**Interfaces — Produces:**
```go
type MailRule struct { Kind, Value string; BuiltIn bool }          // json kind,value,builtIn
type MailProject struct { Key, Tag string }                         // json key,tag
type Mail struct {
    CategoryOn, OutsideOn bool            // per device
    Category       string                 // shared, "aws-reminder"
    CompanyDomains []string               // shared, lowercase; empty = account domain
    Grace          time.Duration          // shared, one of MailGraceOptions
    Rules          []MailRule             // shared
    Projects       []MailProject          // shared
}
type MailShared struct { Category string; CompanyDomains []string; Grace time.Duration; Rules []MailRule; Projects []MailProject }
var MailGraceOptions = []time.Duration{time.Hour, 2*time.Hour, 4*time.Hour, 8*time.Hour}
const DefaultMailCategory = "aws-reminder"
func DefaultMailRules() []MailRule
func DefaultMail() Mail
func (m Mail) Shared() MailShared; func (m Mail) WithShared(p MailShared) Mail; func (p MailShared) Equal(q MailShared) bool
func (m Mail) Validate() error
func (m Mail) ProjectFor(addr string) (tag string, ok bool) // domain, or address for public domains
func MailKeyFor(addr string) string                          // the Projects key for a sender
var PublicMailDomains = []string{"gmail.com","outlook.com","hotmail.com","yahoo.com","icloud.com","proton.me"}
```
`Settings.Mail Mail` (json `mail`); `Shared.Mail MailShared`.

- [ ] Tests: `TestDefaultMailRules` (headers rule, display-name rule, every name part and subject word from the spec, all `BuiltIn`); `TestMailJSONRoundTrip`; `TestMailMissingIsDefault` (settings JSON without `mail` → `DefaultMail()`, rules = defaults); `TestMailEmptyRulesStayEmpty`; `TestMailValidate` (bad grace, empty category, bad tag `"9x"`, unknown kind, empty value for a value kind, > 200 rules); `TestSharedIncludesMail` (Equal false when only a mail rule differs; switches not shared); `TestProjectFor` (`a@client-a.com` → domain key; `a@gmail.com` → address key).
- [ ] Implement; run `go test ./internal/settings/`; commit `feat(settings): mail watch settings block`.

### Task 2: Exclude rules and the owed decision (`internal/mailwatch`)

**Files:** Create `internal/mailwatch/mail.go` (types), `rules.go`, `owed.go`, `workhours.go`, and their `_test.go`.

**Interfaces — Produces:**
```go
type Header struct { EntryID, MessageID, ConversationID string; Received time.Time; Subject string
    Categories []string; FlagComplete bool; SenderName, SenderAddr string }
type Details struct { SenderAddr string; To, CC []string; Headers string; Preview string }
func (h Header) Key() string // lowercase MessageID, else EntryID
type WorkHours struct { Days func(time.Weekday) bool; Start, End int /*minutes*/; Loc *time.Location }
func WorkHoursFrom(s settings.Settings, loc *time.Location) WorkHours
func (w WorkHours) Add(t time.Time, d time.Duration) time.Time
func (w WorkHours) Between(a, b time.Time) time.Duration
type Config struct { CategoryOn, OutsideOn bool; Category string; Company []string; Me []string
    Rules []settings.MailRule; Grace time.Duration; Hours WorkHours }
func NewConfig(s settings.Settings, me []string, loc *time.Location) Config
// Prefilter: cheap checks on the table row. byCategory/outside report which source accepts it;
// excludedBy is the rule that rejected source (b) (nil when none).
func (c Config) Prefilter(h Header) (byCategory, outside bool, excludedBy *settings.MailRule)
// Owed: the full decision with details; at is when it becomes owed.
func (c Config) Owed(h Header, d Details, sentAfter func(conv string, t time.Time) bool, now time.Time) (owed bool, byCategoryOnly bool, excludedBy *settings.MailRule, at time.Time)
func RuleLabel(r settings.MailRule) string // "Sender name part: noreply"
```
Name-part match: lowercase local part with `-`, `_`, `.` removed contains the value with the same removal (`notification(s)` ships as two rules, `notification` and `notifications`; matching `notification` already covers both, so ship the singular forms plus the spec's listed plurals as given). Headers rule: `Auto-Submitted` ≠ `no`, `Precedence: bulk|list|junk`, `List-Unsubscribe`, `List-Id`, `X-Auto-Response-Suppress: All` (header names case-insensitive, folded lines handled). Display-name rule: name has no space and equals, ignoring case, the first label of the sender's domain.

- [ ] Tests (table, fixtures in `fixtures_test.go`): client-system alert from `alerts@client-a.com` subject "Alert: disk 90%" excluded; Sentry weekly report (`noreply@sentry.io`, list headers) excluded; Vercel usage summary excluded by subject; `ShopName <sales@shopname.com>` excluded (display-name, and name part); real `firstname@client-a.com` "Re: invoice layout" owed after grace; user only in CC → not owed; reply already sent (sentAfter true) → not owed; category email from `noreply@client-a.com` → owed, `byCategoryOnly` true; company sender `boss@mycompany.test` → outside false; each rule kind removed then added changes the verdict; uppercase sender `First@Client-A.com` matched as lowercase; empty `SenderAddr` in header → candidate (prefilter true), decided from `Details.SenderAddr`.
- [ ] `TestWorkHoursAdd`: Mon 10:00 + 4h = 14:00; Mon 16:00 + 4h = Tue 11:30 (09:00–17:30); Fri 20:00 + 4h = Mon 13:00; Sat 11:00 + 1h = Mon 10:00; End<=Start → calendar hours. `TestWorkHoursBetween`: Fri 17:00 → Mon 10:00 = 1h30m.
- [ ] Implement; `go test ./internal/mailwatch/`; commit `feat(mailwatch): exclude rules and owed decision`.

### Task 3: Store migration v6, item fields, Atlas mapping

**Files:** Modify `internal/model/item.go`, `internal/store/migrate.go`, `internal/store/store.go`, `internal/cloudsync/atlas/docs.go`; tests in `internal/store/store_test.go`, `internal/cloudsync/atlas/atlas_test.go`.

**Interfaces — Produces:** `model.Item` fields `MailKey, MailEntryID, MailConversation, MailFrom string; MailByCategory bool` (json `mailKey`, `mailEntryId`, `mailConversation`, `mailFrom`, `mailByCategory`). Migration v6 adds columns `mail_key, mail_entry_id, mail_conversation, mail_from` (TEXT NOT NULL DEFAULT ''), `mail_by_category` (INTEGER NOT NULL DEFAULT 0) and `CREATE INDEX items_mail_key ON items(mail_key)`. `(*Store).FindByMailKey(key string) (model.Item, error)` (any status; `ErrNotFound`), `(*Store).ListOpenMail() ([]model.Item, error)` (open, `mail_key != ''`). Atlas keys `mail_key`, `mail_entry_id`, `mail_conversation`, `mail_from`, `mail_by_category`; shared keys `mail_category`, `mail_company_domains`, `mail_grace_ms`, `mail_rules` (array of `{kind,value,built_in}`), `mail_projects` (array of `{key,tag}`).

- [ ] Tests: `TestMailFieldsRoundTrip` (Put/Get), `TestMigrationV6FromV5` (a v5 db upgrades, old rows get empty fields), `TestFindByMailKey` (finds a done item too), `TestListOpenMail`; atlas `TestItemMailFieldsRoundTrip` (itemSet → decodeItem), `TestSharedMailRoundTrip`, and in core `TestApplyRemoteSharedOldDocKeepsMail` (doc without `mail_grace_ms` keeps local mail shared).
- [ ] Implement (also `core.ApplyRemoteShared`: `p.Mail.Grace == 0` → keep local mail shared); run `go test ./internal/store/ ./internal/cloudsync/... ./internal/core/`; commit `feat(store): mail item fields, migration v6, Atlas mapping`.

### Task 4: Core — create and close mail items, mail settings writer

**Files:** Create `internal/core/mail.go`, `internal/core/mail_test.go`; modify `internal/core/core.go` (`SaveSettings` keeps stored `Mail`).

**Interfaces — Produces:**
```go
func MailItemID(mailKey string) string
// CreateMail stores a new reply owed for the email unless an item with that MailKey (or ID) exists in
// any status; created=false then. quiet marks the alerts due by now as notified; otherwise SnoozeUntil=now.
func (c *Core) CreateMail(m mailwatch.Capture, quiet bool) (it model.Item, created bool, err error)
// CloseMail closes an open mail reply with model.ReplyReplied or model.ReplyDropped; a closed or missing one is left alone (false).
func (c *Core) CloseMail(id, outcome string) (bool, error)
func (c *Core) OpenMail() ([]model.Item, error)
func (c *Core) SaveMailSettings(fn func(*settings.Mail)) (settings.Mail, error) // validates, stamps shared when it changed
// SetMailProject maps key→tag and retags every open mail item whose sender maps to key to [tag].
func (c *Core) SetMailProject(key, tag string) error
```
`mailwatch.Capture{Header; Details; ByCategoryOnly bool; Tag string}` is defined in Task 2's `mail.go`; `core` imports `mailwatch` for types only (mailwatch never imports core).

- [ ] Tests: `TestCreateMailFields` (text `Reply to Ana: Re: “draft” #x tomorrow` stored literally, Tags `[inbox]` or project tag, CreatedAt = received, Source `Outlook`, description has address and a blockquote preview); `TestCreateMailDedupe` (second call → created false; after CloseMail → still false); `TestCreateMailSecondDevice` (an item with `MailItemID(key)` applied through `ApplyRemoteItems` blocks creation); `TestCreateMailNudgeNow` (non-quiet: scheduler.Plan at now fires one nudge); `TestCreateMailQuiet` (quiet: Plan at now fires nothing for it; next fire is the next working day 09:00); `TestCloseMail` (replied / dropped outcomes, closed item untouched); `TestSaveSettingsKeepsMail` (Review Focus 4); `TestSaveMailSettingsStampsShared`; `TestSetMailProjectRetags`.
- [ ] Implement; `go test ./internal/core/`; commit `feat(core): create and close mail replies`.

### Task 5: The watcher (`internal/mailwatch/watcher.go`)

**Interfaces — Consumes:** Tasks 2 and 4. **Produces:**
```go
var ErrNotRunning, ErrBlocked, ErrUnsupported error
type Folder int // FolderInbox, FolderDeleted, FolderArchive, FolderOther
type State struct { Found bool; Folder Folder; FlagComplete bool; Categories []string }
type Conn interface {
    Me() ([]string, error)                               // the account SMTP addresses
    Inbox(since time.Time) ([]Header, error)
    Details(entryID string) (Details, error)
    Sent(since time.Time) (map[string]time.Time, error)   // ConversationID → latest SentOn
    State(entryID string) (State, error)
}
type Reader interface { Poll(ctx context.Context, fn func(Conn) error) error; Display(ctx context.Context, entryID string) error }
type Items interface {
    OpenMail() ([]model.Item, error)
    KnownMail(key string) (bool, error)                              // any status, by key or MailItemID
    CreateMail(Capture, bool) (model.Item, bool, error)              // *core.Core satisfies Items
    CloseMail(id, outcome string) (bool, error)
}
type Excluded struct { Sender, Subject, Rule string; At time.Time }
type Status struct { State string /*off|waiting|watching|blocked|error|unsupported*/; Error string; CheckedAt time.Time
    Waiting, Over int; AccountDomain string; Excluded []Excluded; RuleCounts map[string]int; Unmapped []string }
type Watcher struct { ... }
func New(d Deps) *Watcher // Deps{Reader, Items, Settings func() (settings.Settings, error), Meta get/set, Now, Loc, OnSummary func(n, over int), OnStatus func(Status)}
func (w *Watcher) PollOnce(ctx context.Context) error
func (w *Watcher) Run(ctx context.Context)  // 5-min loop; idle while both switches off; Kick() wakes it
func (w *Watcher) Kick(); func (w *Watcher) Status() Status
```

Poll order: settings → both off ⇒ `off`, return. Attach (`ErrNotRunning` ⇒ `waiting`). Close pass over `OpenMail()` (one `State` each; Sent map): Replied if `Sent[conv]` after `CreatedAt`; dropped if not found, Deleted, Archive, flag complete, or (MailByCategory and category gone). Then create pass: Inbox rows since now-7d, newest first, skip known keys, prefilter, details for candidates, `Owed`, cap 50, backlog per ruling 8, quiet per ruling 7. Record excluded (last 20, in memory) and rule counts. Persist `mail.last_poll` and `mail.sources` meta. 20 s context timeout. `ErrBlocked` ⇒ `blocked` for the run (no more polls).

- [ ] Tests with `fakeConn`/`fakeReader`/in-memory `Items` and a fake clock: every Closing row (sent reply, deleted/not found, archive, flag complete, category removed only when by-category, moved to another folder stays open); `TestBacklogOneCard` (first poll with 5 owed → 5 quiet items, OnSummary(5,0) once); `TestCap50` (60 owed → 50 created, Over 10); `TestRegularPollCards` (second poll with 1 new → not quiet, no summary); `TestBurstIsBacklog` (4 new → quiet + summary); `TestNotRunning` (state waiting, nothing created); `TestBlockedStops`; `TestOffNoAttach` (Poll never called); `TestNewSourceIsBacklog`; `TestExcludedList` (cap 20, counts by rule); `TestSecondDeviceNoDuplicate` (KnownMail true ⇒ skipped); `TestLogsNoPII` (capture `log` output during a poll; it contains none of the fixture subjects, names or addresses).
- [ ] Implement; `go test ./internal/mailwatch/`; commit `feat(mailwatch): the poll loop`.

### Task 6: The COM reader (`internal/mailwatch/outlook`)

**Files:** Create `outlook_windows.go`, `com_windows.go` (variant/dispatch helpers, release scope), `outlook_other.go`, `dryrun_windows_test.go`; `go.mod` moves `github.com/go-ole/go-ole` to a direct requirement.

**Interfaces — Produces:** `func New() mailwatch.Reader`. One goroutine with `runtime.LockOSThread` + `ole.CoInitializeEx(0, COINIT_APARTMENTTHREADED)`; `Poll`/`Display` send a job and wait (ctx). Each job: `GetActiveObject` by CLSID of `Outlook.Application` (`MK_E_UNAVAILABLE` → `ErrNotRunning`), `GetNamespace("MAPI")`, default folders 6 (Inbox), 5 (Sent), 3 (Deleted); every IDispatch released at the end of the job. Table columns: `EntryID`, `Subject`, `ReceivedTime`/`SentOn`, `SenderName`, `SenderEmailAddress`, `Categories`, proptags `0x1035001F` (Message-ID), `0x10900003` (flag status, 1 = complete), `0x5D01001F` (sender SMTP), `0x30130102` (conversation ID via `Row.BinaryToString`). Details: `Recipients` (Type 1 To, 2 CC; `AddressEntry.GetExchangeUser().PrimarySmtpAddress`, else proptag `0x39FE001F`, else `Address`), headers `0x007D001F`, `Body` cut to 500 runes. `Me`: `Session.Accounts` → `SmtpAddress`. `Display`: `GetItemFromID(id).Display(false)`.

- [ ] `dryrun_windows_test.go`: `TestDryRun` skips unless `AR_OUTLOOK_DRYRUN=1`; runs one read-only pass (Me, Inbox, Sent, Details for up to 10 rows, State for up to 5) and logs only counts and per-step milliseconds.
- [ ] `go build ./... && go vet ./...` (also `GOOS=linux go vet ./internal/mailwatch/...`); commit `feat(outlook): COM reader`.

### Task 7: MailService, alerts summary card, wiring

**Files:** Create `internal/app/mail.go`, `internal/app/mail_test.go`; modify `internal/app/app.go` (register), `internal/app/alerts.go` (`showMailSummary`).

**Interfaces — Produces (bindings):**
```go
type MailService struct{...}
func (m *MailService) Status() mailwatch.Status        // also event "mail:status"
func (m *MailService) Settings() (settings.Mail, error)
func (m *MailService) SaveSettings(next settings.Mail) (settings.Mail, error) // then Kick
func (m *MailService) RestoreDefaultRules() (settings.Mail, error)
func (m *MailService) SetProject(key, tag string) error
func (m *MailService) SetItemProject(itemID, tag string) error  // key from the item's MailFrom
func (m *MailService) ExcludeSender(itemID string) error         // adds sender rule, DropReply
func (m *MailService) OpenInOutlook(itemID string) error         // Reader.Display(MailEntryID)
```
Summary card: `AlertCard{Key: "mail|<unix>", Kind: "mail", Text: "5 client emails are waiting on you"}` (`1 client email is…`; over → `… (12 more not added)`), only one in the queue at a time.

- [ ] Tests: `TestMailSummaryText` (1, 5, over); `TestExcludeSenderAddsRuleAndDrops`; `TestSetItemProjectPublicDomain` (gmail address → address key); `TestMailSummaryReplacesOld`.
- [ ] Implement, regenerate bindings (`wails3 generate bindings -clean=true -ts -i`), `go test ./internal/app/`; commit `feat(app): MailService and the summary card`.

### Task 8: Frontend — email settings section, item actions, summary card

**Files:** Create `frontend/src/email-settings.ts`, `frontend/src/email-settings.test.ts`, `frontend/src/panel/mail-actions.ts`, `frontend/src/panel/mail-actions.test.ts`; modify `api.ts` (`api.mail.*`, `events.mailStatus`), `icons.ts` (Lucide `mail`), `item-row.ts` (mail icon), `list.ts` (row menu "Exclude this sender"), `panel/panel.ts` (mount mail actions), `alert.ts` (kind `mail`: Open list + dismiss), `settings.ts` (one mount line), `style.css` (one block at the end).

**Interfaces — Produces:** `mountEmailSection(root: HTMLElement): void`; pure helpers `statusText(s): {text, error}`, `ruleLabel(r)`, `parseRuleInput(kind, value): MailRule | string /*error*/`, `parseDomains(text): string[]`.

Section copy is the spec's, verbatim: title "Client emails I haven't answered", the intro, both switch labels and explanations. Controls act at once (like Voice). Status lines: "Watching Outlook · checked 2 min ago · 3 waiting", "Waiting for Outlook (classic) to open", the blocked text "Outlook blocked access. In Outlook: File › Options › Trust Center › Trust Center Settings › Programmatic Access.", or the error.

- [ ] Tests: both switches save independently; category field saves trimmed; company domains placeholder from `accountDomain`; rules list renders built-in badge, Remove, Add rule (validation message for empty value), Restore defaults; "What was excluded" counts and list; projects table lists `unmapped` with a tag input; panel actions shown only for `mailKey` items and call `openInOutlook`, `setItemProject`, `excludeSender`; row menu has "Exclude this sender" for an open mail reply; alert `mail` card shows Open list.
- [ ] `npx tsc --noEmit -p .` and `npx vitest run`; commit `feat(ui): client email settings and actions`.

### Task 9: Checklist, dry run, review, land

- [ ] Add rows CE1–CE8 to `docs/manual-test-checklist.md` (spec's manual list).
- [ ] Run the dry run if Outlook (classic) is running: `AR_OUTLOOK_DRYRUN=1 go test ./internal/mailwatch/outlook -run TestDryRun -v`; record counts/timings (no PII) in the plan's Results.
- [ ] Whole-branch review; fix findings.
- [ ] Merge `origin/master`, full suite (`go build ./... && go vet ./... && go test ./...`, `npx tsc --noEmit -p .`, `npx vitest run`, `wails3 build`), merge into master, push, full suite again.

## Results (29 Nov 2026)

- **Dry run on the user's Outlook** (read-only, counts and timings only): 1 account address; 170 Inbox rows in about 530 ms through the Table (all with Message-ID, ConversationID and SMTP sender); opening an email 25 to 90 ms; state check about 11 ms; no security prompt. With Outlook closed it reports "not running" and does not start Outlook.
- **Changes the dry run forced:** `Namespace.CurrentUser` and `GetExchangeUser` stalled Outlook for over 20 s, so addresses come from local MAPI properties only (`PR_SMTP_ADDRESS`, `PR_SENDER_SMTP_ADDRESS`). The default store's Sent Items was empty, so "replied" also comes from `PR_LAST_VERB_EXECUTED` (102 Reply, 103 Reply All), read from the Inbox table and in `State`.
- **Review fixes:** `MailFoundBy` (only the finding computer asks Outlook where an email went; only not-found HRESULTs mean deleted); last verb in `State`; flag-complete emails never owed; leftovers over the cap stay quiet; COM VARIANTs from `Columns.Add` and similar calls cleared; the stale-draft exemption is limited to the email section's own stamp chain; the email section reloads before each save and queues saves.
- **Seams for My day:** `outlook.Reader` with `Do(ctx, fn(*Session))` on the one STA thread, `Session.Folder(id)` (`FolderInbox`, `FolderSentMail`, `FolderCalendar`), `Session.Body(entryID, limit)` and `PlainBody` (quoted thread stripped).
