"use strict";

const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

const script = fs.readFileSync(path.join(__dirname, "..", "ui", "workspace.js"), "utf8");
const panels = ["actions", "inputs", "folders", "overview", "topology", "console", "issues"];
const shared = {indexSelected: true};
const dev = {environment: "dev"};
const prompt = (kind, id) => ({prompt: {kind, id}});

function workspace(saved = new Map()) {
  const elements = new Map();
  let focused;
  let topologyActive = false;
  let cameraScope;

  class Element {
    children = [];
    attributes = new Map();
    dataset = {};
    classList = {add() {}, toggle() {}};

    append(...children) {
      for (const child of children) {
        if (child.parentNode) {
          const siblings = child.parentNode.children;
          siblings.splice(siblings.indexOf(child), 1);
        }
        child.parentNode = this;
        this.children.push(child);
      }
    }

    insertBefore(child, neighbor) {
      this.append(child);
      if (neighbor) this.children.splice(this.children.indexOf(neighbor), 0, this.children.pop());
    }

    prepend(child) {
      this.append(child);
      this.children.unshift(this.children.pop());
    }

    replaceChildren(...children) {
      for (const child of this.children) child.parentNode = null;
      this.children = [];
      this.append(...children);
    }

    contains(element) {
      for (let parent = element; parent; parent = parent.parentNode) {
        if (parent === this) return true;
      }
      return false;
    }

    setAttribute(name, value) { this.attributes.set(name, value); }
    getAttribute(name) { return this.attributes.get(name); }
    querySelector() { return null; }
    querySelectorAll() { return []; }
    addEventListener() {}
    focus() { focused = this; }
    showModal() { this.open = true; }
    close() { this.open = false; }
  }

  function get(id) {
    if (!elements.has(id)) elements.set(id, new Element());
    return elements.get(id);
  }

  const tablist = new Element();
  get("preview-workspace").querySelector = selector => selector === ".tabs" ? tablist : null;
  tablist.querySelectorAll = selector => selector === ".tab" ? tablist.children : [];
  get("preview-workspace").append(
    tablist, get("preview-interaction-slot"), get("actions-slot"), get("inputs-slot")
  );
  get("wizard").append(get("panel"), get("sign-in"));
  for (const id of ["prompt-actions", "sign-in-actions", "countdown", "stop"]) get("panel").append(get(id));
  get("vault-lock").append(get("lock-panel"));
  get("search").value = "";
  get("filter").value = "all";
  for (const panel of panels) {
    const tab = get(panel + "-tab");
    tab.id = panel + "-tab";
    const selected = panel === "inputs";
    tab.setAttribute("aria-controls", panel + "-panel");
    tab.setAttribute("aria-selected", String(selected));
    tab.tabIndex = selected ? 0 : -1;
    get(panel + "-panel").hidden = !selected;
    tablist.append(tab);
  }

  const document = {
    getElementById: get,
    createElement: () => new Element(),
    querySelector: selector => selector === "#vault-lock .lock-panel" ? get("lock-panel") : null,
    get activeElement() { return focused; }
  };
  const window = {
    addEventListener() {},
    createArtifactTopology: () => ({
      activate() { topologyActive = true; },
      deactivate() { topologyActive = false; },
      setArtifacts(_nodes, _project, viewScope) { cameraScope = viewScope; },
      setSelection() {}
    }),
    artifactHierarchy: () => new Map(),
    defaultTopologyHost: () => null
  };
  for (const phase of ["settings","connect","prepare","preview","apply"]) {
    const row = new Element(); row.dataset.phase = phase; row.textContent = phase; get("phases").append(row);
  }
  vm.runInNewContext(script, {bindIssueCopy() {}, layoutPreferences: scope => ({read:async()=>saved.get(scope), save:order=>saved.set(scope,order)}), window, document, actionProgress: require("../ui/action-progress.js")}, {filename: "workspace.js"});

  return {
    update(...parts) {
      window.updatePreviewWorkspace(Object.assign({run: 1, phase: "settings", status: "running"}, ...parts));
    },
    get,
    cameraScope() { return cameraScope; },
    order() { return tablist.children.map(tab=>tab.id); },
    moveLeft(panel) { get(panel+"-tab").onkeydown({altKey:true,shiftKey:true,key:"ArrowLeft",preventDefault(){}}); },
    select(panel) { get(panel + "-tab").onclick(); },
    press(panel, key) {
      let prevented = false;
      get(panel + "-tab").onkeydown({key, preventDefault() { prevented = true; }});
      assert.ok(prevented);
    },
    expect(selected) {
      for (const panel of panels) {
        const active = panel === selected;
        const tab = get(panel + "-tab");
        assert.equal(tab.getAttribute("aria-selected"), String(active), panel + " selection");
        assert.equal(tab.tabIndex, active ? 0 : -1, panel + " tab order");
        assert.equal(get(panel + "-panel").hidden, !active, panel + " visibility");
      }
      assert.equal(topologyActive, selected === "topology");
    }
  };
}

