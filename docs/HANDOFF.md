# Handoff: Awesome Reminder (end of 28 Nov 2026)

Start here in a new session. Repo: `github.com/priyankatgit/awsome-reminder`. Main checkout: `D:\work\awesome-reminder` on `master`.

## Where things stand

`master` is at **`a4b0576`**, pushed. **Every roadmap item is built, reviewed and merged.** Go and frontend tests and `wails3 build` all pass on `master`.

| Feature | Merge commit | Spec / plan |
|---|---|---|
| Phase 1: hotkey capture box, plain-English parser, tray list, alerts, Settings, `todo.md` export, autostart | (early) | `docs/superpowers/specs/2026-11-27-awesome-reminder-design.md`, `plans/2026-11-27-phase1-local-core.md` |
| Phase 1.5: local voice dictation (whisper.cpp) | (early) | `plans/2026-11-27-phase1.5-voice.md` |
| Phase 1.6: details panel, Markdown and images, priority, reminder bell, pending badge | `931cbd2` | `specs/2026-11-28-task-details-priority-design.md` |
| Motion polish: springs, FLIP reflow, row grows into the panel, fly to tray, celebration | `a50d7ad` | design guide, Motion section |
| Phase 2: optional MongoDB Atlas sync (your own cluster), logging, hardening | `6de9cbc`, `43c7493`, `b953ea8` | `specs/…`, `plans/2026-11-28-phase2-atlas-sync.md`, `docs/atlas-setup.md` |
| Replies owed: Ctrl+Alt+R grabs a selected message; "Waiting on you", nudges, end-of-day sweep | `ede4779`, `43c7493` | `specs/2026-11-28-replies-owed-design.md`, `plans/2026-11-28-replies-owed.md` |
| Phase 3: "Hey Awesome" wake word (sherpa-onnx), multi-task dictation, review list | `800ecf4` | `specs/2026-11-28-hands-free-voice-design.md`, `plans/2026-11-28-phase3-hands-free-voice.md` |
| Data folder: first-run choice, move/adopt, unavailable screen, Settings section | `4bf6cfb`, `1221d6c` | `specs/2026-11-28-data-folder-design.md`, `plans/2026-11-28-data-folder.md` |
| Phase 4: ntfy phone push, scheduled ahead on the server, Done/Snooze from the phone | `3297395` | `specs/2026-11-28-phone-push-ntfy-design.md`, `plans/2026-11-28-phase4-phone-push.md` |
| Black glossy theme ("Obsidian"), 880 px capture box, Shift+Enter / multi-line paste multi-task typing | `d6827a3` | `specs/2026-11-28-black-glossy-theme-design.md` (R1–R9) |
| Capture follow-ups: Ctrl+Enter saves and opens the list, "Saved N · Undo" for typed batches, High dot blinks 9.6 s then glows | `938ddf3`, `a4b0576` | same spec, R10–R12 |
| Voice accuracy: speech model choice (Base / Small, recommended / Large v3 Turbo), beam search, vocabulary prompt, "Words I use" | see `git log --grep "voice accuracy"` | `specs/2026-11-28-voice-accuracy-design.md`, `plans/2026-11-28-voice-accuracy.md` |
| My day, phase 1 (no calendar yet): List · My day switch and Ctrl+D, timeline with now-line and free gaps behind `myday.MeetingsSource` (no-op reports "not connected"), due/overdue and waiting rows, morning brief card with counts. The calendar reader, its Calendar tab and the switches for the brief and "Open My day in the morning" come with the Outlook work | see `git log --grep myday --grep brief` | `specs/2026-11-29-my-day-design.md`, `plans/2026-11-29-my-day-phase1.md` (rulings) |
| Client emails I haven't answered (classic Outlook through COM): category source and outside-company source (off by default), exclude rules with defaults, grace in working hours, closing from Outlook (replied via Sent Items or the last verb, deleted, archived, flag complete, category removed), quiet backlog with one summary card, 50-item cap, Projects, Open in Outlook / Set project… / Exclude this sender. Reader seams for My day: `outlook.Reader.Do`, `Session.Folder`, `Session.Body` / `PlainBody` | see `git log --grep mailwatch --grep outlook` | `specs/2026-11-29-client-email-watch-design.md`, `plans/2026-11-29-client-email-watch.md` (rulings, results) |
| Local AI (llama.cpp `llama-server` b12645 + Llama 3.2 3B Instruct Q4_K_M, 2.0 GB, on consent): Settings › AI tab (download, progress, Remove, "Use AI to check promises", "Summaries"), **Summarize my day** in the My day header, **Summarize this email** in the details panel for Outlook items, the **morning brief** card's body is the model's day summary (waits 15 s, else the counts; a later summary replaces them), `ai.Manager` implements `promise.Confirmer` (not wired yet: nothing calls `promise.Detect`). Below-normal priority, 7 threads, stops after 60 s idle, never during a dictation (`internal/dictation` lease). Files in `ai/` beside `voice/`, moved with the data folder | see `git log --grep "(ai)"` | `specs/2026-11-29-my-day-design.md`, `plans/2026-11-29-local-ai.md` (measurements, model ruling) |
| My day calendar: Outlook meetings in My day (today and tomorrow, recurring expanded, declined/cancelled left out, solo marked, join link from location/body), heads-up card before each meeting (Join, Open in Outlook; once per occurrence; off/1/5/10/15 min), Settings › Calendar tab (meetings switch per device; heads-up, skip solo, morning brief, My day in the morning shared) | see `git log --grep meetwatch --grep calendar` | `plans/2026-11-29-my-day-calendar.md` (rulings) |
| Promises in sent email: Track my promises (Settings › Email; per device, off by default), Sent Items 14 days (first scan 3 working days, quiet, overdue dropped; each email read once, 25 per poll), client To recipients only, `Promised <Name>: <what>` due from the phrase (no date: 1/2/3 working days), closed by a later email in the thread, "You wrote to <Name> since" for a new email to the person; with local AI the model confirms and names promises and judges delivery (one check each per poll) | see `git log --grep promise` | `plans/2026-11-29-my-day-promises.md` (rulings) |
| Meeting notes, phase 1 (transcript, no AI yet): Teams detection (WASAPI render session plus mic in use), ask card (Transcribe / Not this one / Always for Teams), live "Transcribing" card with Stop and a tray line, two-stream capture (mic as Me, WASAPI loopback as Others, 16 kHz, 10-min segments), stop rules (60 s, 15 min after the calendar meeting, 3 h), persisted queue that resumes after a restart, `voice.Manager.TranscribeLong`, one #meeting task per meeting with a `transcript.md` attachment (local-only unless "Don't sync transcripts" is off), Transcript section in the panel, Settings › Meetings (off by default). Phase 2 plugs an `meeting.OutcomeExtractor` into `QueueConfig.Extractor` | see `git log --grep meeting` | `specs/2026-11-29-meeting-notes-design.md`, `plans/2026-11-29-meeting-notes-phase1.md` (rulings 1-18) |
| Meeting notes, phase 2: Summary, My action items (checklist), Others' action items and Decisions from local AI (Llama 3.2 3B, windows of 1,300 counted words, merged), or the promise rules on what the user said without AI; my action items with a due date become their own #meeting tasks with `item:` links both ways; retries and idempotent filing | see `git log --grep "meeting"` | `plans/2026-11-30-meeting-notes-phase2.md` (rulings, results) |
| Quick notes: `note: title #tag` in the capture box (clipboard text offered as a fenced body, Alt+V drops it; later pastes go to the body), Notes view in the list window (Ctrl+E, row Copy of the first code block, `n` new, search), NOTES section in List search, Copy code buttons in the panel. Notes are Items with kind "note" (`core.Notes()`, excluded from `ListOpen`, so no alerts, badge, My day or brief), `notes.md` export beside `todo.md`, one-time items re-pull on upgrade (`internal/app/repull.go`) | see `git log --grep "(notes)"` | `specs/2026-12-02-quick-notes-design.md`, `plans/2026-12-02-quick-notes.md` |

