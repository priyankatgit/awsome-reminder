# Awesome Reminder — UI Design Guide

Binding for every frontend task (capture, list, alert, settings, and the later voice phase). Built from the ui-ux-pro-max recommendation for developer tools (Minimalism/Swiss style, "code dark + run green" palette, JetBrains Mono + IBM Plex Sans). Glassmorphism is used only on the floating surfaces.

## Principles
1. **Keyboard first, mouse friendly.** Every action has a key; every icon button has an accessible name and a visible focus ring.
2. **Quiet until needed.** Neutral slate surfaces with one accent color. Color carries meaning: time, overdue, listening.
3. **Instant.** No web fonts from the network, no animation libraries, no layout shift. Motion never delays an action (the save, the done, the open happen first) and is skipped under `prefers-reduced-motion`. Plain eases stay at or under 180 ms; springs run up to 280 ms but cover 90% of the way in the first third (see **Motion**).
4. **Native feel.** The floating windows use the OS translucent backdrop (Windows 11 Acrylic/Mica, macOS vibrancy) and fall back to a solid surface on Linux.

## Tokens (`frontend/src/tokens.css`, the only place raw values live)
**Updated 28 Nov 2026 (black glossy theme, `specs/2026-11-28-black-glossy-theme-design.md`):** the dark palette is now near-black "Obsidian" (`--bg #07070A`, `--surface #111116`, `--muted #1C1C23`, `--border #2A2A33`, `--fg-muted #A1A1AA`). The dark values in the table below are the old slate ones; `tokens.css` is authoritative. Black is the default on every window whatever the OS theme. The light palette applies under `html[data-theme="light"]`, which `theme.ts` sets only when Settings › Appearance › "Match Windows light mode" is on and Windows is light. New tokens: `--gloss`, `--gloss-edge`, `--sheen` for glossy surfaces, and the decorative `--aurora` gradient (never text, never the focus ring).

