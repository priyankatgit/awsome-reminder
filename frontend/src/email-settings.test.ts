import { beforeEach, describe, expect, it, vi } from "vitest";

// Made-up fixtures only: client-a.com, shopname.com, mycompany.test.
const HOUR = 3_600_000_000_000;

const h = vi.hoisted(() => {
  window.matchMedia = ((q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} })) as never;
  return {
  supported: true,
  settings: null as unknown as Record<string, unknown>,
  status: null as unknown as Record<string, unknown>,
  saved: [] as Record<string, unknown>[],
  saveError: "" as string,
  projects: [] as [string, string][],
  restored: 0,
  push: (() => {}) as (s: unknown) => void,
  };
});

vi.mock("./api", () => {
  const clone = <T>(v: T): T => JSON.parse(JSON.stringify(v));
  return {
    api: {
      mail: {
        supported: async () => h.supported,
        settings: async () => clone(h.settings),
        status: async () => clone(h.status),
        saveSettings: async (m: Record<string, unknown>) => {
          if (h.saveError) throw new Error(h.saveError);
          h.saved.push(clone(m));
          h.settings = clone(m);
          return clone(m);
        },
        restoreDefaultRules: async () => {
          h.restored++;
          return clone(h.settings);
        },
        setProject: async (k: string, t: string) => {
          h.projects.push([k, t]);
          (h.settings.projects as unknown[]).push({ key: k, tag: t });
        },
      },
    },
    errorText: (e: unknown) => (e instanceof Error ? e.message : String(e)),
    events: { mailStatus: "mail:status" },
    mailStatus: (s: unknown) => s,
    on: (_: string, cb: (s: unknown) => void) => {
      h.push = cb;
      return () => {};
    },
  };
});

import {
  agoText,
  excludedSummary,
  mountEmailSection,
  parseDomains,
  parseRuleInput,
  parseTag,
  ruleLabel,
  statusText,
} from "./email-settings";
import type { MailStatus } from "./api";

const baseStatus = (extra: Record<string, unknown> = {}) => ({
  state: "watching", error: "", checkedAt: new Date(Date.now() - 120_000).toISOString(), waiting: 3, over: 0,
  accountDomain: "mycompany.test", excluded: [], ruleCounts: {}, unmapped: [], ...extra,
});

describe("pure helpers", () => {
  it("names rules like Go", () => {
    expect(ruleLabel({ kind: "name", value: "noreply", builtIn: true })).toBe("Sender name part: noreply");
    expect(ruleLabel({ kind: "headers", value: "", builtIn: true })).toBe("Automated-mail headers");
  });
  it("checks Add rule input", () => {
    expect(parseRuleInput("sender", " Sales@ShopName.com ")).toEqual({ kind: "sender", value: "sales@shopname.com", builtIn: false });
    expect(parseRuleInput("domain", "@sentry.io")).toEqual({ kind: "domain", value: "sentry.io", builtIn: false });
    expect(parseRuleInput("sender", "nobody")).toMatch(/whole address/);
    expect(parseRuleInput("domain", "not a domain")).toMatch(/domain/);
    expect(parseRuleInput("subject", "  ")).toMatch(/Type what/);
    expect(parseRuleInput("name", "bot", [{ kind: "name", value: "bot", builtIn: true }])).toMatch(/already/);
  });
  it("parses company domains", () => {
    expect(parseDomains("MyCompany.test, @other.test;mycompany.test")).toEqual(["mycompany.test", "other.test"]);
    expect(parseDomains("")).toEqual([]);
    expect(parseDomains("bad domain!")).toMatch(/not a domain/);
  });
  it("parses tags", () => {
    expect(parseTag("#Alpha")).toBe("alpha");
    expect(parseTag("")).toBe("");
    expect(parseTag("9x")).toEqual({ error: expect.stringMatching(/start with a letter/) });
  });
  it("writes the status line", () => {
    const now = new Date();
    const checkedAt = new Date(now.getTime() - 120_000).toISOString();
    expect(statusText(baseStatus({ checkedAt }) as MailStatus, now)?.text).toBe("Watching Outlook · checked 2 min ago · 3 waiting");
    expect(statusText(baseStatus({ over: 12 }) as MailStatus, now)?.text).toMatch(/12 more not added$/);
    expect(statusText(baseStatus({ state: "waiting" }) as MailStatus, now)).toEqual({ text: "Waiting for Outlook (classic) to open", error: false });
    expect(statusText(baseStatus({ state: "blocked" }) as MailStatus, now)?.text).toMatch(/Programmatic Access/);
    expect(statusText(baseStatus({ state: "error", error: "Outlook was busy" }) as MailStatus, now)).toEqual({ text: "Outlook was busy", error: true });
    expect(statusText(baseStatus({ state: "off" }) as MailStatus, now)).toBeNull();
    expect(agoText(new Date(now.getTime() - 20_000), now)).toBe("just now");
  });
  it("sums the exclusions", () => {
    expect(excludedSummary(baseStatus({ ruleCounts: { "name:noreply": 2, "headers:": 1 } }) as MailStatus)).toBe("The last check kept 3 emails out.");
    expect(excludedSummary(null)).toBe("The last check kept no emails out.");
  });
});