test("the topology camera follows both the selected workspace and the deployment scope", () => {
  const ui = workspace();
  const inventory = {project: "app", repository: "owner/app", environment: "dev",
    account: "account-a", region: "us-east-1", backend: "s3://state/first", stack: "app-dev", artifacts: []};
  function select(target, changes = {}) {
    ui.update(target, prompt("actions", 1), {inventory: {...inventory, ...changes}});
    return ui.cameraScope();
  }
  const devCamera = select(dev);
  assert.ok(devCamera);
  assert.notEqual(select(shared), devCamera);
  for (const change of [{account: "account-b"}, {region: "us-east-2"}, {backend: "s3://state/other"},
    {stack: "another-dev"}, {project: "other-app"}, {repository: "other/app"}]) {
    assert.notEqual(select(dev, change), devCamera);
  }
  assert.equal(select(dev, {revision: "new-preview"}), devCamera);
});

test("workspace switching restores each explicit tab choice and carries the active tab to a new target", () => {
  const ui = workspace();
  ui.update();
  ui.update(shared);
  ui.update(shared, prompt("actions", 1));
  ui.expect("actions");

  ui.select("inputs");
  ui.update(dev, prompt("actions", 2));
  ui.expect("inputs");
  ui.press("inputs", "ArrowRight");
  ui.press("overview", "ArrowRight");
  ui.expect("topology");

  ui.update(shared, prompt("actions", 3));
  ui.expect("inputs");
  ui.update(dev, prompt("actions", 4));
  ui.expect("topology");
});

test("switching from a result keeps the selected tab when Actions becomes ready", () => {
  const ui = workspace();
  ui.update(dev, prompt("actions", 1));
  ui.update(dev, {action: "preview", status: "complete"});
  ui.expect("overview");
  ui.select("console");

  ui.update(shared, {run: 2});
  ui.expect("console");
  ui.update(shared, {run: 2}, prompt("actions", 2));
  ui.expect("console");

  ui.update(shared, {run: 2, action: "preview-index"}, prompt("form", 3));
  ui.expect("inputs");
  ui.update(shared, {run: 2, action: "preview-index", status: "complete"});
  ui.expect("overview");
  ui.select("topology");

  ui.update(shared, {run: 3});
  ui.update(shared, {run: 3}, prompt("actions", 4));
  ui.expect("topology");
});

test("domain setup stays in a dialog without resetting the selected stack tab", () => {
  const ui = workspace();
  ui.update(shared, prompt("actions", 1));
  ui.select("topology");
  ui.update(shared, {prompt: {kind: "form", id: 2, modal: true}});
  ui.expect("topology");
  ui.update(shared, prompt("actions", 3));
  ui.expect("actions");
});

test("tab order belongs to each stack and survives reopening", async () => {
  const saved = new Map();
  let ui = workspace(saved);
  ui.update(dev);
  const defaults = ui.order();
  ui.moveLeft("topology");
  const custom = ui.order();
  assert.notDeepEqual(custom, defaults);
  ui.update(shared);
  assert.deepEqual(ui.order(), defaults);
  ui.update(dev);
  assert.deepEqual(ui.order(), custom);
  ui = workspace(saved);
  ui.update(dev);
  await new Promise(setImmediate);
  assert.deepEqual(ui.order(), custom);
});

test("Overview shows the finished action in its status card until returning to Actions", () => {
  for (const status of ["complete", "failed", "cancelled"]) {
    const ui = workspace();
    ui.update(dev, {action:"drift", status});
    assert.equal(ui.get("panel").parentNode, ui.get("overview-action-outcome"));
    assert.equal(ui.get("overview-progress-content").hidden, true);
    assert.equal(ui.get("overview-status-title").textContent, "Action result");
    ui.update(dev, prompt("actions", 2));
    assert.equal(ui.get("panel").parentNode, ui.get("actions-slot"));
    assert.equal(ui.get("overview-progress-content").hidden, false);
  }
});

