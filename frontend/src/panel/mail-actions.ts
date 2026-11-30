// The details panel's Outlook actions for a reply found in Outlook (the
// client email watch): Open in Outlook, Set project… and Exclude this sender.
import { api, errorText, type Item } from "../api";
import { el } from "../dom";
import { icons } from "../icons";
import { isOpenReply } from "../item-row";
import { parseTag } from "../email-settings";

export interface MailActions {
  root: HTMLElement;
  /** Shows the actions for it (hidden for items that did not come from Outlook). */
  fill(it: Item): void;
}

export interface MailActionHooks {
  /** The item was closed (Exclude this sender): close the panel. */
  closed(id: string): void;
}

function button(icon: string, label: string): HTMLButtonElement {
  const b = el("button", "btn btn-ghost");
  b.type = "button";
  b.innerHTML = `${icon}<span>${label}</span>`;
  return b;
}

export function mailActions(hooks: MailActionHooks): MailActions {
  const root = el("div", "panel-mail");
  root.setAttribute("role", "group");
  root.setAttribute("aria-label", "Outlook email");
  root.hidden = true;
  const row = el("div", "panel-mail-actions");
  const openBtn = button(icons.external, "Open in Outlook");
  const projectBtn = button(icons.tag, "Set project…");
  projectBtn.setAttribute("aria-expanded", "false");
  const excludeBtn = button(icons.userX, "Exclude this sender");
  row.append(openBtn, projectBtn, excludeBtn);

  const form = el("div", "panel-mail-project");
  form.hidden = true;
  projectBtn.setAttribute("aria-controls", "panel-mail-project");
  form.id = "panel-mail-project";
  const label = el("label", "field-label", "Project tag");
  label.setAttribute("for", "panel-mail-tag");
  const input = el("input", "input");
  input.id = "panel-mail-tag";
  input.type = "text";
  input.spellcheck = false;
  input.autocomplete = "off";
  input.maxLength = 40;
  const save = el("button", "btn btn-primary", "Save");
  save.type = "button";
  const cancel = el("button", "btn btn-ghost", "Cancel");
  cancel.type = "button";
  const formRow = el("div", "field-row");
  formRow.append(input, save, cancel);
  const help = el("p", "field-help");
  form.append(label, formRow, help);

  const error = el("p", "field-error");
  error.setAttribute("role", "alert");
  error.hidden = true;
  root.append(row, form, error);

  let item: Item | null = null;
  const showError = (err: unknown) => {
    error.textContent = err ? errorText(err) : "";
    error.hidden = !err;
  };

  function toggleForm(show: boolean): void {
    form.hidden = !show;
    projectBtn.setAttribute("aria-expanded", String(show));
    if (show) {
      input.value = item?.tags?.find((t) => t !== "inbox") ?? "";
      input.focus();
      input.select();
    } else {
      projectBtn.focus();
    }
  }

  async function saveProject(): Promise<void> {
    if (!item) return;
    const t = parseTag(input.value);
    if (typeof t !== "string" || t === "") {
      showError(typeof t === "string" ? "Type a tag, e.g. alpha" : t.error);
      input.focus();
      return;
    }
    try {
      await api.mail.setItemProject(item.id, t);
      showError(null);
      toggleForm(false);
    } catch (err) {
      showError(err);
    }
  }

  openBtn.addEventListener("click", async () => {
    if (!item) return;
    try {
      await api.mail.openInOutlook(item.id);
      showError(null);
    } catch (err) {
      showError(err);
    }
  });
  projectBtn.addEventListener("click", () => toggleForm(form.hidden));
  save.addEventListener("click", () => void saveProject());
  cancel.addEventListener("click", () => toggleForm(false));
  input.addEventListener("keydown", (e) => {
    if (e.key === "Enter") {
      e.preventDefault();
      void saveProject();
    } else if (e.key === "Escape") {
      e.preventDefault();
      e.stopPropagation(); // not the panel's Esc
      toggleForm(false);
    }
  });
  excludeBtn.addEventListener("click", async () => {
    if (!item) return;
    const id = item.id;
    try {
      await api.mail.excludeSender(id);
      showError(null);
      hooks.closed(id);
    } catch (err) {
      showError(err);
    }
  });

  return {
    root,
    fill(it: Item): void {
      const changed = item?.id !== it.id;
      item = it;
      root.hidden = !it.mailKey;
      if (!it.mailKey) return;
      excludeBtn.hidden = !isOpenReply(it) || it.mailKind === "promise"; // a promise's person is the client
      const from = it.mailFrom ?? "";
      const domain = from.split("@")[1] ?? "";
      help.textContent = domain
        ? `Replies from ${/^(gmail|outlook|hotmail|yahoo|icloud)\.com$|^proton\.me$/.test(domain) ? from : domain} get this tag.`
        : "";
      if (changed) {
        form.hidden = true;
        projectBtn.setAttribute("aria-expanded", "false");
        showError(null);
      }
    },
  };
}
