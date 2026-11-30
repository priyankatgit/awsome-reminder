# Meeting notes, phase 1: Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Notice a Teams meeting, ask once, capture the mic ("Me") and the system output ("Others") locally, transcribe after the meeting with the dictation engine, and file one `#meeting` task with the merged transcript attached. The AI outcomes are phase 2.

**Architecture:** A new `internal/meeting` package holds the pure parts: the detection state machine, the resampler, the rolling WAV writer, the transcript merge and Markdown, the config, and the persisted job queue. Windows-only files hold the COM and winmm parts: the WASAPI session probe, the loopback capture and the mic. `voice.Manager.TranscribeLong` chunks a long WAV on silence and runs whisper one chunk at a time, yielding to dictation. `internal/app/meeting.go` wires all of it to core (task, attachment), to the alert cards and to a Wails `MeetingService`.

**Tech Stack:** Go 1.26, `github.com/moutend/go-wca` v0.3.0 (pure Go, on go-ole), winmm via `golang.org/x/sys/windows`, Wails v3, vanilla TypeScript, vitest.

**Spec:** `docs/superpowers/specs/2026-11-29-meeting-notes-design.md`

## Global Constraints

- No cgo: the machine has no gcc. Every Windows API goes through `x/sys/windows`, go-ole or go-wca.
- Non-Windows builds compile and hide the feature (`Supported() == false`).
- Off by default. Nothing is polled or recorded until the user turns on "Meeting notes".
- Privacy: no meeting subject, attendee or transcript text in logs or commits. Logs carry durations, counts and states only.
- Audio is written only under `<data>/meeting/` and deleted once the transcript is saved, unless "Keep audio for 7 days" is on.
- Detection polls every 5 s. Stop rules: Teams' render session gone for 60 s, the user's Stop, or 15 min after the calendar meeting ends; the hard cap is 3 h.
- Chunks are at most 30 s. Audio is 16 kHz mono 16-bit PCM. Segments roll every 10 min.
- Task text: `Meeting: <subject or "Teams call"> (<Mon 1 Dec, 11:30>)`, tag `meeting`, due at the next end of day.
- "Don't sync transcripts" is on by default.

## Rulings (our calls, recorded here)

1. **Meeting settings are per device**, in `<data>/meeting/meeting.json`. They are not in `settings.Settings`: recording is about this computer's microphone, and keeping them out of the shared struct avoids merge conflicts with the sessions changing Settings now.
2. **The transcript is an attachment with mime `text/markdown`**, stored as `<attachments>/<id>.md`. The Attachment row needs no new column. Core learns a file extension per mime. Sync asks a per-device policy: when "Don't sync transcripts" is on, `AttachmentForSync` returns `ErrAttachmentLocalOnly` and the engine drops the outbox entry (as it does for a missing file). Turning syncing on re-queues the existing transcripts.
3. **Speaker labels come from the stream; timestamps from the chunk start.** whisper-server returns text only, so each chunk's text carries the chunk's start time. That is accurate to the chunk (30 s at most, usually one utterance).
4. **Timeline padding:** WASAPI loopback delivers no packets while nothing plays. Each stream writer pads silence to wall-clock time, so both streams share one timeline.
5. **Loopback device:** the endpoint that holds Teams' render session (found by the probe), else the default console render device.
6. **The mic is winmm's default device** (WAVE_MAPPER), as the task asks. A headset that Teams uses but that is not the Windows default is a known gap, listed as a follow-up.
7. **The speech model is the dictation model.** The spec's per-meeting model choice is left out: only one model is kept on disk.
8. **Throttling:** `TranscribeLong` waits while a dictation is in flight or happened in the last 20 s. While it runs, the whisper-server process is set to BELOW_NORMAL priority, and back to NORMAL when it finishes or dictation needs it.
9. **The "Transcribing" indicator** is an alert card of kind `meeting-live` (with Stop; × only hides it) and a tray tooltip line `● Transcribing meeting`. Settings › Meetings also shows "Stop now" while recording.
10. **A Stop by the user, or Not this one, holds for that meeting.** No new card appears until Teams' render session has been gone for 60 s.
11. **Due:** today's end of day (Settings › Reminders) when that is still ahead, else the same time tomorrow.
12. **A crash mid-recording:** at startup, a session folder whose `job.json` says `recording` is queued as it is. The WAV reader trusts the file length over a header that was never finalised.
13. **The Meetings tab** goes after Voice, with the Lucide `video` icon, unless origin/master has a Calendar tab by merge time. (At merge time it had none.)
14. **Moving the data folder** carries the whole `meeting` folder (settings, recordings waiting to be transcribed, kept audio), counted with the attachments, and removes it from the old folder after the switch.
15. **Calendar:** the recorder asks My day's calendar source (`Deps.Meetings`) for the meeting around now: not all-day, started by now (or within 10 min), not over; a Teams link wins. Until a reader is set up the subject is "Teams call" and only the 60 s and 3 h rules stop a recording.
16. **Shutdown:** `MeetingService.ServiceShutdown` stops the recorder (queuing a recording in flight) and the queue before the voice engine shuts down, so a quit is never counted as a failed transcription attempt.
17. **Failures:** "voice not ready" pauses a job until Voice is set up (the task says why). Any other engine failure is retried every 2 min; after 3 failures that segment is left empty and the rest is filed. An unreadable WAV is skipped at once.
18. **A description the user edited** while it transcribes is kept: progress updates only replace a description that is still just the status line, and the final text goes above what the user wrote.

