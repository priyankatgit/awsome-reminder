# Promise Engine (rules only) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A pure Go package `internal/promise` that finds the promises the user made in a sent email ("will send details tomorrow") and resolves each one's due date, with no Outlook and no AI.

**Architecture:** `internal/parser` gains promise time phrases and an exported `FindWhen` that reports the matched phrase and whether it fixed a time of day. `internal/promise` strips the quoted thread, splits sentences, runs the rule pass, pulls the time phrase (through `FindWhen`), resolves the due date, and builds a best-effort imperative `What`. A tiny `Confirmer` interface lets the later AI session confirm candidates; `Detect` works with or without one.

**Tech Stack:** Go 1.26, standard library `regexp`, existing `internal/parser`.

**Spec:** `docs/superpowers/specs/2026-11-29-my-day-design.md`, section "Promises (extends the COM reader and the items)" and "Approaches › Finding promises".

## Global Constraints

- Privacy: no real client domains, company domain, colleague names or mail contents anywhere (code, tests, docs, commits, logs). Fixtures are made up (names like Alex, Sam; domains like `example.com`).
- Existing `parser.Parse` results must not change: every case in `when_test.go`, `parser_test.go` keeps passing unchanged.
- A date without a time is due at the **end-of-day setting** on that date.
- No time phrase: `SentOn` plus **N working days** (default **2**) at end of day.
- Without a model, rule candidates **with** a time phrase become promises; those without one are skipped (spec, Approaches).
- At most **5** candidate sentences go to the model.
- Fixture set: at least **40** made-up sentences, table test passes at **≥ 90%**, misses documented.
- No wiring into Outlook, items or the UI.

## Rulings (builder calls)

1. **`EOD` config.** `parser.Config` gains `EndOfDay Clock`; the zero value means 17:00, so `Parse` keeps today's "eod = 17:00". `settings.ParserConfig` is not changed here (the capture box's "eod" stays 17:00); the outlook follow-up may pass the setting.
2. **New phrases are recognised only by `FindWhen`** (a `prose` flag on its tokens), never by `Parse`, so quick-capture parses cannot change (for example "review this week numbers tomorrow" keeps "tomorrow"). `eod` was already in `Parse` and stays there.
   - clocks: `cob`, `eob`, `end of day`, `end of the day`, `end of business`, `close of business`, each with an optional leading `the` → `EndOfDay`;
   - dates: `later this week`, `this week`, `end of (the) week`, `eow` → Friday of this week (bare-weekday rules); `early next week` → `NextWeekDay` + 1 day (Tuesday by default); `in a couple of days` / `in a couple days` → 2 days; `in a few days` → 3 days (also hours);
   - `by <weekday abbrev>` ("by Tue") counts, like `on <abbrev>`.
3. **`FindWhen` trims edge punctuation** (`.,;:!?()[]"'`) from each token before matching ("by Friday." works); `Parse` does not.
4. **HasTime** is true when the phrase names a clock (including EOD/COB), "tonight" (20:00, after the working day) or a minutes/hours offset. Otherwise the due is moved to end of day on the resolved date; if that is before `SentOn` (said after end of day), the parser's time is kept.
5. **Promise parsing config:** the engine parses with `DefaultTime = NextWeekTime = EndOfDay`, so "on Monday" said on a Monday morning means today at end of day.
6. **Time phrase search:** in the words after the commitment marker first, then the words before it ("By EOD I will…").
7. **One item per email:** `Pick` returns the earliest-due candidate (ties: first in the email).
8. **Confirmer errors / mismatched verdict count:** `Detect` returns the rules-only result *and* the error, so the caller can log and carry on.
9. **Verdict when_phrase:** when non-empty and the parser resolves it, it replaces the rule phrase; otherwise the rule phrase stays.
10. **Filler and non-commitments:** "will do", "I'll keep you posted", "I'll let you know" and "I'll be in touch" with nothing after are filler; "I'll be out / closed / travelling" (a state), "I will need/want/see…", talking or attending ("I'll talk to you tomorrow", "I will join the call at 3pm"), acknowledgements ("I'll keep that in mind", "look forward to", "we'll go with B", "take that as a yes"), a hedge right before the marker ("Hope we will…", "I think I'll…"), "won't" and "will not" are not commitments. A subject-less "will" or "let me" must be followed by an action verb from a fixed list. A "will" whose subject is someone else ("Sam will…", "you'll…") never counts, nor does a later "and will" in that sentence. A reporting verb with someone else as its subject before the marker ("Sam confirmed that we will…") rejects the sentence.
11. **Conditionals:** "if" (except after check/see/confirm/know/ask… where it means "whether"), "unless", "in case", "should you", and "once/when/after/until you" reject the sentence.

