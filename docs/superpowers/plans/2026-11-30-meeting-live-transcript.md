# Meeting notes: live transcript, plan and rulings

**Why:** in a real Teams call (30 Nov 2026) the user saw nothing while they spoke. The task was created only after the call, and the card said "Transcribing" while it was only recording. Both streams carried speech-level audio at the same moments: the mic picks up the speakers (no headset), so the other people's words would also show as "Me".

**Goal:**
- The #meeting task appears in the list as soon as recording starts.
- A live transcript, refreshed every few seconds, can be opened from the card and from the task. It stays scrolled to the newest line.
- The card says what is really happening: Recording / Live transcript during the call, Transcribing… after it.

## Rulings
1. **The task is created when recording starts,** with its final title (`Meeting: Teams call (Tue 1 Dec, 23:53)`, so it never changes) and the meeting's ID. The description is the status line `_● Recording · live transcript_`. The task has no due time (a meeting is a record; only its action items get due times, ruling 17). The queue later finds the task by that ID. Status lines starting `_● Recording` count as ours: they are replaced, and user text below them is kept.
2. **Live audio comes from the capture itself:** every sample the WAV writers put on the timeline (padding included) also goes to a per-stream `LiveBuffer` (the last 3 minutes, with absolute offsets). The live view and the files therefore share one timeline.
3. **The live loop** runs every 4 s while recording. For each stream it takes the audio after its cursor and cuts it with `voice.ChunkOnSilence`.
   - A chunk is ready when it ends at least 1.5 s before the newest audio (the speaker paused), or when the pending audio has reached 25 s (cut then).
   - Ready chunks are transcribed oldest first, Me and Others interleaved by time, and the cursor moves past them.
   - Pending silence is skipped.