## Review Focus

1. **Teams open with no call** (chat only, or a notification sound): there must be no card. The mic must also be in use. Test: `TestMachineRenderWithoutMicDoesNotAsk`.
2. **A Teams call that keeps the render session but the user already said Not this one:** no second card until 60 s with no render. Test: `TestMachineDeclineHoldsUntilMeetingEnds`.
3. **App quit while transcribing:** after a restart the job resumes, segments already done are not redone, and the task is the same one. Test: `TestQueueResumesAfterRestart`.
4. **The user deletes the meeting task while it transcribes:** the job finishes, makes no new task, and deletes the audio. Test: `TestQueueItemDeletedStillCleansUp`.
5. **A silent stream** (muted mic for the whole call): no Me lines, and no "Thank you." hallucinations. Test: `TestTranscribeLongSkipsSilence`.

---

### Task 1: Text attachments in core, local-only sync policy

**Files:**
- Modify: `internal/core/attachments.go` (ext per mime, `AddTextAttachment`, `AttachmentPath`, sweep), `internal/core/sync.go` (`ApplyRemoteAttachment`, `AttachmentForSync`), `internal/cloudsync/engine.go:446`, `internal/app/attroute.go`, `internal/store/outbox.go`
- Create: `internal/core/meeting_item.go` (`AddMeetingTask`)
- Test: `internal/core/attachments_test.go`, `internal/core/sync_test.go`, `internal/app/attroute_test.go`

**Interfaces (produces):**
- `const MimeMarkdown = "text/markdown"`
- `func (c *Core) AddTextAttachment(itemID string, data []byte) (model.Attachment, error)`: valid UTF-8, at most 2 MB
- `func (c *Core) SetLocalOnly(fn func(mime string) bool)`
- `var ErrAttachmentLocalOnly`
- `func (c *Core) RequeueAttachments(mime string) error`
- `func (c *Core) AttachmentText(id string) (string, error)`
- `func (c *Core) AddMeetingTask(text string, tags []string, due *time.Time, description string) (model.Item, error)`: no parsing
- `func (s *Store) EnqueueAttachments(mime string) error`

- [ ] Tests: `TestAddTextAttachment` (the file is `<id>.md`, the row mime is text/markdown, invalid UTF-8 is refused); `TestAttachmentForSyncLocalOnly`; `TestApplyRemoteMarkdown`; `TestSweepRemovesMarkdownFile`; `TestAttRouteMarkdownContentType`; `TestAddMeetingTaskKeepsTextVerbatim` (the text "Meeting: Teams call (Mon 1 Dec, 11:30)" stays as typed; the due date is the one given).
- [ ] Implement, run `go test ./internal/core/ ./internal/app/ ./internal/cloudsync/...`, then commit.

### Task 2: voice.TranscribeLong

**Files:**
- Create: `internal/voice/long.go`, `internal/voice/long_test.go`; `internal/voice/prio_windows.go`, `prio_other.go`
- Modify: `internal/voice/manager.go` (dictation activity marks), `internal/voice/engine.go` (`SetLowPriority` on ServerEngine)

