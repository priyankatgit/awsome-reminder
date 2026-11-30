# Meeting notes, phase 2: AI outcomes — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: superpowers:executing-plans. Steps use checkbox (`- [ ]`) syntax.

**Goal:** Every #meeting task gets a short summary, **My action items** as a checklist, **Others' action items** and **Decisions**, ahead of the transcript link. My action items with a due date also become their own #meeting tasks, linked back. Without local AI, the user's own "I'll…" sentences come from the promise rules.

**Architecture:**
- `internal/ai/meeting.go` adds two prompts to the local model: one window of the script goes to JSON notes, and the final pass merges the summary points into 5–8 bullets.
- `internal/meeting/outcomes.go` implements phase 1's `OutcomeExtractor`: it splits the script into windows, merges and de-duplicates the results, resolves due phrases with `parser.FindWhen`, and falls back to `promise.Find` on the Me lines.
- The queue stores the outcomes in `job.json` once computed, renders them into the description, and files the due action items as tasks whose IDs are derived from the job, so a retry never makes duplicates.

**Spec:** `docs/superpowers/specs/2026-11-29-meeting-notes-design.md`, goals 7–9.

## Global constraints
- The AI runs only through `ai.Manager` and its existing switch "Summaries". `Engine.Chat` already waits while the user dictates and aborts and retries a reply when dictation starts; the engine exits after 60 s idle. Nothing here changes either.
- No meeting content in logs: counts and durations only.
- My action items must come from commitments, not mentions (anti-goal "noise in the to-dos").

## Rulings
1. **Window size: about 1,800 words**, cut at line boundaries (the spec says about 2,500). The engine's context is 4,096 tokens: 1,800 words is about 2,400 tokens, which leaves room for the system prompt and a 600-token reply.
2. **Merge pass:** with one window and at most 8 summary points, the window's points are used as they are. Otherwise `ai.Manager.MeetingSummary` merges all the points into 5–8 bullets. If the merge fails, the first 8 points are kept.
3. **De-duplication:** action items and decisions are de-duplicated on lowercase letters and digits only. Caps: 10 my action items, 10 of others', 8 decisions.
4. **Due dates:** `parser.FindWhen(due_phrase, meeting start, cfg)`, with cfg built from Settings (end of day, next-week day). A phrase with no time of day lands at the end of that working day; a phrase the parser can't read gives no due date (the phrase is still shown).
5. **Fallback without AI** (not installed, "Summaries" off, or every window failed): `promise.Find` runs on each Me line. Only candidates with a time phrase count, as `promise.Detect` does without a confirmer: rules alone are too noisy otherwise. The section is headed "My action items (from what you said)" and keeps the "install local AI" note. With no candidates, the description is the same as in phase 1.
6. **A window that fails** (bad JSON) is skipped and logged. Context cancellation is returned, so the job retries after a restart. `ai.ErrUnavailable` switches to the fallback.
7. **Own tasks:** text is the action, capitalised, tag `meeting`, due as resolved, description `From [<meeting title>](item:<meeting id>)`. The ID is a ULID with the meeting job's timestamp and randomness from SHA-256(job ID + "/" + index), and `AddMeetingTask` is idempotent by ID, so retries never duplicate. The checklist line links the task: `- [ ] Send the deck — by Friday ([task](item:<id>))`.
8. **`item:` links** render as `#item-<ULID>` in the description preview, like `att:` links. Clicking one opens that item in the list (`api.openList(id)`).
9. **Outcomes are saved in `job.json`** once computed, so a crash during filing never runs the model again.
10. **Status while extracting:** `_Transcribing… done · finding action items_` (still a status line, so user edits are respected).
11. **Shutdown order:** AI is registered before meeting notes, so on quit meeting notes stop first (their context is cancelled, and the job retries next time) and AI closes after.
12. **Project tag from the organiser's domain** (spec goal 9) is left out: the calendar reader exposes no organiser yet. Follow-up.

