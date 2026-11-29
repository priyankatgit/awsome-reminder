# My day: meetings, due work, owed replies and my own promises in one place — Design

Builds on:
- `2026-11-29-client-email-watch-design.md`: the classic-Outlook COM reader, "Waiting on you", the project map and the Email tab;
- `2026-11-28-replies-owed-design.md`: reply items, nudges and the end-of-day sweep;
- `2026-11-29-settings-tabs-design.md`;
- the voice work (`internal/voice`), whose download, pinning and engine-lifecycle patterns are reused for the local AI model;
- `2026-11-27-ui-design-guide.md` and the black glossy theme.

## Intent / why
These are the user's own words, lightly trimmed:
- "since you've outlook classic, can you access calander? I would like have my upcoming meeting as also plan for reminder and how my day look like… Which combine everything due task, todays meeting, any mail which is overdue in reply if have say, we will check, we will get back to you etc…"
- "on mail even I have replied but the context of reply say that I need to reply again in few days with details, our system should smart enough, to detect and keep it open with overdue date and remind me in advance… in typical coroparte wrold, we alwasys says that, will get back to you, will look into that, will send updates by eod or tomorrow or next week… so can we keep the mail open, also summarize mode will be good somewhere"
- "in-short I'm leaving this you on guys to desing and for real use"

So there are three things, and every design call below is ours *[our call]*, made for real daily use:
1. **Meetings:** today's Outlook meetings, with a heads-up before each one.
2. **Promises:** "I'll get back to you by EOD" in the user's **own sent emails** becomes an open commitment with a due date, reminded in advance, even though they did reply.
3. **My day:** one view that shows the day (meetings, due tasks, owed replies, promises), plus a **Summarize** mode written by a local AI model.

**Success:** the user opens one screen in the morning and knows the day. No promise made in an email ("will send details tomorrow") is silently forgotten. Nothing leaves the computer.

## Goals
1. **Calendar.** While classic Outlook runs, read today's and tomorrow's appointments from the default Calendar every 5 minutes, through the same COM reader. Each one feeds the My day timeline and a **heads-up alert** (default 5 minutes before) with **Join** (the Teams or other online-meeting link) and **Open in Outlook**. Meetings are not turned into tasks, so they don't clutter the list.
2. **Promises.** Read the user's Sent Items from the last 14 days.
   - **Find:** spot sentences where the user committed to a future action, with or without a time. Patterns include "will get back to you", "will look into it", "will check and update", "will send the details", "by EOD", "tomorrow", "next week", "early next week" and "on Monday".
   - **Record:** each becomes a **promise item**, a reply owed with a due date: `OwedTo` the recipient, text "Send <person> <what was promised>", and the due date from the promise.
   - **Remind:** alerts come before it is due, using the normal lead times.
   - **Fulfil:** a later message the user sends in the same conversation closes it, unless that message makes a new promise, which then replaces it.
3. **My day view.** A second view in the list window (header switch **List · My day**, `Ctrl+D`; it opens on My day before noon on working days *[our call]*), with:
   - **Timeline:** today's meetings on a time rail with a "now" line, free gaps of 30 minutes or more marked as "Free 14:00–15:30", and the next meeting highlighted with a Join button.
   - **Due today and overdue:** the user's tasks, and **promises due**.
   - **Waiting on you:** owed replies, from Ctrl+Alt+R and from Outlook.
   - **Header line:** "4 meetings · 3 due · 2 waiting · 1 promise".