**Interfaces (produces):**
- `type Piece struct{ Start time.Duration; Text string }`
- `type Chunk struct{ Start, End int }`: sample offsets
- `func ChunkOnSilence(pcm []int16) []Chunk`: chunks of at most 30 s, cut at the quietest point; silence-only spans dropped; a pre-roll of 300 ms and a hang of 700 ms
- `func ReadWAV(path string) ([]int16, error)`: 16 kHz mono 16-bit only; uses the file length when the data size is 0 or too large
- `func (m *Manager) TranscribeLong(ctx context.Context, wavPath string, onProgress func(done, total time.Duration)) ([]Piece, error)`
- Dictation (`Warm`, `Transcribe`, `TranscribeSegment`) marks activity; `TranscribeLong` waits between chunks while it is busy or was active in the last 20 s (`dictationQuiet`, overridable in tests).

- [ ] Tests: `TestChunkOnSilenceCutsAt30s`, `TestChunkOnSilenceSplitsOnPauses`, `TestTranscribeLongSkipsSilence`, `TestTranscribeLongOffsetsAndPrompt` (the second chunk's prompt ends with the first chunk's text), `TestTranscribeLongWaitsForDictation`, `TestReadWAVUnfinalisedHeader`.
- [ ] Implement, run `go test ./internal/voice/`, then commit.

### Task 3: meeting core: config, resampler, WAV segments, transcript

**Files:** create `internal/meeting/{config,resample,wav,transcript}.go` and their tests.

**Interfaces (produces):**
- `type Config struct{ Enabled bool; Mode string /* "ask"|"always" */; KeepAudio bool; SyncTranscripts bool }`, with `LoadConfig(dir) Config` and `SaveConfig(dir, Config) error`
- `type Format struct{ Rate, Channels, Bits int; Float bool }`, `type Resampler`, `NewResampler(f Format)`, `(*Resampler) Push(raw []byte) []int16`
- `type SegmentWriter`, `NewSegmentWriter(dir, stream string, t0 time.Time)`, `Write(at time.Time, pcm []int16) error`, `Close() ([]string, error)`: files `<stream>-000.wav` …, with 10-min segments and silence padded to wall-clock time
- `type Line struct{ At time.Time; Who, Text string }`, `Merge(start time.Time, me, others []voice.Piece) []Line`, `TranscriptMarkdown(title string, lines []Line) string`, `TaskText(subject string, start time.Time) string`, `ProgressDescription(pct int) string`, `FinalDescription(attID string, dur time.Duration, aiNote bool) string`

- [ ] Tests: `TestResample48kStereoFloat`, `TestResample16kInt16Passthrough`, `TestSegmentWriterRollsAndPads`, `TestMergeOrdersByTime` (a tie puts Me first), `TestTranscriptMarkdown`, `TestTaskText` ("Meeting: Teams call (Mon 1 Dec, 11:30)"), `TestConfigDefaults` (off, ask, no keep, no sync).
- [ ] Implement, test, commit.

### Task 4: the detection state machine and the recorder loop

**Files:** create `internal/meeting/{machine,recorder}.go` and their tests.

**Interfaces (produces):**
- `type Signals struct{ Render, Mic bool; Device string }`, `type Probe interface{ Sample() (Signals, error) }`
- `type Machine`, `(*Machine) Tick(now, Signals, Config) Effect`, `Answer(now, answer string) Effect` (answers: "transcribe", "skip", "always"), `Stop(now) Effect`
- `type Effect struct{ Ask, Unask, Start, Stop bool; Session string; Reason string }`
- `type Capturer interface{ Start(dir, device string, t0 time.Time) (Capture, error) }`, `type Capture interface{ Stop() (me, others []string, err error) }`
- `type UI interface{ Ask(s Session); Unask(id string); Live(s Session); Unlive(id string) }`
- `type Recorder` (poll loop, config, applies effects, writes `job.json`, hands finished jobs to the queue), `CalendarInfo func(now time.Time) (subject string, end time.Time, ok bool)` (nil now)

- [ ] Tests: `TestMachineAsksOnce`, `TestMachineRenderWithoutMicDoesNotAsk`, `TestMachineDeclineHoldsUntilMeetingEnds`, `TestMachineAlwaysStartsAndStops60s`, `TestMachineCap3h`, `TestMachineCalendarEndPlus15`, `TestMachineAskWithdrawnWhenMeetingEnds`, `TestRecorderStartStopQueuesJob` (a fake probe, capturer and UI).
- [ ] Implement, test, commit.

### Task 5: the persisted queue and task filing

**Files:** create `internal/meeting/queue.go` and its test.