## Review focus
1. The model returns my action items that are really someone else's: the prompt asks only for what the Me speaker committed to or accepted, and the fallback uses only Me lines. Test: `TestRulesFallbackUsesOnlyMe`.
2. A crash after own tasks are made: a retry makes no duplicates. Test: `TestQueueActionTasksOnce`.
3. AI not installed: the description still shows the transcript, with "from what you said" items. Test: `TestExtractorFallsBackWhenUnavailable`.
4. Dictation during extraction: handled by `Engine.Chat`; covered by the ai package's own tests.
5. A long meeting (3 h, about 25k words): about 14 windows; progress shows; no window exceeds the budget. Test: `TestWindowsRespectBudget`.

## Tasks
- [ ] **T1** `internal/ai/meeting.go`: `MeetingWindow(ctx, script) (MeetingNotes, error)` and `MeetingSummary(ctx, points) ([]string, error)`, with JSON schemas, using the "Summaries" switch. Tests use a fake engine (`manager_test.go` pattern). PromptVersion goes to 4.
- [ ] **T2** `internal/meeting/outcomes.go`: `Outcomes{Summary, Mine, Others, Decisions, FromRules}`, `Windows(lines, words)`, `Extractor{AI, Config func() parser.Config, Loc}` and `Extract`, the rules fallback, and `OutcomesMarkdown`. Tests cover windows, merge and de-duplication, due resolution, fallback, and Markdown.
- [ ] **T3** Queue: store `Job.Outcomes`, the extracting status line, the description built from the outcomes, own tasks with derived IDs and linked checklist lines. Tests.
- [ ] **T4** App wiring (`registerMeeting` gets the extractor, AI registered first) and the frontend `item:` links. Test with the real model on a sample script.
- [ ] **T5** Review, merge origin/master, the full suite and `wails3 build`, merge into master and push.

## Results (30 Nov 2026, i7-11850H, CPU)

`TestRealMeeting` (Llama 3.2 3B Q4_K_M, prompt version 4) on `internal/ai/testdata/meeting.txt`, an invented 17-line meeting with 2 commitments of mine, 2 of others', 1 decision and distractors ("let me share my screen", small talk):
- **First prompt:** my actions 2 of 2, others' 2 of 2, but `who_hint` was "Others" and decisions repeated the summary.
- **Fixes:** `who_hint` "Others", "Me" and the like are dropped; decisions must be explicit agreements; actions done during the call are ruled out in the prompt and filtered in code (`isInCall`).
- **After the fixes, two runs in a row:** my actions 2 of 2 with due phrases ("by Thursday", "tomorrow"), others' 2 of 2, decisions 1 of 1, nothing extra.
- **Time:** about 26 s per window with the model load (about 12 s without), and about 5 s for the merge. A one-hour meeting is about 4 windows, so about 1–2 minutes after the transcript.

## Review fixes
- **Token budget:** each line counts its words plus 6 for the time and speaker (`ai.LineWords`). A window is 1,300 counted words, the reply is 1,000 tokens, and the schema caps are tighter (5 / 6 / 6 / 4 items). A full window (1,380 counted words, 102 lines) runs on the real model in 57 s and returns all the action items. A one-hour meeting is about 7 windows, so about 5–7 minutes after the transcript.
- **AI failures:** when the engine fails on every part (slow to start, crashed), `Extract` returns `ErrOutcomesFailed`. The queue retries every 2 minutes and falls back to the rules only after 3 attempts. "Not installed" and "Summaries off" (`ErrUnavailable`) fall back at once. A quit never counts as a failure.
- **Re-filing** after a crash replaces the identical final block instead of stacking a second copy.
- **Model and transcript text** is escaped in the description's Markdown: no links, checkboxes, headings or HTML from it.
- **Due phrases** resolve from the first line of the part they were said in. "Next week" defaults to Monday.
- **AI note:** "Local AI adds a summary and action items when it is installed and Summaries is on (Settings › AI)." It now covers the switch being off as well as AI not being installed.

## Follow-ups
- **Per-window checkpoints:** outcomes are saved only after every window is done, so a restart re-runs the model for that meeting (a few minutes of background CPU).
- **Project tag** for an action item from the organiser's domain (spec goal 9): the calendar reader has no organiser yet.
