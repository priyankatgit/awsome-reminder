// Settings › "Email": "Client emails I haven't answered", the
// client email watch (classic Outlook, internal/app/mail.go). Like the Voice
// and Sync sections it sits outside the form's Save/dirty flow: every
// control saves at once. Windows only; the section hides itself elsewhere.
// The pure helpers are tested; mountEmailSection draws them.
import {
  api,
  errorText,
  events,
  mailStatus,
  on,
  type MailExcluded,
  type MailRule,
  type MailSettings,
  type MailStatus,
} from "./api";
import { el } from "./dom";
import { icons } from "./icons";

const HOUR = 3_600_000_000_000; // a Go time.Duration hour, in nanoseconds
export const GRACE_HOURS = [1, 2, 4, 8];
/** Chase a reply a client owes after this many working days (internal/settings: 1–10). */
const CHASE_DAYS_MIN = 1;
const CHASE_DAYS_MAX = 10;

export const INTRO =
  "While classic Outlook is open, the app checks your Inbox from the last 7 days every 5 minutes for client emails " +
  "you haven't replied to, and lists them under 'Waiting on you'. Replying, deleting, archiving or completing the " +
  "email in Outlook clears it. Your mail stays on this computer.";
export const CATEGORY_HELP =
  "Every email with this category counts as a client email and is waiting on you at once, with no wait, until you reply. " +
  "Set the category by hand or with an Outlook rule, for example 'sender address includes client.com → categorize'.";
export const OUTSIDE_HELP =
  "Catches clients your category rule doesn't cover yet. Automated mail (alerts, reports, newsletters) is filtered " +
  "out by the rules below, which you can change.";
export const PROMISES_HELP =
  "Reads your sent emails from the last 14 days for things you said you'd do ('I'll get back to you by EOD', " +
  "'will send details next week') to a client, and reminds you before they're due. Replying in that email's thread " +
  "clears it; a new email to the person shows on the promise, or clears it when the local AI (Settings › AI) sees it " +
  "delivers what you promised. Your mail stays on this computer.";
export const BLOCKED_TEXT =
  "Outlook blocked access from other programs, so checking stopped until the app restarts. In Outlook: File › " +
  "Options › Trust Center › Trust Center Settings › Programmatic Access.";

/** The rule kinds the user can add (the headers and display-name rules are built-in only). */
export const ADD_KINDS: { kind: string; label: string; placeholder: string }[] = [
  { kind: "sender", label: "Sender address", placeholder: "sales@shopname.com" },
  { kind: "name", label: "Sender name part", placeholder: "noreply" },
  { kind: "domain", label: "Domain", placeholder: "sentry.io" },
  { kind: "subject", label: "Subject words", placeholder: "weekly report" },
];

/** How Settings names a rule; matches Go's mailwatch.RuleLabel. */
export function ruleLabel(r: MailRule): string {
  switch (r.kind) {
    case "sender":
      return `Sender: ${r.value}`;
    case "name":
      return `Sender name part: ${r.value}`;
    case "domain":
      return `Domain: ${r.value}`;
    case "subject":
      return `Subject words: ${r.value}`;
    case "headers":
      return "Automated-mail headers";
    case "display-name":
      return "Display name is the sender's domain";
  }
  return `${r.kind}: ${r.value}`;
}

/** The per-rule key of Go's ruleCounts (settings.MailRule.Key). */
export function ruleKey(r: MailRule): string {
  return `${r.kind}:${r.value}`;
}

const DOMAIN_RE = /^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$/;
const TAG_RE = /^[a-z][a-z0-9_-]*$/;

/** Checks an Add rule entry: the rule, or the error to show. */
export function parseRuleInput(kind: string, raw: string, existing: MailRule[] = []): MailRule | string {
  let value = raw.trim().toLowerCase();
  if (kind === "sender" || kind === "domain") value = value.replace(/^@/, "");
  if (value === "") return "Type what the rule should match";
  if (kind === "sender" && !/^[^@\s]+@[^@\s]+\.[^@\s]+$/.test(value)) return "Type a whole address, e.g. sales@shopname.com";
  if (kind === "domain" && !DOMAIN_RE.test(value)) return "Type a domain, e.g. sentry.io";
  if (value.length > 200) return "That is too long";
  if (existing.some((r) => r.kind === kind && r.value === value)) return "That rule is already in the list";
  return { kind, value, builtIn: false };
}

