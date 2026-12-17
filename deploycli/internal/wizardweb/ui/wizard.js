"use strict";

const get = (id) => document.getElementById(id);
const node = (tag, text, className) => {
  const el = document.createElement(tag);
  if (text) el.textContent = text;
  if (className) el.className = className;
  return el;
};

const themeControl = get("theme");
const themeKey = "infra-composer-theme";
const savedTheme = sessionStorage.getItem(themeKey);
themeControl.value = savedTheme === "light" || savedTheme === "dark" ? savedTheme : "system";

function applyTheme() {
  const theme = themeControl.value;
  themeControl.title = "Color theme · " + themeControl.selectedOptions[0].title;
  if (theme === "system") {
    delete document.documentElement.dataset.theme;
    sessionStorage.removeItem(themeKey);
  } else {
    document.documentElement.dataset.theme = theme;
    sessionStorage.setItem(themeKey, theme);
  }
}

applyTheme();
themeControl.addEventListener("change", applyTheme);

const sessionKey = "infra-composer-session";
const fragment = location.hash.slice(1);
if (/^[A-Za-z0-9_-]{43}$/.test(fragment)) {
  sessionStorage.setItem(sessionKey, fragment);
  history.replaceState(null, "", location.pathname);
}
const token = sessionStorage.getItem(sessionKey);
let revision = 0;
let panelKey = "";
let activityKey = "";
let authText = "";
let planRun;
let current;
let closed = false;
let countdownTick;
let answeringPrompt;
let vaultLocked = false;
let focusBeforeLock;
let activityTimer;
let lastActivityReport = -Infinity;
const footer = get("action-bar");
const promptActions = get("prompt-actions");
const stopControl = get("stop");