test("idle Overview follows the latest deployment or teardown by finish time", () => {
  const ui = workspace();
  const first = {operation:"deploy", outcome:"succeeded", finishedAt:"2026-12-12T01:00:00Z"};
  const teardown = {...first, operation:"destroy", applyStatus:"succeeded", finishedAt:"2026-12-12T02:00:00Z"};
  ui.update(dev, prompt("actions", 1), {deploymentHistory:[first,teardown]});
  assert.equal(ui.get("overview-status-title").textContent, "Latest teardown");
  assert.match(ui.get("overview-status-detail").textContent, /Resources removed/);
  ui.update(dev, prompt("actions", 2), {deploymentHistory:[teardown,{...first,finishedAt:"2026-12-12T03:00:00Z"}]});
  assert.equal(ui.get("overview-status-title").textContent, "Latest deployment");
});

test("removal review stays in the modal through repeated updates and all confirmation steps", () => {
  const ui = workspace();
  ui.update(dev, prompt("actions", 10));
  ui.update(dev, {action:"destroy-all"});
  for (const id of [11, 11, 12, 13]) {
    ui.update(dev, {action:"destroy-all"}, prompt("teardown", id));
    assert.equal(ui.get("workspace-dialog").open, true);
    assert.equal(ui.get("panel").parentNode, ui.get("dialog-content"));
  }
});

test("settings and modal prompts return their controls to the current panel", () => {
  const ui = workspace();
  ui.update(dev, prompt("form", 1));
  assert.equal(ui.get("prompt-actions").parentNode, ui.get("settings-controls-bottom"));
  assert.equal(ui.get("stop").parentNode, ui.get("settings-controls-bottom"));
  ui.select("folders");
  ui.expect("folders");
  ui.update(dev, prompt("confirm", 2));
  assert.equal(ui.get("stop").parentNode, ui.get("dialog-actions"));
  ui.update(dev, {action:"deploy"});
  assert.equal(ui.get("stop").parentNode, ui.get("overview-controls"));
  assert.equal(ui.get("settings-controls-bottom").hidden, true);
});


test("a completed run returns to a usable action menu with Overview still selected", () => {
  const ui = workspace();
  ui.update(dev, {action:"deploy", status:"complete"});
  ui.update(dev, {run:2});
  ui.update(dev, {run:2}, prompt("actions", 7));
  ui.expect("overview");
  assert.equal(ui.get("overview-status-title").textContent, "Action result");
  assert.equal(ui.get("panel").parentNode, ui.get("actions-slot"));
  ui.select("actions");
  ui.expect("actions");
});

test("a new plan takes precedence over the prior teardown badge", () => {
  for (const [target, action] of [[shared, "deploy-index"], [dev, "deploy"]]) {
    const ui = workspace();
    const inventory = {source:"teardown", artifacts:[]};
    ui.update(target, {inventory}, prompt("actions", 1));
    assert.equal(ui.get("plan-state").textContent, "Resources removed");
    ui.update(target, {action, inventory, phase:"connect"});
    assert.equal(ui.get("plan-state").textContent, "Preparing plan");
    assert.match(ui.get("inventory-source").textContent, /previous teardown/);
    ui.update(target, {action, inventory, reviewed:true});
    assert.equal(ui.get("plan-state").textContent, "Plan ready");
  }
});

test("verification exposes the check-specific stop control for both stack types", () => {
  for (const [target, action] of [[shared, "deploy-index"], [dev, "deploy"]]) {
    const ui = workspace();
    ui.update(target, {action, readiness:{id:1, attempt:2, method:"GET", expected:200}});
    assert.equal(ui.get("overview-controls").hidden, true);
    assert.equal(ui.get("readiness-check").hidden, false);
    assert.equal(typeof ui.get("stop-readiness").onclick, "function");
    ui.update(target, {action});
    assert.equal(ui.get("overview-controls").hidden, false);
    assert.equal(ui.get("readiness-check").hidden, true);
  }
});


test("teardown prerequisites open over the project teardown workspace", () => {
  const ui = workspace();
  ui.update(dev, {action:"destroy-all"}, prompt("form", 1));
  assert.equal(ui.get("workspace-dialog").open, true);
  assert.equal(ui.get("panel").parentNode, ui.get("dialog-content"));
  ui.update(dev, {action:"destroy-all"}, prompt("teardown", 2));
  assert.equal(ui.get("workspace-dialog").dataset.mode, "teardown");
});
