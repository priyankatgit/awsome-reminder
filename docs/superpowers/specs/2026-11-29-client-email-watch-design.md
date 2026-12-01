# Outlook email: unanswered client emails become "replies owed" — Design

Builds on `2026-11-28-replies-owed-design.md` ("Waiting on you", the reply nudges, `Item.Reply` and `ReplyOutcome`), Phase 2 Atlas sync (items sync to the user's own Atlas), the settings tabs design (`2026-11-29-settings-tabs-design.md`, where this feature's settings live) and `2026-11-27-ui-design-guide.md`.

## Intent / why
The user's words: "I often gets mails from different project, since working on different project, sometime I Forget to reply client. I want to do something in reminder app to help me."

The existing "Replies owed" feature needs the user to press Ctrl+Alt+R on a message, and the failure we are fixing is that they forget the message was there at all. The app should notice, by itself, a client email the user hasn't replied to, put it in "Waiting on you" under the right project, and keep nudging until the user replies or deals with it in Outlook.

**Who counts as a client** comes from two sources. Each is a separate switch with its own explanation:
1. **Emails with my Outlook category `aws-reminder`.** The user's Outlook rule, "Awsome Reminder Rule", puts this category on every email from their client domains (four today). They will keep that rule up to date. This is the precise source.
2. **Anyone outside my company,** filtered by editable exclude rules. This is the broad source, for clients the rule doesn't know yet.

**Success:** no client email goes unanswered without the user knowing. Dealing with it in Outlook (replying, deleting, archiving, completing) clears it in the app without a second step.

## Decided with the user
- **Mail source: classic Outlook desktop, read on this computer through COM.** There is no Microsoft sign-in and no IT approval. Categories and flags live on the Exchange server, so marks set in the new Outlook or on the phone are visible too. The app reads only while classic Outlook is running (it may be minimised).
- **Never disturb.** The user asked whether classic Outlook would "distrube me in between". The app never starts Outlook, never opens windows and never takes focus. Only the user's click on **Open in Outlook** brings Outlook forward.
- **Inbox only.** In the user's words: "just keep eye on inbox, thats user responsbility as those are importnat mails, should be withing inbox".
- **Recent mail only.** The 5 GB mailbox is never scanned.
- **Category emails are reminded only if unanswered.** An email carrying `aws-reminder` is owed a reply only if the user hasn't replied after the grace period, and it clears when they reply. The user chose this over "every marked email becomes a task". The category name is editable.
- **Exclude rules:** the system ships default exclude rules for the "outside my company" source. The user sees them, and can remove any and add their own.
- **Closing.** A reply sent in the conversation closes an item as **Replied**. Each of the following closes it as **No reply needed**:
  - deleting the email in Outlook;
  - archiving it;
  - marking its flag complete;
  - removing its category, for items that came only from the category.
- **Projects come from the client's email domain** (`client-a.com → #project`), mapped once.
- **Separate switches, each with its own explanation,** in the Email tab of the new tabbed Settings.

