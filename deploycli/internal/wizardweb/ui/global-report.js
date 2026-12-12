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
    const stacksTitle = element("h2","All stacks");
    stacksTitle.className = "stacks-title";
    stacksTitle.append(element("small",list.length + (list.length === 1 ? " stack" : " stacks")));
    content.append(stacksTitle);
    if (!list.length) content.append(element("p","No registered stacks in this scope."));
    const groups = new Map();
    for (const r of list) {
      const title = r.Repository + " / " + r.Deployment;
      if (!groups.has(title)) groups.set(title,[]);
      groups.get(title).push(r);
    }
    for (const title of [...groups.keys()].sort()) {
      const section = element("details","");
      section.open = true;
      section.className = "stack-cards";
      const {Repository, Deployment} = groups.get(title)[0];
      const repo = Repository.split("/").pop();
      const name = Deployment.startsWith(repo + "-") ? Deployment.slice(repo.length + 1) : Deployment;
      const heading = element("h3",repo + " / " + name);
      heading.title = title;
      const groupLabel = element("summary","");
      groupLabel.append(heading);
      section.append(groupLabel);
      content.append(section);
      for (const r of groups.get(title)) {
        const card = element("article","");
        card.className = "stack-card";
        card.classList.toggle("report-selected", selected === key(r));
        section.append(card);
        const summary = element("div","");
        summary.className = "stack-summary";
        const identity = element("div","");
        identity.className = "stack-identity";
        identity.append(element("h4",r.Name), element("code","Pulumi stack · " + (r.Stack || "Unrecorded")));
        identity.append(element("small","AWS region · " + (r.Region || "Unrecorded")),
          element("small","Recorded artifacts · " + (r.ArtifactCount ?? "Unrecorded")));
        card.append(identity,summary);
        const history = element("div","");
        history.className = "stack-history";
        if (r.Attempt || r.Changes) card.append(history);
        if (r.Attempt) {
          const attempt = r.Attempt;
          const report = element("button","");
          const outcome = element("span",attempt.outcome);
          outcome.className = "report-status " + (attempt.outcome === "succeeded" ? "good" : "warning");
          report.append("Last attempt · ",element("time",new Date(attempt.finishedAt).toLocaleString()), " · ",outcome);
          if (attempt.applyStatus) report.append(" · Apply " + attempt.applyStatus);
          if (r.AttemptPublication) report.append(" · " + r.AttemptPublication);
          report.className = "stack-report-link";
          report.title = "Download the saved deployment report";
          report.onclick = async () => {
            const index = r.Name === "Shared index";
            const params = new URLSearchParams({deployment:r.Deployment,env:index ? "shared-index" : r.Name,index:String(index),id:attempt.id});
            try {
              const response = await fetch("/api/global-report/attempt?" + params,{headers:authHeaders});
              if (!response.ok) throw new Error();
              const url = URL.createObjectURL(await response.blob());
              const link = element("a",""); link.href=url; link.download="deployment-" + attempt.id + ".html"; link.click();
              setTimeout(() => URL.revokeObjectURL(url),30000);
            } catch { get("global-time").textContent="Saved deployment report unavailable."; }
          };
          history.append(report);
        }
        if (r.Changes) {
          const counts = [["created","created"],["updated","updated"],["replaced","replaced"],["deleted","deleted"],["other","other"]]
            .filter(([key]) => r.Changes[key] > 0).map(([key,label]) => r.Changes[key] + " " + label);
          history.append(element("small","Last completed apply · " + (counts.join(" · ") || "No changes recorded")));
        }
        for (const [label,value] of [["Apply",r.Apply],["Endpoint",r.Health],["Discovery",r.Publication]]) {
          const field = element("div","");
          field.append(element("small",label));
          const status = element("span", value);
          const expected = r.Probe?.match(/expected HTTP (\d+)/)?.[1];
          const healthy = /^(Applied$|Directory valid$|ready$|Published ·|\d+ environments?$)/.test(value) ||
            (expected && value === "HTTP " + expected);
          const unknown = ["Unchecked","Unrecorded","checking"].includes(value);
          status.className = "report-status " + (healthy ? "good" : unknown ? "unknown" : "warning");
          field.append(status);
          const observed = label === "Endpoint" ? r.EndpointChecked : label === "Discovery" ? r.DiscoveryChecked : "";
          if (observed) field.append(element("small",new Date(observed).toLocaleString()));
          if (label === "Endpoint" && r.EndpointURL?.startsWith("https://")) {
            const link = element("a",r.Name === "Shared index" ? "Open directory" : "Open health endpoint");
            link.href=r.EndpointURL; link.target="_blank"; link.rel="noopener noreferrer"; field.append(link);
          }
          if (label === "Endpoint" && r.Probe) field.append(element("small",r.Probe));
          summary.append(field);
        }
        const checked = element("div","");
        checked.append(element("small","Last checked"), element("span",r.Checked ? new Date(r.Checked).toLocaleString() : "—"));
        summary.append(checked);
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
            const details = element("div","");
            details.className = "report-details";
            card.append(details);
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
  get("global-refresh").onclick = () => load(true);
  scope.onchange = render;
  get("global-download").onclick = () => {
    const copy = content.cloneNode(true);
    copy.querySelectorAll(".report-details").forEach(actions => actions.remove());
    for (const b of copy.querySelectorAll("button")) b.replaceWith(document.createTextNode(b.textContent === "Open stack" ? "" : b.textContent));
    const doc = document.implementation.createHTMLDocument("Global report");
    doc.body.append(element("h1","Global report"),element("p",(scope.value || "All registered deployments") + " · " + new Date().toLocaleString()),copy);
    const style = element("style","body{font:16px system-ui;margin:2rem}.stack-card{border:1px solid #aaa;border-radius:6px;padding:1rem;margin:.7rem 0;break-inside:avoid}.stack-summary{display:grid;grid-template-columns:repeat(4,1fr);gap:1rem;overflow-wrap:anywhere}.stack-summary small{display:block;color:#555}.stack-identity,.stack-history,.stacks-title{display:flex;align-items:center;gap:1rem;flex-wrap:wrap}.stack-identity h4{margin:0}.stack-history{margin-top:1rem}.stacks-title small{margin-left:auto;font-size:.8rem}@media(max-width:700px){.stack-summary{grid-template-columns:1fr 1fr}}");
    doc.head.append(style);
    const url = URL.createObjectURL(new Blob(["<!doctype html>",doc.documentElement.outerHTML],{type:"text/html"}));
    const a = element("a",""); a.href=url; a.download="global-report.html"; a.click();
    setTimeout(() => URL.revokeObjectURL(url),1000);
  };
})();
