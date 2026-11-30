# Settings in tabs — Design (short)

**Why.** The user's words: "Now its time to design setting screen tab wise related to each feature." Settings is one long page: a form with a Save button, followed by five sections that save at once (Appearance, Sync, Phone push, Voice, Data folder). The client email feature (`2026-11-29-client-email-watch-design.md`) adds a large section of its own. The user wants each feature's settings in its own tab, every setting with an explanation.

**Approved with the user (29 Nov 2026):** the seven tabs below in a left rail, with every change saved as soon as it is made.

## Approaches
- **Left rail of tabs (chosen).** Seven tabs fit on the user's wide screen with room for their names, and ↑/↓ moves between them.
- **Top tabs.** Seven labels crowd a single row; scrolling or wrapping tabs are worse.
- **One page with a jump list.** This keeps today's long scroll, which is what the user asked to leave.

## Tabs (in order)
| Tab | Lucide icon | Holds |
|---|---|---|
| General | `settings` | capture hotkey, start at login, show pending count, theme (today's Appearance section), Markdown export |
| Reminders | `alarm-clock` | default time, "next week" means, alerts before the due time, working days, end of day |
| Replies | `reply` | reply hotkey, end-of-day sweep |
| Email | `mail` | `#email-section`, the client email watch and promises (hidden off Windows). Split out of "Replies & email" on 30 Nov: with the narrow window showing icons only, nobody found the mail switches behind the reply arrow. |
| Voice | `mic` | the voice section as it is (speech model, Words I use, "Hey Awesome") |
| Phone push | `smartphone` | the phone push section |
| Sync | `cloud` | the Atlas sync section |
| Data folder | `folder` | the data folder section |

Working days and end of day move from "Replies" to Reminders, because the email grace period uses them too.

## Behaviour
- **Rail markup.** The rail is `role="tablist"` with `aria-orientation="vertical"`. The buttons are `role="tab"` with `aria-selected` and `aria-controls`; each panel is `role="tabpanel"`.
- **Keyboard.** ↑/↓ and Home/End move focus between tabs and select them. Tab moves into the panel.
- **Panel header.** Each panel opens with its title and a one-line explanation of what the tab is for. Every setting keeps its own help line under it.
- **Last tab remembered.** The app reopens Settings on the last tab used, kept in `localStorage` (a per-device convenience; it falls back to General if storage fails).
- **Auto-save.**
  - **The Save button goes.** A form field saves once it settles: on `change` for selects, switches and time inputs, after recording finishes for the hotkey recorders, and on blur or Enter for text and lead-time inputs. Saves are debounced by 400 ms and run through the existing save path (`api.saveSettings`), which keeps its stale-stamp handling.
  - **Bad values.** Field validation runs first. A bad value shows its error under the field and is not saved; the rest stays saved.
  - **Status.** A small "Saved" or "Saving…" or error status sits in the panel header, announced politely through an `aria-live` region.
  - **Unchanged sections.** The sections that already save at once (sync, push, voice, data folder, appearance) keep their behaviour.
- **Narrow windows.** Below 640 px the rail collapses into a single row of icon tabs above the panel (labels become `aria-label`/`title`).
- **Look.** Tokens only (the black glossy theme), and the design guide's motion rules (`prefers-reduced-motion`). CSS goes in one block at the end of `style.css`, reusing the existing field classes.

## Non-goals
- Changing what any existing setting does, or its validation in Go.
- Search inside Settings.
- Moving settings between "shared" (synced) and "per device".

## Left to the builder
- The exact debounce and error-focus details.
- Whether the rail lives in `settings.ts` or a small `settings-tabs.ts` helper (preferred, so it can be tested on its own).

## Verification
- **vitest:**
  - tab switching by mouse and keyboard;
  - the last tab remembered, including when storage throws;
  - each field auto-saves once, with debounce;
  - a bad value is not saved and shows its error;
  - every existing settings test still passes after being adapted to auto-save.
- **Manual:** each tab in the built app, maximised and at 900 px.