## Review Focus

1. Other people's promises quoted back ("You said you'll send…", "Sam will share…") must not become candidates.
2. "check if / see if" are not conditionals; "if needed I will…" is.
3. Text after a quoted header ("On … wrote:" spread over two lines, `From:` blocks, `>` lines) never yields candidates.
4. A time phrase in the greeting part of the sentence ("As discussed on Monday, I'll send it tomorrow") must not win over the one after the marker.
5. Hard-wrapped plain text ("I will send the details\nby tomorrow.") keeps its time phrase.

Each has a test in Task 2 or Task 3.

## Results

- Review: `Parse` was compared old vs new on 148,877 generated inputs built from the new and old phrase words (no difference); `Find` was fuzzed for 40 s (~950k inputs, no panic); an adversarial batch found the talking/attending/acknowledgement/hedge false positives, now ruled out and in the fixtures.

- Fixture set: 73 made-up sentences, **71/73 correct (97.3%)**. The two known misses are first-person-in-practice promises with another subject ("It will be ready by Friday.", "Our team will send the revised SOW on Monday."); the rules take only I/we commitments by design, and the model can catch these. `TestFixtures` fails if the set of misses changes, so the list stays honest.

---

### Task 1: Parser promise phrases and `FindWhen`

**Files:**
- Modify: `internal/parser/parser.go` (Config.EndOfDay), `internal/parser/when.go`, `internal/parser/clock.go`
- Create: `internal/parser/find.go`, `internal/parser/find_test.go`

**Interfaces:**
- Produces:
  ```go
  type When struct {
      Phrase  string    // the words matched, as written, including a leading by/on/at
      Due     time.Time // UTC
      HasTime bool      // a clock, EOD/COB, or a minutes/hours offset was said
  }
  func FindWhen(text string, now time.Time, cfg Config) (When, bool)
  ```
- `parseWhen` is split into `findPhrase(tokens) (phrase, bool)` and `resolvePhrase(p phrase, now, cfg) (time.Time, string)`; `Parse` behaviour is identical.

- [ ] **Step 1: Failing tests** in `find_test.go`, now = Wed 2026-11-25 10:00 UTC, cfg EndOfDay 18:00 (and a case with zero EndOfDay → 17:00):
  `"will send by EOD."` → phrase `by EOD`, 11-25 18:00, HasTime; `"by end of the day"` → 18:00; `"COB tomorrow"` → 11-26 18:00; `"by tomorrow"` → 11-26 09:00, !HasTime; `"early next week"` → 12-01 09:00; `"later this week"` → 11-27 09:00; `"in a couple of days"` → 11-27 10:00; `"in a few days"` → 11-28; `"by Fri"` → 11-27; `"by Friday,"` → 11-27; `"next week"` → 11-30 09:00; `"in 2 hours"` HasTime; `"no time here"` → false.
  Parse-level: `"eod push branch"` still 17:00 with zero EndOfDay; `"cob push"` → 17:00.
- [ ] **Step 2:** `go test ./internal/parser/` fails.
- [ ] **Step 3:** implement (rulings 1–3).
- [ ] **Step 4:** `go test ./internal/parser/` passes, including all old cases.
- [ ] **Step 5:** commit `feat(parser): promise time phrases (EOD, COB, early next week…) and FindWhen`.

### Task 2: `internal/promise` text pipeline

