"use strict";
(() => {
  const get = id => document.getElementById(id);
  const panel = get("global-report"), scope = get("global-scope"), content = get("global-content");
  let rows = [], selected = "", state, generation = 0;
  function element(tag, text) {
    const el = document.createElement(tag);
    el.textContent = text;
    return el;
  }
  const key = row => row.Deployment + "/" + row.Name;
  function close() {
    generation++;
    panel.hidden = true;
    document.body.classList.remove("global-report-open");
    get("environment-tabs").dispatchEvent(new Event("report-visibility"));
  }
  window.closeGlobalReport = close;
  window.updateGlobalReport = view => {
    state = view;
    get("global-tab").hidden = !view;
    if (!view) { close(); rows = []; content.replaceChildren(); scope.replaceChildren(); }
  };
  async function request(live) {
    const response = await fetch("/api/global-report?refresh=" + encodeURIComponent(live), {headers:authHeaders});
    if (!response.ok) throw new Error("Could not read the deployment registry.");
    return response.json();
  }
  async function load(live) {
    const id = ++generation;
    get("global-time").textContent = live ? "Checking stack status…" : "Reading saved status…";
    try {
      const saved = await request("");
      if (id !== generation) return;
      rows = saved;
      const previous = scope.value;
      scope.replaceChildren(new Option("All registered deployments", ""));
      for (const name of new Set(rows.map(row => row.Deployment))) scope.add(new Option(name, name));
      scope.value = previous;
      render();
      if (live) {
        const names = [...new Set(visible().map(row => row.Deployment))];
        for (const name of names) {
          try {
            const fresh = await request(name);
            if (id !== generation) return;
            rows = rows.filter(row => row.Deployment !== name).concat(fresh);
          } catch {
            if (id !== generation) return;
            for (const row of rows.filter(row => row.Deployment === name)) {
              row.Health = "Unable to refresh"; row.Attention = true;
            }
          }
          render();
        }
      }
      get("global-time").textContent = (live ? "Last refreshed " : "Saved status loaded ") + new Date().toLocaleTimeString();
    } catch (err) { if (id === generation) get("global-time").textContent = err.message; }
  }
  function open(live) {
    if (!state) return;
    panel.hidden = false;
    document.body.classList.add("global-report-open");
    get("environment-tabs").dispatchEvent(new Event("report-visibility"));
    if (live || !rows.length) load(live); else render();
  }
  function visible() {return rows.filter(row => !scope.value || scope.value === row.Deployment);}
  function render() {
    content.replaceChildren(element("h2","Needs attention"));
    const list = visible(), issues = list.filter(row => row.Attention);
    if (!issues.length) {
      const empty = element("p","No recorded issues.");
      empty.className = "report-clear";
      content.append(empty);
    }
    for (const r of issues) {
      const b = element("button",r.Deployment + " / " + r.Name + " — " + r.Health + " · " + r.Publication);
      b.className = "report-issue";
      b.onclick = () => {selected = key(r); render(); content.querySelector(".report-selected")?.scrollIntoView({block:"nearest"});};
      content.append(b);
    }
    content.append(element("h2","All stacks"));
    if (!list.length) content.append(element("p","No registered stacks in this scope."));
    const groups = new Map();
    for (const r of list) {
      const title = r.Repository + " / " + r.Deployment;
      if (!groups.has(title)) groups.set(title,[]);
      groups.get(title).push(r);
    }
    for (const title of [...groups.keys()].sort()) {
      const section = element("section",""), table = element("table","");
      section.className = "report-group";
      const {Repository, Deployment} = groups.get(title)[0];
      const repo = Repository.split("/").pop();
      const name = Deployment.startsWith(repo + "-") ? Deployment.slice(repo.length + 1) : Deployment;
      const heading = element("h3",repo + " / " + name);
      heading.title = title;
      section.append(heading,table); content.append(section);
      const head = table.createTHead().insertRow();
      for (const col of ["Stack","Last recorded apply","Endpoint health","Discovery","Last checked"]) head.append(element("th",col));
      for (const r of groups.get(title)) {
        const tr = table.insertRow();
        tr.classList.toggle("report-selected", selected === key(r));
        tr.insertCell().append(element("strong",r.Name));
        for (const value of [r.Apply,r.Health,r.Publication]) {
          const status = element("span", value);
          const expected = r.Probe?.match(/expected HTTP (\d+)/)?.[1];
          const healthy = /^(Applied$|Directory valid$|ready$|Published ·|\d+ environments?$)/.test(value) ||
            (expected && value === "HTTP " + expected);
          const unknown = ["Unchecked","Unrecorded","checking"].includes(value);
          status.className = "report-status " + (healthy ? "good" : unknown ? "unknown" : "warning");
          tr.insertCell().append(status);
        }
        const stamp = tr.insertCell();
        stamp.className = "report-stamp";
        stamp.textContent = r.Checked ? new Date(r.Checked).toLocaleString() : "—";
        const details = table.insertRow().insertCell();
        details.colSpan = 5; details.className = "report-details";
        details.append(element("p","Pulumi stack · " + (r.Stack || "Unrecorded")));
        if (r.Probe) details.append(element("p",r.Probe));
        if (r.Current && ((state.indexSelected && r.Name === "Shared index") || (!state.indexSelected && state.environment === r.Name))) {
          const output = element("button","View process output");
          output.onclick = () => { close(); get("console-tab").click(); };
          details.append(output);
        }
        if (r.Current) {
          const active = () => state?.indexSelected ? r.Name === "Shared index" : state?.environment === r.Name;
          const canSwitch = state?.prompt?.kind === "actions" || ["complete","failed","cancelled"].includes(state?.status);
          if (active() || canSwitch) {
            const navigate = async topology => {
              try {
                if (!active()) {
                  const index = r.Name === "Shared index";
                  const res = await post("/api/environment", {id:state.prompt?.id ?? state.revision, mode:index ? "index" : "open", name:index ? "" : r.Name});
                  if (!res.ok) throw new Error();
                  await refresh();
                  if (!active()) throw new Error();
                }
                close();
                if (topology) get("topology-tab").click();
              } catch {
                get("global-time").textContent = "Unable to open " + r.Name + ".";
              }
            };
            for (const [label,topology] of [["View topology",true],["Open stack",false]]) {
              const action = element("button",label);
              action.setAttribute("aria-label",label + " · " + r.Name);
              action.onclick = () => navigate(topology);
              details.append(action);
            }
          }
        }
      }
    }
  }
  get("global-tab").onclick = () => open(false);
  get("generate-global").onclick = () => { get("main-menu-toggle").click(); open(true); };
  get("global-return").onclick = close;
  get("global-refresh").onclick = () => load(true);
  scope.onchange = render;
  get("global-download").onclick = () => {
    const copy = content.cloneNode(true);
    copy.querySelectorAll(".report-details button").forEach(button => button.remove());
    for (const b of copy.querySelectorAll("button")) b.replaceWith(document.createTextNode(b.textContent === "Open stack" ? "" : b.textContent));
    const doc = document.implementation.createHTMLDocument("Global report");
    doc.body.append(element("h1","Global report"),element("p",(scope.value || "All registered deployments") + " · " + new Date().toLocaleString()),copy);
    const style = element("style","body{font:16px system-ui;margin:2rem}table{border-collapse:collapse;width:100%}td,th{padding:.6rem;border-bottom:1px solid #aaa;text-align:left}");
    doc.head.append(style);
    const url = URL.createObjectURL(new Blob(["<!doctype html>",doc.documentElement.outerHTML],{type:"text/html"}));
    const a = element("a",""); a.href=url; a.download="global-report.html"; a.click();
    setTimeout(() => URL.revokeObjectURL(url),1000);
  };
})();