**Interfaces (produces):**
- `type Job struct{ ID, Subject, ItemID, State string; Start, End time.Time; Me, Others []string; Done map[string][]voice.Piece; Progress int }`, stored in `<data>/meeting/sessions/<id>/job.json`
- `type Transcriber interface{ TranscribeLong(ctx, wav string, onProgress func(done, total time.Duration)) ([]voice.Piece, error) }`
- `type Items interface{ AddMeetingTask(...); SetDescription(id, md string) error; AddTranscript(id string, md []byte) (attID string, err error); Exists(id string) bool }`
- `type OutcomeExtractor interface{ Extract(ctx, transcript []Line) (Outcomes, error) }` (phase 2; nil now)
- `type Queue`, `NewQueue(dir, Transcriber, Items, func() Config)`, `Add(Job)`, `Run(ctx)` (resumes jobs on disk first), `Status() QueueStatus`

- [ ] Tests: `TestQueueFilesTaskAndDeletesAudio`, `TestQueueResumesAfterRestart`, `TestQueueItemDeletedStillCleansUp`, `TestQueueKeepAudioMovesAndSweeps7Days`, `TestQueueRecordingAtCrashIsQueued`.
- [ ] Implement, test, commit.

### Task 6: Windows probe and capture

**Files:** create `internal/meeting/{probe_windows,capture_windows,probe_other}.go`; `internal/wakehelper/mic_export_windows.go`.

- Probe: COM on a locked thread. Enumerate the active render endpoints; for each, enumerate its sessions and match `GetProcessId` to an image name in `{ms-teams.exe, teams.exe}` with state Active. Mic: the ConsentStore `microphone` keys (packaged `MSTeams_*`, and NonPackaged paths containing `teams`) with `LastUsedTimeStop == 0` and `LastUsedTimeStart > 0`, or an active capture session of Teams.
- Capture: loopback `IAudioClient` (shared, `AUDCLNT_STREAMFLAGS_LOOPBACK`, 1 s buffer, polled every 50 ms) on the probe's device, then `Resampler`, then `SegmentWriter`; the mic through `wakehelper.OpenMic`, then `SegmentWriter`.
- `cmd`: a hidden `--meeting-capture-test <seconds> <dir>` flag in `main.go` for the manual check (prints the probe result and the per-stream RMS).

- [ ] Build: `go build ./... && GOOS=linux go build ./... && GOOS=darwin go vet ./internal/meeting/`.
- [ ] Manual (from a temp copy): 60 s with audio playing gives two WAVs with non-zero RMS; measure the CPU.
- [ ] Commit.

### Task 7: app wiring and the alert cards

**Files:** create `internal/app/meeting.go`; modify `internal/app/app.go`, `alerts.go` (`AlertCard.Meeting`), `badge_wiring.go` (tooltip line), `events.go`; frontend `api.ts`, `alert.ts`; regenerate the bindings.

- `MeetingService`: `Supported() bool`, `Config() meeting.Config`, `SetConfig(meeting.Config) error`, `Status() meeting.Status`, `Answer(session, answer string) error`, `Stop() error`, `Transcript(attID string) (string, error)`.
- Cards: kind `meeting-ask` ("Transcribe this meeting? · <subject>", with Transcribe / Not this one / Always for Teams) and kind `meeting-live` ("● Transcribing · <subject>", with Stop).

- [ ] Tests: `alert.test.ts`: the ask card's buttons call `answerMeeting`; the live card's Stop calls `stopMeeting`. Go: `TestMeetingCardsQueue`.
- [ ] Commit.

### Task 8: Settings › Meetings and the Transcript section

**Files:** create `frontend/src/meeting-settings.ts`, `frontend/src/panel/transcript.ts` and their tests; modify `settings-tabs.ts`, `settings.ts`, `icons.ts`, `panel/panel.ts`, `panel/panel.css`, `style.css`.

- Settings: the switch with help text (what is recorded, that it stays here, to tell attendees); Ask every time / Always for Teams; Keep audio for 7 days; Don't sync transcripts (on); "Stop now" while recording. Every change saves at once.
- Panel: when the item has a `text/markdown` attachment, a **Transcript** section, collapsed, with a search box that filters lines and highlights matches, a line count and Copy. A `[Transcript](att:<id>)` link in the description opens the section.

- [ ] Tests: `parseTranscript` lines, the filter, Copy; the Settings section saves each change.
- [ ] Commit.

### Task 9: review, merge, the full suite, the manual check, landing

- [ ] Whole-branch review; fix.
- [ ] `git merge origin/master`; the full suite; `wails3 build`.
- [ ] Manual capture check (Task 6) with the CPU figure, recorded in `docs/manual-test-checklist.md` (MN1–MN6).
- [ ] Merge into master, push, run the suite again.
