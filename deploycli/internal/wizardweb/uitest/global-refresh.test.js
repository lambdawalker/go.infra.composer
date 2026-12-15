const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");
const path = require("node:path");

function reportUI(fetch) {
  const controls = new Map();
  class Element {
    constructor() { this.children = []; this.classList = {remove(){}, toggle(){}}; }
    setAttribute() {} prepend() {} before() {} dispatchEvent() {}
    append(...items) { this.children.push(...items); }
    get firstElementChild() { return this.children[0]; }
    get text() { return [this.textContent, ...this.children.map(c => c.text ?? c)].join(" "); }
    querySelector() { return new Element(); }
    replaceChildren(...items) { this.children = items; }
  }
  const document = {
    body: new Element(), createElement: () => new Element(), createElementNS: () => new Element(),
    getElementById(id) {
      if (!controls.has(id)) controls.set(id, new Element());
      return controls.get(id);
    }
  };
  let tick;
  const window = {};
  const context = {layoutPreferences: () => ({read:async()=>undefined}), window, document, Event, fetch, authHeaders: {},
    setInterval(fn, delay) { assert.equal(delay, 60000); assert.equal(tick, undefined); tick = fn; return 1; },
    clearInterval(id) { if (id === 1) tick = undefined; },
  };
  vm.runInNewContext(fs.readFileSync(path.join(__dirname, "../ui/global-report.js"), "utf8"), context);
  return {window, controls, get tick() { return tick; }};
}

const current = {Deployment:"email-ibis", Repository:"owner/email", Name:"dev", Stack:"ibis-dev", Current:true};
const foreign = {Deployment:"test-fox", Repository:"owner/test", Name:"dev", Stack:"fox-dev", Attention:true};

test("startup, timer and manual refresh only check the active group", async () => {
  const urls = [];
  let release;
  const ui = reportUI(async url => {
    urls.push(url);
    if (urls.length === 1) await new Promise(resolve => { release = resolve; });
    return {ok:true, json:async () => [foreign, current]};
  });
  const {window, controls} = ui;
  window.updateGlobalReport({});
  assert.equal(ui.tick, undefined);
  assert.equal(urls.length, 0);
  window.updateGlobalReport({reportDeployment:"email-ibis"});
  window.updateGlobalReport({reportDeployment:"email-ibis"});
  ui.tick();
  controls.get("global-refresh").onclick();
  assert.equal(urls.length, 1);
  release();
  await new Promise(setImmediate);
  const cycle = ["/api/global-report?refresh=", "/api/global-report?refresh=email-ibis"];
  assert.deepEqual(urls, cycle);
  assert.match(controls.get("report-stacks").text, /ibis-dev/);
  assert.doesNotMatch(controls.get("report-stacks").text, /fox/);
  assert.match(controls.get("report-attention").text, /0 issues/);
  ui.tick();
  await new Promise(setImmediate);
  assert.deepEqual(urls, [...cycle, ...cycle]);
  window.updateGlobalReport(null);
  assert.equal(ui.tick, undefined);
  assert.equal(controls.get("report-stacks").text, "");
  assert.equal(controls.get("global-download").disabled, true);
});

test("a delayed live response cannot restore a previous deployment", async () => {
  let release;
  const ui = reportUI(async url => {
    if (url.endsWith("=email-ibis")) await new Promise(resolve => { release = resolve; });
    return {ok:true, json:async () => [current, foreign]};
  });
  ui.window.updateGlobalReport({reportDeployment:"email-ibis"});
  await new Promise(setImmediate);
  assert.match(ui.controls.get("report-stacks").text, /ibis-dev/);
  ui.window.updateGlobalReport({reportDeployment:"test-fox"});
  assert.equal(ui.controls.get("report-stacks").text, "");
  await new Promise(setImmediate);
  release();
  await new Promise(setImmediate);
  assert.equal(ui.controls.get("global-deployment").text, "test-fox");
  assert.match(ui.controls.get("report-stacks").text, /fox-dev/);
  assert.doesNotMatch(ui.controls.get("report-stacks").text, /ibis/);
  assert.match(ui.controls.get("report-attention").text, /1 issue/);
});