| Token | Dark | Light | Use |
|---|---|---|---|
| `--bg` | `#0F172A` | `#F8FAFC` | window background |
| `--surface` | `#1B2336` | `#FFFFFF` | cards, rows |
| `--surface-glass` | `rgba(15,23,42,0.72)` | `rgba(255,255,255,0.78)` | capture box / alert over the OS backdrop |
| `--muted` | `#272F42` | `#EEF2F7` | hover, chips background |
| `--fg` | `#F8FAFC` | `#0F172A` | primary text |
| `--fg-muted` | `#94A3B8` | `#475569` | secondary text, hints |
| `--border` | `#334155` | `#E2E8F0` | dividers (1px) |
| `--accent` | `#22C55E` | `#16A34A` | focus ring, "saved" flash, decorative accent (not text, not button fill in light) |
| `--accent-fill` | `var(--accent)` | `#15803D` | primary button fill (white text 5.0:1; `#16A34A` gives only 3.3:1) |
| `--accent-text` | `#4ADE80` | `#15803D` | accent used as text (the hotkey recorder prompt): 10.3:1 dark, 5.0:1 light |
| `--on-accent` | `#0F172A` | `#FFFFFF` | text on `--accent-fill` |
| `--time` | `#F59E0B` | `#B45309` | reminder icon, decorative time color |
| `--time-text` | `#F59E0B` | `#92400E` | due-time text on rows that may sit on `--muted` |
| `--time-chip-fg` / `--time-chip-bg` | `#F59E0B` / `rgba(245,158,11,.14)` | `#92400E` / `#FEF3C7` | due-time chip (6.6:1 dark, 6.4:1 light) |
| `--danger` | `#EF4444` | `#DC2626` | overdue/delete/**listening** icons and borders |
| `--danger-text` | `#F87171` | `#B91C1C` | danger as text on `--muted` hover rows (4.8:1 dark) |
| `--ring` | `#22C55E` | `#16A34A` | 2px focus outline, 2px offset |
| `--remind` | `#F87171` | `#DC2626` | reminder red: alert card edge bar and bell (graphic, not text); Phase 1.6 capture-box bell |
| `--remind-tint` | `#2A1A24` | `#FEF2F2` | alert card fill (opaque, so contrast is fixed) |
| `--remind-tint-strong` | `#3A1C26` | `#FEE2E2` | missed/overdue alert card fill |
| `--remind-text` | `#FCA5A5` | `#B91C1C` | alert time line: 8.7 / 8.1:1 dark, 5.9 / 5.3:1 light (on tint / strong tint) |
| `--remind-border` | `var(--border)` | `#FCA5A5` | ghost-button borders on the tint (light `--border` vanishes on it) |
| `--remind-glow` | `0 0 12px 2px rgba(248,113,113,.55)` | `0 0 12px 2px rgba(220,38,38,.4)` | one 600 ms (`--dur-remind-glow`) glow of the edge bar when a card appears |
| `--highlight` | `rgba(34,197,94,.16)` | `rgba(22,163,74,.16)` | row highlight after the list opens on an item; fades out |
| `--prio-high` | `#F87171` | `#B91C1C` | High priority dot, chip and label (Phase 1.6) |
| `--prio-med` | `#FBBF24` | `#92400E` | Medium priority |
| `--prio-low` | `#60A5FA` | `#1D4ED8` | Low priority |
| `--panel-width` | `max(50%, 420px)` | same | details panel width (`--panel-share`, `--panel-min`); slide-in `--dur-panel` 180 ms |
| `--shadow-menu` | `0 8px 24px rgba(0,0,0,.28)` + 1px `--border` | `0 8px 24px rgba(15,23,42,.12)` + 1px `--border` | row `⋯` menu (softer than the window shadow) |
| `--sync-ok-fg` / `--sync-ok-bg` | `#4ADE80` / `#12301F` | `#166534` / `#DCFCE7` | "All synced" pill (8.21 dark, 6.49 light). The plan's light `#15803D` gave only 4.57:1 and was darkened to `#166534` |
| `--sync-muted-fg` / `--sync-muted-bg` | `#A8B3C7` / `#272F42` | `#475569` / `#EEF2F7` | Offline pill (6.32 / 6.74) |
| `--sync-danger-fg` / `--sync-danger-bg` | `#FCA5A5` / `#3A1C26` | `#B91C1C` / `#FEE2E2` | Sync error pill (8.05 / 5.30) |
| `--sync-glow` | `0 0 10px 2px rgba(74,222,128,.6)` | `0 0 10px 2px rgba(22,163,74,.45)` | one glow of the pill when the last waiting change reaches Atlas |
| `--sync-pill-height`, `--sync-popover-width` | `24px`, `296px` | same | pill and details popover size |
| `--dur-sync-glow`, `--dur-marker-fade`, `--dur-sync-spin` | `600ms`, `180ms`, `1000ms` | same | glow, marker fade-out, spinner turn |
| `--person-input-width` | `16ch` | same | reply mode's inline person editor in the capture box |
| `--reply-source-max` | `14ch` | same | the source name on a Waiting row; a longer name truncates |
| `--person-field-max` | `28ch` | same | the details panel's **For** input |

Rule: text uses the `-text` / `-fg` variants, never the plain `--accent` / `--time` / `--danger`, so contrast holds on `--bg`, `--surface` and `--muted` in both themes. `frontend/src/tokens.css` is authoritative if this table drifts.

Tag chips get a stable hue from `hash(tag) % 8` over a fixed 8-hue list (desaturated: slate-blue, teal, violet, rose, amber, cyan, lime, orange). Text and background must keep ≥ 4.5:1 contrast in both themes (shipped pairs: dark ≥ 7.4:1). `#inbox` is always neutral (`--tag-inbox-*`).

**Type:** IBM Plex Sans (400/500/600) for UI text; JetBrains Mono (400/500) for tags, times, hotkeys, and the capture input. Fonts are bundled locally via `@fontsource/ibm-plex-sans` and `@fontsource/jetbrains-mono`, Latin subset, woff2 only. Sizes: capture input 20px; body 14px; secondary 12px (the minimum); section headers 12px uppercase, letter-spacing .06em, `--fg-muted`.

**Spacing** (4-pt scale): 4, 8, 12, 16, 24, 32. **Radius:** windows 14, cards 10, chips/buttons 8, pills 999. **Shadow** (floating windows only, `--shadow-float`): `0 20px 50px rgba(0,0,0,.35), 0 0 0 1px var(--border)`; menus use `--shadow-menu`.

**Icons:** Lucide SVG (`lucide` package, import individual icons), 18px, stroke 1.75. **No emoji as icons anywhere**; this overrides the ⏰/☐ in the plan text.



## Motion
Tokens live in `tokens.css` (the "Motion" blocks); JS reads them through `frontend/src/motion.ts` (Web Animations API, no libraries).

**Rules**
- Animate only `opacity` and `transform`. The one place the browser would animate size, the View Transition title morph, is overridden with a translate (see below). Keyframe shapes (offsets, the ring's damping steps) live in `motion.ts`/`capture.ts`; every duration, distance, scale and curve is a token.
- Exits run at about 60–70% of their entrance.
- `prefers-reduced-motion`: CSS animations and transitions are off (global rule in `style.css`), and every `motion.ts` helper is a no-op, so springs, glides, the fly, the ring, confetti, the toast bar and the morph don't run. State changes stay instant.
- Nothing loops or runs on a timer while idle. Each effect is started by a user action or a data change and ends on its own; the list's 60 s re-render measures rows but starts no animation when nothing moved. **Two exceptions (black glossy theme, R6):** the capture box's aurora strip and input glow drift while the box is visible, and the dot on an open High-priority row blinks with a ripple. Both are static under reduced motion.
- Interruptible: animations are visual only, so a key or click acts at once. A new glide starts from where the row is on screen; any key or click skips the panel morph; reopening the capture box mid-flight shows a clean box.

**Curves**
- `--ease-enter` `cubic-bezier(.2,.8,.2,1)` and `--ease-exit` ease-in for plain enters/exits (enter 140 ms `--dur-enter`, exit 90 ms `--dur-exit`, hover 150 ms).
- `--ease-spring`: a `linear()` sample of a damped spring (ζ 0.75, 2.8% overshoot, 90% of the way at 37% of the duration). Panel slide, alert entrance, row glides.
- `--ease-spring-pop`: ζ 0.5, 16% overshoot, for small pops (bell, priority chips, the checkbox).
- Engines without `linear()` (older WebKit) get cubic-bezier stand-ins: the `linear()` values are set inside `@supports (transition-timing-function: linear(0, 1))`, because a token that fails to parse would void the whole `transition` shorthand. `motion.ts` also checks `CSS.supports` before passing an easing to WAAPI.

**What ships**

| Effect | Where | Motion | Tokens |
|---|---|---|---|
| Fly to tray | capture, on save | after `Capture` succeeds, a copy of the line (scrolled like the input, for long lines) rises (`--fly-lift`), then dives to the bottom-right corner shrinking to `--fly-scale` and fading; the input goes blank and the box fades over the last 90 ms, so the window hides as the line lands | `--dur-fly` 220 ms, `--ease-fly` |
| Bell pop + ring | capture, first detected time | bell pops on the spring, then rings once about its top (±`--ring-angle`, damped, `--ease-ring`) | `--dur-pop` 280 ms / exit `--dur-pop-exit` 180 ms, `--dur-ring` 420 ms after `--dur-ring-delay` 120 ms |
| Priority chip pop | capture chips, panel segmented control | a chip turning on pops from `--chip-pop-scale` | `--dur-chip` 240 ms |
| Done | list | the box pops (`--check-pop-scale`), the check draws left to right (an accent cover scales away), the strike follows `--done-stagger` later, then the row leaves as a fading ghost and the rows below glide up | `--dur-check` 240 ms, `--dur-done` 180 ms, `--dur-glide` 260 ms |
| Reflow (FLIP) | list, on data changes and the Done toggle (not while typing a search) | rows and section headers glide from their old place; a row whose section changed glides across; new rows (Undo) fade in from `--row-enter-offset` | `--dur-glide`, `--dur-enter` |
| Row grows into the panel | list → panel, opening (click or Enter) | same-document View Transition: the row title and the panel title share `view-transition-name: item-title`; the UA size morph is replaced by a translate while old and new titles cross-fade; the panel springs in as its own layer; the rest of the page switches at once. A narrow window widens first (a viewport resize mid-transition aborts it); a click mid-morph passes through the overlay (`::view-transition { pointer-events: none }`). Falls back to the slide where `startViewTransition` is missing (WebKitGTK, macOS before Safari 18), or when the transition is aborted other than by the user (no frames within `--dur-panel`, a resize); a key or click skips it to the open panel | `--dur-panel` 280 ms |
| Panel slide | panel | spring in, ease-in out; a `--panel-overshoot-cover` strip of surface past the right edge hides the overshoot | `--dur-panel` 280 ms / `--dur-panel-exit` 180 ms |
| Alert entrance | alert | spring slide/fade, several new cards cascade `--stagger-alert` apart; a card revealed while others close a gap waits `--alert-gap-wait` | `--dur-alert-enter` 260 ms / `--dur-alert-exit` 170 ms |
| Alert gap close | alert, a card leaves | the other cards glide into the gap (FLIP); cards sit at the bottom of the window and the window shrink waits for the glide, since Go pins it bottom-right | `--dur-glide` |
| Undo bar | list toast with an action | a `--toast-bar` line along the toast's bottom edge scales down over the 5 s undo window; it rests full while pointer or focus is on the toast and restarts after, and stays empty through the toast's fade-out | `--toast-bar`, `--toast-bar-opacity` |
| Capture open (gloss) | capture, every open | springs up from `--capture-enter-scale` with a `--enter-blur` blur clearing; a `--sheen` band sweeps across once | `--dur-capture-enter` 320 ms, `--dur-sheen` 900 ms |
| List cascade | list, first view after the window opens | headers slide in and rows fade up from `--cascade-offset`, `--stagger-row` apart (capped at `--stagger-max`) | `--dur-cascade` 360 ms |
| High dot blink | list, open High-priority rows | opacity blink to `--blink-dim` plus a ring rippling to `--ripple-scale`, for `--dur-blink-active` (10 s) after the window opens or regains focus, then glow only | `--dur-blink` 1.6 s |
| Today is clear | list, completing the last open item due by the end of today (overdue counts) | `--confetti-count` (12) dots burst from the checkbox, drift down and fade; the layer leaves the DOM afterwards | `--dur-confetti` 700 ms, `--ease-burst`, `--confetti-*` |

## Capture box (Spotlight)
```
┌────────────────────────────────────────────────────────────┐
│  ⌕  remind me tomorrow 5pm check deploy #backend      [🎤] │  ← mono 20px input; right action slot
├────────────────────────────────────────────────────────────┤
│  (bell) Reminder · Thu 26 Nov, 17:00   #backend             │  ← preview row, role="status"
│         alerts 1h · 10m · at time                           │
└────────────────────────────────────────────────────────────┘
   ↵ save    Tab time    Esc close                ← 12px hint row, mono keycaps
```
- 880 px wide (was 640, widened for long tasks). The input is a one-task textarea that wraps and grows up to 5 lines, then scrolls (kept at the newest words while dictating). Height grows with the input and the preview (no jump: preview row reserves 1 line min). Glass surface + shadow, radius 14.
- Leading icon: `search` muted → swaps to `bell` (`--time`) when a time is detected, `check-square` when it's a to-do.
- Preview pieces are chips: time chip `--time` tinted, tag chips hashed, warnings amber text with `triangle-alert`.
- **Right action slot (48×48 hit area)** is reserved in Phase 1 and holds the mic button in the voice phase. Phase 1 renders nothing there.
- Save feedback: input flashes an `--accent` underline for 120 ms, then the window hides.
- Errors are shown inline under the input in `--danger`, never as alerts.
- **Several tasks by typing:** Shift+Enter moves the line into the review list (the one dictation fills) and keeps the box open; Enter saves the list and the input together. A paste of several lines stages every line but the last, dropping list markers (`-`, `*`, `1.`, `[ ]`). The hint row shows `Shift+↵ add another`. Not in reply mode. Enter on more than one task keeps the box open with "Saved N tasks · Undo" for 5 s. **Ctrl+Enter** saves, hides and opens the list on the last saved task.
- **Priority chips (Phase 1.6):** a row of `High` `Med` `Low` chips under the input (`--prio-chip-height` 24 px, an 8 px `--prio-*` dot plus the word, so it never relies on colour alone). Chips are buttons with `aria-pressed` and `aria-keyshortcuts`, and come after the input and the time picker in Tab order. `Alt+1/2/3` set the priority and `Alt+0` clears it. A chip edits the typed token (`!high` / `!med` / `!low`) in the input, which stays the single source of truth; the active chip follows the parse. The hint row adds `Alt+1–3 priority` and `Alt+0 clear`.
- **Live reminder indicator (Phase 1.6):** when the preview has a due time, the lead icon becomes a `--remind` bell with a spring pop (`--dur-pop` 280 ms on `--ease-spring-pop`, `scale(--pop-scale → 1)` + opacity) and then rings once (see **Motion**; neither under reduced motion), and a `chip-remind` badge "Reminder · Thu 26 Nov, 17:00" (`--remind-text` on `--remind-tint`) leads the preview row. Removing the time words fades both out (`--dur-pop-exit`, 180 ms). `role="status"` announces "Reminder detected for …" and "Reminder removed". The mic keeps the right action slot.

### Listening state (Phase 3: multi-task dictation)
```
┌────────────────────────────────────────────────────────────┐
│  1  ☐  refactor auth                 To-do · #backend    × │  ← review rows (hands-free spec §5)
│  2  🔔 check deploy        Reminder · Thu 26 Nov 17:00   × │
├────────────────────────────────────────────────────────────┤
│  🎙 call Sam about the invoice tomorrow at 10 ···      [■]  │  ← input stays visible and editable; ··· while a piece is transcribed
│     Reminder · Fri 27 Nov 10:00                            │  ← live preview of the current task
└────────────────────────────────────────────────────────────┘
   ● Listening… ▁▃▅▇▅▃▁ 0:42   "new task" next   "save all" done   Esc stop
```
(The bracketed glyphs and the bell, check-square and mic are Lucide icons in the real UI.)
- Every dictation (mic button, `Ctrl+M`) is a session that can hold several tasks: the audio is cut at pauses and each piece is transcribed while recording goes on. Spoken phrases drive the review list: "new task" moves the input into a new row, "scratch that" clears the input (or drops the last row), "save all" saves everything with an Undo note, "cancel" discards with an Undo note.
- **The input stays visible** while listening: it shows the current task as it grows, with the dictation fade-in for each piece, and the user can still type in it. The preview row under it previews the current task; while the input is empty it shows "Speak naturally — "remind me tomorrow at 5 pm to call Sam"" instead. The leading icon is a `mic` in `--danger`.
- While a piece is being transcribed, the 3-dot shimmer (`cap-dots`, `--fg-muted`) sits at the end of the input.
- **The listening indicators replace the hint row**: an 8 px `--danger` pulse dot (`--listen-dot`, opacity pulse over `--dur-pulse`, static under reduced motion), "Listening…" in `--danger-text`, the waveform (24 bars of 3px with 2px gap, `--wave-height` 16 px, canvas ≤ 30 fps, `--danger` at 80%) and the timer in mono `--fg-muted`. Then the hints `"new task" next`, `"save all" done`, `↵ save N` (only when Enter would save more than one task: rows plus a non-empty input), `Esc stop`. In reply mode dictation is one line of text, so the hints read `auto-stops after a pause`, `Esc stop`.
- The mic button (`mic` icon, `aria-label="Start dictation"`, `aria-pressed`) stays a `square` stop button in `--danger` for the whole session, with a pulsing ring: 1.4 s loop, `scale 1→1.35`, `opacity .5→0`, `--danger`. Under reduced motion it's a static ring.
- The session ends 2 s after the last speech (8 s after a "new task", so the next task can start), on `Ctrl+M` or the stop button, on Enter (which then saves), or after 5 minutes ("Stopped after 5 minutes", the tasks stay). With nothing said for 8 s: "Didn't catch that. Try again closer to the mic." After it stops, the label reads "Transcribing…" (the input keeps its shimmer) until the last pieces land; the pulse dot and waveform hide.
- **Esc while listening** stops listening and keeps everything; only audio not yet cut into a piece is dropped, and pending pieces still land. **Esc while transcribing** (a second Esc) gives up on the pending pieces: what already landed stays, and the error row says "Couldn't transcribe the last bit: cancelled". Window blur releases the mic the same way as Esc while listening; pending pieces land in the draft, and a blur before the mic opens stops the start.
- A piece that fails shows "Couldn't transcribe the last bit: …" in the error row and the session goes on. A piece with no answer after 30 s is cancelled and fails the same way ("… timed out"), so a stuck engine never holds the box.
- One task said and a pause gives the Phase 1.5 result: the text in the input, the preview, "Ready to save". **Enter saves**: dictation never auto-saves, except by the spoken "save all".
- `role="status"` announces "Listening", "Task 2 added", "Removed", "Stopped listening", "Ready to save".

### Reply mode (Replies owed)
- The reply hotkey (or `--reply`) opens the same box with `data-mode="reply"`: the line is pre-filled with the message in double quotes (`Reply to Priya: "can you check the deploy before 5?"`), so its times, `#tags` and `!priority` stay literal text and the saved title drops the quote marks; a `"` inside the message becomes `”`. The preview row starts with a `Reply owed` chip, then `for` and a person chip, then `from Teams` and the nudge plan in mono (`nudge in 2h, then 9:00`; with a due time, `alerts before 17:00, then daily 9:00`). The leading icon is the reply arrow (it swaps in with the bell's pop); the nudge summary stands in for the reminder bell.
- The person chip is a button (`Alt+P`): it swaps for an inline input `--person-input-width` wide with the placeholder "Someone"; Enter or blur commits, Esc puts the chip back. Preview refreshes never take focus from the input. Nobody is shown as "Someone".
- **Quote row.** When a quote came with the hotkey, it shows on its own line under the input (`.cap-quote`, a `role="group"` labelled "Quote saved with the reply"): the Lucide `text-quote` icon, the quote on one line in `--fg-muted` small text (ellipsis when long), drawn with the description's block-quote bar (`--md-quote-bar` in `--border`), and an `icon-btn` × labelled **Remove quote** (`Alt+Q`, also reachable with Tab). Removing it hides the row, announces "Quote removed" and puts focus back on the line; only a quote still shown is saved as the description. A quote taken from the clipboard (nothing was selected) also leaves as soon as the line no longer holds its first 20 characters. No new tokens.
- The hint row changes to `↵ save`, `Alt+P person`, `Alt+Q remove quote` (only while there is a quote), `Tab time`, `Esc cancel`. Priority chips, tokens and `Tab` time work as in normal capture.
- On macOS without the Accessibility permission, a one-line note under the input says to allow Awesome Reminder in System Settings › Privacy & Security › Accessibility and that the clipboard is used meanwhile.

## List window (tray)
```
┌ Awesome Reminder ─────────────────────────────── [ ⌕ Search ] [⚙] ┐
│ TODAY / UPCOMING                                                    │
│  ● 09:30  overdue · standup notes                 #team    ⋯        │  ← overdue in --danger
│  ○ 17:00  check deploy                            #backend ⋯        │
│ #INBOX (2)                                                          │
│  ☐ read RFC 9110                                           ⋯        │
│ #BACKEND (3)                                                        │
│  ☐ fix flaky test                                          ⋯        │
│ ▸ DONE (12)                                                         │
└─────────────────────────────────────────────────────────────────────┘
```
- Single column, max content width `clamp(760px, 72vw, 1320px)` (wider when the window is maximised), centered; rows 40 px; the full row is the click target; checkbox 20 px inside a 40 px hit area.
- Row hover shows `--muted` background and reveals the `⋯` menu (snooze 10m / 1h / tomorrow, stop repeating, delete). The menu is also reachable by keyboard (`.` or context-menu key).
- Times in mono `--time`; overdue rows prefix "overdue ·" in `--danger` (not color alone).
- Keys: `/` focus search, `↑/↓` move, `Space` toggle done, `Enter` open the details panel (title focused), `F2` inline edit, `s` snooze menu, `Del` delete, `Esc` close the panel / clear search / close. A click on the row opens the panel once the double-click time has passed; a double-click on the text edits inline.
- Priority (Phase 1.6): an 8 px `--prio-*` dot before the text with an `aria-label` ("High priority"). Tag sections sort High → Medium → Low → none, keeping creation order within each; Today/Upcoming stays in time order.
- Done draws the check and a strike-through and fades the row (180 ms + 60 ms stagger), then the row moves to Done while the rows below glide up (see **Motion**). Delete shows a bottom toast "Deleted · Undo" for 5 s (`role="status"`) with a thin bar running down over the undo window.
- **Waiting on you** is the first section when a reply is open, titled `WAITING ON YOU (n)`. Its rows sit under one subheading per person (oldest group first, "Someone" last). Each reply row carries, in mono at the end of the row, the source and its age: `Teams · 2 h` in `--fg-muted` (source truncated at `--reply-source-max`), with the age in `--time-text` once the reply is older than 24 hours (the words carry it too: "yesterday", "3 days"; the title says "Waiting since ..."). The checkbox's label is "Mark replied". The `⋯` menu adds **No reply needed** and snoozes work without a due time. A closed-as-dropped reply shows "no reply needed" in Done. No new colours: these reuse existing pairs, with contrast figures in `tokens.css`. Open replies are not repeated under tags or Today/Upcoming.
- Empty state: a centered `inbox` icon, "Nothing here. Press Ctrl+Shift+Space to capture." with the real hotkey shown as keycaps.

### Planning into free time (My day)
- On working days the rest of the day shows as free gaps even with no meetings. Gaps start at now rounded up to 15 min; past gaps are dimmed and have no Plan button.
- Each open gap reads `Free 11:00–12:30` with a ghost **Plan** button (visible on hover or focus). Plan opens a popover: a "Search tasks" box and up to 5 suggestions (overdue, due later today without a slot, prioritised todos, other todos), up to 8 rows when searching. Enter or a click places the task at the gap's start; Esc closes.
- Drag a Due row onto a gap (gaps over an hour take the 15-minute mark under the pointer). `P` plans the selected task into the next gap; with none left the toast says "No free time left today". The toast reads `Planned 11:00 · Undo`. A task due later on another day isn't moved: "Due Fri 17:00 — kept".
- Planned tasks draw as 30-minute blocks: check icon, `--fg` on `--surface-2`, no accent. They share lanes side by side with meetings they overlap. Done ones are struck through; click or Enter opens the item.
```
10:00 ┃ ▌Standup                       │
11:00 ┃  Free 11:00–12:30   [Plan]     │
11:00 ┃ ☐ Send Acme the revised SOW    │
11:30 ┃  Free 11:30–12:30              │
```

## Notes view (Quick notes)
```
┌ [⌕ Search /]  [ List | My day | Notes ]                      [⚙] ┐
│                                                   [+ New note]   │
│ #INBOX (1)                                                       │
│  ▤ wifi password office        guest network · ask IT   [⧉] ⋯    │
│ #PMX (3)                                                         │
│  ▤ restart queue worker        sudo systemctl restart …  [⧉] ⋯   │
│  ▤ prod db read replica        psql -h replica-1.pmx …   [⧉] ⋯   │
│  ▤ release checklist           1. bump version 2. tag…   [⧉] ⋯   │
└──────────────────────────────────────────────────────────────────┘
```
- The header switch is `List | My day | Notes`; Notes has the `notebook-pen` icon, `title="Notes (Ctrl+E)"` and `aria-keyshortcuts="Control+E"`. Ctrl+E toggles Notes and List. The view remembers nothing across launches.
- Same layout as the List: a section per project (`#PMX (4)`, `#inbox` first, then A to Z), 40 px rows, notes A to Z within a section, a note under every tag it carries. A note row has no checkbox: a 20 px `file-text` icon in `--fg-muted`, the title, then a one-line excerpt of the body's first non-empty line in `--fg-muted` (Markdown stripped, code in mono, ellipsis).
- **Copy** at the right of the row, revealed on hover and focus like `⋯` and always visible on the selected row. It copies the first fenced code block, else the whole body, else the title, and shows the "Copied" toast for 1.5 s (no Undo). The `⋯` menu holds Copy, Open and Delete.
- Keys: `↑/↓` move, `Enter` opens the panel, `c` copy, `F2` rename inline, `Del` delete (Undo toast), `/` search, `n` new note (only when nothing is being typed).
- **+ New note** is a ghost button, right-aligned above the sections. It creates "Untitled note", tagged with the project when the search is exactly one `#tag`, and opens it in the panel with the title selected.
- Empty state: a centered `file-text` icon, "No notes yet. Type `note:` in the capture box, or press N." with the real capture hotkey as keycaps.
- Search: in the Notes view it filters on title, body and `#tags`. In the List view an active search adds a final `NOTES (n)` section of the same note rows; with no search the List shows no notes, and My day never does.
- Capture box: a `note:` line shows a small `Note` chip in place of the due time and kind (no time or priority is parsed). Entering note mode reads the clipboard once; when it holds text under 20 000 characters, a body preview of its first 3 lines in mono `--fg-muted` shows under the input with "Clipboard → body · Alt+V to drop". Alt+V toggles it.
- Note panel: the same drawer, with Priority, Due, Repeat, Mark done and Snooze hidden. The body opens in Preview when it has content and in Edit when it is empty. Every code block in Preview has a ghost icon button at its top-right (`aria-label="Copy code"`) that copies that block and swaps to a check briefly; task descriptions get it too.

## Details panel (Phase 1.6)
```
┌ list ──────────────────────────┬─ panel ──────────────────────────── ✕ ┐
│ ☐ fix flaky test    #backend   │ [fix flaky test..................]      │  ← title, 16 px
│▶☐ check deploy 17:00  ● High   │ Priority  (High)(Med)(Low)(None)        │
│ ☐ read RFC                     │ Due       Thu 26 Nov, 17:00   Repeat ▾  │
│                                │ Tags      #backend #ops  [+ tag]        │
│                                │ [B][I][H][•][☑][</>][🔗][🖼]  Edit|Preview │
│                                │ ┌──────────────────────────────────┐    │
│                                │ │ Markdown textarea / preview       │    │
│                                │ └──────────────────────────────────┘    │
│                                │ created 25 Nov · Saved ✓                │
│                                │ [✓ Mark done] [Snooze ▾]      [Delete]  │
└────────────────────────────────┴─────────────────────────────────────────┘
```
(The bracketed glyphs are Lucide icons in the real UI.)
- An in-page drawer in the list window, never a new window. Width `--panel-width` (50% of the window, min 420 px). A window narrower than 1100 px widens to 1100 px (capped to the screen) while it is open and restores on close. It springs in from the right over `--dur-panel` (280 ms, transform only), with the clicked row's title growing into the panel title where View Transitions exist; no slide or morph under reduced motion. The panel module and `marked` / `dompurify` load on first open.
- Field labels are `--panel-label` (10ch) wide, on `--surface` / `--bg` with the existing colour tokens. Errors show inline per field in `--danger-text`. Repeat is disabled, with the note "Set a due time first", until a due time exists.
- No Save button. The footer status reads "Saving…", "✓ Saved" or "Couldn't save · Retry". Edits made elsewhere refresh the panel except for the field being edited.
- Description toolbar: Bold, Italic, Heading, Bulleted list, Checklist, Code, Link, Image, then an Edit | Preview toggle. The toolbar is one tab stop with arrow keys between buttons. Each tooltip shows the shortcut and the Markdown it inserts. Preview typography uses `--md-h1` 18 px and `--md-h2` 16 px, a `--md-quote-bar` (3 px) quote bar, and code on `--muted`. Images are at most `--md-image-max` (320 px) tall and open a lightbox on `--lightbox-backdrop` (Esc closes it, and focus returns to the preview).
- Footer actions: Mark done (primary; once done it becomes a ghost Reopen), Snooze menu (ghost, reminders only), and Delete (ghost in `--danger-text`, right-aligned; it closes the panel and shows the list's Undo toast).

## Pending-count badge (Phase 1.6)
- A red disc (`#DC2626`, the light-theme `--danger`; white text is 4.8:1) with the count in white Go Bold, centred by its ink bounds. It shows `1`–`9`, then `9+`, and nothing at 0. It is drawn in Go (`internal/badge`), not CSS, because it ends up in OS icons.
- **Tray:** composited over the bottom-right quarter of each tray icon, with the glyph cleared under the disc. In the macOS template icon the number is cut out of the disc, because template images keep only alpha. The tooltip reads "Awesome Reminder — N pending" plus any hotkey error.
- **Windows taskbar:** the overlay icon (`ITaskbarList3::SetOverlayIcon`, 16 px, or 32 px at 150% DPI and above) on the one button owned by a native window. Its accessible text is "N pending". **macOS:** the Dock badge label. **Linux:** tray only.
- Settings › "Show pending count" (switch, default on) turns all of them off.

## Alert popup
```
┌──────────────────────────────────────────┐
│ (bell) in 10 min · 17:00            ✕    │
│ check deploy                              │
│ #backend                                  │
│ [ ✓ Done ]  [ Snooze ▾ ]  [ Open ]        │
└──────────────────────────────────────────┘
```
- 380 px, glass surface, bottom-right with 16 px inset. Slides up 8 px + fades in on a spring (260 ms; several cards cascade 40 ms apart). Multiple alerts stack as cards inside the one window (max 3 visible, then "+N more").
- **Light-red reminder cards** (catch the eye; the list window and capture box stay neutral). Every card has an opaque `--remind-tint` fill, a 4 px `--remind` left edge bar (`--remind-bar`), a `--remind` Lucide `bell` at the start of the time line, and the time line ("in 10 min · 17:00", "now · 17:00", "snoozed · was due …") in `--remind-text`, mono 12px medium.
- Missed and overdue cards ("missed · was due 14:00", "overdue 5m · 14:00") read more urgent: `--remind-tint-strong` fill and a 6 px bar (`--remind-bar-strong`). The words carry the state too, never color alone.
- Entrance: besides the spring slide/fade, the edge bar glows once (`--remind-glow`, opacity 0 → 1 → 0 over 600 ms on a `::after` layer). None under `prefers-reduced-motion`. Only opacity/transform animate; the bar and glow are absolutely positioned, so nothing shifts.
- Contrast on the tint (dark / light, base / strong tint): `--fg` 15.8 / 14.6 and 16.3 / 14.6; `--fg-muted` (repeats, "Snooze for", ghost-button hover is `--muted`) 6.4 / 6.0 and 6.9 / 6.2; `--danger-text` (inline error) 6.0 / 5.5 and 5.9 / 5.3. Tag chips keep their own opaque background, so their ratios are unchanged.
- Done is the primary button (`--accent-fill`, green: actions stay distinct from the alert red); Snooze and Open are ghost buttons (border `--remind-border` on the tint). Buttons are 32 px tall with a 40 px hit area. Never steal focus.
- **Shipped deviation:** Snooze does not open a dropdown. The Snooze button toggles an inline row ("Snooze for" + preset buttons) inside the same card, so the small alert window never needs a popup layer of its own and the choices stay keyboard reachable (`aria-expanded` / `aria-controls`).

### Reply nudge and end-of-day wrap cards
- Same card, same `--remind` tint and bar, but the lead icon is the reply icon, not the bell. A **nudge** reads `waiting 2 h · Priya` on the time line (recomputed every tick), the reply text as the body, and **Replied** (primary), **Snooze** and **Open**; Snooze works for a reply with no due time. A snoozed reply comes back as this same nudge card (never "snoozed · was due …"), with or without a due time.
- The **wrap** replaces the old sweep: one card for the day, not tied to an item, at the same time. The title is "Wrap up the day", the time line reads `end of day`, and the body lines are `Done today: N`, up to 5 leftover tasks (each opens the item), `+N more`, `Still waiting on you: Priya, Sam`, and the tomorrow line (`Tomorrow starts 09:30 with Standup`, `Tomorrow: 3 tasks due`, or the weekday name when the next working day isn't tomorrow). Buttons: **Move to tomorrow** (primary, only with leftovers), **Open My day**, **Open list**. After a move the card reads "Moved 4 to tomorrow" with **Undo** and dismisses itself after 6 s. A clean day shows no card. A newer wrap replaces an older one; no Snooze row.

### Meeting prep
The meeting heads-up card (kind `heads-up`) carries a prep block under the subject when Go sends one (`AlertCard.prep`; absent when there are no people, agenda or open rows, so a solo block or a bare invite keeps the plain card). Spec: [meeting prep](2026-12-03-meeting-prep-design.md).
```
┌ ● in 5 min · 14:00                                   ✕ ┐
│ Quarterly review – Acme                                │
│ With Priya, Sam, Ana +2                                │
│ Review Q3 numbers; agree the January rollout plan      │
│ OPEN WITH THEM                                         │
│  ✋ Promised Priya: send the revised SOW                │
│  ⌛ Waiting on Sam: confirm the go-live date            │
│ [Join]  [Open in Outlook]                   [Snooze ▾] │
└────────────────────────────────────────────────────────┘
```
- Still a light-red reminder card: same tint, bar and buttons. The block (`.alert-prep`) sits right after the subject (`.alert-text`), 4 px (`--space-1`) between its lines; each part shows only when it has content.
- **People** (`.alert-prep-people`): "With" and up to 4 first names, then "+N" for the rest. **Agenda** (`ul.alert-prep-agenda`): up to 3 lines of the invite's own text. Both `--fg-muted`, `--text-small` / `--line-small` (contrast on the tint as above: 6.4 / 6.0).
- **"Open with them"** (`.alert-prep-label`): the small section label, as `.sec-head` (`--fg-muted`, 12 px semibold, `--tracking-header`, uppercase). Under it up to 4 rows.
- **Rows** (`button.alert-prep-row`, in a `role="group"` labelled by the label): a 14 px (`--icon-size-inline`) Lucide icon in `--fg-muted` by kind, then the text in `--fg`, 12 px. Icons: promise `hand`, reply `reply`, waiting `hourglass`, task `square-check`. 32 px tall (`--control-height`); the icon lines up with the text above and the hover fill (`--muted`, as ghost buttons on the tint) bleeds 8 px out to each side. The focus ring is the usual `--ring`, drawn inside the row. `title` is the full text and the label reads "Open: <text>".
- Clicking a row (or Enter / Space on it) opens the list window with that item in the details panel (`api.openList(id)`) and dismisses the card, like a reminder's **Open**.
- **Clipping:** every prep line is one line ending in an ellipsis (`white-space: nowrap; text-overflow: ellipsis`); the card never wraps them. A full card is about 350 px tall; the alert window's height follows its content up to 560 px, then scrolls.
- **Shipped deviation:** the sketch's `[Snooze ▾]` is not on the heads-up card; it keeps its Join and Open in Outlook only (the ✕ dismisses it), as before.

## Settings
- A single scrolling form, 520 px, with labeled fields (labels above, helper text below in `--fg-muted`, errors inline in `--danger`).
- Hotkey recorder: a pill showing keycaps; click → "Press keys…" → captures the combo; shows the registration error inline.
- Lead-time chips with ✕ and an "+ add" input accepting `30m`, `2h`, `1d`.
- Save button at the bottom-right (accent); unsaved changes enable it.
- **Replies group** (a `fieldset` titled "Replies", after the capture hotkey): the reply hotkey recorder (same pill as the capture hotkey, with its own inline error; the same key as the capture hotkey is refused), **Working days** as seven day chips, **End of day** as a time field, and an **End-of-day wrap** switch.
- "Show pending count" switch (Phase 1.6) after "Start at login"; its help text names the tray icon plus the taskbar (Windows) or the Dock (macOS).
- **Voice section** (Phase 3, `voice-settings.ts`, a `settings-sync`-style section after Sync; outside the form and its Save button, so it never dirties the form; says "Voice settings apply right away."): a **Listen for "Hey Awesome"** switch with the privacy help text (mic stays on, audio never stored or sent, about 70 MB), then a **Play a sound when it hears you** switch (disabled while the wake word is off), then a status line (`Listening for "Hey Awesome"`, `Starting…`, or the error in `--danger` with **Try again**). Turning the wake switch on with the files absent opens an inline consent box (the capture box's download panel look: `cap-voice-*` and `cap-progress` classes) with the total download (wake files plus dictation files when those are absent too), **Download** (primary, focused) and **Not now**; during the download the box shows a `role="progressbar"` bar with sizes and **Cancel** (dictation first, then the wake word). When dictation is unsupported the wake switch is disabled and the hint shows under it.

## Sync status (Phase 2)
Only exists once the user has connected an Atlas cluster; with no connection string nothing below is drawn. Wording is in `internal/app/synctext.go` (tray) and `frontend/src/sync-status.ts` (pill); the two share one vocabulary.

- **Pill** (list header, before the settings button, `--sync-pill-height` 24 px, radius pill): a 14 px Lucide icon and text, in the tone's `--sync-*` colors. States: `Syncing…` (`refresh-cw`, turning once per `--dur-sync-spin`, neutral), `All synced · just now` / `All synced · 2 min ago` (`cloud-check`, ok), `Synced · N waiting` (`cloud`, neutral), `Offline` / `Offline · N changes waiting` (`cloud-off`, muted), `Sync error` (`cloud-exclamation-point`, danger; the installed Lucide has no `cloud-alert`). Relative times re-render every 30 s: "just now", "N min ago", "N h ago", then "on 26 Nov". When the last waiting change reaches Atlas the pill glows once (`--sync-glow`, `--dur-sync-glow`); no glow under `prefers-reduced-motion`.
- **Popover** (click the pill; `aria-expanded` / `aria-controls`): state line, "Last synced 14:32 (2 min ago)", "N changes waiting", the error text, warnings (clock off, scope too broad), "Cluster <host>" (never credentials), **Sync now** and **Sync settings**. Opening focuses Sync now; Esc closes and returns focus to the pill; a click or focus outside closes it. Sync now is `aria-disabled` while syncing so it keeps focus. A `role="status"` line announces state changes.
- **Row marker:** a 14 px `cloud-off` icon after the row text in `--fg-muted` with `aria-label` and `title` "Not synced yet", shown on rows whose changes have not reached Atlas. Once synced it fades out over `--dur-marker-fade`; the slot stays reserved while sync is on, so nothing shifts.
- **Settings section** "Sync across machines": a password-type field for the connection string with a show/hide eye, **Connect**; once connected, the same status line as the pill, cluster host, where the string is stored, "Images in Atlas: N MB of 512 MB", warnings, **Sync now** and **Disconnect** (with an inline confirm). It sits outside the Save flow: its buttons act at once.
- **Tray dot:** drawn over the top-right quarter of the tray icon (diameter 40% of the icon, the glyph cleared 1 px around it). Synced is a solid green dot, syncing alternates a green ring and a solid green dot, offline is a grey ring, error is a red dot, off draws nothing. The tooltip appends `Synced · 2 min ago`, `Syncing…`, `Offline · N changes waiting` (`1 change waiting`; just `Offline` at 0) or `Sync error` (the reason shows in the pill and Settings; the tooltip is capped at the 127 characters Windows allows, ending in an ellipsis).
- **Shipped deviation (macOS template icon):** the macOS tray icon is a template image, which the system draws from alpha alone and tints itself, so colour cannot carry the state. There the dot is black and the state is its shape: synced is a filled dot, offline a ring, error a filled dot with a knocked-out bar, and syncing alternates ring and filled. Windows and Linux use the colours above. State is therefore never colour alone on any OS.
- Contrast: popover text on `--surface`, `--fg-muted` 6.11 / 7.58 (dark / light), `--danger-text` 5.66 / 6.47, `--time-text` 7.30 / 7.09; the row marker on `--bg` 6.96 / 7.24.

## Pre-delivery checklist (every UI task)
- [ ] No emoji icons; all icon buttons have `aria-label`
- [ ] Visible focus ring on every interactive element; full keyboard path works
- [ ] Text contrast ≥ 4.5:1 in dark **and** light (check tag chips)
- [ ] `prefers-reduced-motion` disables pulses/slides, and any new WAAPI effect goes through `motion.ts` (a no-op under it)
- [ ] Only opacity/transform animated; no layout shift when the preview or toast appears
- [ ] Raw hex/px only in `tokens.css`; components use variables
- [ ] Fonts load from the bundle (works offline)
