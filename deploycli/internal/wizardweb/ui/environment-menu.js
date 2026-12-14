"use strict";

(() => {
  const get = id => document.getElementById(id);
  const node = (tag, text) => {
    const element = document.createElement(tag);
    if (text) element.textContent = text;
    return element;
  };
  const menu = get("environment-menu");
  const toggle = get("main-menu-toggle");
  const items = get("main-menu-items");
  const tabs = get("environment-tabs");
  const projectMenu = get("project-menu-section");
  const removeAll = projectMenu.querySelector("button");
  const dialog = get("environment-dialog");
  const fields = get("environment-dialog-fields");
  const error = get("environment-dialog-error");
  const submit = get("environment-submit");
  const atActionMenu = state => state?.status === "running" && state.prompt?.kind === "actions";
  const selectable = state => atActionMenu(state) ||
    (state?.status === "running" && state.prompt?.kind === "environment") ||
    (state && ["complete", "failed", "cancelled"].includes(state.status));
  const selectionID = state => state.prompt?.id ?? state.revision;
  let view;
  let request;
  let tabsKey;

  function showMenu(show, focus = false) {
    items.hidden = !show;
    toggle.setAttribute("aria-expanded", String(show));
    if (focus) (show ? items.querySelector("button") : toggle).focus();
  }

  function showDialog(mode) {
    if (!selectable(view)) return;
    pauseCountdown();
    request = {mode, id: selectionID(view)};
    showMenu(false);
    error.hidden = true;
    fields.replaceChildren();
    get("environment-dialog-title").textContent = {
      new: "New Environment", open: "Open Environment",
    }[mode];
    submit.textContent = mode === "new" ? "Create" : "Open";
    submit.disabled = false;
    if (mode === "new") {
      const label = node("label", "Environment name");
      const input = node("input");
      input.name = "environment";
      input.type = "text";
      input.required = true;
      input.maxLength = 31;
      input.placeholder = "e.g. dev";
      input.autocomplete = "off";
      input.spellcheck = false;
      label.append(input);
      fields.append(label, node("p", "Use lowercase letters, digits, or hyphens. Start with a letter."));
    } else {
      const environments = view.environments || [];
      const deployed = environments.filter(environment => environment.status === "deployed");
      const saved = environments.filter(environment => environment.status !== "deployed");
      const initial = environments.some(environment => environment.name === view.environment)
        ? view.environment : (deployed[0] || saved[0])?.name;
      for (const [title, options] of [["Recorded deployments", deployed], ["Saved setups", saved]]) {
        if (!options.length) continue;
        const list = node("fieldset");
        list.append(node("legend", title));
        for (const environment of options) {
          const row = node("label");
          row.className = "environment-option";
          const input = node("input");
          input.type = "radio";
          input.name = "environment";
          input.value = environment.name;
          input.required = true;
          input.checked = environment.name === initial;
          row.append(input, node("strong", environment.name));
          if (environment.status === "draft") row.append(node("small", "Draft"));
          list.append(row);
        }
        fields.append(list);
      }
      if (!environments.length) {
        fields.append(node("p", "No environments saved for this project yet. Use New Environment to get started."));
        submit.disabled = true;
      }
    }
    const updateTarget = () => {
      const input = fields.querySelector('input[type="text"], input:checked');
      get("environment-dialog-target").textContent = input?.value || (mode === "new" ? "New environment" : "No selection");
    };
    fields.oninput = updateTarget;
    updateTarget();
    dialog.showModal();
    (fields.querySelector("input[type=text], input:checked") || get("environment-cancel")).focus();
  }

  toggle.addEventListener("click", () => {
    if (selectable(view)) showMenu(items.hidden, true);
  });
  items.addEventListener("click", event => {
    const option = event.target.closest("[data-environment-mode]");
    if (option === removeAll) startTeardown();
    else if (option) showDialog(option.dataset.environmentMode);
  });
  get("open-material-lab").addEventListener("click", () => showMenu(false, true));
  document.addEventListener("pointerdown", event => {
    if (!menu.contains(event.target)) showMenu(false);
  });
  menu.addEventListener("keydown", event => {
    if (event.key === "Escape" && !items.hidden) {
      event.preventDefault();
      showMenu(false, true);
    }
  });
  get("environment-cancel").addEventListener("click", () => dialog.close());
  dialog.addEventListener("close", () => {
    request = undefined;
    if (!toggle.disabled) toggle.focus();
  });
  get("environment-dialog-form").addEventListener("submit", async event => {
    event.preventDefault();
    if (!request || submit.disabled) return;
    const selection = request;
    const name = String(new FormData(event.currentTarget).get("environment") || "").trim();
    error.hidden = true;
    submit.disabled = true;
    try {
      const response = await post("/api/environment", {...selection, name});
      if (!response.ok) throw new Error((await response.text()).trim());
      if (request === selection && dialog.open) dialog.close();
      await refresh();
    } catch (err) {
      if (request !== selection) return;
      error.textContent = err.message || "Couldn’t select this environment.";
      error.hidden = false;
    } finally {
      if (request === selection) submit.disabled = false;
    }
  });

  const loading = get("teardown-loading");
  let pendingTeardown;
  loading.addEventListener("cancel", event => event.preventDefault());
  function syncTeardownLoading(state) {
    if (!pendingTeardown) return;
    const originalMenu = state?.prompt?.kind === "actions" && state.prompt.id === pendingTeardown.id;
    if (!state || state.run !== pendingTeardown.run || state.status !== "running" ||
        (state.deletion && state.deletion.id !== pendingTeardown.previousReport) || (state.prompt?.kind === "actions" && !originalMenu)) {
      pendingTeardown = null;
    }
    // Sign-in and prerequisite prompts need the keyboard before review can continue.
    const waiting = pendingTeardown && !state.signIn && (!state.prompt || originalMenu);
    if (waiting && !loading.open) loading.showModal();
    if (!waiting && loading.open) loading.close();
  }

  async function startTeardown() {
    if (pendingTeardown || !atActionMenu(view) || removeAll.disabled) return;
    pauseCountdown();
    showMenu(false, true);
    const intent = {id:selectionID(view), run:view.run, previousReport:view.deletion?.id};
    pendingTeardown = intent;
    window.closeGlobalReport?.();
    renderTabs(view, false);
    renderDeletion(view.deletion);
    syncTeardownLoading(view);
    try {
      const response = await post("/api/project-teardown", {id:intent.id});
      if (!response.ok) throw new Error(response.status === 409 ? "The action menu changed. Open the removal review again." : (await response.text()).trim());
      await refresh();
    } catch (err) {
      if (pendingTeardown === intent) {
        pendingTeardown = null;
        if (loading.open) loading.close();
        renderTabs(view, Boolean(selectable(view)));
        renderDeletion(view?.deletion);
      }
      showConnection(err.message || "Couldn’t start teardown review.");
    }
  }

  function preparingTeardown(state) {
    return Boolean(pendingTeardown || (!state?.deletion && state?.action === "destroy-all" && state.status === "running"));
  }

  function renderTabs(state, available) {
    const deleting = preparingTeardown(state) || Boolean(state?.deletion && !state.deletion.finished);
    const names = (state?.openEnvironments || []).map(name => ({name, index: false}));
    if (state?.sharedIndex) names.unshift({name: "Shared index", index: true});
    const key = JSON.stringify([Boolean(state), names, state?.environment, state?.indexSelected, state?.sharedIndex, available, deleting]);
    if (key === tabsKey) return;
    tabsKey = key;
    const focused = tabs.contains(document.activeElement) ? document.activeElement.textContent : "";
    tabs.hidden = !state;
    tabs.querySelectorAll("[data-index]").forEach(tab => tab.remove());
    tabs.append(...names.map(({name, index}) => {
      const tab = node("button", name);
      tab.type = "button";
      tab.className = "environment-tab";
      tab.title = index ? "Shared index · " + state.sharedIndex.status : name;
      tab.dataset.index = String(index);
      const current = index ? state.indexSelected : !state.indexSelected && name === state.environment;
      if (current) tab.dataset.target = "current";
      tab.disabled = deleting || (!current && (!available || (index && state.prompt?.kind === "environment")));
      return tab;
    }));
    syncTabSelection();
    if (focused && available) {
      [...tabs.children].find(tab => tab.textContent === focused)?.focus();
    }
  }

  const deletionPanel = get("deletion-report");
  const deletionTab = node("button", "Project teardown");
  deletionTab.className = "environment-tab";
  deletionTab.type = "button";
  deletionTab.setAttribute("aria-controls", "deletion-report");
  let deletionID, deletionKey;
  function showDeletion(open) {
    deletionPanel.hidden = !open;
    document.body.classList.toggle("deletion-open", open);
    syncTabSelection();
  }
  let cleanupID, completedDeletionID;
  function renderDeletion(report) {
    const prompt = view?.prompt;
    const cleanup = get("deletion-finish");
    cleanup.hidden = prompt?.kind !== "finish-deletion";
    if (!cleanup.hidden && cleanupID !== prompt.id) {
      cleanupID = prompt.id;
      const review = get("deletion-confirmation"), open = get("deletion-open-confirm");
      review.hidden = true;
      open.setAttribute("aria-expanded","false");
      open.onclick = () => {
        review.hidden = !review.hidden;
        open.setAttribute("aria-expanded",String(!review.hidden));
        if (!review.hidden) get("deletion-confirm-name").focus();
      };
      const field = get("deletion-confirm-name"), confirm = get("deletion-confirm");
      field.value = "";
      confirm.disabled = true;
      get("deletion-confirm-label").textContent = "Type " + prompt.label + " to confirm.";
      field.oninput = () => {confirm.disabled = field.value !== prompt.label;};
      get("deletion-cancel").onclick = () => {
        field.value = "";
        confirm.disabled = true;
        review.hidden = true;
        open.setAttribute("aria-expanded", "false");
        open.focus();
      };
      confirm.onclick = () => answer(prompt, "remove " + field.value);
      get("deletion-keep").onclick = () => answer(prompt, "keep");
    }
    if (preparingTeardown(view)) {
      if (tabs.lastElementChild !== deletionTab) tabs.append(deletionTab);
      cleanup.hidden = true;
      get("deletion-meter").removeAttribute("value");
      get("deletion-percent").textContent = "Preparing teardown";
      get("deletion-targets").replaceChildren();
      get("deletion-output").textContent = (view.activity || []).join("\n");
      deletionKey = "";
      showDeletion(true);
      return;
    }
    if (report?.finished && !report.error) {
      deletionTab.remove();
      showDeletion(false);
      if (completedDeletionID !== report.id) {
        completedDeletionID = report.id;
        window.openGlobalReportAfterDeletion();
        get("global-tab").focus();
      }
      return;
    }
    if (!report) {
      deletionTab.remove();
      deletionKey = "";
      get("deletion-output").textContent = "";
      get("deletion-targets").replaceChildren();
      showDeletion(false);
      return;
    }
    if (tabs.lastElementChild !== deletionTab) tabs.append(deletionTab);
    const output = get("deletion-output");
    const log = [...(report.output || []), ...(report.error ? [report.error] : [])].join("\n");
    if (output.textContent !== log) {
      const follow = deletionID !== report.id || output.scrollHeight - output.clientHeight - output.scrollTop <= 8;
      output.textContent = log;
      if (follow) output.scrollTop = output.scrollHeight;
    }
    const key = JSON.stringify([report.id,report.targets,report.error]);
    if (deletionKey !== key) {
      deletionKey = key;
      const progress = report.targets.reduce((sum, target) => sum + target.progress, 0);
      get("deletion-meter").max = report.targets.length;
      get("deletion-meter").value = progress;
      get("deletion-percent").textContent = Math.floor(100 * progress / report.targets.length) + "%";
      const cards = report.targets.map(target => {
        const card = node("article");
        card.dataset.status = target.status;
        card.append(node("strong", target.stack), node("span", " · " + target.status));
        const steps = node("ol");
        steps.className = "deletion-substeps";
        function addStep(label, state, mark) {
          const row = node("li");
          row.dataset.state = state;
          const icon = node("span", mark);
          icon.setAttribute("aria-hidden", "true");
          row.append(icon, node("span", label));
          row.setAttribute("aria-label", state + ": " + label);
          steps.append(row);
        }
        for (const label of target.completedSteps || []) addStep(label, "Completed", "✓");
        if (target.step) {
          const stopped = target.status === "Stopped";
          addStep(target.step, stopped ? "Stopped" : "In progress", stopped ? "×" : "●");
        }
        if (steps.childElementCount) card.append(steps);
        if (target.status === "Resources removed") {
          card.append(node("p", "The resources in this stack have been removed. Pulumi still retains its history and configuration."),
            node("span", "To remove the stack completely, run "), node("code", "pulumi stack rm " + target.stack));
        }
        return card;
      });
      if (report.error) cards.push(node("p", report.error));
      get("deletion-targets").replaceChildren(...cards);
    }
    if (deletionID !== report.id) {
      deletionID = report.id;
      window.closeGlobalReport?.();
      showDeletion(true);
      deletionTab.focus();
    }
  }
  function syncTabSelection() {
    const reportOpen = !get("global-report").hidden;
    for (const tab of tabs.children) {
      const active = reportOpen ? tab.id === "global-tab" : !deletionPanel.hidden ? tab === deletionTab : tab.dataset.target === "current";
      if (active) tab.setAttribute("aria-current", "true");
      else tab.removeAttribute("aria-current");
    }
  }
  tabs.addEventListener("report-visibility", syncTabSelection);
  tabs.addEventListener("click", async event => {
    const tab = event.target.closest(".environment-tab");
    if (tab?.disabled) return;
    if (tab === deletionTab) {
      window.closeGlobalReport?.();
      showDeletion(true);
      return;
    }
    if (tab) showDeletion(false);
    if (tab?.id === "global-tab") return;
    if (tab) window.closeGlobalReport?.();
    if (!tab || !selectable(view) || (tab.dataset.index === "true" ? view.indexSelected : (!view.indexSelected && tab.textContent === view.environment))) return;
    pauseCountdown();
    try {
      const response = await post("/api/environment", {id: selectionID(view), mode: tab.dataset.index === "true" ? "index" : "switch", name: tab.dataset.index === "true" ? "" : tab.textContent});
      if (!response.ok && response.status !== 409) throw new Error((await response.text()).trim());
      await refresh();
    } catch (err) {
      showConnection(err.message || "Couldn’t switch environments.");
    }
  });

  window.renderEnvironmentMenu = state => {
    view = state;
    syncTeardownLoading(state);
    window.updateGlobalReport?.(state);
    menu.hidden = !state;
    const available = Boolean(selectable(state));
    toggle.disabled = !available;
    toggle.title = available ? "Main menu" : "Finish or stop the operation to change the environment";
    projectMenu.hidden = !state?.canRemoveAll;
    removeAll.disabled = !atActionMenu(state);
    removeAll.title = removeAll.disabled ? "Return to Actions to review project teardown" : "";
    renderTabs(state, available);
    renderDeletion(state?.deletion);
    if (toggle.disabled) {
      showMenu(false);
      if (dialog.open) dialog.close();
    } else if (dialog.open && request?.id !== selectionID(state)) {
      dialog.close();
    }
  };
})();
