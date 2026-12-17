"use strict";

const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

function element(tag) {
  return {
    tag,
    children: [],
    attributes: {},
    append(child) { this.children.push(child); },
    setAttribute(name, value) { this.attributes[name] = value; },
  };
}

test("renders direct recorded dependencies and dependents as navigation targets", () => {
  const window = {};
  const document = {createElement: element};
  const code = fs.readFileSync(path.join(__dirname, "..", "ui", "artifact-dependencies.js"), "utf8");
  vm.runInNewContext(code, {window, document});

  const role = {key: "role", name: "Lambda role"};
  const fn = {key: "fn", name: "Host Lambda", dependencies: ["role", "role", "unknown", "fn"]};
  const permission = {key: "permission", name: "Invoke permission", dependencies: ["fn"]};
  const container = element("div");
  let selected;
  window.renderArtifactDependencies(container, fn, [role, fn, permission], target => { selected = target; });

  const [dependsOn, dependencyList, usedBy, userList] = container.children;
  assert.equal(dependsOn.textContent, "Depends on");
  assert.equal(usedBy.textContent, "Used by");
  assert.equal(dependencyList.children.length, 1);
  assert.equal(userList.children.length, 1);

  const dependencyButton = dependencyList.children[0].children[0];
  const userButton = userList.children[0].children[0];
  assert.equal(dependencyButton.textContent, role.name);
  assert.equal(userButton.textContent, permission.name);
  dependencyButton.onclick();
  assert.equal(selected, role);
  userButton.onclick();
  assert.equal(selected, permission);
});

test("relationship previews follow hover or keyboard focus without navigating, and clear on disposal", () => {
  const window = {};
  const document = {createElement: element};
  vm.runInNewContext(fs.readFileSync(path.join(__dirname, "..", "ui", "artifact-dependencies.js"), "utf8"), {window, document});
  const role = {key:"role", name:"Role"};
  const fn = {key:"fn", dependencies:["role"]};
  const permission = {key:"permission", dependencies:["fn"]};
  const container = element("div");
  let selection = fn, highlighted;
  const clear = window.renderArtifactDependencies(container, fn, [role, fn, permission],
    target => { selection = target; }, target => { highlighted = target; });
  const dependency = container.children[1].children[0].children[0];
  const user = container.children[3].children[0].children[0];
  dependency.onpointerenter();
  assert.equal(highlighted, role);
  assert.equal(selection, fn);
  dependency.onpointerleave();
  assert.equal(highlighted, null);
  dependency.onfocus();
  assert.equal(highlighted, role);
  user.onpointerenter();
  assert.equal(highlighted, permission);
  dependency.onblur();
  assert.equal(highlighted, permission, "blur must not clear a different hovered relationship");
  user.onfocus();
  user.onpointerleave();
  assert.equal(highlighted, permission, "keyboard focus survives pointer leave");
  user.onblur();
  assert.equal(highlighted, null);
  dependency.onpointerenter();
  dependency.onfocus();
  clear();
  assert.equal(highlighted, null, "rerendering details must clear a stale preview");
  assert.equal(selection, fn);
  dependency.onclick();
  assert.equal(selection, role, "click navigation is preserved");
});

test("section headings preview exactly their listed artifacts and share row focus cleanup", () => {
  const window = {};
  vm.runInNewContext(fs.readFileSync(path.join(__dirname, "..", "ui", "artifact-dependencies.js"), "utf8"),
    {window, document: {createElement: element}});
  const role = {key: "role"}, table = {key: "table"};
  const child = {key: "child", children: [{key: "grandchild"}]}, otherChild = {key: "other-child"};
  const selected = {key: "fn", dependencies: ["role", "table", "missing"], children: [child, otherChild]};
  const user = {key: "user", dependencies: ["fn"]}, otherUser = {key: "other-user", dependencies: ["fn"]};
  const container = element("div");
  let highlighted, navigated;
  const clear = window.renderArtifactDependencies(container, selected,
    [selected, role, table, user, otherUser, child, otherChild],
    artifact => { navigated = artifact; }, artifacts => { highlighted = artifacts; });
  const keys = () => Array.from(Array.isArray(highlighted) ? highlighted : highlighted ? [highlighted] : [], a => a.key);
  const titles = [container.children[0], container.children[2], container.children[4]];
  assert.equal(titles[2].textContent, "Subartifacts (2)");
  for (const [i, expected] of [[0, ["role", "table"]], [1, ["user", "other-user"]], [2, ["child", "other-child"]]]) {
    const title = titles[i];
    assert.equal(title.tabIndex, 0);
    title.onpointerenter();
    assert.deepEqual(keys(), expected);
    assert.equal(navigated, undefined, "group preview must not navigate");
    title.onpointerleave();
    assert.deepEqual(keys(), []);
    title.onfocus();
    assert.deepEqual(keys(), expected);
    title.onblur();
    assert.deepEqual(keys(), []);
  }
  titles[0].onfocus();
  const childButton = container.children[5].children[0].children[0];
  childButton.onpointerenter();
  assert.deepEqual(keys(), ["child"], "hovering a row overrides a focused group");
  childButton.onpointerleave();
  assert.deepEqual(keys(), ["role", "table"], "leaving restores the keyboard preview");
  titles[1].onpointerenter();
  titles[0].onblur();
  assert.deepEqual(keys(), ["user", "other-user"]);
  clear();
  assert.deepEqual(keys(), []);
  childButton.onclick();
  assert.equal(navigated, child);
});

test("empty relationship sections do not offer group previews", () => {
  const window = {};
  vm.runInNewContext(fs.readFileSync(path.join(__dirname, "..", "ui", "artifact-dependencies.js"), "utf8"),
    {window, document: {createElement: element}});
  const container = element("div");
  window.renderArtifactDependencies(container, {key: "fn"}, [], () => {}, () => assert.fail("empty preview"));
  for (const title of container.children.filter(child => child.tag === "h3")) {
    assert.equal(title.tabIndex, undefined);
    assert.equal(title.onpointerenter, undefined);
  }
});

test("bucket details keep ordinary dependencies visible and file links in closed disclosures", () => {
  const window = {};
  vm.runInNewContext(fs.readFileSync(path.join(__dirname, "..", "ui", "artifact-dependencies.js"), "utf8"),
    {window, document: {createElement: element}});
  const files = Array.from({length:10}, (_, i) => ({key:"file-"+i, dependencies:["web"]}));
  const policy = {key:"policy", dependencies:["web"]};
  const bucket = {key:"web", children:[policy,...files], files:new Set(files)};
  const container = element("div");
  let selected;
  window.renderArtifactDependencies(container,bucket,[bucket,...files,policy],item=>{selected=item;});
  for(const list of [container.children[3],container.children[5]]){
    assert.equal(list.children.length,2);
    assert.equal(list.children[0].children[0].textContent,"policy");
    const group=list.children[1].children[0];
    assert.equal(group.tag,"details");assert.ok(!group.open);
    assert.equal(group.children[0].textContent,"10 S3 files");
    group.children[1].children[9].children[0].onclick();
    assert.equal(selected,files[9]);
  }
});
