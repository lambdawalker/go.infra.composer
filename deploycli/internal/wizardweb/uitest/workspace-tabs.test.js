"use strict";

const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

const script = fs.readFileSync(path.join(__dirname, "..", "ui", "workspace.js"), "utf8");
const panels = ["actions", "inputs", "overview", "topology", "console"];
const shared = {indexSelected: true};
const dev = {environment: "dev"};
const prompt = (kind, id) => ({prompt: {kind, id}});

function workspace() {
  const elements = new Map();
  let focused;
  let topologyActive = false;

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
      setArtifacts() {},
      setSelection() {}
    }),
    artifactHierarchy: () => new Map(),
    defaultTopologyHost: () => null
  };
  for (const phase of ["settings","connect","prepare","preview","apply"]) {
    const row = new Element(); row.dataset.phase = phase; row.textContent = phase; get("phases").append(row);
  }
  vm.runInNewContext(script, {window, document, actionProgress: require("../ui/action-progress.js")}, {filename: "workspace.js"});

  return {
    update(...parts) {
      window.updatePreviewWorkspace(Object.assign({run: 1, phase: "settings", status: "running"}, ...parts));
    },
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
  ui.expect("actions");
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
