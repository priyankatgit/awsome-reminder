# My day: promises in sent email (phase 2) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans. Steps use checkbox (`- [ ]`) syntax.

**Goal:** "I'll get back to you by EOD" in the user's own sent emails to clients becomes a promise item, a reply owed with a due date. It closes when the user writes again in the conversation.

**Architecture:**
- **Reading:** the Outlook reader gains `Session.Sent(since)` rows with recipients, read through the Sent Items table and opened per candidate.
- **Deciding:** a new pure package, `internal/promisewatch`, decides with `internal/promise` (rules, plus the optional Confirmer), the client definition from the Email tab, the no-flood rules and fulfilment. It shares the mail watcher's poll loop: the mail watcher calls it when the switch is on.
- **Storing:** core stores promise items with `MailKind "promise"` and `MailTo`.

**Spec:** `docs/superpowers/specs/2026-11-29-my-day-design.md`, sections "Promises" and "Settings › Replies & email". Builds on the client email watch and the calendar plans.

## Rulings
1. **Settings:**
   - `Mail.PromisesOn` (per device, off by default) and `Mail.PromiseDays` (shared: 1, 2 or 3 working days; default 2).
   - Atlas key `mail_promise_days`. An old document has 0, which keeps the local value.
2. **Item fields:** `MailKind` (`""` = an unanswered client email, `"promise"`) and `MailTo` (the To addresses, lowercase, comma-joined). This is a migration v7; v6 has shipped. Atlas keys `mail_kind` and `mail_to`.
3. **Identity:** `MailKey` = lowercase Message-ID + `#promise`, so the item ID is `MailItemID(MailKey)`. One item per sent email (`promise.Pick`). It is never recreated once closed.
4. **Which sent emails:**
   - At least one **To** recipient is a client: outside the company domains and not excluded by a sender, domain or name rule. Subject and header rules don't apply to the user's own mail.
   - Or a recipient's domain has an open or closed category item, meaning `aws-reminder` mail was seen from it.
5. **Window:**
   - Sent Items from the last 14 days.
   - The first scan after the switch turns on (no `mail.promise_scan` meta yet) covers the last 3 working days. It skips promises due more than 1 working day ago, and creates the rest quietly, with one summary card "N promises from your recent emails". The 50-item cap and the leftover rule are the mail watcher's.
6. **Item shape:**
   - Text `Promised <Name>: <what>`, `OwedTo` the first client To recipient's display name (else the local part).
   - `DueAt` is `Candidate.Due`, so it is a reminder and the normal lead-time alerts apply. Created quietly or not, `CreatedAt` is the sent time.
   - The description quotes the sentence and gives the sent time.
   - The tag is the project of that recipient's key.
7. **Fulfilment:**
   - On each poll, an open promise whose `MailConversation` has a sent message after its `CreatedAt` closes as Replied.
   - If that later message holds a promise of its own, it gets its own item (its own Message-ID), which is the replacement.
   - Without the Confirmer, a later sent email in another conversation to an address in `MailTo` sets nothing in the store. The list row shows "You wrote to <Name> since" from `MailWroteSince`, which the watcher sets when it saw such an email.
8. **Local AI (landed with `internal/ai`):** when the model is installed and "Use AI to check promises" is on, `promise.Detect` gets it as the Confirmer. The model confirms candidates and supplies the "what", and an email with no time phrase can still be a promise.
   - **Delivery:** a later email to the person in another conversation goes to `Delivers`. A yes closes the promise as Replied; a no, an error or no budget leaves the "You wrote to <Name> since" note.
   - **Budget:** each check takes seconds inside the Outlook job, so one confirming email and one delivery check per poll, and only with 10 s of the poll's time left. The rest wait (confirming) or fall back to the note (delivery).
   - **Without the model:** the rules alone apply.
9. **Switch copy:** "Track my promises in sent email", with the spec's explanation, plus a "When no date is said" select (1, 2 or 3 working days). It sits in the email section, under the Projects table.

## Tasks
- [ ] 1. Settings fields, migration v7, Atlas, memsync, core `CreatePromise`. Tests.
- [ ] 2. The reader's `Session.SentMail(since)` (table rows: EntryID, Message-ID, ConversationID, SentOn, To display) and `SentDetails(entryID)` (To and CC addresses with names, body via `PlainBody`). Dry run counts.
- [ ] 3. `internal/promisewatch`: decide, create and fulfil, with fakes, table tests and no PII in logs.
- [ ] 4. Wiring into the mail poll, the frontend switch and row text, the "promise" icon (`handshake`), tests.
- [ ] 5. Checklist rows PR1–PR5, review, merge, full suite, push.

## Results (30 Nov 2026)
- **Sent Items:** on 29 Nov the Sent Items folder was empty because a new profile was still syncing. On 30 Nov the dry run (counts only) read 43 sent emails from 14 days in 88 ms, and opening one took about 19 ms.
- **Review fixes:**
  - Emails are marked read only after their items exist.
  - Switching off and on restarts the first scan, and a long gap is a quiet catch-up.
  - The 14-day rows feed the closing check.
  - A promise already followed up in its thread is skipped.
  - "Wrote since" covers emails read in the same pass.
  - Reading stops before the poll timeout.
  - Company addresses are never clients.
  - Core saved the promise switch alone only after a fix.
- **Local AI:** wired as the Confirmer and the delivery check, per ruling 8.