const flush = () => new Promise((r) => setTimeout(r, 0));

async function mount(): Promise<HTMLElement> {
  document.body.innerHTML = `<section id="email-section"></section>`;
  const host = document.getElementById("email-section")!;
  mountEmailSection(host);
  await flush();
  await flush();
  return host;
}

describe("mountEmailSection", () => {
  beforeEach(() => {
    h.supported = true;
    h.saved = [];
    h.saveError = "";
    h.projects = [];
    h.restored = 0;
    h.settings = {
      categoryOn: false, outsideOn: false, promisesOn: false, promiseDays: 2, category: "aws-reminder", companyDomains: [], grace: 4 * HOUR,
      rules: [{ kind: "headers", value: "", builtIn: true }, { kind: "name", value: "noreply", builtIn: true }],
      projects: [{ key: "client-a.com", tag: "alpha" }],
    };
    h.status = baseStatus({
      ruleCounts: { "name:noreply": 4 },
      excluded: [{ sender: "noreply@shopname.com", subject: "Your receipt", rule: "Sender name part: noreply", ruleKey: "name:noreply", at: "" }],
      unmapped: ["pat@gmail.com"],
    });
  });

  it("stays hidden where Outlook can't be read", async () => {
    h.supported = false;
    const host = await mount();
    expect(host.hidden).toBe(true);
  });

  it("shows the spec's copy and both switches off", async () => {
    const host = await mount();
    expect(host.hidden).toBe(false);
    expect(host.querySelector("h2")!.textContent).toBe("Client emails I haven't answered");
    expect(host.textContent).toContain("Your mail stays on this computer.");
    const cat = host.querySelector<HTMLInputElement>("#email-cat-on")!;
    const out = host.querySelector<HTMLInputElement>("#email-out-on")!;
    expect(cat.checked).toBe(false);
    expect(out.checked).toBe(false);
    expect(host.querySelector<HTMLElement>("#email-out-fields")!.hidden).toBe(true);
    expect(host.querySelector("#email-status-text")!.textContent).toBe("Watching Outlook · checked 2 min ago · 3 waiting");
  });

  it("saves each switch on its own", async () => {
    const host = await mount();
    const cat = host.querySelector<HTMLInputElement>("#email-cat-on")!;
    cat.checked = true;
    cat.dispatchEvent(new Event("change"));
    await flush();
    expect(h.saved.at(-1)).toMatchObject({ categoryOn: true, outsideOn: false });
    const out = host.querySelector<HTMLInputElement>("#email-out-on")!;
    out.checked = true;
    out.dispatchEvent(new Event("change"));
    await flush();
    expect(h.saved.at(-1)).toMatchObject({ categoryOn: true, outsideOn: true });
    expect(host.querySelector<HTMLElement>("#email-out-fields")!.hidden).toBe(false);
  });

  it("saves the category name trimmed and refuses an empty one", async () => {
    const host = await mount();
    const input = host.querySelector<HTMLInputElement>("#email-category")!;
    input.value = "  ";
    input.dispatchEvent(new Event("change"));
    await flush();
    expect(h.saved).toHaveLength(0);
    expect(host.querySelector<HTMLElement>("#email-category-error")!.hidden).toBe(false);
    input.value = " clients ";
    input.dispatchEvent(new Event("change"));
    await flush();
    expect(h.saved.at(-1)).toMatchObject({ category: "clients" });
  });

  it("pre-fills the company domain from the account", async () => {
    const host = await mount();
    expect(host.querySelector<HTMLInputElement>("#email-domains")!.placeholder).toContain("mycompany.test");
  });

  it("lists, removes, adds and restores rules", async () => {
    const host = await mount();
    const rows = () => [...host.querySelectorAll("#email-rules .email-row")];
    expect(rows().map((r) => r.querySelector(".email-row-label")!.textContent)).toEqual(["Automated-mail headers", "Sender name part: noreply"]);
    expect(rows()[1].querySelector(".email-badge")!.textContent).toBe("built-in");
    expect(rows()[1].querySelector(".email-count")!.textContent).toBe("4 last check");

    rows()[1].querySelector<HTMLButtonElement>(".email-remove")!.click();
    await flush();
    expect((h.saved.at(-1)!.rules as unknown[]).length).toBe(1);

    const add = host.querySelector<HTMLButtonElement>("#email-rule-add")!;
    add.click();
    await flush();
    expect(host.querySelector("#email-rule-error")!.textContent).toBe("Type what the rule should match");

    host.querySelector<HTMLSelectElement>("#email-rule-kind")!.value = "domain";
    host.querySelector<HTMLInputElement>("#email-rule-value")!.value = "sentry.io";
    add.click();
    await flush();
    expect(h.saved.at(-1)!.rules).toContainEqual({ kind: "domain", value: "sentry.io", builtIn: false });
    expect(host.querySelector<HTMLInputElement>("#email-rule-value")!.value).toBe("");

    host.querySelector<HTMLButtonElement>("#email-rules-restore")!.click();
    await flush();
    expect(h.restored).toBe(1);
  });

  it("shows what was excluded", async () => {
    const host = await mount();
    expect(host.querySelector("#email-excluded-summary")!.textContent).toBe("The last check kept 4 emails out.");
    expect(host.querySelector("#email-excluded")!.textContent).toContain("noreply@shopname.com · Your receipt");
  });

  it("maps projects, listing the unmapped ones", async () => {
    const host = await mount();
    const rows = [...host.querySelectorAll<HTMLElement>("#email-projects .email-project")];
    expect(rows.map((r) => r.querySelector("label")!.textContent)).toEqual(["client-a.com", "pat@gmail.com"]);
    const input = rows[1].querySelector<HTMLInputElement>("input")!;
    input.value = "#Beta";
    input.dispatchEvent(new Event("change"));
    await flush();
    await flush();
    expect(h.projects).toEqual([["pat@gmail.com", "beta"]]);
    const bad = host.querySelectorAll<HTMLElement>("#email-projects .email-project")[0].querySelector<HTMLInputElement>("input")!;
    bad.value = "9x";
    bad.dispatchEvent(new Event("change"));
    await flush();
    expect(host.querySelectorAll<HTMLElement>("#email-projects .email-project")[0].querySelector<HTMLElement>(".field-error")!.hidden).toBe(false);
  });

  it("shows a save error and keeps the last saved state", async () => {
    const host = await mount();
    h.saveError = "mail.grace: 3h0m0s is not one of 1, 2, 4 or 8 hours";
    const grace = host.querySelector<HTMLSelectElement>("#email-grace")!;
    expect(grace.value).toBe(String(4 * HOUR));
    grace.value = String(HOUR);
    grace.dispatchEvent(new Event("change"));
    await flush();
    expect(host.querySelector<HTMLElement>("#email-error")!.hidden).toBe(false);
    expect(grace.value).toBe(String(4 * HOUR));
  });

  it("keeps a rule added elsewhere while Settings was open, and queues quick changes", async () => {
    const host = await mount();
    (h.settings.rules as unknown[]).push({ kind: "sender", value: "sales@shopname.com", builtIn: false }); // Exclude this sender
    const cat = host.querySelector<HTMLInputElement>("#email-cat-on")!;
    const out = host.querySelector<HTMLInputElement>("#email-out-on")!;
    cat.checked = true;
    cat.dispatchEvent(new Event("change"));
    out.checked = true;
    out.dispatchEvent(new Event("change"));
    await flush();
    await flush();
    await flush();
    expect(h.saved).toHaveLength(2);
    expect(h.saved.at(-1)).toMatchObject({ categoryOn: true, outsideOn: true });
    expect(h.saved.at(-1)!.rules).toContainEqual({ kind: "sender", value: "sales@shopname.com", builtIn: false });
  });

  it("tracks promises with its own switch and the no-date choice", async () => {
    const host = await mount();
    const sw = host.querySelector<HTMLInputElement>("#email-promises-on")!;
    expect(sw.checked).toBe(false);
    expect(host.querySelector<HTMLElement>("#email-promise-fields")!.hidden).toBe(true);
    sw.checked = true;
    sw.dispatchEvent(new Event("change"));
    for (let i = 0; i < 4; i++) await flush();
    expect(h.saved.at(-1)).toMatchObject({ promisesOn: true, categoryOn: false, outsideOn: false });
    const days = host.querySelector<HTMLSelectElement>("#email-promise-days")!;
    expect(days.value).toBe("2");
    days.value = "3";
    days.dispatchEvent(new Event("change"));
    for (let i = 0; i < 4; i++) await flush();
    expect(h.saved.at(-1)).toMatchObject({ promiseDays: 3 });
  });

  it("follows status events", async () => {
    const host = await mount();
    h.push(baseStatus({ state: "waiting" }));
    expect(host.querySelector("#email-status-text")!.textContent).toBe("Waiting for Outlook (classic) to open");
  });
});

