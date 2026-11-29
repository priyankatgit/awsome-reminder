# Meeting notes: transcribe team meetings locally and file their to-dos — Design

Builds on:
- `internal/voice`: whisper.cpp, the speech models (Small recommended) and the vocabulary prompt;
- `internal/wakehelper`: microphone capture through winmm;
- `2026-11-29-my-day-design.md`: the calendar meetings and the local AI engine (`internal/ai`);
- items with Markdown descriptions and attachments;
- the settings tabs.

## Intent / why
The user's words: "I have to do many meetings in team so when team meeting is started, will this application start automatically transcribing and generate outcome todo separately? To make it better arrange, it should have #meeting and should fall under each new meeting as task. For this, it should have specail transcript section and all the todo should be part of description automatically. … we're developer so you know our pains and make it better". Later: "I'm leaving this you on guys to desing and for real use".

**Success:** after each Teams meeting, one `#meeting` task appears with a short summary, **my action items** as a checklist, others' action items, and the full transcript a click away. It is done on this computer, with nothing to start by hand.

All calls below are ours *[our call]*. The user delegated the design.

## Goals
1. **Notice a meeting.** A Teams meeting is live when Teams (`ms-teams.exe`) has an active audio **render** session (WASAPI session enumeration) **and** the microphone is in use by Teams. This works for scheduled and ad-hoc calls. When the calendar reader is on, the Outlook meeting overlapping now supplies the subject and attendees.
2. **Ask, once per meeting.** A small, unfocused alert card shows: "Transcribe this meeting? · <subject or 'Teams call'>", with **Transcribe**, **Not this one** and **Always for Teams**.
   - **Why ask rather than start silently:** recording colleagues needs their knowledge. The card reminds the user to tell them, and **Always** is the user's own informed choice.
   - **Once "Always" is on:** it starts by itself and shows a small "● Transcribing" pill in the tray tooltip and the alert stack, with a **Stop** button.
3. **Capture two streams.** It captures the **microphone** (winmm, as the wake helper does) as **"Me"**, and the **system output by WASAPI loopback** (`github.com/moutend/go-wca`, pure Go on go-ole, no cgo) as **"Others"**.
   - Both are resampled to 16 kHz mono and written to two WAV files in a temp folder under the data folder, in rolling 10-minute segments.
   - Keeping the streams separate gives speaker labels for free (me against everyone else) without a diarization model.
4. **Stop** when Teams' render session has been gone for 60 s, when the user clicks Stop, or 15 min after the calendar meeting's end, whichever comes first. The hard cap is 3 hours.
5. **Transcribe after the meeting, in the background,** with the user's chosen speech model (Small by default) and the vocabulary prompt.
   - **Chunking:** each stream is cut on silence into chunks of at most 30 s (reusing the gate idea).
   - **Throttling:** it runs at low priority, only while no dictation is running, and pauses when the user is dictating.
   - **Expected time:** about 10–15 min for a 1-hour meeting on this laptop. The task shows progress ("Transcribing… 40%").
6. **Merge** the two transcripts by timestamp into one script: `[11:32] Me: …` / `[11:32] Others: …`.
7. **Extract outcomes with the local AI** (if installed). The transcript is fed in windows of about 2,500 words, each producing JSON `{summary_points[], my_actions[{what, due_phrase}], others_actions[{who_hint, what}], decisions[]}`. A final pass merges them into a summary of 5–8 bullets.
   - **Mine or theirs:** "my" actions come from things said on the Me stream ("I'll…", "let me…") and requests addressed to the user that the user accepted.
   - **Due dates:** resolved by the promise engine's parser extensions.
   - **Without the AI:** the task still gets the transcript, and the user's own "I'll…" sentences come from the promise rule engine (`internal/promise`) as my-action candidates.
8. **File one task per meeting**, tagged `#meeting`.
   - **Text:** `Meeting: <subject> (<Mon 1 Dec, 11:30>)`, due by end of day.
   - **Description (Markdown):**
     - **Summary** (bullets);
     - **My action items**, a `- [ ]` checklist with due phrases;
     - **Others' action items**;
     - **Decisions**;
     - a link to the transcript.
   - **Transcript:** saved as the item's attachment `transcript.md`. The details panel shows a **Transcript** section (a collapsible, searchable view of the script) and **Copy**.