**Files:** Create `internal/promise/text.go` (StripQuoted, Sentences), `rules.go` (the rule pass), `what.go`; tests in `promise_test.go`.

**Interfaces:**
- `func StripQuoted(body string) string` — cuts at the first line that is `From:`, `-----Original Message-----`, an underscore separator (`____…`), `-------- Forwarded message --------`, `Begin forwarded message:`, a `-- ` signature line, or `On … wrote:` (on one line, or across two); drops `>` lines.
- `func Sentences(text string) []string` — splits on `.!?` + space, on paragraph breaks, and on line breaks after punctuation or before bullets; joins hard-wrapped lines; keeps `e.g.`, `i.e.`, `etc.`, `a.m.`, `p.m.`, `Mr.`, `Dr.`, `vs.` intact; strips bullets.
- `func commitment(sentence string) (markerEnd int, ok bool)` — the rule pass; returns where the commitment marker ends (byte offset into the normalised sentence).
- `func what(tail string) string` — imperative from the words after the marker (time phrase already removed): drop `try to`/adverbs, `be <verb>ing` → base form for common verbs, `you/your` → `them/their`, trailing `shortly/soon/asap`, inner `and will` → `and`, at most 12 words, lower-case first letter.

- [ ] **Step 1: Failing tests** for StripQuoted (each separator, two-line "On … wrote:", `>` lines, nothing to strip), Sentences (abbreviations, hard wrap, bullets, greeting/sign-off lines), what (`"send you the access details"` → `"send them the access details"`, `"be sharing the deck"` → `"share the deck"`, `"try to fix it asap"` → `"fix it"`).
- [ ] **Step 2–4:** implement, run `go test ./internal/promise/`.
- [ ] **Step 5:** commit with Task 3.

### Task 3: Candidates, due dates, `Pick`, `Confirmer`, fixture set

**Files:** Create `internal/promise/promise.go`, `fixtures_test.go`; extend `promise_test.go`.

**Interfaces:**
```go
type Candidate struct { Sentence, What, WhenPhrase string; Due time.Time; HasTime bool }
type Options struct {
    Loc *time.Location       // nil: SentOn's location
    EndOfDay parser.Clock    // zero: 17:00
    WorkDays []time.Weekday  // nil: Mon–Fri
    DefaultWorkingDays int   // <= 0: 2
    NextWeekDay time.Weekday // "next week" day; zero value Sunday is treated as Monday
}
func Find(body string, sentOn time.Time, opt Options) []Candidate
func Pick(c []Candidate) (Candidate, bool)
type Verdict struct { IsPromise bool; What, ToWhom, WhenPhrase string }
type Confirmer interface { Confirm(ctx context.Context, subject string, sentences []string) ([]Verdict, error) }
func Detect(ctx context.Context, c Confirmer, subject, body string, sentOn time.Time, opt Options) ([]Candidate, error)
```

- [ ] **Step 1: Failing tests:** due resolution (EOD → EOD on SentOn day; tomorrow → EOD next day; next week; no phrase sent Friday → Tuesday EOD; N = 3; custom work days); Review Focus 1–5; Pick earliest; Detect without confirmer drops untimed; with a fake confirmer (rejects, replaces What and WhenPhrase, error → fallback + error, wrong count → error); at most 5 sentences sent.
- [ ] **Step 2: Fixture table** (`fixtures_test.go`): ≥ 40 made-up sentences `{text, promise bool, phrase string}`; the test counts correct classification and fails below 90%, logging each miss. Known misses are listed in a comment at the top of the table.
- [ ] **Step 3–4:** implement, `go test ./internal/promise/ ./internal/parser/`.
- [ ] **Step 5:** commit `feat(promise): rule engine for promises in sent mail`.

### Task 4: Land

- [ ] Whole-branch review (one fresh reviewer), fix findings.
- [ ] `git merge origin/master`; full suite: `go build ./... && go vet ./... && go test ./...`, `npx tsc --noEmit -p .` and `npx vitest run` in `frontend/`, `wails3 build`.
- [ ] Merge into `master`, push, run the suite again on master.