/** "mycompany.com, Other.test" → ["mycompany.com", "other.test"], or the error to show. */
export function parseDomains(text: string): string[] | string {
  const out: string[] = [];
  for (const part of text.split(/[\s,;]+/)) {
    const d = part.trim().toLowerCase().replace(/^@/, "");
    if (!d) continue;
    if (!DOMAIN_RE.test(d)) return `"${d}" is not a domain, e.g. mycompany.com`;
    if (!out.includes(d)) out.push(d);
  }
  return out;
}

/** A tag typed in the Projects table, or the error to show; "" clears the mapping. */
export function parseTag(raw: string): string | { error: string } {
  const t = raw.trim().toLowerCase().replace(/^#/, "");
  if (t === "" || TAG_RE.test(t)) return t;
  return { error: "Tags start with a letter and use a-z, 0-9, - or _" };
}

/** "just now", "2 min ago", "1 h ago". */
export function agoText(at: Date, now: Date): string {
  const min = Math.floor((now.getTime() - at.getTime()) / 60_000);
  if (min < 1) return "just now";
  if (min < 60) return `${min} min ago`;
  return `${Math.floor(min / 60)} h ago`;
}

export interface StatusLine {
  text: string;
  error: boolean;
}

/** The status line under the title; null when both sources are off. */
export function statusText(s: MailStatus | null, now: Date): StatusLine | null {
  if (!s || s.state === "off" || s.state === "unsupported") return null;
  switch (s.state) {
    case "waiting":
      return { text: "Waiting for Outlook (classic) to open", error: false };
    case "blocked":
      return { text: BLOCKED_TEXT, error: true };
    case "error":
      return { text: s.error || "Couldn't read Outlook", error: true };
  }
  const checked = s.checkedAt && !s.checkedAt.startsWith("0001") ? agoText(new Date(s.checkedAt), now) : "not yet";
  let text = `Watching Outlook · checked ${checked} · ${s.waiting} waiting`;
  if (s.over > 0) text += ` · ${s.over} more not added`;
  return { text, error: false };
}

/** "The last check kept 3 emails out." */
export function excludedSummary(s: MailStatus | null): string {
  const n = Object.values(s?.ruleCounts ?? {}).reduce((a, b) => a + b, 0);
  if (n === 0) return "The last check kept no emails out.";
  return n === 1 ? "The last check kept 1 email out." : `The last check kept ${n} emails out.`;
}

const TEMPLATE = `
<h2 class="sync-title" id="email-title">Client emails I haven't answered</h2>
<p class="field-help" id="email-intro"></p>
<div class="voice-status email-status" id="email-status" role="status" aria-live="polite" hidden>
  <p class="voice-status-text" id="email-status-text"></p>
</div>

<div class="field">
  <div class="field-row field-switch">
    <label class="field-label" for="email-cat-on">Emails with my Outlook category</label>
    <input class="switch" id="email-cat-on" type="checkbox" role="switch" aria-describedby="email-cat-help" />
  </div>
  <p class="field-help" id="email-cat-help"></p>
</div>
<div class="field email-sub-field" id="email-cat-fields">
  <label class="field-label" for="email-category">Category name</label>
  <div class="field-row">
    <input class="input input-path" id="email-category" type="text" spellcheck="false" autocomplete="off" maxlength="64"
           aria-describedby="email-category-error" />
  </div>
  <p class="field-error" id="email-category-error" role="alert" hidden></p>
</div>

<div class="field">
  <div class="field-row field-switch">
    <label class="field-label" for="email-out-on">Anyone outside my company</label>
    <input class="switch" id="email-out-on" type="checkbox" role="switch" aria-describedby="email-out-help" />
  </div>
  <p class="field-help" id="email-out-help"></p>
</div>
<div class="email-sub-field" id="email-out-fields">
  <div class="field">
    <label class="field-label" for="email-domains">My company's domains</label>
    <div class="field-row">
      <input class="input input-path" id="email-domains" type="text" spellcheck="false" autocomplete="off"
             aria-describedby="email-domains-help email-domains-error" />
    </div>
    <p class="field-help" id="email-domains-help"></p>
    <p class="field-error" id="email-domains-error" role="alert" hidden></p>
  </div>

  <div class="field">
    <h3 class="field-label" id="email-rules-title">Exclude rules</h3>
    <p class="field-help">Mail matching any rule is not counted as a client email. Emails with your category always count.</p>
    <ul class="email-list" id="email-rules" aria-labelledby="email-rules-title"></ul>
    <div class="field-row email-add">
      <select class="input input-select" id="email-rule-kind" aria-label="Rule kind"></select>
      <input class="input" id="email-rule-value" type="text" spellcheck="false" autocomplete="off" maxlength="200"
             aria-label="What the rule matches" aria-describedby="email-rule-error" />
      <button class="btn" id="email-rule-add" type="button">Add rule</button>
    </div>
    <p class="field-error" id="email-rule-error" role="alert" hidden></p>
    <div class="field-row">
      <button class="btn btn-ghost" id="email-rules-restore" type="button">Restore defaults</button>
    </div>
  </div>

  <div class="field">
    <h3 class="field-label" id="email-excluded-title">What was excluded</h3>
    <p class="field-help" id="email-excluded-summary"></p>
    <ul class="email-list email-excluded" id="email-excluded" aria-labelledby="email-excluded-title"></ul>
  </div>
</div>

<div class="field">
  <div class="field-row field-switch">
    <label class="field-label" for="email-promises-on">Track my promises in sent email</label>
    <input class="switch" id="email-promises-on" type="checkbox" role="switch" aria-describedby="email-promises-help" />
  </div>
  <p class="field-help" id="email-promises-help"></p>
</div>
<div class="field email-sub-field" id="email-promise-fields">
  <label class="field-label" for="email-promise-days">When no date is said, due after</label>
  <div class="field-row">
    <select class="input input-select" id="email-promise-days" aria-describedby="email-promise-days-help"></select>
  </div>
  <p class="field-help" id="email-promise-days-help">"I'll get back to you" with no date is due at the end of this working day after you sent it.</p>
</div>
<div class="field email-sub-field" id="email-chase-fields">
  <div class="field-row field-switch">
    <label class="field-label" for="email-chase-on">Chase replies clients owe you</label>
    <input class="switch" id="email-chase-on" type="checkbox" role="switch" aria-describedby="email-chase-help" />
  </div>
  <label class="field-label" for="email-chase-days">after</label>
  <div class="field-row">
    <select class="input input-select" id="email-chase-days" aria-describedby="email-chase-help"></select>
  </div>
  <p class="field-help" id="email-chase-help">A question you asked a client in a sent email waits under "Waiting on them" and reminds you once if they haven't replied this many working days later.</p>
</div>

<div class="field">
  <label class="field-label" for="email-grace">Wait before reminding</label>
  <div class="field-row">
    <select class="input input-select" id="email-grace" aria-describedby="email-grace-help"></select>
  </div>
  <p class="field-help" id="email-grace-help">An email from outside your company counts as unanswered this long after it arrives, counting only working hours (your working days and end of day). Emails with your category don't wait.</p>
</div>

<div class="field">
  <h3 class="field-label" id="email-projects-title">Projects</h3>
  <p class="field-help">Replies from a client's domain get this tag. For gmail.com and similar, the tag is for that one address.</p>
  <ul class="email-list" id="email-projects" aria-labelledby="email-projects-title"></ul>
</div>
<p class="field-error" id="email-error" role="alert" hidden></p>`;

/** Mounts the section into host (#email-section in Settings › Email). */
export function mountEmailSection(host: HTMLElement): void {
  host.setAttribute("aria-labelledby", "email-title");
  host.hidden = true; // until Go says this computer can read Outlook
  host.innerHTML = TEMPLATE;
  const $ = <T extends HTMLElement>(id: string) => host.querySelector<T>(`#${id}`)!;
  $("email-intro").textContent = INTRO;
  $("email-cat-help").textContent = CATEGORY_HELP;
  $("email-out-help").textContent = OUTSIDE_HELP;
  $("email-promises-help").textContent = PROMISES_HELP;
  const promisesOn = $<HTMLInputElement>("email-promises-on");
  const promiseFields = $("email-promise-fields");
  const promiseDays = $<HTMLSelectElement>("email-promise-days");
  for (const d of [1, 2, 3]) promiseDays.append(new Option(d === 1 ? "1 working day" : `${d} working days`, String(d)));
  // Chasing replies clients owe rides on promises: it reads the same sent mail.
  const chaseFields = $("email-chase-fields");
  const chaseOn = $<HTMLInputElement>("email-chase-on");
  const chaseDays = $<HTMLSelectElement>("email-chase-days");
  for (let d = CHASE_DAYS_MIN; d <= CHASE_DAYS_MAX; d++) chaseDays.append(new Option(d === 1 ? "1 working day" : `${d} working days`, String(d)));
  const statusBox = $("email-status");
  const statusP = $("email-status-text");
  const catOn = $<HTMLInputElement>("email-cat-on");
  const outOn = $<HTMLInputElement>("email-out-on");
  const catFields = $("email-cat-fields");
  const outFields = $("email-out-fields");
  const category = $<HTMLInputElement>("email-category");
  const domains = $<HTMLInputElement>("email-domains");
  const domainsHelp = $("email-domains-help");
  const rulesList = $("email-rules");
  const ruleKind = $<HTMLSelectElement>("email-rule-kind");
  const ruleValue = $<HTMLInputElement>("email-rule-value");
  const ruleAdd = $<HTMLButtonElement>("email-rule-add");
  const restore = $<HTMLButtonElement>("email-rules-restore");
  const excludedSummaryP = $("email-excluded-summary");
  const excludedList = $("email-excluded");
  const grace = $<HTMLSelectElement>("email-grace");
  const projectsList = $("email-projects");
  const errBox = $("email-error");

  for (const k of ADD_KINDS) ruleKind.append(new Option(k.label, k.kind));
  for (const h of GRACE_HOURS) grace.append(new Option(h === 1 ? "1 working hour" : `${h} working hours`, String(h * HOUR)));
  const placeholder = () => {
    ruleValue.placeholder = `For example: ${ADD_KINDS.find((k) => k.kind === ruleKind.value)?.placeholder ?? ""}`;
  };
  ruleKind.addEventListener("change", placeholder);
  placeholder();

  let m: MailSettings | null = null;
  let status: MailStatus | null = null;
  let queue: Promise<unknown> = Promise.resolve(); // saves run one after another

  function fieldError(id: string, text: string): void {
    const p = $(id);
    p.textContent = text;
    p.hidden = text === "";
    const input = id === "email-category-error" ? category : id === "email-domains-error" ? domains : id === "email-rule-error" ? ruleValue : null;
    if (input) input.setAttribute("aria-invalid", String(text !== ""));
  }

  function setError(text: string): void {
    errBox.textContent = text;
    errBox.hidden = text === "";
  }

  /**
   * Saves the settings with change applied to the stored ones, read again
   * first: a rule added from an item (Exclude this sender) or synced from
   * another computer while Settings was open is kept. Saves run in order; on
   * failure the stored settings are drawn again.
   */
  function save(change: (next: MailSettings) => void, errorAt = "email-error"): Promise<boolean> {
    const run = async (): Promise<boolean> => {
      if (!m) return false;
      try {
        m = await api.mail.settings();
        const next: MailSettings = structuredClone(m);
        change(next);
        m = await api.mail.saveSettings(next);
        if (errorAt !== "email-error") fieldError(errorAt, "");
        setError("");
        return true;
      } catch (err) {
        if (errorAt === "email-error") setError(errorText(err));
        else fieldError(errorAt, errorText(err));
        return false;
      } finally {
        render();
      }
    };
    const p = queue.then(run);
    queue = p.catch(() => undefined);
    return p;
  }

  function iconButton(icon: string, label: string, onClick: () => void): HTMLButtonElement {
    const b = el("button", "icon-btn email-remove");
    b.type = "button";
    b.innerHTML = icon;
    b.setAttribute("aria-label", label);
    b.title = label;
    b.addEventListener("click", onClick);
    return b;
  }

  function renderRules(): void {
    if (!m) return;
    const hadFocus = rulesList.contains(document.activeElement);
    rulesList.replaceChildren();
    m.rules.forEach((r, i) => {
      const li = el("li", "email-row");
      const label = el("span", "email-row-label", ruleLabel(r));
      li.append(label);
      if (r.builtIn) li.append(el("span", "email-badge", "built-in"));
      const n = status?.ruleCounts[ruleKey(r)] ?? 0;
      if (n > 0) li.append(el("span", "email-count", n === 1 ? "1 last check" : `${n} last check`));
      li.append(
        iconButton(icons.close, `Remove rule: ${ruleLabel(r)}`, () => {
          void save((next) => (next.rules = next.rules.filter((o) => o.kind !== r.kind || o.value !== r.value))).then(() => {
            const rows = rulesList.querySelectorAll<HTMLButtonElement>(".email-remove");
            (rows[Math.min(i, rows.length - 1)] ?? ruleValue).focus();
          });
        }),
      );
      rulesList.append(li);
    });
    if (m.rules.length === 0) rulesList.append(el("li", "email-row email-empty", "No exclude rules."));
    if (hadFocus && !rulesList.contains(document.activeElement)) ruleValue.focus();
  }

  function renderExcluded(): void {
    excludedSummaryP.textContent = excludedSummary(status);
    excludedList.replaceChildren();
    for (const x of status?.excluded ?? ([] as MailExcluded[])) {
      const li = el("li", "email-row email-excluded-row");
      li.append(el("span", "email-row-label", `${x.sender} · ${x.subject || "(no subject)"}`), el("span", "email-count", x.rule));
      excludedList.append(li);
    }
    excludedList.hidden = excludedList.childElementCount === 0;
  }

  function projectRow(key: string, tag: string): HTMLLIElement {
    const li = el("li", "email-row email-project");
    const id = `email-project-${key.replace(/[^a-z0-9]/g, "-")}`;
    const label = el("label", "email-row-label", key);
    label.setAttribute("for", id);
    const input = el("input", "input email-tag");
    input.id = id;
    input.type = "text";
    input.spellcheck = false;
    input.autocomplete = "off";
    input.maxLength = 40;
    input.placeholder = "tag";
    input.value = tag;
    const err = el("p", "field-error");
    err.setAttribute("role", "alert");
    err.hidden = true;
    const commit = async () => {
      const t = parseTag(input.value);
      if (typeof t !== "string") {
        err.textContent = t.error;
        err.hidden = false;
        input.setAttribute("aria-invalid", "true");
        return;
      }
      err.hidden = true;
      input.removeAttribute("aria-invalid");
      if (t === tag) return;
      if (t === "") {
        await save((next) => (next.projects = next.projects.filter((p) => p.key !== key)));
        return;
      }
      try {
        await api.mail.setProject(key, t); // also retags that sender's open replies
        m = await api.mail.settings();
        setError("");
      } catch (e) {
        err.textContent = errorText(e);
        err.hidden = false;
      }
      render();
    };
    input.addEventListener("change", () => void commit());
    input.addEventListener("keydown", (e) => {
      if (e.key === "Enter") {
        e.preventDefault();
        void commit();
      }
    });
    li.append(label, input, err);
    return li;
  }

  function renderProjects(): void {
    if (!m) return;
    const focused = document.activeElement instanceof HTMLInputElement && projectsList.contains(document.activeElement) ? document.activeElement.id : "";
    projectsList.replaceChildren();
    for (const p of m.projects) projectsList.append(projectRow(p.key, p.tag));
    for (const key of status?.unmapped ?? []) {
      if (!m.projects.some((p) => p.key === key)) projectsList.append(projectRow(key, ""));
    }
    if (projectsList.childElementCount === 0) {
      projectsList.append(el("li", "email-row email-empty", "Client domains appear here once their emails are waiting on you."));
    }
    if (focused) projectsList.querySelector<HTMLInputElement>(`#${focused}`)?.focus();
  }

  function render(): void {
    const line = statusText(status, new Date());
    statusBox.hidden = !line;
    statusP.textContent = line?.text ?? "";
    statusP.classList.toggle("is-error", !!line?.error);
    if (!m) return;
    catOn.checked = m.categoryOn;
    outOn.checked = m.outsideOn;
    catFields.hidden = !m.categoryOn;
    outFields.hidden = !m.outsideOn;
    promisesOn.checked = m.promisesOn;
    promiseFields.hidden = !m.promisesOn;
    promiseDays.value = String(m.promiseDays || 2);
    chaseFields.hidden = !m.promisesOn;
    chaseOn.disabled = !m.promisesOn;
    chaseOn.checked = m.chaseOn;
    chaseDays.disabled = !m.promisesOn || !m.chaseOn;
    chaseDays.value = String(m.chaseDays || 2);
    if (document.activeElement !== category) category.value = m.category;
    if (document.activeElement !== domains) domains.value = m.companyDomains.join(", ");
    const acct = status?.accountDomain ?? "";
    domains.placeholder = acct ? `${acct} (your Outlook account's domain)` : "mycompany.com";
    domainsHelp.textContent = acct
      ? `Mail from these domains is from colleagues. Leave empty to use ${acct}.`
      : "Mail from these domains is from colleagues. Leave empty to use your Outlook account's domain.";
    grace.value = String(m.grace);
    renderRules();
    renderExcluded();
    renderProjects();
  }

  // Each change captures its value now: a queued save runs after an earlier
  // one has redrawn the controls.
  catOn.addEventListener("change", () => {
    const on = catOn.checked;
    void save((n) => (n.categoryOn = on));
  });
  outOn.addEventListener("change", () => {
    const on = outOn.checked;
    void save((n) => (n.outsideOn = on));
  });
  promisesOn.addEventListener("change", () => {
    const on = promisesOn.checked;
    void save((n) => (n.promisesOn = on));
  });
  promiseDays.addEventListener("change", () => {
    const d = Number(promiseDays.value);
    void save((n) => (n.promiseDays = d));
  });
  chaseOn.addEventListener("change", () => {
    const on = chaseOn.checked;
    void save((n) => (n.chaseOn = on));
  });
  chaseDays.addEventListener("change", () => {
    const d = Number(chaseDays.value);
    if (!Number.isInteger(d) || d < CHASE_DAYS_MIN || d > CHASE_DAYS_MAX) return; // Go refuses it too
    void save((n) => (n.chaseDays = d));
  });
  grace.addEventListener("change", () => {
    const g = Number(grace.value);
    void save((n) => (n.grace = g));
  });
  category.addEventListener("change", () => {
    const v = category.value.trim();
    if (v === "") {
      fieldError("email-category-error", "Give the category a name");
      return;
    }
    void save((n) => (n.category = v), "email-category-error");
  });
  domains.addEventListener("change", () => {
    const parsed = parseDomains(domains.value);
    if (typeof parsed === "string") {
      fieldError("email-domains-error", parsed);
      return;
    }
    fieldError("email-domains-error", "");
    void save((n) => (n.companyDomains = parsed), "email-domains-error");
  });
  const addRule = async () => {
    if (!m) return;
    const r = parseRuleInput(ruleKind.value, ruleValue.value, m.rules);
    if (typeof r === "string") {
      fieldError("email-rule-error", r);
      ruleValue.focus();
      return;
    }
    fieldError("email-rule-error", "");
    if (await save((n) => n.rules.push(r), "email-rule-error")) ruleValue.value = "";
    ruleValue.focus();
  };
  ruleAdd.addEventListener("click", () => void addRule());
  ruleValue.addEventListener("keydown", (e) => {
    if (e.key === "Enter") {
      e.preventDefault();
      void addRule();
    }
  });
  restore.addEventListener("click", async () => {
    try {
      m = await api.mail.restoreDefaultRules();
      setError("");
    } catch (err) {
      setError(errorText(err));
    }
    render();
  });

  on(events.mailStatus, (s) => {
    status = mailStatus(s as Parameters<typeof mailStatus>[0]);
    render();
  });
  // Keep "checked 2 min ago" true while Settings stays open.
  window.setInterval(() => {
    if (status?.state === "watching") render();
  }, 30_000);

  void (async () => {
    try {
      if (!(await api.mail.supported())) return;
      host.hidden = false;
      [m, status] = await Promise.all([api.mail.settings(), api.mail.status()]);
    } catch (err) {
      host.hidden = false;
      setError(errorText(err));
    }
    render();
  })();
}