const actions = {
  setup: "Setup", build: "Build", preview: "Preview", deploy: "Deploy", status: "Status",
  report: "Artifact report", drift: "Drift check", "github-setup": "GitHub setup", destroy: "Remove environment",
  "destroy-all": "Tear down all environments", "github-teardown": "Remove GitHub configuration",
  "clean-cache": "Clear build cache",
  "deploy-index": "Deploy shared index", "register-index": "Register shared index", "preview-index": "Preview shared index",
  "status-index": "Check shared index", "report-index": "Shared index report", "destroy-index": "Remove shared index",
};
const statuses = {
  running: "In progress", stopping: "Stopping", cancelled: "Stopped",
  complete: "Complete", failed: "Failed",
};
const completed = (status) => ["complete", "failed", "cancelled"].includes(status);
const canClose = (view) => completed(view.status) || ["actions", "environment"].includes(view.prompt?.kind);
const clean = (text) => text.replace(/\x1b\[[0-?]*[ -/]*[@-~]/g, "");
const authHeaders = {Authorization: "Bearer " + token};

function button(label, variant, type = "button") {
  const control = node("button", label, "button " + variant);
  control.type = type;
  return control;
}

function showConnection(text) {
  get("connection").textContent = text;
  get("connection").hidden = !text;
}

async function post(path, payload = null, signal) {
  return fetch(path, {
    method: "POST",
    headers: {...authHeaders, "Content-Type": "application/json"},
    body: payload === null ? null : JSON.stringify(payload),
    signal,
  });
}

// Wizard ports change between launches. Keep layout choices with the repository preferences.
function layoutPreferences(scope, key) {
  const url = "/api/topology-preferences?project=" + encodeURIComponent("layout:" + scope);
  let writes = Promise.resolve();
  return {
    async read() {
      try {
        const response = await fetch(url, {headers:authHeaders});
        if (!response.ok) throw new Error();
        return (await response.json())[key];
      } catch { showConnection("Could not load layout preferences."); }
    },
    save(value) {
      writes = writes.then(async () => {
        const response = await post(url, {key, value});
        if (!response.ok) throw new Error();
      }).catch(() => showConnection("Could not save layout preferences."));
    }
  };
}

function reportActivity() {
  if (closed || vaultLocked || document.hidden) return;
  lastActivityReport = performance.now();
  post("/api/activity").catch(() => {});
}

function noteActivity(event) {
  if (!event.isTrusted || closed || vaultLocked || document.hidden) return;
  if (activityTimer !== undefined) return;
  const delay = 1000 - (performance.now() - lastActivityReport);
  if (delay <= 0) {
    reportActivity();
    return;
  }
  activityTimer = setTimeout(() => {
    activityTimer = undefined;
    reportActivity();
  }, delay);
}

function revealVaultPassphrase(visible) {
  get("vault-unlock-input").type = visible ? "text" : "password";
  const control = get("vault-visibility");
  control.setAttribute("aria-label", visible ? "Hide passphrase" : "Show passphrase");
  control.setAttribute("aria-pressed", String(visible));
}
get("vault-visibility").onclick = () => revealVaultPassphrase(get("vault-unlock-input").type === "password");

function renderVaultLock(locked) {
  if (vaultLocked === locked) return;
  vaultLocked = locked;
  const screen = get("vault-lock");
  const wizard = get("wizard");
  const input = get("vault-unlock-input");
  if (locked) focusBeforeLock = document.activeElement;
  screen.hidden = true;
  if (locked && get("preview-workspace").hidden) {
    window.updatePreviewWorkspace?.({title: "Deployment wizard", status: "running", activity: []});
  }
  wizard.hidden = locked;
  footer.hidden = locked;
  input.value = "";
  revealVaultPassphrase(false);
  get("vault-unlock-error").hidden = true;
  if (locked) {
    if (get("manual-confirm").open) get("manual-confirm").close("cancel");
    resetCountdown();
    window.renderEnvironmentMenu?.(null);
    renderDeploymentDirectories({});
    document.querySelectorAll('#wizard input[type="password"], #preview-workspace input[type="password"], #interaction [data-passphrase]').forEach(field => {
      field.value = "";
      field.type = "password";
    });
    if (current?.prompt?.kind === "passphrase-pair") panelKey = "";
    window.setWizardDialog?.("vault");
    input.focus();
  } else {
    window.setWizardDialog?.(null);
    focusBeforeLock?.focus();
    focusBeforeLock = undefined;
  }
}

get("vault-unlock-form").addEventListener("submit", async event => {
  event.preventDefault();
  const field = get("vault-unlock-input");
  const submit = get("vault-unlock-button");
  const error = get("vault-unlock-error");
  const passphrase = field.value;
  revealVaultPassphrase(false);
  field.value = "";
  submit.disabled = true;
  error.hidden = true;
  try {
    const response = await post("/api/unlock", {passphrase});
    if (response.status === 422) {
      await refresh();
      if (vaultLocked) throw new Error("The vault passphrase didn’t match. Try again.");
      return;
    }
    if (!response.ok) throw new Error("Couldn’t unlock the wizard. Try again.");
    await refresh();
  } catch (err) {
    error.textContent = err.message;
    error.hidden = false;
    field.focus();
  } finally {
    submit.disabled = false;
  }
});

function resetCountdown() {
  clearInterval(countdownTick);
  countdownTick = undefined;
  const submit = get("wizard-continue");
  delete get("settings-continue-top").dataset.countdown;
  if (submit) delete submit.dataset.countdown;
  get("countdown").append(get("pause-countdown"));
  get("countdown").hidden = true;
  get("pause-countdown").hidden = false;
}

function pauseCountdown() {
  if (countdownTick === undefined) return;
  clearInterval(countdownTick);
  countdownTick = undefined;
  const pause = get("pause-countdown");
  delete get("settings-continue-top").dataset.countdown;
  const wasFocused = document.activeElement === pause;
  const submit = get("wizard-continue");
  if (submit) delete submit.dataset.countdown;
  get("countdown-text").textContent = "Countdown paused";
  get("countdown").append(pause);
  pause.hidden = true;
  if (wasFocused) submit?.focus();
}

function startCountdown(prompt) {
  const submit = get("wizard-continue");
  if (!submit || !prompt.countdownSeconds) return;
  const pause = get("pause-countdown");
  const deadline = Date.now() + prompt.countdownSeconds * 1000;
  const label = prompt.kind === "confirm" ? submit.textContent + " in" :
    "Using defaults in";
  const update = remaining => {
    get("countdown-text").textContent = label + " " + remaining + "s";
    submit.dataset.countdown = remaining + "s";
    if (prompt.kind === "form") get("settings-continue-top").dataset.countdown = submit.dataset.countdown;
  };
  update(prompt.countdownSeconds);
  get("countdown").hidden = false;
  submit.before(pause);
  countdownTick = setInterval(() => {
    if (!submit.isConnected || current?.prompt?.id !== prompt.id) {
      pauseCountdown();
      return;
    }
    const remaining = Math.ceil((deadline - Date.now()) / 1000);
    if (remaining <= 0) {
      resetCountdown();
      if (prompt.kind === "confirm") {
        answer(prompt, prompt.default);
      } else {
        submit.click();
      }
      return;
    }
    update(remaining);
  }, 1000);
}

get("pause-countdown").addEventListener("click", pauseCountdown);
function pauseOnInteraction(event) {
  // Keep controls in place while the user is activating one. Pausing on
  // pointerdown would move buttons before the browser can dispatch the click.
  const control = event.target.closest?.("button, a");
  if (control && (footer.contains(control) || control.closest("#dialog-actions, .local-actions"))) return;
  if (event.type === "keydown" && event.key === "Enter" && event.target.form?.id === "wizard-form") return;
  pauseCountdown();
}
document.addEventListener("keydown", pauseOnInteraction, {capture: true, passive: true});
document.addEventListener("pointerdown", pauseOnInteraction, {capture: true, passive: true});
for (const event of ["input", "wheel"]) {
  document.addEventListener(event, pauseCountdown, {capture: true, passive: true});
}
for (const event of ["keydown", "pointerdown", "pointermove", "input", "wheel"]) {
  document.addEventListener(event, noteActivity, {capture: true, passive: true});
}
document.addEventListener("visibilitychange", () => {
  if (!document.hidden) refresh().catch(() => {});
});
new ResizeObserver(() => {
  document.documentElement.style.setProperty("--action-bar-size", footer.offsetHeight + "px");
}).observe(footer);

function addSubmit(form, label = "Continue") {
  form.id = "wizard-form";
  const submit = button(label, "primary", "submit");
  submit.id = "wizard-continue";
  submit.setAttribute("aria-label", label);
  submit.setAttribute("form", form.id);
  promptActions.append(submit);
}

async function answer(prompt, value, action) {
  if (answeringPrompt === prompt.id) return;
  answeringPrompt = prompt.id;
  resetCountdown();
  const controls = document.querySelectorAll("#interaction button, #prompt-actions button");
  controls.forEach((control) => { control.disabled = true; });
  try {
    const payload = ["form", "passphrase-pair"].includes(prompt.kind) ? {id: prompt.id, values: value, action} : {id: prompt.id, value};
    const response = await post("/api/answer", payload);
    if (!response.ok && response.status !== 409) throw new Error("The wizard couldn’t accept this response.");
    await refresh();
  } catch (error) {
    showConnection(error.message);
  } finally {
    controls.forEach((control) => { control.disabled = false; });
    if (answeringPrompt === prompt.id) answeringPrompt = undefined;
    if (current?.prompt?.id === prompt.id && prompt.teardown?.step === 3) {
      const field = get("teardown-target");
      get("wizard-continue").disabled = field.value !== prompt.teardown.type;
    }

  }
}

window.requestDriftCheck = async function () {
  if (!current?.canCheckDrift) return;
  const id = current.prompt?.kind === "actions" ? current.prompt.id : current.revision;
  resetCountdown();
  try {
    const response = await post("/api/drift", {id});
    if (!response.ok) throw new Error("Couldn't start the drift check. Verify the target and try again.");
    await refresh();
  } catch (error) {
    showConnection(error.message);
  }
};

function renderSingleInput(container, prompt) {
  const form = node("form");
  const field = node("input");
  field.type = prompt.kind === "secret" ? "password" : "text";
  field.autocomplete = "off";
  field.spellcheck = false;
  field.required = prompt.kind === "secret" || prompt.kind === "deliberate";
  field.maxLength = 4096;
  if (prompt.default) {
    field.placeholder = prompt.default;
    form.append(node("div", "Default · " + prompt.default, "muted"));
  }
  field.setAttribute("aria-labelledby", "panel-title");
  form.append(field);
  addSubmit(form, prompt.kind === "deliberate" ? "Confirm" : "Continue");
  form.addEventListener("submit", (event) => {
    event.preventDefault();
    const value = field.value;
    if (prompt.kind === "secret") field.value = "";
    answer(prompt, value);
  });
  container.append(form);
  field.focus();
}

const passphraseOnsets = "b c d f g h j k l m n p r s t v w z bl br cl cr dr fl fr gl gr pl pr sk sl st tr tw".split(" ");
const passphraseVowels = "a e i o u ai ea oo".split(" ");
const passphraseCodas = "b c d f g k l m n p r s t v ck nd nt sh st th".split(" ");

function generatePassphrase() {
  const random = new Uint16Array(1);
  const pick = parts => {
    const limit = Math.floor(65536 / parts.length) * parts.length;
    do {
      crypto.getRandomValues(random);
    } while (random[0] >= limit);
    return parts[random[0] % parts.length];
  };
  // Use independent syllable parts and reject biased samples, as in the Android wizard.
  return Array.from({length: 25}, () => pick(passphraseOnsets) + pick(passphraseVowels) + pick(passphraseCodas)).join(" ");
}

function renderPassphrasePair(container, prompt) {
  const form = node("form", "", "passphrase-pair-form");
  const addField = (id, title) => {
    const row = node("div", "", "settings-field");
    const label = node("label", title);
    label.htmlFor = id;
    const input = node("input");
    input.id = id;
    input.type = "password";
    input.required = true;
    input.maxLength = 4096;
    input.autocomplete = "new-password";
    input.spellcheck = false;
    input.dataset.passphrase = "";
    row.append(label, input);
    form.append(row);
    return input;
  };
  const passphrase = addField("new-passphrase", "Passphrase");
  const confirmation = addField("confirm-passphrase", "Confirm passphrase");
  const tools = node("div", "", "buttons passphrase-tools");
  const generate = button("Generate passphrase", "outline small");
  const reveal = button("Show passphrases", "outline small");
  reveal.setAttribute("aria-controls", "new-passphrase confirm-passphrase");
  reveal.setAttribute("aria-pressed", "false");
  const copy = button("Copy passphrase", "outline small");
  copy.disabled = true;
  tools.append(generate, reveal, copy);
  const copyStatus = node("div", "", "field-help");
  copyStatus.setAttribute("role", "status");
  copyStatus.hidden = true;
  const error = node("p", "", "problem");
  error.id = "passphrase-error";
  error.setAttribute("role", "alert");
  error.hidden = true;
  confirmation.setAttribute("aria-describedby", error.id);
  form.append(tools, copyStatus, error);
  const resetCopy = () => {
    copy.disabled = !passphrase.value.trim();
    copyStatus.hidden = true;
    copyStatus.textContent = "";
  };
  const showError = message => {
    error.textContent = message;
    error.hidden = !message;
    if (message) confirmation.setAttribute("aria-invalid", "true");
    else confirmation.removeAttribute("aria-invalid");
  };
  generate.addEventListener("click", () => {
    passphrase.value = confirmation.value = generatePassphrase();
    resetCopy();
    showError("");
  });
  reveal.addEventListener("click", () => {
    const visible = passphrase.type === "password";
    passphrase.type = confirmation.type = visible ? "text" : "password";
    reveal.textContent = visible ? "Hide passphrases" : "Show passphrases";
    reveal.setAttribute("aria-pressed", String(visible));
  });
  copy.addEventListener("click", async () => {
    const value = passphrase.value.trim();
    if (!value) return;
    let message;
    try {
      await navigator.clipboard.writeText(value);
      message = "Passphrase copied.";
    } catch {
      if (passphrase.value.trim() !== value) return;
      if (passphrase.type === "password") {
        reveal.focus();
        message = "Clipboard access is unavailable. Show the passphrase to copy it manually.";
      } else {
        passphrase.focus();
        passphrase.select();
        message = "Press Ctrl+C or Command+C to copy the selected passphrase.";
      }
    }
    if (passphrase.value.trim() !== value) return;
    copyStatus.hidden = false;
    copyStatus.textContent = message;
  });
  passphrase.addEventListener("input", resetCopy);
  form.addEventListener("input", () => showError(""));
  addSubmit(form, prompt.submitLabel);
  form.addEventListener("submit", async event => {
    event.preventDefault();
    const value = passphrase.value.trim();
    const repeated = confirmation.value.trim();
    if (!value || value !== repeated) {
      showError(!value ? "Enter a passphrase." : "The passphrases do not match.");
      (!value ? passphrase : confirmation).focus();
      return;
    }
    passphrase.value = confirmation.value = "";
    resetCopy();
    await answer(prompt, {passphrase: value, confirmation: repeated});
    copy.disabled = !passphrase.value.trim();
  });
  container.append(form);
  passphrase.focus();
}

function renderTeardown(container, prompt) {
  const review = prompt.teardown;
  const cancel = button("Cancel", "outline");
  cancel.addEventListener("click", () => stopControl.click());
  promptActions.append(cancel);
  const scopeText = {project:"all deployed environments and the shared discovery index for this project",
    environment:"the stack-managed resources for this environment", index:"the shared discovery index resources"};
  const warning = node("div", "", "teardown-warning");
  const icon = node("span", "⚠");
  icon.setAttribute("aria-hidden", "true");
  warning.append(icon, node("span", "This permanently removes " + scopeText[review.scope] + ". This action cannot be undone."));
  const targets = node("ul", "", "teardown-target-list");
  for (const name of review.targets) {
    const parts = name.split(" · ");
    const shared = review.scope === "index" || (review.scope === "project" && parts[0] === "Shared index");
    const row = node("li");
    const title = shared ? "Shared index" : "Environment · " + (review.scope === "project" ? parts[0] : current.environment);
    const symbol = outlineIcon(shared ? "M12 3l8 5-8 5-8-5z M4 12l8 5 8-5 M4 16l8 5 8-5" : "M3 4h18v6H3z M3 14h18v6H3z");
    row.append(symbol, node("span", title), node("code", review.scope === "project" ? parts.slice(1).join(" · ") : name));
    targets.append(row);
  }
  container.append(warning, targets);

  if (review.step === 2) {
    const warning = node("section", "", "teardown-effects");
    warning.append(node("h3", "Review what will be removed"));
    const effects = node("ul");
    for (const effect of review.effects) effects.append(node("li", effect));
    warning.append(effects);
    container.append(warning);
  }
  if (review.step < 3) {
    const label = review.step === 1 ? review.intent : "I understand what will be removed";
    const next = button(label, "outline");
    next.classList.add("teardown-next");
    next.addEventListener("click", () => answer(prompt, "yes"));
    promptActions.append(next);
    return;
  }

  const form = node("form", "", "teardown-form");
  const label = node("label", "Type ");
  label.htmlFor = "teardown-target";
  label.className = "sr-only";
  label.textContent = "Type " + review.type + " to confirm";
  const field = node("input");
  field.id = "teardown-target";
  field.placeholder = review.type;
  field.type = "text";
  field.required = true;
  field.autocomplete = "off";
  field.spellcheck = false;
  const instruction = node("div", "", "teardown-instruction");
  const copy = button("", "outline teardown-copy");
  copy.append(node("code", review.type), outlineIcon("M8 3h12v15H8z M5 6H4v15h12v-1"));
  copy.title = "Copy required confirmation name";
  copy.setAttribute("aria-label", "Copy required confirmation name: " + review.type);
  const feedback = node("span");
  feedback.setAttribute("role", "status");
  copy.onclick = async () => {
    try {
      await navigator.clipboard.writeText(review.type);
      feedback.textContent = "";
      field.focus();
    } catch {
      feedback.textContent = "Copy unavailable. Select the name to copy it manually.";
    }
  };
  instruction.append(label, document.createTextNode("Type "), copy, document.createTextNode(" to confirm"), feedback);
  form.append(instruction, field);
  addSubmit(form, review.final);
  const submit = get("wizard-continue");
  submit.classList.add("teardown-submit");
  submit.prepend(outlineIcon("M3 6h18 M9 6V3h6v3 M6 6l1 15h10l1-15 M10 10v7 M14 10v7"));
  submit.disabled = true;
  field.addEventListener("input", () => { submit.disabled = field.value !== review.type; });
  form.addEventListener("submit", event => {
    event.preventDefault();
    if (field.value === review.type) answer(prompt, field.value);
  });
  container.append(form);
}

const projectActions = new Set(["configure-domain", "deploy-index", "register-index", "preview-index", "status-index", "report-index", "destroy-index"]);

function deploymentTarget(view, action = view.action) {
  if (action === "configure-domain" || action === "destroy-all") return "All environments";
  if (view.indexSelected || projectActions.has(action)) return "Shared index";
  return view.environment || "No environment selected";
}

function confirmTarget(target, title, detail, seconds = 0, applicable = () => true) {
  pauseCountdown();
  const dialog = get("manual-confirm");
  get("manual-confirm-target").textContent = target;
  get("manual-confirm-title").textContent = title;
  get("manual-confirm-detail").textContent = detail;
  dialog.returnValue = "";
  return new Promise(resolve => {
    const confirm = dialog.querySelector('[value="confirm"]');
    let timer;
    if (seconds) {
      const deadline = Date.now() + seconds * 1000;
      confirm.textContent = "Confirm (" + seconds + "s)";
      timer = setInterval(() => {
        if (!dialog.open) return;
        if (!applicable()) { dialog.close("cancel"); return; }
        const remaining = Math.ceil((deadline - Date.now()) / 1000);
        if (remaining <= 0) dialog.close("confirm");
        else confirm.textContent = "Confirm (" + remaining + "s)";
      }, 200);
    }
    dialog.addEventListener("close", () => {
      clearInterval(timer);
      confirm.textContent = "Confirm";
      resolve(dialog.returnValue === "confirm" && applicable());
    }, {once:true});
    dialog.showModal();
  });
}

function actionTitle(view, option) {
  const title = node("span", option.label, "action-title");
  title.append(node("strong", deploymentTarget(view, option.value), "action-environment"));
  return title;
}

function renderActions(container, prompt) {
  const form = node("form", "", "wide-form");
  if (current.sharedIndex && !current.sharedIndex.ready) {
    const notice = node("div", "", "index-prerequisite");
    notice.append(node("p", current.sharedIndex.message || "Deploy the shared index before deploying an environment."));
    if (!current.indexSelected) {
      const open = button("Open Shared index", "outline");
      open.addEventListener("click", async () => {
        try {
          const response = await post("/api/environment", {id: prompt.id, mode: "index", name: ""});
          if (!response.ok) throw new Error("Couldn’t open the shared index.");
          await refresh();
        } catch (error) { showConnection(error.message); }
      });
      notice.append(open);
    }
    form.append(notice);
  }
  const grid = node("fieldset", "", "action-grid");
  grid.append(node("legend", prompt.label, "sr-only"));
  prompt.options.forEach((option, index) => {
    const card = node("button", "", "action-card");
    card.type = "button";
    const title = actionTitle(current, option);
    const description = node("span", option.description, "action-description");
    title.id = "action-title-" + index;
    description.id = "action-description-" + index;
    card.setAttribute("aria-labelledby", title.id);
    card.setAttribute("aria-describedby", description.id);
    card.addEventListener("click", async () => {
      const target = deploymentTarget(current, option.value);
      const applicable = () => current?.prompt?.id === prompt.id && !vaultLocked &&
        !closed && deploymentTarget(current, option.value) === target;
      const needsTarget = !current.environment && !projectActions.has(option.value);
      targetHint.hidden = !needsTarget;
      if (needsTarget || get("manual-confirm").open) return;
      if (await confirmTarget(target, "Start " + option.label + "?", option.description, 20, applicable)) {
        await answer(prompt, option.value);
      }
    });
    card.append(title, description);
    grid.append(card);
  });
  const targetHint = node("p", "Use the main menu to create or open an environment first.", "standby-note");
  targetHint.id = "action-target-hint";
  targetHint.hidden = true;
  form.append(targetHint, grid);
  form.addEventListener("submit", event => event.preventDefault());
  container.append(form);
}

function settingsLabel(field, id) {
  const label = node("label", field.label);
  label.htmlFor = id;
  if (!field.saved) return label;
  const row = node("div", "", "settings-label");
  row.append(label, node("span", "Saved in vault", "vault-saved-ribbon"));
  return row;
}

function renderSettings(container, prompt) {
  const form = node("form", "", "wide-form settings-form");
  form.noValidate = true;
  const groups = new Map();
  const previews = new Map();
  const feedback = new Map();
  const controls = new Map();
  const conditions = [];
  prompt.fields.forEach((field, index) => {
    if (!groups.has(field.group)) {
      const group = node("fieldset", "", "settings-group");
      group.dataset.group = field.group;
      group.append(node("legend", field.group));
      groups.set(field.group, group);
      form.append(group);
    }
    const row = node("div", "", "settings-field");
    row.dataset.field = field.name;
    const id = "setting-" + index;
    let control;
    if (field.kind === "select" || field.options?.length) {
      control = node("select");
      control.append(new Option("Choose an option", "", false, true));
      for (const option of field.options || []) {
        control.append(new Option(option.label, option.value, false, option.value === field.value));
      }
    } else if (field.kind === "checkbox") {
      control = node("input");
      control.type = "checkbox";
      control.value = "true";
      control.checked = field.value === "true";
      control.disabled = Boolean(field.readOnly);
      row.classList.add("settings-checkbox");
    } else {
      control = node("input");
      const password = field.kind === "password";
      control.type = password ? "password" : "text";
      control.value = password ? "" : field.value;
      if (password && field.saved) control.placeholder = "*****";
      control.maxLength = 4096;
      control.autocomplete = password ? "new-password" : "off";
      control.spellcheck = false;
      if (field.kind === "email") control.inputMode = "email";
      if (field.kind === "number") control.inputMode = "numeric";
    }
    control.id = id;
    controls.set(field.name, control);
    if (field.readOnly) {
      control.readOnly = true;
    } else {
      control.name = field.name;
    }
    row.append(settingsLabel(field, id), control);
    const descriptions = [];
    if (field.help) {
      const help = node("div", field.help, "field-help");
      help.id = id + "-help";
      descriptions.push(help.id);
      row.append(help);
    }
    if (field.composed) {
      if (field.readOnly) {
        control.placeholder = "Calculated from project inputs";
        previews.set(field.name, (value) => { control.value = value; });
      } else {
        const preview = node("div", "", "field-help");
        preview.id = id + "-preview";
        preview.setAttribute("aria-live", "polite");
        descriptions.push(preview.id);
        row.append(preview);
        previews.set(field.name, (value) => {
          preview.textContent = value ? "Resolved value: " + value : "";
        });
      }
    }
    const error = node("div", "", "field-error");
    error.id = id + "-error";
    error.setAttribute("aria-live", "polite");
    descriptions.push(error.id);
    row.append(error);
    const showError = (message) => {
      error.textContent = message;
      error.hidden = !message;
      if (message) control.setAttribute("aria-invalid", "true");
      else control.removeAttribute("aria-invalid");
    };
    showError(field.error || "");
    feedback.set(field.name, showError);
    control.setAttribute("aria-describedby", descriptions.join(" "));
    if (field.action) {
      const action = button(field.action.label, "outline small");
      action.addEventListener("click", () => {
        answer(prompt, Object.fromEntries(new FormData(form)), field.action.value);
      });
      row.append(action);
    }
    groups.get(field.group).append(row);
    if (field.whenField) conditions.push({row, field});
  });
  const updateConditions = () => {
    for (const {row, field} of conditions) {
      const source = controls.get(field.whenField);
      const value = source?.type === "checkbox" && !source.checked ? "" : source?.value;
      row.hidden = value !== field.whenValue || Boolean(source?.closest(".settings-field")?.hidden);
    }
    for (const group of groups.values()) {
      group.hidden = [...group.querySelectorAll(".settings-field")].every(row => row.hidden);
    }
  };
  if (conditions.length) {
    form.addEventListener("change", updateConditions);
    updateConditions();
  }
  const hasErrors = prompt.fields.some((field) => field.error);
  if (hasErrors) {
    const warning = node("p", "Check the highlighted fields and continue.", "problem");
    warning.setAttribute("role", "alert");
    form.prepend(warning);
  }
  addSubmit(form);
  form.addEventListener("submit", (event) => {
    event.preventDefault();
    answer(prompt, Object.fromEntries(new FormData(form)));
  });
  container.append(form);
  if (prompt.previewFields) {
    const touched = new Set();
    const submittedErrors = new Set(prompt.fields.filter(field => field.error).map(field => field.name));
    const previewFields = new Set(prompt.previewFields || []);
    let timer;
    let request;
    async function updatePreviews() {
      if (!form.isConnected) return;
      request = new AbortController();
      const {signal} = request;
      const data = new FormData(form);
      const values = Object.fromEntries(Array.from(previewFields, name => [name, data.get(name) ?? ""]));
      try {
        const response = await post("/api/form-preview", {id: prompt.id, values}, signal);
        if (!response.ok) return;
        const resolved = await response.json();
        if (signal.aborted || !form.isConnected) return;
        previews.forEach((render, name) => render(resolved.values?.[name] || ""));
        for (const name of touched) feedback.get(name)?.(resolved.errors?.[name] || "");
      } catch {
        // Continue still validates the complete form if preview is unavailable.
      }
    }
    const validateField = (event) => {
      const name = event.target.name;
      if (!previewFields.has(name)) return;
      if (event.type === "focusout" && submittedErrors.has(name) && !touched.has(name)) return;
      touched.add(name);
      request?.abort();
      clearTimeout(timer);
      timer = setTimeout(updatePreviews, 160);
    };
    form.addEventListener("input", validateField);
    form.addEventListener("focusout", validateField);
    updatePreviews();
  }
  if (hasErrors) form.querySelector('[aria-invalid="true"]')?.focus();
}

const settingsTop = get("settings-controls-top");
const settingsBottom = get("settings-controls-bottom");
get("settings-continue-top").onclick = () => get("wizard-continue")?.click();
get("settings-stop-top").onclick = () => stopControl.click();
new IntersectionObserver(([entry]) => {
  settingsTop.hidden = settingsBottom.hidden || !entry.rootBounds ||
    entry.boundingClientRect.bottom <= entry.rootBounds.bottom;
}, {root:get("inputs-panel"), threshold:[0, 1]}).observe(settingsBottom);

let deploymentFoldersKey = "";

function outlineIcon(pathData) {
  const ns = "http://www.w3.org/2000/svg";
  const svg = document.createElementNS(ns, "svg");
  svg.setAttribute("viewBox", "0 0 24 24");
  svg.setAttribute("aria-hidden", "true");
  const path = document.createElementNS(ns, "path");
  path.setAttribute("d", pathData);
  svg.append(path);
  return svg;
}

function renderDeploymentDirectories(view) {
  const directories = view.deploymentDirectories || [];
  const environment = view.environment || "";
  const target = view.indexSelected ? "Shared index" : environment;
  const key = JSON.stringify([environment, target, directories]);
  if (key === deploymentFoldersKey) return;
  deploymentFoldersKey = key;
  get("folders-target").textContent = target ? "the " + target + " deployment target" : "this deployment target";
  get("folders-count").textContent = directories.length + (directories.length === 1 ? " location" : " locations");
  get("folders-empty").hidden = directories.length > 0;
  const status = get("deployment-directory-status");
  status.hidden = true;
  status.textContent = "";
  get("deployment-directory-list").replaceChildren(...directories.map(directory => {
    const row = node("li");
    const info = node("div");
    const title = node("strong", directory.label);
    title.prepend(outlineIcon("M3 6h7l2 2h9v11H3z"));
    const path = node("code", directory.path);
    info.append(title, node("small", directory.description), path);
    const tools = node("div", "", "directory-actions");
    const copy = button("", "outline small");
    copy.title = "Copy path";
    copy.setAttribute("aria-label", "Copy path for " + directory.label);
    copy.append(outlineIcon("M8 3h12v15H8z M5 6H4v15h12v-1"));
    copy.onclick = async () => {
      try {
        await navigator.clipboard.writeText(directory.path);
      } catch {
        const range = document.createRange();
        range.selectNodeContents(path);
        const selection = window.getSelection();
        selection.removeAllRanges();
        selection.addRange(range);
        status.textContent = "Path selected. Press Ctrl+C or Command+C to copy.";
        status.hidden = false;
      }
    };
    const open = button("Open folder", "outline small");
    open.prepend(outlineIcon("M3 18V5h7l2 2h8v3 M3 18l3-8h16l-3 8z"));
    open.setAttribute("aria-label", "Open " + directory.label);
    open.addEventListener("click", async () => {
      pauseCountdown();
      open.disabled = true;
      status.classList.remove("problem");
      status.textContent = "Opening " + directory.label + "…";
      status.hidden = false;
      try {
        const response = await post("/api/deployment-directories/open", {id: directory.id, environment});
        if (!response.ok) throw new Error((await response.text()).trim());
        if (open.isConnected) status.textContent = "Opened " + directory.label + ".";
      } catch (err) {
        if (open.isConnected) {
          status.classList.add("problem");
          status.textContent = err.message || "Couldn’t open the folder.";
        }
      } finally {
        open.disabled = false;
      }
    });
    tools.append(copy, open);
    row.append(info, tools);
    return row;
  }));
}

// Keep the same fields and action cards visible outside their active prompts.
// These controls are deliberately disabled: only the current prompt may submit.
let standbySettingsKey = "";
let standbyActionsKey = "";
function renderStandbyWorkspace(view) {
  renderDeploymentDirectories(view);
  const settings = get("settings-standby");
  const actions = get("actions-standby");
  const editing = view.prompt?.kind === "form";
  const choosing = view.prompt?.kind === "actions";
  settings.hidden = editing;
  actions.hidden = choosing;

  if (!editing) {
    const fields = view.settingsFields || [];
    const options = choosing ? view.prompt.options || [] : [];
    const key = JSON.stringify([view.indexSelected, fields, options]);
    if (key !== standbySettingsKey) {
      standbySettingsKey = key;
      settings.replaceChildren();
      if (!fields.length) {
        settings.append(node("p", "Loading deployment inputs…", "muted"));
      } else {
        const form = node("form", "", "wide-form settings-form standby-form");
        const groups = new Map();
        fields.forEach((field, index) => {
          if (!groups.has(field.group)) {
            const group = node("fieldset", "", "settings-group");
            group.dataset.group = field.group;
            group.append(node("legend", field.group));
            groups.set(field.group, group);
            form.append(group);
          }
          const row = node("div", "", "settings-field");
          row.dataset.field = field.name;
          const id = "standby-setting-" + index;
          let control;
          if (field.kind === "select" || field.options?.length) {
            control = node("select");
            control.append(new Option("Choose an option", ""));
            for (const option of field.options || []) {
              control.append(new Option(option.label, option.value));
            }
            if (field.value && ![...control.options].some(option => option.value === field.value)) {
              control.append(new Option(field.value, field.value));
            }
            control.value = field.value || "";
          } else if (field.kind === "checkbox") {
            control = node("input");
            control.type = "checkbox";
            control.checked = field.value === "true";
            row.classList.add("settings-checkbox");
          } else {
            control = node("input");
            control.type = field.kind === "password" ? "password" : "text";
            control.value = field.kind === "password" ? "" : field.value || "";
            if (field.kind === "password" && field.saved) control.placeholder = "*****";
          }
          control.id = id;
          control.disabled = true;
          row.append(settingsLabel(field, id), control);
          if (view.indexSelected && ["index-bucket", "index-backend", "index-url"].includes(field.name) && field.value && field.value !== "new") {
            control.disabled = false;
            control.readOnly = true;
            const tools = node("div", "", "buttons");
            const copy = button("Copy", "outline small");
            copy.setAttribute("aria-label", "Copy " + field.label);
            const status = node("span", "", "field-help");
            status.setAttribute("role", "status");
            copy.addEventListener("click", async () => {
              try {
                await navigator.clipboard.writeText(field.value);
                status.textContent = "Copied.";
              } catch {
                control.focus();
                control.select();
                status.textContent = "Press Ctrl+C or Command+C to copy.";
              }
            });
            tools.append(copy, status);
            if (field.name === "index-bucket") {
              const link = node("a", "Open in AWS Console", "button outline small");
              link.href = "https://s3.console.aws.amazon.com/s3/buckets/" + encodeURIComponent(field.value);
              link.target = "_blank";
              link.rel = "noopener noreferrer";
              tools.append(link);
            }
            row.append(tools);
          }
          if (field.help) row.append(node("div", field.help, "field-help"));
          if (field.action) {
            const action = button(field.action.label, "outline small");
            action.type = "button";
            action.disabled = !options.some(option => option.value === field.action.value);
            action.addEventListener("click", () => {
              const prompt = current?.prompt;
              if (prompt?.kind === "actions" && prompt.options?.some(option => option.value === field.action.value)) {
                answer(prompt, field.action.value);
              }
            });
            row.append(action);
          }
          groups.get(field.group).append(row);
        });
        settings.append(node("p", "Settings are available when the wizard opens the form.", "standby-note"), form);
      }
    }
  }

  if (!choosing) {
    const options = view.actionOptions || [];
    const key = JSON.stringify([options, view.actionDefault, view.action, view.environment, view.indexSelected]);
    if (key !== standbyActionsKey) {
      standbyActionsKey = key;
      actions.replaceChildren();
      if (!options.length) {
        actions.append(node("p", "Loading deployment actions…", "muted"));
      } else {
        const grid = node("fieldset", "", "action-grid standby-action-grid");
        grid.append(node("legend", "What would you like to run?", "sr-only"));
        for (const option of options) {
          const card = node("button", "", "action-card");
          card.type = "button";
          card.disabled = true;
          card.classList.toggle("current-action", option.value === (view.action || view.actionDefault));
          card.append(actionTitle(view, option),
            node("span", option.description, "action-description"));
          grid.append(card);
        }
        actions.append(node("p", "Actions can be selected when the wizard opens the action menu.", "standby-note"), grid);
      }
    }
  }
}

window.renderStandbyWorkspace = renderStandbyWorkspace;

function addCopyDiagnostics(controls, content, diagnostics) {
  const copy = button("Copy diagnostics", "outline");
  const feedback = node("span", "", "muted");
  feedback.setAttribute("role", "status");
  const manual = node("textarea", "", "diagnostics-text");
  manual.readOnly = true;
  manual.hidden = true;
  manual.setAttribute("aria-label", "Diagnostics");
  manual.value = diagnostics;
  copy.addEventListener("click", async () => {
    try {
      await navigator.clipboard.writeText(diagnostics);
      feedback.textContent = "Diagnostics copied.";
      manual.hidden = true;
    } catch {
      feedback.textContent = "Press Ctrl+C or Command+C to copy the selected diagnostics.";
      manual.hidden = false;
      manual.focus();
      manual.select();
      manual.scrollIntoView({block: "nearest"});
    }
  });
  controls.append(copy, feedback);
  content.append(manual);
}

function renderPrompt(view) {
  const prompt = view.prompt;
  const key = prompt ? "prompt:" + prompt.id : view.run + ":" + view.status + ":" + view.phaseTitle;
  if (panelKey === key) return;
  panelKey = key;
  resetCountdown();
  promptActions.replaceChildren();
  const content = get("interaction");
  content.replaceChildren();
  const title = get("panel-title");
  get("wizard-panel-heading").hidden = prompt?.kind === "actions" || prompt?.kind === "environment";
  if (!prompt) {
    title.textContent = view.pendingVerification ? "Deployment complete with inconclusive checks" : view.status === "complete" ? (actions[view.action] || "Wizard") + " complete" :
      view.status === "failed" ? "The wizard stopped" :
      view.status === "cancelled" ? "Wizard stopped" :
      view.status === "stopping" ? "Stopping the current operation" : view.phaseTitle;
    if (view.pendingVerification) content.append(node("p", view.pendingVerification));
    if (view.error) content.append(node("p", view.error, "problem"));
    if (completed(view.status)) {
      if (view.diagnostics) addCopyDiagnostics(promptActions, content, view.diagnostics);
      // A startup error can happen before any action is selected. Let the user retry it.
      if (!view.action) {
        const retry = button("Return to actions", "primary");
        retry.onclick = () => resumeActions(view).catch(error => showConnection(error.message));
        promptActions.append(retry);
      }
    }
    if (view.status === "stopping") content.append(node("p", "Waiting for the operation to exit and release its locks."));
    return;
  }
  if (prompt.kind === "finish-deletion") return;
  title.textContent = prompt.label;
  if (prompt.message) content.append(node("p", prompt.message, prompt.kind === "form" ? "problem" : ""));
  if (prompt.kind === "actions") {
    renderActions(content, prompt);
  } else if (prompt.kind === "environment") {
    content.append(node("p", "Use the main menu to create or open an environment before continuing."));
  } else if (prompt.kind === "form") {
    renderSettings(content, prompt);
  } else if (prompt.kind === "teardown") {
    renderTeardown(content, prompt);
  } else if (prompt.kind === "passphrase-pair") {
    renderPassphrasePair(content, prompt);
  } else if (prompt.kind === "confirm") {
    for (const option of prompt.options) {
      const control = button(option.label, option.value === "yes" ? "primary" : "outline");
      if (option.value === prompt.default) control.id = "wizard-continue";
      control.addEventListener("click", () => answer(prompt, option.value));
      promptActions.append(control);
    }
  } else {
    renderSingleInput(content, prompt);
  }
  if (prompt.kind !== "actions") startCountdown(prompt);
}

function renderSignIn(text) {
  if (authText === text) return;
  authText = text;
  get("sign-in").hidden = !text;
  const links = get("sign-in-actions");
  links.replaceChildren();
  get("sign-in-output").textContent = clean(text);
  const urls = clean(text).match(/https:\/\/[^\s<>"']+/g) || [];
  const providerLinks = new Map();
  for (const candidate of urls) {
    try {
      const url = new URL(candidate.replace(/[).,]+$/, ""));
      const host = url.hostname;
      if (host.endsWith(".awsapps.com") || host.endsWith(".amazonaws.com") ||
          (/^[a-z0-9-]+\.signin\.aws$/.test(host) && url.pathname === "/platform/authorize")) {
        // AWS CLI lists the device URL that fills in the code last.
        providerLinks.set("AWS", url);
      } else if (host === "github.com" && url.pathname === "/login/device") {
        providerLinks.set("GitHub", url);
      }
    } catch {
      // Provider output is still available as text.
    }
  }
  for (const [provider, url] of providerLinks) {
    const link = node("a", `Open ${provider} sign-in`, "button primary");
    link.href = url.href;
    link.target = "_blank";
    link.rel = "noopener noreferrer";
    links.append(link);
  }
}

const iconPaths = {
  stack: "M12 2 2 7l10 5 10-5-10-5ZM2 12l10 5 10-5M2 17l10 5 10-5",
  database: "M20 6c0 2.2-3.6 4-8 4S4 8.2 4 6m16 0c0-2.2-3.6-4-8-4S4 3.8 4 6m16 0v12c0 2.2-3.6 4-8 4s-8-1.8-8-4V6m16 6c0 2.2-3.6 4-8 4s-8-1.8-8-4",
  key: "M21 3a5 5 0 0 0-6.2 7.8L3 22v-5l9.9-9.9A5 5 0 0 1 21 3Zm-2 3h.01",
  shield: "M12 22c-5-2-8-5.5-8-10V5l8-3 8 3v7c0 4.5-3 8-8 10Zm-4-10 3 3 5-5",
  route: "M3 5h18v14H3zM3 9h18m-14 5 3 2-3 2m6 0h4",
  terminal: "M3 5h18v14H3zm4 5 3 3-3 3m6 0h4",
  globe: "M22 12a10 10 0 1 0-20 0 10 10 0 0 0 20 0ZM2 12h20M12 2c3 3 4 6 4 10s-1 7-4 10c-3-3-4-6-4-10s1-7 4-10Z",
  mail: "M3 5h18v14H3zm0 1 9 7 9-7",
  activity: "M2 12h4l3-9 5 18 3-9h5",
  identity: "M20 21v-2a4 4 0 0 0-4-4H8a4 4 0 0 0-4 4v2m12-14a4 4 0 1 0-8 0 4 4 0 0 0 8 0Z",
  certificate: "M14 3H6a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V9Zm0 0v6h6M8 15l2 2 4-4",
};

function icon(name) {
  const ns = "http://www.w3.org/2000/svg";
  const svg = document.createElementNS(ns, "svg");
  const path = document.createElementNS(ns, "path");
  svg.setAttribute("viewBox", "0 0 24 24");
  svg.setAttribute("aria-hidden", "true");
  svg.setAttribute("focusable", "false");
  path.setAttribute("d", iconPaths[name] || iconPaths.stack);
  svg.append(path);
  return svg;
}

const resourceGroups = {
  acm: ["AWS Certificate Manager", "certificate"],
  apigatewayv2: ["Amazon API Gateway", "route"],
  apigateway: ["Amazon API Gateway", "route"],
  cloudflare: ["Cloudflare DNS", "globe"],
  cloudwatch: ["Amazon CloudWatch and EventBridge", "activity"],
  cognito: ["Amazon Cognito", "identity"],
  dynamodb: ["Amazon DynamoDB", "database"],
  iam: ["AWS IAM", "shield"],
  kms: ["AWS KMS", "key"],
  lambda: ["AWS Lambda", "terminal"],
  pulumi: ["Pulumi components", "stack"],
  random: ["Generated values", "key"],
  route53: ["Amazon Route 53", "globe"],
  s3: ["Amazon S3", "database"],
  secretsmanager: ["AWS Secrets Manager", "key"],
  ses: ["Amazon SES", "mail"],
  sesv2: ["Amazon SES", "mail"],
};

const resourceTypes = {
  "acm:Certificate": ["TLS certificate", "Secures the HTTPS endpoint."],
  "acm:CertificateValidation": ["Certificate validation", "Verifies domain ownership for the certificate."],
  "apigatewayv2:Api": ["API", "Receives requests to the application."],
  "apigatewayv2:ApiMapping": ["API mapping", "Connects a custom domain to an API stage."],
  "apigatewayv2:Authorizer": ["Authorizer", "Checks whether requests can access the API."],
  "apigatewayv2:DomainName": ["API custom domain", "Gives the API its public hostname."],
  "apigatewayv2:Integration": ["API integration", "Connects API requests to the backend."],
  "apigatewayv2:Route": ["API route", "Maps an HTTP method and path to an integration."],
  "apigatewayv2:Stage": ["API stage", "Serves a deployment of the API."],
  "cloudflare:DnsRecord": ["DNS record", "Publishes a hostname or certificate validation record."],
  "cloudwatch:EventRule": ["EventBridge rule", "Defines when to invoke the target."],
  "cloudwatch:EventTarget": ["EventBridge target", "Sends scheduled or matching events to a service."],
  "cloudwatch:LogGroup": ["Log group", "Collects application logs."],
  "cognito:UserPool": ["User pool", "Manages users and signs authentication tokens."],
  "cognito:UserPoolClient": ["App client", "Configures how the app signs in to the user pool."],
  "dynamodb:Table": ["DynamoDB table", "Stores application records."],
  "iam:Role": ["IAM role", "Defines an identity an AWS service or workload can assume."],
  "iam:RolePolicy": ["IAM role policy", "Defines what the role can do."],
  "kms:Key": ["KMS key", "Manages a key used for encryption or signing."],
  "lambda:Function": ["Lambda function", "Runs backend code in response to an invocation."],
  "lambda:Permission": ["Invocation permission", "Authorizes a source to invoke a Lambda function."],
  "pulumi:Stack": ["Pulumi stack", "Tracks the resources for this deployment."],
  "random:RandomBytes": ["Random bytes", "Generates bytes for the application."],
  "route53:Record": ["DNS record", "Publishes a hostname or certificate validation record."],
  "s3:Bucket": ["S3 bucket", "Stores objects."],
  "s3:BucketV2": ["S3 bucket", "Stores objects."],
  "secretsmanager:Secret": ["Secret", "Stores protected application configuration."],
  "secretsmanager:SecretVersion": ["Secret version", "Stores a version of the secret value."],
  "ses:EmailIdentity": ["Email identity", "Verifies an email address for sending."],
  "apexfission:StorageAndSigner": ["Verification storage and signer", "Groups the verification table and signing key."],
  "apexfission:TestHost": ["Email verification test host", "Groups the resources used by the demo."],
};

function words(value) {
  return value.replace(/([A-Z])([A-Z][a-z])/g, "$1 $2")
    .replace(/([a-z0-9])([A-Z])/g, "$1 $2").replace(/[-_]/g, " ");
}

function describeResource(resource) {
  const parts = resource.split("::");
  if (!parts[0].startsWith("urn:pulumi:") || parts.length < 4) {
    return {name: resource, type: "Resource", group: "Other resources", symbol: "stack"};
  }
  const [provider, module, kind] = parts[2].split("$").at(-1).split(":");
  const service = provider === "aws" ? module?.split("/")[0] : provider;
  const [group, symbol] = resourceGroups[service] || (provider === "aws" ?
    ["AWS " + words(service || "resources"), "stack"] : resourceGroups.pulumi);
  const [type, purpose] = resourceTypes[service + ":" + kind] || [words(kind || "Resource"), ""];
  return {name: parts.slice(3).join("::"), type, purpose, group, symbol};
}

function renderPlan(view) {
  const preview = get("preview");
  preview.hidden = !view.reviewed;
  if (!view.reviewed || planRun === view.run) return;
  planRun = view.run;
  const container = get("preview-changes");
  container.replaceChildren();
  const changes = view.changes || [];
  const count = view.total;
  get("preview-count").textContent = count === 0 ? "No resource operations planned." :
    count + (count === 1 ? " resource operation" : " resource operations") +
    (changes.length < count ? " · Showing the first " + changes.length : "");
  const groups = new Map();
  for (const {operation, resource} of changes) {
    const {name, type, purpose, group, symbol} = describeResource(resource);
    if (!groups.has(group)) {
      const section = node("section", "", "artifact-group");
      const heading = node("h3", group);
      const list = node("ul");
      section.append(heading, list);
      groups.set(group, list);
      container.append(section);
    }
    const item = node("li", "", "artifact");
    const picture = node("span", "", "artifact-icon");
    picture.append(icon(symbol));
    const details = node("details");
    const summary = node("summary", name);
    const urn = node("code", resource, "artifact-urn");
    details.append(summary, urn);
    const description = node("div", "", "artifact-info");
    description.append(node("strong", type), details);
    if (purpose) description.append(node("p", purpose));
    const label = words(operation);
    const badge = node("span", label.charAt(0).toUpperCase() + label.slice(1), "operation");
    badge.dataset.operation = operation;
    item.append(picture, description, badge);
    groups.get(group).append(item);
  }
}

function render(view) {
  current = view;
  get("dialog-target").textContent = view.prompt?.teardown?.name || deploymentTarget(view);
  window.renderEnvironmentMenu?.(view);
  get("project").textContent = view.title;
  get("action").textContent = actions[view.action] || "Deployment wizard";
  footer.hidden = false;
  stopControl.textContent = canClose(view) ? "Close wizard" : "Stop wizard";
  stopControl.classList.toggle("stop-wizard", !canClose(view));
  stopControl.disabled = view.status === "stopping";
  const status = get("status");
  status.dataset.status = view.status;
  status.classList.toggle("teardown-status", view.status === "complete" && ["destroy", "destroy-index"].includes(view.action));
  status.textContent = view.prompt ? "Waiting for you" : statuses[view.status];

  const phases = Array.from(get("phases").children);
  const active = phases.findIndex((step) => step.dataset.phase === view.phase);
  phases.forEach((step, index) => {
    const selected = index === active;
    const visited = (view.visited || []).includes(step.dataset.phase);
    step.hidden = !visited && (
      (step.dataset.phase === "preview" && view.action && !["deploy", "preview", "drift", "drift-index", "deploy-index", "preview-index"].includes(view.action)) ||
      (step.dataset.phase === "apply" && view.action && !["deploy","deploy-index","destroy-index"].includes(view.action))
    );
    step.classList.toggle("active", selected && view.status !== "complete");
    step.classList.toggle("passed", visited && (index < active || view.status === "complete"));
    if (selected && view.status === "running") step.setAttribute("aria-current", "step");
    else step.removeAttribute("aria-current");
  });
  renderPrompt(view);

  renderSignIn(view.signIn || "");
  renderPlan(view);

  const activity = view.activity || [];
  const serial = JSON.stringify(activity);
  if (serial !== activityKey) {
    activityKey = serial;
    const log = get("events");
    log.replaceChildren(...(activity.length ? activity.map((line) => node("li", clean(line))) :
      [node("li", "Waiting for the wizard to start.", "muted")]));
    log.scrollTop = log.scrollHeight;
  }
  window.updatePreviewWorkspace?.(view);
}

async function refresh() {
  if (closed) return;
  const response = await fetch("/api/state?after=" + revision, {headers: authHeaders});
  if (response.status === 401 || response.status === 403) {
    closed = true;
    resetCountdown();
    window.renderEnvironmentMenu?.(null);
    footer.hidden = true;
    get("status").textContent = "Session unavailable";
    get("panel-title").textContent = "Open the URL from your terminal";
    window.updatePreviewWorkspace?.({title: "Deployment wizard", closed: true});
    return;
  }
  if (response.status === 204) return;
  if (!response.ok) throw new Error("The local wizard is unavailable.");
  const view = await response.json();
  if (view.revision > revision) {
    showConnection("");
    if (view.locked && !get("dialog-target").textContent) get("dialog-target").textContent = deploymentTarget(view);
    renderVaultLock(Boolean(view.locked));
    if (!view.locked) render(view);
    revision = view.revision;
  }
}

async function resumeActions(view) {
  const response = await post("/api/actions", {revision:view.revision});
  if (!response.ok && response.status !== 409) throw new Error("Couldn’t reopen the action menu.");
  await refresh();
}

async function poll() {
  try {
    await refresh();
    if (!closed && !vaultLocked && current?.action && completed(current.status) && !current.prompt) {
      await resumeActions(current);
    }
  } catch {
    showConnection("Connection interrupted. Check the terminal. Retrying…");
  }
  if (!closed) setTimeout(poll, 400);
}

stopControl.addEventListener("click", async () => {
  const {run, phase, status} = current;
  const close = canClose(current);
  if (phase === "apply" && status === "running" && current.prompt?.kind !== "teardown" &&
      !(await confirmTarget(deploymentTarget(current), "Stop this operation?", "Changes already sent to the cloud may still finish."))) return;
  try {
    const response = await post("/api/stop", {run, close});
    if (response.status === 409) {
      await refresh();
      return;
    }
    if (!response.ok) throw new Error("The wizard couldn’t stop. Check the terminal.");
    if (close) {
      closed = true;
      sessionStorage.removeItem(sessionKey);
      resetCountdown();
      window.renderEnvironmentMenu?.(null);
      footer.hidden = true;
      showConnection("");
      get("interaction").replaceChildren(node("p", "Local session closed. You can close this tab."));
      window.updatePreviewWorkspace?.({title: current.title, closed: true});
    } else {
      await refresh();
    }
  } catch (error) {
    showConnection(error.message);
  }
});
// The first revision must reach the report and workspace renderers. Later
// polls can return 204 until the user answers the first prompt.
document.addEventListener("DOMContentLoaded", poll, {once: true});
