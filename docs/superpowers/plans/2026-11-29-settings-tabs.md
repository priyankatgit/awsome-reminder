# Settings Tabs Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Turn Settings into a seven-tab left rail that saves every change as it is made.

**Architecture:** A small `settings-tabs.ts` builds an accessible vertical tablist over existing panels and remembers the last tab. `settings.ts` keeps its draft, validation and save path, minus the Save button. A debounced `scheduleSave()` runs when a field settles: `change` events bubbling to the root, plus explicit calls for chips, lead times, hotkey recorders and push buttons.

**Tech Stack:** Vanilla TypeScript, vitest with jsdom, CSS tokens from `tokens.css`.

**Spec:** `docs/superpowers/specs/2026-11-29-settings-tabs-design.md`

## Global Constraints
- Seven tabs, in this order: General `settings`, Reminders `alarm-clock`, Replies & email `reply`, Voice `mic`, Phone push `smartphone`, Sync `cloud`, Data folder `folder`.
- Tab contents:
  - **General:** capture hotkey, start at login, show pending count, the appearance section, Markdown export.
  - **Reminders:** alerts before the due time, default time, "next week" means, working days, end of day.
  - **Replies & email:** reply hotkey, end-of-day sweep, and an empty `<section id="email-section">`.
  - **Voice, Phone push, Sync, Data folder:** their existing sections.
- Each panel header is an `h2` plus one explanation line.
- Saves are debounced by 400 ms and go through the existing `api.saveSettings` path. An invalid field shows its error and nothing is saved.
- The last tab is kept in `localStorage` under `settings.tab`, with every read and write in try/catch; the fallback is `general`.
- Below 640 px the rail becomes an icon row.
- Tokens only, and `prefers-reduced-motion` is respected. The CSS is one block appended at the end of `style.css`.

## Review Focus
- **Typing in a text field** (the export path, the push server or topic) must not save on every keystroke. It saves on blur or Enter.
- **A change made while a save is in flight** must be saved afterwards, not lost.
- **Escape with an unsaved, valid change** saves first, then closes. With an invalid change it stays open and shows the error.
- **Storage that throws** (a private window or blocked storage) still opens on General.
- **Hidden panels' fields** must not be focus targets, so the tab order never walks into a hidden panel.

---

### Task 1: `settings-tabs.ts` (the rail)

**Files:** Create `frontend/src/settings-tabs.ts` and `frontend/src/settings-tabs.test.ts`.

**Interfaces:**
- Produces: `export interface TabDef { id: string; label: string; icon: string; blurb: string }`
- Produces: `export const SETTINGS_TABS: TabDef[]` (the seven entries; the `icon` values come from `icons.ts`, with new ones added there if missing)
- Produces: `export function mountTabs(rail: HTMLElement, panels: Record<string, HTMLElement>, tabs?: TabDef[]): { select(id: string): void; current(): string }`

- [ ] Write the tests:
  - `renders seven role=tab buttons in order with aria-controls to panels`
  - `click selects: aria-selected, only the chosen panel visible, others hidden`
  - `ArrowDown/ArrowUp/Home/End move focus and select, wrapping`
  - `remembers the tab in localStorage settings.tab and restores it on mount`
  - `falls back to general when localStorage throws or holds an unknown id`
- [ ] Run `npx vitest run src/settings-tabs.test.ts`. Expect FAIL.
- [ ] Implement the rail: roving `tabindex` (0 on the selected tab, -1 on the others), and panels hidden with the `hidden` attribute.
- [ ] Run the tests again. Expect PASS.
- [ ] Commit: `feat(settings): tab rail helper`.

### Task 2: Restructure `settings.ts` into panels, with auto-save

**Files:** Modify `frontend/src/settings.ts` (the TEMPLATE, the save flow and the mount) and `frontend/src/settings.test.ts`.

**Interfaces:**
- Consumes: `mountTabs` and `SETTINGS_TABS` from Task 1.

- [ ] Adapt or add these tests in `settings.test.ts` (fake timers for the 400 ms):
  - `a switch change saves once after 400 ms`
  - `typing in export path does not save until change (blur)`
  - `two quick changes save once`
  - `a change during an in-flight save is saved after it`
  - `an invalid time shows its error and does not save`
  - `Escape saves a pending valid change then closes`
  - `Escape with an invalid change stays open with the error`
  - `the Save button is gone; Ctrl+S saves now`
  - `email-section exists in the replies panel`

  Rewrite the existing `requestSubmit` tests to make a change and advance the timers.
- [ ] Run `npx vitest run src/settings.test.ts`. Expect FAIL.
- [ ] Implement:
  - **Template:** the TEMPLATE becomes a `.settings-tabs` layout, holding `nav#settings-rail` and `main#settings-scroll` with seven `section.settings-panel[role=tabpanel]#panel-<id>`. `#settings-form` becomes a `div`, and the fields move into their panels per the Global Constraints. The footer keeps `#form-error` and `#settings-status` and drops `#settings-save`.
  - **The submit handler** becomes `async function saveNow(): Promise<boolean>`.
  - **`scheduleSave(delay = 400)`:** debounces, and when it fires during a save, sets a `pending` flag that re-runs once the save finishes.
  - **What triggers a save:** a root `change` listener and Enter on text inputs call `scheduleSave()`; so do day-chip toggles, `addLead`, lead removal, `recorder.stop` with a combo, and `pushForm.patch` (except server and topic, which save through `change`). `bind`'s `input` listener only updates the draft.
  - **Escape:** flushes `saveNow()` and closes when it returns true.
- [ ] Run `npx tsc --noEmit -p .` and `npx vitest run`. Expect everything to pass.
- [ ] Commit: `feat(settings): tabs and save-as-you-go`.

### Task 3: Styles and manual check

**Files:** Modify `frontend/src/style.css` (append one block at the end).

- [ ] Add rules for:
  - `.settings-tabs`: a grid with a 200 px rail and a panel;
  - `.settings-rail [role=tab]`: tokens for the rest, hover, selected and focus-visible states;
  - `.settings-panel-head` and `.settings-panel-blurb`;
  - the `@media (max-width: 640px)` icon row.

  Use only `var(--…)` tokens.
- [ ] Build with `wails3 build`, then check each tab maximised and at 900 px from a temp copy. Never run the exe from the repo path.
- [ ] Commit: `style(settings): tab rail`.