4. **Summarize** (local AI; nothing leaves the computer):
   - **Summarize my day:** a 3–5 sentence brief at the top of My day (meetings, the busiest stretch, what's overdue, promises due), and optionally as the **morning brief** alert at the default time.
   - **Summarize this email:** on any Outlook-sourced item in the details panel, 2–4 bullets covering what they want, what you promised and any deadline.
5. **Local AI model, consented and pinned.** A small instruct model runs through `llama.cpp`'s `llama-server`. It is downloaded on consent with a pinned SHA-256, started on demand, and stopped when idle, exactly like the speech engine. It is optional: without it, promises are found by rules alone and Summarize is hidden.

## Non-goals
- Creating, changing or answering meetings, and sending or drafting email.
- Calendars other than the default Outlook calendar, shared calendars, and Teams chats.
- Cloud AI. The user wants a local model; nothing is sent to any AI service.
- Meeting transcription (item 3 of the user's earlier list; a separate design).

## Anti-goals (failure even if it works)
- Promise noise: polite filler ("let me know", "happy to help", "will do") or the *other* person's promises become items. Precision beats recall.
- A promise reappears after the user closed it, or one sent email creates several items.
- The model makes the laptop sluggish: slow typing, or dictation stalls while it runs.
- My day is slower to open than the list, or empty-looking when Outlook is closed (it must still show tasks and owed replies).
- Meeting alerts fire for declined or cancelled meetings, or twice for one meeting.

## Approaches
**Finding promises:**
- **Rules plus a local model (chosen).** A fast rule pass on the user's own text (quoted thread stripped) finds candidate sentences: a first-person future commitment ("I'll", "I will", "we will", "will get back", "let me check", "I'll share/send/update", "will revert") plus an optional time phrase. The model then sees only the candidate sentences and the subject. It answers in strict JSON: `{is_promise, what, to_whom_hint, when_phrase}`, and `when_phrase` is resolved by the app's existing date parser, not by the model. Without the model, rule candidates with a time phrase become promises, and those without one are skipped. This is cheap (only candidates reach the model) and private, and it degrades gracefully.
- **The model reads every sent email.** It catches more, but it is too slow on this laptop's CPU (Small speech takes about 5 s per phrase; a 1–3 B model takes several seconds per short email), and it is noisier.
- **Rules only.** Fast, but "I'll look into it and revert" with no date, or indirect phrasing, slips through. Kept as the fallback.

**Calendar:** COM through the existing reader (chosen). The alternative, Graph, was rejected for the same reasons as for mail.

**My day placement:**
- **A view inside the list window (chosen):** one window, already open with the hotkey and tray.
- **A separate window:** more windows to manage.
- **A section at the top of the list:** too crowded.

## Design

### Calendar reading (extends the COM reader)
- **Query:** `GetDefaultFolder(olFolderCalendar).Items`, sorted by `[Start]` with `IncludeRecurrences = true`, then `Restrict("[Start] < '<tomorrow 23:59>' AND [End] > '<today 00:00>'")`. Iterate and stop past the end. A recurring series must not be read whole.
- **Fields:** `GlobalAppointmentID` plus `Start` (the occurrence key), `Subject`, `Start`, `End`, `Location`, `AllDayEvent`, `BusyStatus`, `ResponseStatus` (skip declined), `MeetingStatus` (skip cancelled), `Organizer`, and the online-meeting link. Take that from `IsOnlineMeeting` with the join URL where available, else the first `https://teams.microsoft.com/l/meetup-join/…` or similar meeting URL in the body.
- **Storage:** meetings live in memory, plus a small cache table for My day when Outlook is closed (today only, cleared daily). They are not items and are not synced.
- **Heads-up alerts:**
  - **One per meeting occurrence,** at Start minus the lead time (Settings: off, 1, 5 (the default), 10 or 15 min). It uses the existing alert card: "Starts in 5 min · Room/Teams" with **Join** (opens the URL with the system browser or app), **Open in Outlook** and **Dismiss**.
  - **Skipped** for all-day events, declined or cancelled meetings, and meetings the user is the only attendee of *[our call: personal blocks]*.
  - **Deduplicated** by occurrence key, so a reschedule moves the alert rather than adding one.

### Promises (extends the COM reader and the items)
- **Which sent emails** *[our call, builder check]*: only emails with a **client** in To. A client is a recipient outside the company domains and not matched by an exclude rule, or a recipient whose domain has had `aws-reminder` mail. These are the same definitions as the client-email design, from the Email tab's shared settings. Internal mail ("I'll check with the team") is out of scope for v1; it is the main source of noise. The promise switch works on its own, but uses the company domains and exclude rules from the Email tab.
- **What is read:** Sent Items from the last 14 days, the plain-text body with the quoted thread stripped (cut at the first "From:", "-----Original Message-----", "On … wrote:" or the Outlook reply separator), plus subject, recipients, `ConversationID`, `SentOn` and the Internet `Message-ID`.
- **Rule pass (Go, table-tested):**
  - **Split** the user's text into sentences.
  - **Candidate:** a sentence with a first-person future commitment (an `I'll / I will / I shall / we'll / we will / I'm going to / let me / will revert / will get back / will share / will send / will update / will check / will look into / will confirm / will circle back / will follow up` family).
  - **Not a candidate:** a question or a conditional ("will you…?", "if…"), or polite filler (`will do`, `happy to help`, `let me know`, `will keep you posted` without an object *[our call]*).
  - **Time phrase:** found by the existing `internal/parser` time grammar, extended with `EOD`, `end of day`, `COB`, `by tomorrow`, `early next week`, `later this week`, `in a couple of days`, `by <weekday>` and `next week`.
- **Model pass** (when installed): the candidate sentences (at most 5) plus the subject go to the model with a fixed prompt and JSON grammar (llama.cpp `json_schema`). It returns `is_promise`, `what` (at most 12 words, imperative, "send the access details") and `when_phrase` (verbatim or empty). If the model rejects the candidate, nothing is created.
- **Due date:**
  - **With a time phrase:** the parser resolves it against `SentOn`, where `EOD` means the end-of-day setting on that day.
  - **Date only:** a phrase with a date but no time ("tomorrow", "next week", "on Monday") is due at the **end-of-day setting** on that date, not the parser's 09:00 default *[our call, builder check]*. The promise is kept during that working day, so the lead-time alerts land within it.
  - **No time phrase:** `SentOn` plus 2 working days, at end of day *[our call: the corporate "I'll get back to you" norm]*.
- **The item:**
  - **Fields:** `Reply: true`, `Source: "Outlook"`, `OwedTo` the main To recipient's display name, `MailKind: "promise"`.
  - **Text:** `Promised <Name>: <what>`.
  - **Due:** the due date, so the normal lead-time alerts give the "remind me in advance" the user asked for.
  - **Tag:** the project of the recipient's domain.
  - **Description:** the promise sentence quoted, the sent time, and **Open in Outlook**.
  - **Identity:** `MailKey` is the Message-ID plus `#promise`, so it is deduplicated and never recreated once closed.
- **Fulfilment** *[our call, builder check]*:
  - **Same conversation:** on each poll, an open promise whose conversation has a later sent message closes as **Replied**, if that message has no new promise. If it has one, the old promise closes and the new one is created.
  - **New email to the same person:** people often send the promised details as a new email with a new subject. When the model is installed, a later sent email to the same recipient address, before the due date plus one working day, is shown to the model with the promise ("Does this email deliver: <what>? yes/no"), and a yes closes it as Replied. Without the model, a new email never closes it; instead the promise's row shows "You wrote to <Name> since", with a one-click **Done**.
  - The item stores the To recipients' addresses (`MailTo`) for this matching.
  - The user can also mark it done, choose "No longer needed", or snooze it.
- **Turning it on with old mail** *[our call, builder check]*:
  - **Lookback:** the first scan looks back only 3 working days, not 14. The 14-day window applies after that.
  - **Overdue promises:** any whose due date is more than 1 working day past are skipped, on the reasoning that they are likely done, or too old to nag about.
  - **No alert flood:** the rest are created quietly, with one summary card ("3 promises from your recent emails"), following the same no-flood rules as the client-email design (at most 50 items, one card).
- **List placement:** promises show in "Waiting on you" under the person, with a `handshake` icon and the due chip, and in My day under "Due today / overdue".

### Local AI model
- **Engine:** the `llama.cpp` release `llama-server` CPU build for Windows x64, pinned by release tag and SHA-256 and downloaded on consent. It sits in the voice folder's sibling `ai/` folder, which moves with the data folder.
- **Model:** a small instruct GGUF, pinned by Hugging Face commit, size and SHA-256. Candidates are measured on this laptop:
  - Qwen2.5-1.5B-Instruct Q4_K_M (about 1.1 GB, Apache-2.0);
  - Llama-3.2-3B-Instruct Q4_K_M (about 2.0 GB);
  - Phi-3.5-mini-instruct Q4_K_M (about 2.4 GB, MIT).

  Pick the smallest that passes the promise fixture set (at least 90% correct on 40 hand-written promise and non-promise sentences, made up and containing no real data) within **8 s per email** and **15 s for the day summary** on this laptop under normal load. Record the measurements in the plan.
- **Lifecycle:** like `voice.ServerEngine`.
  - Started on first need, stopped after 60 s idle.
  - Low process priority, and `-t` at half the cores minus 1 (at least 1).
  - The promise backlog runs only when the user has been idle for 2 minutes, or in small batches of at most 3 emails per poll, so typing and dictation never compete with it.
  - **Never concurrently with a dictation:** the voice session holds a lock that the AI work waits on.
- **Prompts:** fixed and versioned in code, with JSON schema output for extraction. The summaries use plain text with a 120-word cap and strict instructions not to invent facts beyond the given lists (meetings, tasks and replies are passed as compact lines).

### My day view (list window)
```
┌ Sat 29 Nov ─────────────── List · [My day] ─────────── ✨ Summarize ┐
│ 4 meetings · 3 due · 2 waiting · 1 promise                          │
│ ┌ brief (after Summarize) ─────────────────────────────────────────┐ │
│ │ Busy morning: sprint scrum at 11:30 and client review at 12:30…     │ │
│ └──────────────────────────────────────────────────────────────────┘ │
│  TODAY                        │  DUE & OVERDUE                       │
│  09:30  Standup (15m)   Join  │  ● Promised Alex: send access details│
│  ── now 10:12 ──────────────  │    due today 17:30   (from email)    │
│  11:30  Sprint scrum    Join  │  ○ Fix scroll-to-bottom issue  #web   │
│  12:30  Client review   Join  │  WAITING ON YOU                      │
│  Free 13:30–16:00             │  ↩ Sam · "Request for access…"  2d   │
│  16:00  1:1 with Jordan       │  ↩ Riya · "Shipping costs"      5h   │
└─────────────────────────────────────────────────────────────────────┘
```
(The names in the sketch are made up.)

- **Layout:** two columns on wide windows (the timeline on the left, about 40%), stacked below 900 px. It uses the existing row component for tasks and replies, so actions (Done, snooze, details) behave the same everywhere.
- **Timeline:** fixed slots from 1 h before the first meeting to 1 h after the last (or 9:00–18:00 when there are none).
  - The now-line moves every minute.
  - Past meetings are dimmed (`--fg-muted`).
  - The next meeting is highlighted with `--accent-text` and has **Join**.
  - Overlapping meetings sit side by side.
- **Without Outlook:** the timeline shows "Open classic Outlook to see your meetings" when Outlook is closed (with a cached copy if one is from today). It shows "Calendar is off" (linking to Settings) when that switch is off.
- **Summarize:**
  - The ✨ (Lucide `sparkles`) button shows the brief in a card, with a subtle shimmer while it generates. It is cached until the day's data changes, and there is a **Regenerate** button. Without the model, the button reads "Set up summaries" and opens the AI consent.
  - **Morning brief:** at the default time on working days, an alert card says "Your day: 4 meetings, 3 due, 2 waiting" with **Open My day**. The model summary is the card body when available.
- **Keyboard:** `Ctrl+D` toggles List and My day. Rows work like list rows. `J` joins the next meeting when the timeline has focus.
- **Look:** tokens only, Lucide icons (`calendar`, `sparkles`, `handshake`, `video`), `prefers-reduced-motion`, and contrast of at least 4.5:1, following the design guide.

### Settings
- **Replies & email tab (alongside the Email section):** add "**Track my promises in sent email**", a switch, off by default. Explanation: *"Reads your sent emails from the last 14 days for things you said you'd do ('I'll get back to you by EOD', 'will send details next week') and reminds you before they're due. Closes them when you write to that person again."* Fields: the default due when no date is said (1, 2 (the default) or 3 working days). Promises use the Email tab's company domains and exclude rules to know who is a client.
- **New Calendar tab** (`calendar`), placed after Reminders:
  - **Show my Outlook meetings**, a switch, off by default;
  - the heads-up time;
  - the "Skip meetings where I'm the only attendee" option;
  - the morning brief, on or off;
  - "Open My day in the morning".
- **New AI tab** (`sparkles`):
  - **Local AI for summaries and promise detection**: model download and consent (size shown), status, Remove;
  - **Use AI to check promises**, which defaults on once installed;
  - **Summaries**, on or off.

  The explanation says that everything runs on this computer, and how much memory and disk it uses.

### Data
- **Items:** promise items use the client-email item fields (`MailKey`, `MailEntryID`, `MailConversation`, `MailFrom`) plus `MailKind` (`"unanswered"` or `"promise"`), as an additive migration that syncs.
- **Meetings:** a local cache table `meetings_today`, not synced.
- **The AI files** live in `ai/`, alongside the `voice/` folder.

## Privacy
- **Calendar, mail and the AI model all stay on this computer.** Only items (the promise text and its quote) sync to the user's own Atlas, like every item.
- **Prompts and model output are never logged.** Logs hold counts and timings only.
- **Phone push** "hide text" applies to promises.

## Constraints
- **Windows only.** Classic Outlook COM through `go-ole` (no cgo), behind the same interface as the client-email reader.
- **No polling** while the relevant switches are off or Outlook isn't running.
- **CPU:** the AI work never runs while a dictation is in progress, and the backlog runs only when the user is idle.
- **Repository hygiene:** no real names, domains or mail in the repo, fixtures, logs or commits. Fixtures are made up.

## Phasing (each lands separately: merged, pushed and the suite run)
1. **Calendar and My day, without AI.** Calendar reading, heads-up alerts, the My day view, the Calendar tab and the morning brief (counts only).
2. **Promises by rules.** The Sent Items read, the rule pass, promise items and fulfilment, and the setting.
3. **Local AI.** The llama.cpp engine and model (measured and pinned), the model check for promises, Summarize my day, Summarize this email, and the AI tab.

Phase 1 needs the client-email reader on master first, so it starts after that lands. Phase 2 can run alongside phase 1 if the two touch different files (the reader request interface is shared, so phase 2 rebases on phase 1).

## Left to the builder
- The COM request plumbing.
- Exact regexes and the sentence splitter.
- The llama.cpp release tag and model choice, within the measurement rule.
- Timeline rendering details within the design guide.
- Migration numbers.

## Verification
- **Go tests:**
  - **Calendar:** occurrence expansion, with skips for declined, cancelled, solo and all-day meetings, in table tests over a fake COM layer.
  - **Heads-up:** dedupe and reschedule.
  - **Promises:** the rule pass on the 40-sentence fixture set; due-date resolution (EOD, tomorrow, next week, no phrase); fulfilment and replacement; no recreation after closing.
  - **AI engine:** the lifecycle and the dictation lock, with a fake server like the voice tests.
- **Frontend (vitest):**
  - the My day layout (two columns and stacked);
  - the now-line and free gaps;
  - empty and Outlook-closed states;
  - Summarize's states (not installed, generating, done, error);
  - `Ctrl+D`;
  - the new Settings tabs.
- **Manual:**
  - a real morning with Outlook open: meetings correct (including a recurring one), Join opens Teams, the heads-up fires once;
  - a sent "will send details tomorrow" email becomes a promise due tomorrow, and a later email to that person closes it;
  - Summarize stays under 15 s;
  - dictation is never slowed.
