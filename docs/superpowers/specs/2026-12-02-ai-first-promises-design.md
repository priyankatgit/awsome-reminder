# AI-first promises: design

Status: approved in conversation, 2026-12-02 ("Yes, AI reads replies").

## Why

The user's question: "are you using regex to decide? or AI local model? if you're using regex then it's impossible to cover every edge case."

Today the local model only ever sees sentences that the promise rules picked out first. A reply the rules miss never reaches the model. The real case that showed this: "ok lets me check and provide more detail on that." was missed because of the typo "lets". That typo is fixed (f788d6b), but the gap is structural.

A second, hidden defect: the model check runs inside the Outlook poll. The poll has a hard 20 s timeout, and one model check takes 12–14 s on this laptop. On 2 Dec at 12:42 a check ran out of time ("context deadline exceeded"). The email then fell back to the rules and was **marked as read**, so it is never looked at again.

## Goals

- When AI is usable (installed and "Use AI to check promises" on), the model judges **every sentence the user wrote** in each sent email to a client, not only the rule candidates.
- Model work runs **outside** the Outlook poll, with no 20 s cap. Outlook is never kept busy by the model.
- An email is marked as read for promises only after it has been decided. A model failure or a restart retries it later and never drops it silently.
- Without AI, behaviour is unchanged: rules, with candidates that have a time phrase.

## Non-goals

- Changing the delivery check ("does this later email deliver it?"). It falls back harmlessly to "You wrote to <Name> since".
- Changing which emails count (client To recipients only, the 14-day window, the first-scan rules).
- A new model or a new prompt style: the existing one-sentence "kind" classifier (`confirmSystem`) is kept. It is the reliable form for a 3B model.

## Anti-goals

- Polite filler becomes promises ("Thanks, noted", "Let me know", the signature block). The kind classifier already has "polite closing". Greetings, sign-offs and contact lines are dropped before the model.
- The laptop gets sluggish. The model stays below-normal priority and takes one email at a time, with dictation still taking precedence (the existing `ai.Manager` rules).
- A promise appears twice, or an email is lost between the queue and the item.

## Design

### Sentences the model sees: `promise.OwnSentences(body string) []string`

- Start from `StripQuoted(body)`, then cut at the first sign-off line. That is a line that, trimmed and lower-cased with its trailing punctuation removed, is one of: thanks, thank you, thanks and regards, regards, best regards, kind regards, warm regards, best, cheers, sincerely, br, thx. Everything after it is the signature.
- Split with `Sentences`. Drop:
  - greeting lines (`hi …,` / `hello …,` / `dear …,` / `hey …,` up to 5 words ending in a comma);
  - lines containing an email address, `mailto:`, a URL, or 7 or more digits (phone numbers);
  - sentences with fewer than 2 words.
- Order: the rule candidates' sentences first, in written order, then the other sentences in written order. Duplicates are removed. Cap at `promise.MaxConfirm` (5).

### Detection with the model: `promise.DetectAll`

`promise.DetectAll(ctx, conf, subject, body, sentOn, opt) ([]Candidate, error)` sends `OwnSentences(body)` to the Confirmer and keeps the confirmed ones:

- A sentence that is also a rule candidate keeps the rule's Due and What unless the model gives a What or a when-phrase that the parser resolves (today's merge rule in `Detect`).
- Any other confirmed sentence becomes `Candidate{Sentence, What: verdict.What (or the sentence clipped to 12 words when empty), Due: resolved when_phrase or defaultDue}`.
- On a Confirmer error it returns the error **and no candidates**. The caller retries later rather than falling back.

`Detect` (rules-first) is unchanged and is still used when AI is off.

### Queue outside the poll

- **In the poll** (`promisePass`), with AI usable:
  - An unread sent email to a client that has no later email in its conversation is **queued**: a `PromiseJob` holding the SentMail fields, the client recipient, the To addresses, the own text (`StripQuoted`, at most 4 000 characters), the mapped tag and the catch-up flag.
  - It is **not** marked as read in this pass. The poll does no model call for promise detection. Delivery checks stay as they are.
  - An email that is not to a client, or that has a later email in its conversation, is marked as read as today.
- **Where the queue lives:** the store's meta table under `mail.promise_queue` (JSON array, oldest first, keyed by the email's Key; adding a key already queued is a no-op). It survives a restart. It is capped at 50 jobs; beyond that the oldest are decided by the rules alone, so the queue never grows without bound.
- **The worker:** `Watcher.runPromiseQueue(ctx)`. It runs in its own goroutine after each poll that queued something, and once at start-up if the queue is non-empty. One worker runs at a time (a mutex or try-lock; a second trigger while one runs is a no-op). It works through the jobs oldest first. For each job:
  1. Run `DetectAll` with the model under a 3-minute timeout, applying the catch-up "due more than a working day ago" drop.
  2. Pick and create the promise with `Items.CreatePromise` (quiet when the job is a catch-up). Mark the email as read (`MarkSentSeen`), then remove the job, in that order, so a crash repeats at worst a creation that `CreatePromise` already de-duplicates by key.
  3. **On a model error:** leave the job queued, log `mailwatch: promise queue: model check failed (n left)`, and stop this run. The next poll triggers a retry.
  4. **When AI is no longer usable** (removed or switched off): decide the remaining jobs with the rules (`Detect` with a nil Confirmer) and finish them.