describe("chasing replies clients owe you", () => {
  beforeEach(() => {
    h.supported = true;
    h.saved = [];
    h.saveError = "";
    h.projects = [];
    h.restored = 0;
    h.settings = {
      categoryOn: false, outsideOn: false, promisesOn: true, promiseDays: 2, chaseOn: true, chaseDays: 2,
      category: "aws-reminder", companyDomains: [], grace: 4 * HOUR, rules: [], projects: [],
    };
    h.status = baseStatus({});
  });

  const settle = async () => {
    for (let i = 0; i < 4; i++) await flush();
  };

  it("sits under the promise switch, on by default, chasing after 2 working days", async () => {
    const host = await mount();
    const sw = host.querySelector<HTMLInputElement>("#email-chase-on")!;
    expect(host.querySelector('label[for="email-chase-on"]')!.textContent).toBe("Chase replies clients owe you");
    expect(sw.getAttribute("role")).toBe("switch");
    expect(sw.checked).toBe(true);
    expect(sw.disabled).toBe(false);
    const fields = host.querySelector<HTMLElement>("#email-chase-fields")!;
    expect(fields.hidden).toBe(false);
    // Below the promise switch and its fields.
    const promise = host.querySelector<HTMLElement>("#email-promise-fields")!;
    expect(promise.compareDocumentPosition(fields) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    const days = host.querySelector<HTMLSelectElement>("#email-chase-days")!;
    expect(host.querySelector('label[for="email-chase-days"]')!.textContent).toBe("after");
    expect(days.value).toBe("2");
    expect(days.selectedOptions[0].textContent).toBe("2 working days");
    expect(Array.from(days.options).map((o) => Number(o.value))).toEqual([1, 2, 3, 4, 5, 6, 7, 8, 9, 10]);
    expect(days.options[0].textContent).toBe("1 working day");
  });

  it("rides on promises: hidden and disabled while promises are off", async () => {
    h.settings.promisesOn = false;
    const host = await mount();
    expect(host.querySelector<HTMLElement>("#email-chase-fields")!.hidden).toBe(true);
    expect(host.querySelector<HTMLInputElement>("#email-chase-on")!.disabled).toBe(true);
    expect(host.querySelector<HTMLSelectElement>("#email-chase-days")!.disabled).toBe(true);
    const promises = host.querySelector<HTMLInputElement>("#email-promises-on")!;
    promises.checked = true;
    promises.dispatchEvent(new Event("change"));
    await settle();
    expect(host.querySelector<HTMLElement>("#email-chase-fields")!.hidden).toBe(false);
    expect(host.querySelector<HTMLInputElement>("#email-chase-on")!.disabled).toBe(false);
  });

  it("the switch saves chaseOn; off, the days are disabled", async () => {
    const host = await mount();
    const sw = host.querySelector<HTMLInputElement>("#email-chase-on")!;
    sw.checked = false;
    sw.dispatchEvent(new Event("change"));
    await settle();
    expect(h.saved.at(-1)).toMatchObject({ chaseOn: false, chaseDays: 2, promisesOn: true });
    expect(host.querySelector<HTMLSelectElement>("#email-chase-days")!.disabled).toBe(true);
  });

  it("the days save chaseDays, 1 to 10 only", async () => {
    const host = await mount();
    const days = host.querySelector<HTMLSelectElement>("#email-chase-days")!;
    days.value = "5";
    days.dispatchEvent(new Event("change"));
    await settle();
    expect(h.saved.at(-1)).toMatchObject({ chaseDays: 5, chaseOn: true });
    // A value outside 1–10 is never saved.
    const n = h.saved.length;
    const bad = new Option("11", "11");
    days.append(bad);
    days.value = "11";
    days.dispatchEvent(new Event("change"));
    await settle();
    expect(h.saved).toHaveLength(n);
  });
});