## Goals
1. **Watch.** While classic Outlook is running, every 5 minutes, look at Inbox mail received in the last 7 days.
2. **Decide "owed".** An email is owed a reply when all of these hold:
   - **It comes from a client,** through either switched-on source:
     - **(a)** it carries the `aws-reminder` category; or
     - **(b)** the sender's domain is not one of the user's company domains (default: the Outlook account's own domain; editable), and no exclude rule matches.
   - **It is addressed to the user directly:** they are in **To**, not only in CC.
   - **The user hasn't replied in that conversation:** nothing in Sent Items has the same `ConversationID` and was sent after it.
   - **The grace period has passed:** by default 4 working hours, using the working days and end of day from Settings.
3. **Show** it as a reply owed (the existing `Reply` item) in "Waiting on you", tagged with the project. The details panel has **Open in Outlook**.
4. **Clear** it by itself (see Closing).
5. **Nudge** with the existing reply nudges, starting at once, since it is already late by the grace period.
6. **No floods.**
   - **Quiet backlog:** the first poll after a source is switched on, or after Outlook was closed for more than a working day, adds what it finds quietly: no per-item cards, and the first nudge is the next working morning. One summary card says "5 client emails are waiting on you", with **Open list**.
   - **One card per poll:** no single poll ever fires more than one card for items found in a backlog.
   - **Cap:** one poll creates at most 50 items. Anything over that is reported in the summary card and in Settings, not created.
7. **Learn from the user.**
   - **No reply needed** closes the item.
   - **Exclude this sender** closes it and adds a sender rule. That rule applies to source (b); a category email from that sender still counts, because the user's own rule says it is a client.
   - **Set project…** maps the domain to a tag.

## Non-goals
- **Other mail apps:** the new Outlook on its own (it has no automation interface), Outlook on the web, Microsoft Graph and Gmail.
- **Other systems:** macOS and Linux, where the feature is hidden.
- **Other scope:** folders other than the Inbox, sending or drafting replies, and AI or cloud classification.
- **Chat:** Teams and Slack messages; Ctrl+Alt+R still covers those.

## Anti-goals (failure even if it works)
- **Outlook suffers:** it becomes slow or freezes, or shows "a program is trying to access…" prompts while the user works.
- **The app intrudes:** it starts Outlook, opens a window or steals focus in the background.
- **Noise:** "Waiting on you" fills with alerts, reports and newsletters (such as the client-system "Alert" emails, Sentry weekly reports or Vercel usage summaries), so the user stops trusting it.
- **Items come back:** a closed item reappears, or the same email appears twice (for example, from a second computer).
- **Mail leaks:** mail text leaves the computer beyond the items' existing sync to the user's own Atlas.

## Approaches
- **A. Automatic detection through COM, polling every 5 minutes.** This is source (b).
- **C. Emails the user marks in Outlook.** This is source (a), which the user asked for; their rule sets the `aws-reminder` category. A and C share one COM reader, one poll and one "owed" decision.
- **B. An Outlook add-in pushing events.** Rejected: it means C#/.NET (VSTO) or an Office web add-in installed into Outlook, often with IT approval, only to beat a 5-minute poll.

## Design

### Reading Outlook (Windows only)
- **Threading:**
  - One goroutine locks its OS thread, initialises COM as a single-threaded apartment, and does all the Outlook work.
  - Each poll attaches with `GetActiveObject("Outlook.Application")` only, so Outlook is never started.
  - Each poll releases every COM object afterwards, so Outlook can close normally.
  - When Outlook isn't running, the poll does nothing and Settings shows "Waiting for Outlook (classic) to open".
- **Queries:**
  - **Inbox** of the default store: `Restrict("[ReceivedTime] >= '<7 days ago>'")`, reading `MailItem`s only.
  - **Sent Items:** one `Restrict` over the last 7 days, giving `ConversationID → latest SentOn`.
  - **Open items:** each open watcher item is fetched with `GetItemFromID(EntryID)` to check its folder, flag and categories (see Closing). That is one call per open item, bounded at tens of items.
- **Fields read per email:**
  - `EntryID`, and the Internet `Message-ID` (`PR_INTERNET_MESSAGE_ID`, `0x1035001F`), which is the same on every computer;
  - `ConversationID`, `ReceivedTime`, `Subject`, `Categories` and `FlagStatus` (`olFlagComplete = 1`);
  - the sender's SMTP address, and the To and CC SMTP addresses. Exchange `EX` addresses are resolved through `GetExchangeUser().PrimarySmtpAddress`, falling back to `PR_SMTP_ADDRESS`;
  - the transport headers (`PR_TRANSPORT_MESSAGE_HEADERS`, `0x007D001F`);
  - the first 500 characters of the plain-text body.
- **Budget:**
  - A poll is cancelled after 20 s.
  - It must stay well under 1 s of Outlook busy time on the user's mailbox.
  - Measure it with a read-only dry run that logs counts and timings only.
- **Object Model Guard:**
  - If Outlook's programmatic-access security blocks the calls, the watcher stops for this app run.
  - Settings shows the reason, with a pointer to Trust Center › Programmatic Access.
  - It never retries in a way that would show prompts again and again.

### Exclude rules (source (b) only; category emails are never excluded)
- **Rule kinds.** The rules are a visible, editable list. Each rule has a kind and a value:
  - **Sender address:** `sales@shopname.com`.
  - **Sender name part:** `noreply`. Matches the local part of the address, ignoring `-`, `_` and `.`.
  - **Domain:** `sentry.io`.
  - **Subject words:** `weekly report`.
  - **Automated-mail headers:** one built-in rule that can be switched off. It matches any of `Auto-Submitted` other than `no`, `Precedence: bulk|list|junk`, `List-Unsubscribe` or `List-Id`, or `X-Auto-Response-Suppress: All`.
- **Built-in defaults.** These ship marked "built-in". They can be removed, and **Restore defaults** brings them back.
  - **Headers:** the automated-mail headers rule.
  - **Sender name parts:** `noreply`, `donotreply`, `notification(s)`, `alert(s)`, `mailer`, `mailerdaemon`, `postmaster`, `bounce(s)`, `system`, `automated`, `report(s)`, `billing`, `invoice(s)`, `sales`, `orders`, `newsletter`, `marketing`, `info`, `support`, `admin`, `bot`.
  - **Subject words:** `alert`, `weekly report`, `daily report`, `digest`, `newsletter`, `receipt`, `invoice #`, `order #`, `notification`, `usage summary`.
  - **Display name:** a switchable built-in rule matching a sender whose display name has no space and equals, ignoring case, the first label of their domain (`ShopName <…@shopname.com>`).
- **User rules** come from **Add rule** in Settings, and from **Exclude this sender** on an item (which adds a sender address rule).
- **"What was excluded."**
  - Settings shows how many of the last poll's client emails each rule excluded, and lists the last 20 (sender, subject, the rule that matched).
  - This lets the user see what the system did and remove a rule that is too eager.
  - The list is kept in memory only.
- **Precision beats recall.** Table tests use realistic fixtures, including at least:
  - the client-system alert, a Sentry weekly report and a Vercel usage summary;
  - a real client email from `firstname@client.com`;
  - a client email with the user only in CC;
  - a reply already sent;
  - a category email from a sender an exclude rule matches (it still counts);
  - each kind of rule removed and added.

### Items
- **One reply owed per email:** `Reply: true`, `OwedTo` is the sender's display name, and `Source: "Outlook"`.
  - Text: `Reply to <Name>: <Subject>`, with any `"` in the subject turned into `”`.
  - Description: the sender's address, the received time, and the 500-character preview as a Markdown blockquote.
- **Tag:** the project mapped to the sender's domain, else `inbox`. For public mail domains (gmail.com, outlook.com, hotmail.com, yahoo.com, icloud.com, proton.me), **Set project…** maps that one address instead of the whole domain.
- **New item fields,** added by an additive store migration at the next free schema version and synced to Atlas like the other item fields:
  - `MailKey`: the lowercase Internet `Message-ID`, or the `EntryID` when there is none;
  - `MailEntryID`, `MailConversation` and `MailFrom`;
  - `MailByCategory`: true when only the category made it a client email, for the category-removed rule.
- **Deduplication:**
  - The item ID is a stable hash of `MailKey`, so a second computer creates the same ID and sync merges the two instead of duplicating.
  - Before creating an item, the watcher checks for any item with that key, open or done. A closed email is never recreated.
  - An email matching both sources is one item.

### Closing (checked on each poll for open watcher items)
| What happened in Outlook | The item becomes |
|---|---|
| A reply in the conversation appears in Sent Items | Replied |
| The email is deleted (now in Deleted Items, or `GetItemFromID` fails) | No reply needed |
| The email is archived (now in the Archive folder) | No reply needed |
| The email's flag is marked complete (`FlagStatus = olFlagComplete`) | No reply needed |
| The `aws-reminder` category is removed, and the item came only from the category | No reply needed |

The watcher never reopens a closed item. Moving the email to another folder (other than Deleted Items or Archive) does not close it.

### Settings: the "Email" tab
- **Shown on Windows only.** Section title: "Client emails I haven't answered". It has one short intro: *"While classic Outlook is open, the app checks your Inbox from the last 7 days every 5 minutes for client emails you haven't replied to, and lists them under 'Waiting on you'. Replying, deleting, archiving or completing the email in Outlook clears it. Your mail stays on this computer."*
- **Two independent switches,** each **off by default** and each with its own explanation:
  1. **"Emails with my Outlook category"**
     - Explanation: *"Every email with this category counts as a client email. Set the category by hand or with an Outlook rule, for example 'sender address includes client.com → categorize'."*
     - Field: the category name, default `aws-reminder`.
  2. **"Anyone outside my company"**
     - Explanation: *"Catches clients your category rule doesn't cover yet. Automated mail (alerts, reports, newsletters) is filtered out by the rules below, which you can change."*
     - Fields: the company domains (pre-filled); the **Exclude rules** list, with **Add rule**, **Remove** and **Restore defaults**; and **What was excluded**.
- **Shared by both switches:**
  - the grace period: 1, 2, 4 (the default) or 8 working hours;
  - the **Projects** table (client domain or address → tag), which lists unmapped domains it has seen, each with a tag picker;
  - the status line: "Watching Outlook · checked 2 min ago · 3 waiting", "Waiting for Outlook (classic) to open", or the error.
- **Per device or shared.**
  - The switches are per device, since Outlook is per device.
  - The company domains, grace period, exclude rules, category name and project map are shared settings, synced last-writer-wins.
  - Two computers editing them at the same moment can lose one edit. That is accepted for v1, since the user works on one laptop.

### List, details panel and alerts
- **List rows:** rows from the watcher show a Lucide `mail` icon next to the source, plus the project tag chip.
- **Details panel:**
  - **Open in Outlook:** `GetItemFromID(EntryID).Display()`, only on the user's click;
  - **Set project…**;
  - **Exclude this sender**.
- **Row menu:** adds **Exclude this sender** next to the existing **No reply needed**.
- **Alerts:** the alert cards and the end-of-day sweep are unchanged.

## Privacy
- **Where it's read:** mail is read only on this computer.
- **What's stored:** only the item text, the description preview and the new fields. They sync only to the user's own Atlas cluster, as every item already does.
- **Phone push:** its "hide text" setting applies here as for any other item.
- **Excluded emails:** the "What was excluded" list stays in memory.
- **Logs:** counts and timings only, never subjects, names or addresses.

## Constraints
- **COM library:** Go with COM via `github.com/go-ole/go-ole`, which is pure Go with no cgo (this machine has no gcc). Build-tagged for Windows; a no-op elsewhere.
- **No idle polling:** nothing polls while both switches are off or Outlook isn't running.
- **UI rules:** the design guide and the black glossy theme tokens, with Lucide icons and full keyboard support. Any CSS goes in one small block at the end of `style.css`.
- **Existing behaviour:** the Ctrl+Alt+R replies owed and their nudges stay unchanged.

## Left to the builder
- The COM plumbing and `go-ole` helpers.
- The store migration number.
- The stable-ID hash.
- The data shape of the rule list.
- The Email tab's layout within the design guide.
- Whether the poll interval is a constant.

## Verification
- **Go tests:**
  - the exclude-rule table tests, using the fixtures above;
  - the owed decision for both sources, against a fake clock and working hours;
  - every row of the Closing table;
  - deduplication across a simulated second device, and no recreation after closing;
  - the backlog: at most one card, and the 50-item cap;
  - the migration, the Atlas mapping of the new fields, and the settings round trip.
- **COM layer:** behind an interface, with a fake for the tests. A manual read-only dry run against the user's Outlook logs counts and timings only.
- **Frontend:** tsc and vitest for the Email tab (both switches, the rules list, "What was excluded", the projects table) and for the item actions.
- **Manual (checklist rows):**
  - With Outlook closed, nothing happens and Outlook doesn't start.
  - Category source: an unanswered `aws-reminder` email appears after the grace period, one answered within it never appears, and removing the category clears it.
  - Outside-company source: a real client email appears after the grace period, and replying clears it within 5 minutes.
  - Deleting, archiving or completing the email clears its item.
  - client-system alerts never appear.
  - No security prompt appears, and Outlook doesn't stutter.

## Ruling, 1 Dec: category emails skip the grace period

The user asked for this after two tagged emails that arrived at 23:03 and 23:43 would only have shown at 13:00 the next working day.

Tagging an email with the category (by hand or with an Outlook rule) is a deliberate "remind me", so `Decide` now treats a category email differently:
- It is owed as soon as it arrives (`At = Received`), with no grace period and no working-hours count.
- It also counts when the user is only in Cc.
- A reply in the conversation still closes it, and a completed Outlook flag still skips it.

Untagged mail from outside the company keeps the grace period. Settings › Email says so in the category help and under "Wait before reminding".


## Ruling, 1 Dec: one reply reminder per thread

Zach Gaines sent two emails in one thread, both tagged, about 21 hours apart, and the user got two identical "Reply to Zach Gaines: Re: Call Schedule…" rows. Unanswered mail is now tracked per conversation:
- **No second reminder.** While a thread has an open reply reminder, newer emails in it don't create another. The Inbox rows run newest first, so when a poll finds several owed emails in one thread, only the newest becomes a reminder.
- **Existing duplicates collapse.** When two open reply reminders share a conversation, the next poll keeps the newer and closes the older as "no reply needed". This cleans up reminders made before this rule, or found on two computers.
- **Promises are not affected.**

Also fixed: the poll loop's early "still inside the grace period" skip ran before `Decide`, so tagged emails still waited, despite the ruling above. It now applies only to untagged mail.