The UI rules are in `docs/superpowers/specs/2026-11-27-ui-design-guide.md`; follow them for any UI work.

## The user's install

- **Fresh build:** `D:\work\awesome-reminder\bin\awesome-reminder.exe` (built from `a4b0576`). **Already installed** to `D:\program\awesome-reminder\` on 28 Nov; the previous exe is kept beside it as `awesome-reminder.exe.bak`.
- **The user runs it from** `D:\program\awesome-reminder\awesome-reminder.exe`. To update, quit the app from the tray, copy the new executable over the old one, and run it.
- **Data:** in the data folder chosen on first run. The default is `%APPDATA%\awesome-reminder\` (holding `awesome.db`, `awesome.log` and attachments). Voice files are in `%LOCALAPPDATA%\awesome-reminder\voice\`, unless they were moved with the data folder.
- **Keychain:** the Atlas connection string and the ntfy token live in the Windows keychain (service `dev.awesome-reminder.app`), per OS user.

## Still to verify (needs the user)

All of these are listed in `docs/manual-test-checklist.md` with "needs human" or a blank result:
- **Replies owed, R1–R6:** select text in Outlook, Teams, Slack or Chrome, then Ctrl+Alt+R; check the clipboard is restored; check Outlook's own Ctrl+Shift+R still works.
- **Phase 3:** a real microphone, saying "Hey Awesome", multi-task dictation, false wake-ups.
- **Phase 4, P1–P10:** a real phone with the ntfy app; pushes while the computer is closed; Done and Snooze from the phone.
- **Phase 2:** sync between two machines (a single machine against real Atlas is already verified).
- **Data folder:** the first run on the user's real profile (adopting or moving the existing `%APPDATA%` data).
- **Black glossy theme:** how it looks over the real Acrylic backdrop (the aurora strip, the sheen on open), dark title bars, Settings › Appearance › "Match Windows light mode", the capture width on the user's screen, Shift+Enter / paste / Ctrl+Enter / batch Undo in the real box.
- **Voice accuracy, VA1–VA7:** the user's own voice, comparing Base and Small, and switching models in Settings.
- **Local AI:** download it in Settings › AI (2.0 GB), then Summarize my day and Summarize this email on a real Outlook item; check typing and dictation stay smooth while it works. Re-run the timing benchmark on a quiet machine (`AR_AI_BENCH`, see the plan's Measurements): it was measured at 60–100 % CPU from parallel builds and missed the 8 s / 15 s targets there.
- **Earlier visual checks:** pinning the taskbar button, the row-to-panel morph at the default 900 px window, how the alert window shrinks.
- **Not runnable here:** the macOS and Linux builds (the macOS grab and Dock code has never been compiled, since there's no Mac), and `go test -race` (it needs cgo/gcc, which this machine doesn't have).
- **Clean-up:** two "Atlas sync test" items may still be in the user's Atlas `items` collection.

## Known minor follow-ups

- **Meeting notes:** needs a real Teams call (MN1-MN6 in the manual checklist). The mic is winmm's default device: a headset Teams uses but Windows does not have as default records the wrong mic (follow-up: capture the mic through WASAPI on the endpoint Teams uses, which the probe already finds). Measured: capture costs 0.8 % of one core; Base transcribes 60 s of audio in about 10 s.
- **Client email watch:** renaming the Outlook category in Settings closes every category-only item on the next poll (their emails still carry the old name). "Open in Outlook" waits behind a running poll on the single COM thread (up to 10 s). `TestSetModelSwitchesInBackground` (voice) flaked once under a parallel full run; it passes on its own.

`docs/follow-ups/2026-11-28-replies-owed-deferred.md` lists the minor findings that were judged fine to leave. The design docs and plans also record per-phase rulings.

## How the user wants work done

These are also saved as memory files:
- **Decide, don't wait for approval.** Make design and plan calls yourself, record them as rulings, and build. Stop only for destructive actions on real data, or for things only the user can do (credentials, physical checks).
- **No PRs.** Merge into `master` and push without asking, then run the full suite again after every merge: `go build ./... && go vet ./... && go test ./...`, then `npx tsc --noEmit -p .` and `npx vitest run` in `frontend/`, then `wails3 build`.
- **Run independent work in parallel**, in separate sessions and worktrees. Merge `origin/master` in before landing.
- **Method:** brainstorming, then a design doc, then writing-plans, then **subagent-driven development** (per-task implementer plus reviewer, then a whole-branch review), then merge.

## Gotchas

- **Never run `bin/awesome-reminder.exe` from the repo path.** It registers autostart from that path. Use a copy under `%TEMP%` with `APPDATA` and `LOCALAPPDATA` pointed at a temp folder.
- **Temp copies still sync to the real Atlas.** The keychain is per OS user, so a temp copy finds the real connection string and pushes its test items and settings. For checks that create data, use a Go test harness (store + core) instead, or expect the copy to sync and clean up afterwards.
- **Single-instance lock:** only one copy of the app can run. A second launch is handed to the running one. Stop test copies promptly, and check `Get-Process awesome-reminder, ar` before testing.
- **Phase 4 test topics:** the same keychain caveat applies to the ntfy token and topic.
- **Line endings:** working copies are CRLF (`core.autocrlf=true`), so `gofmt -l` flags files. Check the committed content instead (`git show :file | gofmt -l`).
- **Leftover worktrees:** about 11 under `.claude/worktrees/` are from finished work (all merged), and can be removed with `git worktree remove` once you've confirmed they have no uncommitted changes.

## Next ideas (not planned)

- **GPU speech engine:** the laptop has an NVIDIA T600; a CUDA build of whisper.cpp would make Large v3 Turbo usable (it takes about 20 s per phrase on the CPU). See ruling 12 of the voice accuracy spec.
- Adding tasks from the phone, calendar integration, meeting notes.

Brainstorm the next one with the user first.
