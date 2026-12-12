const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");
const path = require("node:path");

test("startup, timer and manual refresh share one live check", async () => {
  const controls = new Map();
  class Element {
    constructor() { this.value = ""; this.classList = {remove(){}, toggle(){}}; }
    setAttribute() {} prepend() {} append(first) { this.firstElementChild ??= first; } before() {} add() {} dispatchEvent() {}
    querySelector() { return new Element(); }
    replaceChildren(first) { this.firstElementChild = first; }
  }
  const document = {
    body: new Element(), createElement: () => new Element(), createElementNS: () => new Element(),
    getElementById(id) {
      if (!controls.has(id)) controls.set(id, new Element());
      return controls.get(id);
    }
  };
  let tick, stopped = false, release;
  const urls = [], window = {};
  const context = {layoutPreferences: () => ({read:async()=>undefined}), window, document, Event, Option: Element, authHeaders: {},
    setInterval(fn, delay) { assert.equal(delay, 60000); assert.equal(tick, undefined); tick = fn; return 1; },
    clearInterval(id) { stopped = id === 1; },
    async fetch(url) {
      urls.push(url);
      if (urls.length === 1) await new Promise(resolve => { release = resolve; });
      return {ok: true, json: async () => [{Deployment: "dev", Repository: "owner/project", Name: "stack"}]};
    }
  };
  vm.runInNewContext(fs.readFileSync(path.join(__dirname, "../ui/global-report.js"), "utf8"), context);
  window.updateGlobalReport({});
  window.updateGlobalReport({});
  tick();
  controls.get("global-refresh").onclick();
  assert.equal(urls.length, 1);
  release();
  await new Promise(setImmediate);
  const cycle = ["/api/global-report?refresh=", "/api/global-report?refresh=dev"];
  assert.deepEqual(urls, cycle);
  tick();
  await new Promise(setImmediate);
  assert.deepEqual(urls, [...cycle, ...cycle]);
  window.updateGlobalReport(null);
  assert.equal(stopped, true);
});