9. **My action items with a due date** also become their own tasks, tagged `#meeting` and the meeting's project tag when the calendar organizer's domain maps to a project, with a link back to the meeting task.

   *[Our call]*: the checklist alone gives no reminders, and the user's pain is follow-through.
10. **Audio is deleted** once the transcript is saved. An option keeps it for 7 days; it is off by default.

## Non-goals
- Meetings in apps other than Teams in v1 (Zoom, Meet in the browser). The detection is written so they can be added by process name.
- Live captions during the meeting.
- Sending notes to attendees, posting to Teams, and cloud transcription or cloud AI.
- Telling individual "Others" apart by voice.

## Anti-goals
- **Recording without the user knowing.** Every recording is either explicitly confirmed or explicitly set to Always, and a visible indicator shows while it records.
- **Slowing the meeting:** choppy Teams audio or a laggy laptop. Capture is cheap, and the heavy work waits until after the meeting.
- **Audio lingering on disk,** or any of it leaving the computer.
- **Noise in the to-dos:** turning chit-chat into tasks. My action items must come from commitments, not from mentions.

## Approaches
- **Capture:**
  - **Local capture of mic plus loopback (chosen):** works for any Teams meeting with no admin rights.
  - **Teams' own transcript through Microsoft Graph:** needs the organizer to enable transcription, plus tenant admin consent.
  - **A virtual audio driver:** an install, and an admin prompt.
- **Transcribe after the meeting rather than live (chosen):** live transcription would compete with Teams for the CPU on a laptop where Small already needs about 5 s per phrase.
- **Speaker labels from the two streams (chosen):** a diarization model would add size and CPU for little gain over Me and Others.

## Design notes
- **Package layout:**
  - `internal/meeting`: detection, capture, the session state machine and the transcription queue;
  - `internal/meeting/capture_windows.go`: WASAPI loopback through go-wca plus winmm for the mic; a no-op elsewhere, where the feature is hidden.
- **Detection:** poll every 5 s, only while the "Meeting notes" switch is on.
  - **Teams render:** enumerate render sessions on the default device and look for `ms-teams.exe` with state Active.
  - **Mic in use:** the `CapabilityAccessManager` ConsentStore registry `LastUsedTimeStop == 0` for Teams, or an active capture session.
- **Transcription queue:** persisted, so a meeting recorded before shutdown finishes transcribing after restart. It reuses `voice.Manager`'s engine through a new `TranscribeLong(ctx, wavPath, onProgress)` that chunks by silence. The prompt is `BuildPrompt(words, previous chunk text)`.
- **Status:** the task is created at meeting end with "Transcribing… N%", then filled in. If the AI is unavailable, it notes "Install local AI in Settings › AI for a summary and action items".
- **Settings, Calendar tab** (or a new **Meetings** tab, `video` icon, if Calendar isn't there yet):
  - **Meeting notes**: a switch, off by default, explaining what is recorded, that it stays on this computer, and to tell attendees;
  - Ask every time / Always for Teams;
  - Keep audio for 7 days, off by default;
  - which speech model to use (defaults to the dictation model).

## Privacy
- Audio and transcripts stay on this computer. Audio is deleted after transcription unless kept.
- The meeting task and its transcript attachment sync to the user's own Atlas like any item. The transcript attachment can be excluded from sync with "Don't sync transcripts", which is on by default *[our call]*.
- Nothing about meeting content is logged beyond durations and counts.

## Dependencies and phasing
1. **Capture, detection, transcript and task.** Depends only on `internal/voice` and the items, so it can be built now. The subject comes from the calendar when that lands; until then it is "Teams call".
2. **AI outcomes:** summary, my and others' actions, decisions, and action items as tasks. Depends on `internal/ai` and the `internal/promise` parser extensions, so it starts after those land.

## Verification
- **Go:**
  - the session state machine (detect, ask, record, stop) against a fake audio-session source;
  - two-stream merge ordering;
  - chunking a long WAV, with whisper faked;
  - the queue resuming after a restart;
  - the task Markdown;
  - audio deletion.
- **Manual (the user):**
  - a real 10-minute Teams call: the prompt appears, Teams audio stays smooth, the task arrives with a correct Me/Others script, and the audio is deleted;
  - Always mode starts and stops by itself.