4. **Speed during the call: live chunks always use Base with greedy decoding.**
   - **Measured** (`TestRealLiveSpeed`, 49 s of speech, i7-11850H):

     | Model | Greedy | Beam 5 |
     |---|---|---|
     | Large v3 Turbo (the user's model) | 0.76× real time | 0.84× |
     | Base | 0.06× | 0.09× |

     With both streams talking, Turbo cannot keep up during a call, and it would load the CPU while Teams runs. Base greedy is about 16× faster than real time, so two streams use roughly 12 % of the engine's threads.
   - **Its own engine:** Base runs in a separate whisper-server with 4 threads at below-normal priority. It exits 30 s after the call. Its model file is in `voice/live/`, outside `models/` (where only the chosen model is kept), and is downloaded once (148 MB) when the user turns on **Live transcript** in Settings › Meetings. When the chosen model is Base itself, its file and engine are used, with no download.
   - Live chunks wait while the user dictates, like the long transcription.
   - **Falling behind:** when more than 60 s of a stream is waiting, the live view skips ahead to the last 30 s (logged).
   - **The final transcript** after the call is made again from the WAV files with the chosen model and beam 5. The live view is a preview; the file is the record.
   - **Off by default:** Live transcript is off until the user turns it on, because it downloads 148 MB. While it is off, the card says "Recording" and points to the switch.
5. **Echo guard** (no headset): a Me line whose words overlap an Others line's by 60 % or more (by word count, over the shorter line), within ±20 s, is the speakers heard by the mic, so it is dropped. This applies to both the live view and the final transcript (`Merge`). A real Me line that is a near-copy of what someone just said ("can you send it?" said back) is rare, and the cost of keeping echoes is doubling the whole meeting.
6. **The live view** is the task's Transcript section in a live mode:
   - it opens by itself when the panel shows the recording meeting;
   - new lines arrive through the `meeting:live` event;
   - it stays scrolled to the newest line unless the user has scrolled up (as `keepEndInView` does in the capture box);
   - search and Copy work on the lines so far.
   - After the call, the section shows "Transcribing…" until the transcript file is attached, then the file.
7. **Cards:**
   - During the call: "Recording · Teams call" until the first live line, then "Live transcript · Teams call". The time label reads `● recording · 12 min`. Buttons: **Open** (the list, with the task's panel and live transcript open) and **Stop**.
   - After the call: a card "Transcribing · Teams call" with `transcribing… 40%` (from the queue) and **Open**. It goes away when the task is filed; × hides it.
   - The tray line stays "● Transcribing meeting" during the call.
8. **Opening from the card:** `OpenList("transcript:<id>")` makes the list show the item, open its panel and open the Transcript section.
9. **Live lines are not saved:** they live in memory for the session and are dropped when the final transcript is filed. A restart mid-call loses the preview, not the recording.

## Tasks
- [ ] **L1** `voice.Manager.TranscribeLive(ctx, pcm, prev)`, which uses greedy decoding through `ServerEngine.TranscribeWith`.
- [ ] **L2** `meeting/live.go`: `LiveBuffer`, `Live` (the loop, chunk readiness, skip-ahead, echo guard), with tests using a fake transcriber.
- [ ] **L3** `EchoFilter` in `Merge`; `SegmentWriter.OnSamples`; the Capturer tap.
- [ ] **L4** Recorder: task at start (`Queue.StartTask`), the live loop, card states, done card; queue progress to the done card.
- [ ] **L5** App: `MeetingService.Live(session)`, the `meeting:live` event, `transcript:<id>` focus.
- [ ] **L6** Frontend: live Transcript mode with auto-scroll; card labels and buttons.
- [ ] **L7** Measurement: greedy Small on the recorded test audio; CPU while live. Then review, merge, the suite, build, push.

## Rulings from the real-audio check

`TestRealLive` feeds the 60 s capture recording (synthetic speech from the speakers; the mic hears it too, like a call without a headset) through the live loop with Base, at twice real time.

10. **Live chunks are at most 8 s** (`voice.ChunkOnSilenceMax`, cut at the quietest point in the last third). With 30 s chunks, continuous speech showed about 38 s late; with 8 s chunks a line shows about 8–12 s after it was said.
11. **Me waits for Others:** a Me chunk is transcribed only once Others has been read past its end, so the echo guard has the matching Others line to compare with. Without this, an echo was shown before its original.
12. **The loopback pads to wall-clock time on every tick** (nothing playing delivers no packets), so Others never lags and never holds Me back.
13. **The live preview always drops whisper's silence phrases** ("Thank you.", "you", …): the mic's echo noise made Base say "Thank you." on stretches over 3 s. The final transcript keeps the usual rule (under 1.5 s of speech).

**Result after the rulings:** 7 Others lines in sentence-sized pieces, 0 echoed Me lines (before: 4 garbled or echoed Me lines).
14. **Mic chunks must be confident** (`TranscribeLive(…, strict)`). Live requests ask for `verbose_json`.
    - **Measured on the recording:** real speech scored `avg_logprob` about −0.05 with word probability about 0.95. Text made up from the mic's echo noise scored −0.3 to −0.8 and 0.26 to 0.78.
    - **Rule:** a Me chunk under −0.3 or 0.7 is dropped. The loopback (Others) is clean audio and is not filtered.
    - **Tried and dropped:** an acoustic check (Me's loudness correlated with Others' at lags up to 600 ms). On the real recording the echo showed no consistent lag (−2.7 s to +2.8 s) and scores were 0.0–0.57, so it caught nothing reliably.
15. **No fixed passage in live prompts:** live chunks are prompted only with "Words I use" and the stream's previous line (`BuildLivePrompt`). With the dictation passage, Base echoed it into noise ("Book a cab to the end."). In strict mode, a one-word line counts only if it is a real reply (yes, no, sure, okay, thanks, …); noise came out as a confident "I" or "The".
16. **The encoder is sized to the chunk** (`audio_ctx` = the chunk's 20 ms frames plus a margin): whisper otherwise encodes 30 s for every 8 s chunk. This halved the live engine's CPU.

**Result on the 60 s recording (the mic hears only the speakers: the worst case):**
- Others: 8 of 8 lines exact.
- Me: 1 made-up line left (it was 4).
- Delay: a line shows about 6–8 s after it was said.
- CPU: the live engine used 60 CPU-seconds for 60 s of meeting, about one core (6 % of the i7-11850H's 16 threads), at below-normal priority. It was 99 s before the encoder sizing.

## Rulings from the first real call (30 Nov 2026, 14m38s, Large v3 Turbo)

17. **The meeting task has no due time:** a meeting is a record. With a due time it showed twice, under Today and under #meeting. Only its action items get due times. (The phase 1 ruling 11, "due at end of day", is withdrawn.)
18. **Progress moves within a segment:** the status line is updated at each chunk (about 30 s of audio) in 1 % steps, with the time left at the speed measured so far: "_Transcribing… 12% · about 9 min left_".
    - That call's final transcript took 33 minutes on Turbo: about 1× real time per stream, with two streams.
    - Small takes about a third of that.
19. **The Outlook actions** ("Open in Outlook", "Set project…", "Exclude this sender") showed on every task, meeting tasks included. The panel hid them with `hidden`, which the block's own `display: flex` overrode. A `.panel-mail[hidden]` rule fixes it. They show only for items from email (`mailKey`).

## Review fixes
- **Echo guard (ruling 5 revised):** a Me line is an echo only when it starts within ±1.5 s of an Others line and they share 60 % of *each* line's distinct content words (stopwords out, at least 3 each). The first version took real answers for echoes ("Can you do that by Friday?" / "Yes I can do that, but only if you send me the numbers") and dropped them from the final transcript too. A confirming reply that repeats the request is told apart by when it starts: after the question, not with it.
- **"Recording" left on the task after the call:** `Queue.Add` and the start of each job now write the status line.
- **The after-call card** is shown before the job is queued (a short job could be filed first and leave it stuck), and withdrawn if queueing fails.
- **Live model lost to a model switch** (moving off Base deletes Base): with Live on, it downloads again at app start and at the next meeting.
- **A stalled loopback** (device change) no longer holds the mic's live lines back.
- **The live goroutine** is joined when recording stops.
- **The live buffer** trims only at twice its size.
- **Open** shows only that meeting's transcript.
- **Live lines** are ordered by real time.
- **The Transcript section** stays open when the file replaces the live view.
