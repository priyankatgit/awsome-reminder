# My day: calendar (phase 1, calendar part) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans. Steps use checkbox (`- [ ]`) syntax.

**Goal:** Today's and tomorrow's classic-Outlook meetings feed My day's timeline (`myday.MeetingsSource`) and a heads-up alert before each one, configured in a new Calendar tab.

**Architecture:** `outlook.Session.Meetings` reads the calendar on the existing COM thread. A new pure-Go package `internal/meetwatch` polls it while the switch is on, keeps today's copy for when Outlook closes, implements `myday.MeetingsSource` and fires heads-up alerts with dedupe in `notify_log`. `CalendarService` binds the settings section `frontend/src/calendar-settings.ts` and "Open in Outlook".

**Spec:** `docs/superpowers/specs/2026-11-29-my-day-design.md` (Calendar reading, Heads-up alerts, Settings › Calendar tab). Builds on `2026-11-29-client-email-watch.md` (the reader) and `2026-11-29-my-day-phase1.md` (rulings 1–10).

## Global Constraints
- Never start Outlook; attach with `GetActiveObject` only, on the one COM thread (`outlook.Reader.Do`).
- No polling while "Show my Outlook meetings" is off (the default).
- Meetings are not items and are not synced. Logs carry counts and timings only.
- Fixtures are made up. UI follows the design guide, with Lucide icons, tokens only and one CSS block at the end of `style.css`.

## Rulings
1. **Settings block `Calendar`** (json `calendar`):
   - **Fields:** `On` is per device (Outlook is per device); `HeadsUp` (0 = off, 1, 5 (the default), 10 or 15 min), `SkipSolo` (true), `MorningBrief` (true) and `MyDayMorning` (true) are shared.
   - **Owner:** like `Mail`, it is written only by `core.SaveCalendarSettings` (`CalendarService`). `core.SaveSettings` keeps the stored block, and the email section's stamp-chain exemption covers calendar saves too.
   - **Atlas:** `cal_heads_up_ms`, `cal_skip_solo`, `cal_morning_brief`, `cal_my_day_morning`. A document without `cal_heads_up_ms` keeps the local values (decoded as `HeadsUp = -1`).
2. **Query:**
   - `Calendar.Items` with `Sort("[Start]")` and `IncludeRecurrences = true`, then `Restrict("[Start] < 'to' AND [End] > 'from'")`, with the dates written in the user's own short date and time format (`GetDateFormatEx` / `GetTimeFormatEx`, `LOCALE_NAME_USER_DEFAULT`). The Jet date parser is locale-bound.
   - Iteration stops past `to`, with at most 200 occurrences.
3. **Left out at the source:** declined (`ResponseStatus` 4), and cancelled (`MeetingStatus` 5 or 7).
   - **Solo:** `MeetingStatus` 0 (an appointment, not a meeting) or at most 1 recipient. Solo meetings show on the timeline; only the heads-up skips them when `SkipSolo` is on.
   - **All-day:** all-day events never get a heads-up.
4. **Join link:**
   - The first meeting URL in `Location`, then in `Body`: `teams.microsoft.com/l/meetup-join`, `teams.live.com/meet`, `*.zoom.us/j/`, `meet.google.com/`, `*.webex.com/`. Only `https://`.
   - `IsOnlineMeeting` is not in the classic object model for appointments, so the body link is the source.
5. **Keys:**
   - `Meeting.Key` = `GlobalAppointmentID|YYYY-MM-DD` (local date of the start). A reschedule within the day keeps the key.
   - The heads-up's notify key is `meet|<sha256(key)[:16]>|<startUnix>`, so a rescheduled meeting alerts at its new time once, and never twice for one time.
6. **Heads-up:**
   - Fires once `now ≥ Start − HeadsUp` and `now < Start`. One that is late (app asleep) still fires before Start; after Start it is dropped.
   - The card has kind `meeting`, the time line "starts in 5 min · <Location>", and the body is the subject.
   - **Buttons:** **Join** (when there's a link; through `OpenURL`), **Open in Outlook** (`CalendarService.OpenMeeting`, by EntryID) and the close button (Dismiss). No phone push.
7. **Freshness:**
   - The watcher polls every 5 min while on (and on Kick), keeping today's and tomorrow's meetings in memory.
   - `Meetings()` for My day reads live (bounded by My day's 5 s), falling back to the in-memory copy from today with `outlookClosed`. There is no `meetings_today` table: a restart with Outlook closed shows "Open classic Outlook…".
8. **Morning brief and My day in the morning:**
   - `appRules` takes `Brief` from `Calendar.MorningBrief`.
   - The list's `shouldOpenMyDay` also needs `calendar.myDayMorning` (missing = true).
9. **Tab:** `calendar` (icon `calendar`) after Reminders, with `<section id="calendar-section">`, mounted like the email section.

## Tasks
- [ ] 1. Settings `Calendar` block, Shared, Atlas and memsync, old-document rule, `core.SaveCalendarSettings`, `SaveSettings` keeps it. Tests: JSON defaults, validate, round trip, old doc.
- [ ] 2. `myday.Meeting` gains `Solo` and `EntryID` (json `entryId`). `internal/meetwatch`: Watcher (poll, cache, `MeetingsSource`, heads-up planner). Tests with a fake reader and clock: skip solo and all-day, dedupe, reschedule, late fire before start, off means no read, Outlook closed returns the cache.
- [ ] 3. `outlook.Session.Meetings(from, to)` and the locale date format; `JoinURL` extraction (pure, tested); dry run row (counts only).
- [ ] 4. App: `CalendarService` (Settings, SaveSettings, Status, OpenMeeting), the heads-up card (`AlertCard.JoinURL`, `Location`, `EntryID`), wiring (`Deps.Meetings` = the watcher), `rules.go` brief from settings. Tests.
- [ ] 5. Frontend: the `calendar` tab and `calendar-settings.ts`; the alert card kind `meeting`; `shouldOpenMyDay` with the setting. Tests.
- [ ] 6. Checklist rows CA1–CA6, review, merge `origin/master`, full suite, merge into master, push.

## Results (30 Nov 2026)
- **Calendar dry run on the user's Outlook** (read-only, counts only): 9 occurrences for today and tomorrow in 171 ms (5 today, 2 solo, 7 with a join link, recurring series expanded across both days). The Restrict dates are in the user's own format (`30-11-2026 12:00 AM`), and the Jet parser reads them. `GetNext` past the last item returns S_FALSE as an error from go-ole, and that now ends the walk.
- **Review fixes:**
  - A blocked `Body` read stops the read: it is a blocked state, and there are no repeated prompts.
  - COM errors are no longer taken for the end of the list.
  - My day's short reads leave the status alone, and a busy Outlook keeps today's copy.
  - A failed settings read keeps the switch.
  - There is no heads-up from a copy read on an earlier day.
  - A missing GlobalAppointmentID is an error.
  - The occurrence limit returns what was read.
  - Newer Teams links and two-level Webex hosts are recognised.
  - A rescheduled meeting's card replaces the old one.
- **Merge with meeting notes:** that work uses alert kinds `meeting-ask` and `meeting-live`, so the heads-up kind is `heads-up`.