- **Logging:** the poll line `model checks` keeps counting delivery checks only. A worker line reads `mailwatch: promise queue: decided N, created M, left K, %dms`. No subjects or text are logged.
- **Switching promises off** clears the queue (the existing `promiseSwitch` handling).

### Wiring

`Watcher` already has `d.AI` and `d.Items`. The worker needs `Meta` and `SetMeta` (already in `Deps`) and the settings and options a poll computes, so the job stores what it needs (tag, catch-up, client), and the worker builds `promise.Options` from current settings via `promiseOptions`.

## Testing

- `promise`:
  - `OwnSentences` on the real-shaped case: "ok lets me check and provide more detail on that." with a name/title/phone/mailto signature gives one sentence.
  - Greetings and sign-offs are dropped, rule candidates come first, and the cap of 5 holds.
  - `DetectAll` with a fake Confirmer: it confirms a non-rule sentence with the default due; a when-phrase resolves; on error it returns no candidates.
- `mailwatch` (with the existing fakes):
  - With AI usable, a sent client email is queued, not marked read, and no Confirm is called in the poll.
  - The worker creates the promise and marks it read.
  - A Confirm error keeps the job, and the next run creates it.
  - With AI turned off before the worker runs, rules decide.
  - The queue survives a new Watcher on the same meta.
  - An email that isn't to a client is marked read and never queued.
  - The cap of 50 holds.
- Manual: add PR1 to `docs/manual-test-checklist.md`. Send a client a reply with no time phrase ("let me check and get back to you"). Within about 5 minutes plus model time, a "Promised <Name>: …" item due in the default working days appears.

## Left to the builder

- Whether the worker is triggered by a channel or a direct `go` call guarded by an atomic flag.
- The exact greeting and sign-off regexes, within the lists above.

## As built

What shipped differs from the design above in these points (commits 19a13ba to 1bc999e on `claude/quick-notes-642b2d`):

- **Manual check:** the check described under Testing is **PR7** in `docs/manual-test-checklist.md`, because PR1 already existed in that section. PR1 now says that with AI on, the first-scan card comes after the worker finishes.
- **Sign-offs:** the list also has "many thanks", "thanks again", "thanks in advance" and "best wishes". A sign-off line starts the signature when something the user wrote comes before it, or when it ends in a comma ("Many thanks," then the name). A "Thanks!" before any text opens the email: it is dropped, not cut at.
- **Greetings:** besides hi/hello/dear/hey (up to 5 words), a name alone ("Ana,", 1 to 3 capitalised words and a comma) and "Good morning/afternoon/evening …," (up to 6 words) are greetings.
- **Rule candidates always reach the model.** They come from the whole `StripQuoted` text, as `Detect` reads it, even when they hold a phone number or sit after a sign-off. So with AI on, the model never sees fewer sentences than the rules found.
- **The contact filter works per sentence** (after `Sentences`); greetings are dropped per line. A phone number is a run of 7 or more digits in groups (spaces, dashes, dots or parentheses between them), with no letter glued to it, after dates (`\d{1,4}[-./]\d{1,2}[-./]\d{2,4}`) are taken out. So "15-12-2026", "2026-12-15" and "INC0012345" reach the model, and "(M) 960.1400.227" does not.
- **The worker shows the card:** a run that created quiet promises calls `OnPromises(n)`. A promise is quiet when its job is a catch-up, or when the run started with more than 3 jobs (the poll's burst rule).
- **Followed-up jobs are dropped:** when a later email appears in a queued email's conversation, the poll marks the queued email read and removes it from the queue. It never becomes a promise.
- **Trigger:** `Run` starts the worker after **every** poll while the queue is non-empty, whatever the poll's result (Outlook closed included). That is also how a model failure is retried and how the queue is picked up at start-up. `Run` waits for the worker before returning.
- **Try counter:** each job keeps `tries` (in its JSON, so it survives a restart). A model failure while the watcher runs adds one and stops the run. At 3 tries, or on a failure for an email over a working day old, the rules decide the job (`mailwatch: promise queue: model failed 3 times, decided by rules`) and the run goes on to the next job.
- **"You wrote to <Name> since" with the queue:**
  - A poll notes on each queued job the latest later email it read to the same person in another conversation (`wroteSince` in the job).
  - When the worker creates the promise, it applies that note. It also looks at the jobs still queued and the jobs decided earlier in its run. For those it runs the delivery check (at most 2 per promise, 3-minute timeout) and closes the promise as Replied when the model says the email delivers. Otherwise it notes the latest one.
  - A promise created over the 50-job cap (inside the poll) only gets the note.
- **Delivery check in the poll:** it is skipped while the worker is on the model (an atomic flag around the worker's model calls), because llama-server serves one request at a time. The note is made instead. The check also gets its own context, which ends 3 s before the poll's deadline, so a slow model never fails the poll.
- **Counting:** a job counts as decided only once its decision is stored.
