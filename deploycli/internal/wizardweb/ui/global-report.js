"use strict";
(() => {
  const get = id => document.getElementById(id);
  const panel = get("global-report"), scope = get("global-scope"), content = get("global-content");
  const attention = get("report-attention"), stacks = get("report-stacks"), divider = get("report-divider");
  const widthPreference = layoutPreferences("global-report","attention-width");
  let widthEdited = false;
  widthPreference.read().then(value => {
    if (!widthEdited && Number.isFinite(Number(value))) resizeAttention(Number(value));
  });
  let widthPercent = 25, drag = null;
  function resizeAttention(percent) {
    widthPercent = Math.max(14, Math.min(50, percent));
    content.style.setProperty("--attention-width", widthPercent + "%");
    divider.setAttribute("aria-valuenow", String(Math.round(widthPercent)));
  }
  divider.onpointerdown = event => {
    if (event.button !== 0 || drag) return;
    widthEdited = true;
    divider.setPointerCapture(event.pointerId);
    drag = {id:event.pointerId, x:event.clientX, percent:widthPercent};
  };
  divider.onpointermove = event => {
    if (drag?.id === event.pointerId) {
      resizeAttention(drag.percent + 100 * (event.clientX - drag.x) / content.clientWidth);
    }
  };
  divider.onlostpointercapture = () => { if (drag) widthPreference.save(String(widthPercent)); drag = null; };
  divider.onkeydown = event => {
    const values = {ArrowLeft:widthPercent-1, ArrowRight:widthPercent+1, Home:14, End:50};
    if (!Object.hasOwn(values,event.key)) return;
    event.preventDefault();
    widthEdited = true;
    resizeAttention(values[event.key]);
    widthPreference.save(String(widthPercent));
  };
  let rows = [], selected = "", state, generation = 0;
  let refreshTimer = null, loading = false;
  function element(tag, text) {
    const el = document.createElement(tag);
    el.textContent = text;
    return el;
  }
  // Outlines from Google's Material Symbols Outlined. See ui/licenses/material-symbols.txt.
  // Inline paths travel with downloaded reports and work offline.
  const outlines = {
    inventory_2: "M800.0 880.0H160.0C120.0 880.0 80.0 844.0 80.0 800.0V679.6C80.0 650.8 97.2 626.0 120.0 612.0V160.0C120.0 116.0 164.0 80.0 200.0 80.0H760.0C796.0 80.0 840.0 116.0 840.0 160.0V612.0C862.8 626.0 880.0 650.8 880.0 679.6V800.0C880.0 844.0 840.0 880.0 800.0 880.0ZM760.0 160.0H200.0V600.0H760.0V160.0ZM800.0 680.0H160.0V800.0H800.0V680.0ZM360.0 480.0H600.0V400.0H360.0V480.0Z",
    public: "M480.0 880.0C259.20000000000005 880.0 80.0 700.8 80.0 480.0C80.0 259.20000000000005 259.20000000000005 80.0 480.0 80.0C700.8 80.0 880.0 259.20000000000005 880.0 480.0C880.0 700.8 700.8 880.0 480.0 880.0ZM160.0 480.0C160.0 504.4 163.2 528.4000000000001 168.4 551.2L359.6 360.0V320.0C359.6 276.0 395.6 240.0 439.6 240.0V162.79999999999995C282.4 182.79999999999995 160.0 317.20000000000005 160.0 480.0ZM715.6 264.0C705.1999999999999 296.4 675.6 320.0000000000001 639.6 320.0000000000001H599.6V440.0000000000001C599.6 462.0000000000001 581.6 480.00000000000006 559.6 480.00000000000006H319.6V560.0H399.6C421.6 560.0 439.6 578.0 439.6 600.0V680.0H519.6C563.6 680.0 599.6 716.0 599.6 760.0V776.4C716.8000000000001 729.2 800.0 614.0 800.0 480.0C800.0 396.79999999999995 767.6 320.79999999999995 715.6 264.0Z",
    account_tree: "M600 120V240H440V640H360V520H80V840H360V720H600V840H880V520H600V640H520V320H600V440H880V120ZM160 760V600ZM680 360V200ZM680 760V600ZM680 600H800V760H680ZM680 200H800V360H680ZM160 600H280V760H160Z",
    check_circle: "M424 296 706 578 650 634 424 408 310 522 254 466ZM480 80Q397 80 324.0 111.5Q251 143 197.0 197.0Q143 251 111.5 324.0Q80 397 80 480Q80 563 111.5 636.0Q143 709 197.0 763.0Q251 817 324.0 848.5Q397 880 480 880Q563 880 636.0 848.5Q709 817 763.0 763.0Q817 709 848.5 636.0Q880 563 880 480Q880 397 848.5 324.0Q817 251 763.0 197.0Q709 143 636.0 111.5Q563 80 480 80ZM480 160Q614 160 707.0 253.0Q800 346 800 480Q800 614 707.0 707.0Q614 800 480 800Q346 800 253.0 707.0Q160 614 160 480Q160 346 253.0 253.0Q346 160 480 160ZM480 480Q480 480 480.0 480.0Q480 480 480 480Q480 480 480.0 480.0Q480 480 480 480Q480 480 480.0 480.0Q480 480 480 480Q480 480 480.0 480.0Q480 480 480 480Z",
    cloud_done: "M414 280 640 506 582 564 413 395 329 479 272 422ZM260 160Q169 160 104.5 223.0Q40 286 40 377Q40 455 87.0 516.0Q134 577 210 594Q235 686 310.0 743.0Q385 800 480 800Q597 800 678.5 718.5Q760 637 760 520Q829 512 874.5 460.5Q920 409 920 340Q920 265 867.5 212.5Q815 160 740 160ZM260 240H740Q782 240 811.0 269.0Q840 298 840.0 340.0Q840 382 811.0 411.0Q782 440 740 440H680V520Q680 603 621.5 661.5Q563 720 480 720Q397 720 338.5 661.5Q280 603 280 520H260Q202 520 161.0 479.0Q120 438 120 380Q120 322 161.0 281.0Q202 240 260 240ZM480 480Q480 480 480.0 480.0Q480 480 480 480Q480 480 480.0 480.0Q480 480 480 480Q480 480 480.0 480.0Q480 480 480 480Q480 480 480.0 480.0Q480 480 480 480Q480 480 480.0 480.0Q480 480 480.0 480.0Q480 480 480.0 480.0Q480 480 480 480Z",
    deployed_code: "M440 183V457L200 596V322Q200 322 200.0 322.0Q200 322 200 322ZM520 183 760 322Q760 322 760.0 322.0Q760 322 760 322V596L520 457ZM480 526 717 663 480 800Q480 800 480.0 800.0Q480 800 480 800L243 663ZM160 252Q141 263 130.5 281.0Q120 299 120 321V639Q120 661 130.5 679.0Q141 697 160 708L440 869Q459 880 480.0 880.0Q501 880 520 869L800 708Q819 697 829.5 679.0Q840 661 840 639V321Q840 299 829.5 281.0Q819 263 800 252L520 91Q501 80 480.0 80.0Q459 80 440 91ZM480 480Q480 480 480.0 480.0Q480 480 480 480Q480 480 480.0 480.0Q480 480 480 480Q480 480 480.0 480.0Q480 480 480 480Q480 480 480.0 480.0Q480 480 480 480Q480 480 480.0 480.0Q480 480 480 480Q480 480 480.0 480.0Q480 480 480 480Z",
    download: "M480 320 280 520 336 578 440 474V800H520V474L624 578L680 520ZM240 160Q207 160 183.5 183.5Q160 207 160 240V360H240V240Q240 240 240.0 240.0Q240 240 240 240H720Q720 240 720.0 240.0Q720 240 720 240V360H800V240Q800 207 776.5 183.5Q753 160 720 160Z",
    expand_more: "M480 345 240 585 296 641 480 457 664 641 720 585Z",
    folder_open: "M160 160Q127 160 103.5 183.5Q80 207 80 240V720Q80 753 103.5 776.5Q127 800 160 800H400L480 720H800Q833 720 856.5 696.5Q880 673 880 640H447L367 720H160Q160 720 160.0 720.0Q160 720 160 720V240Q160 240 160.0 240.0Q160 240 160 240L256 560H940L837 217Q829 191 807.5 175.5Q786 160 760 160ZM244 240H760L832 480H316ZM244 240 316 480 244 240ZM160 640V720Q160 720 160.0 720.0Q160 720 160 720V640Z",
    layers: "M480 118 120 398 186 448 480 220 774 448 840 398ZM480 320 120 600 480 880 840 600ZM480 600ZM480 422 710 600 480 778 250 600Z",
    notifications_none: "M160 200V280H240V560Q240 643 290.0 707.5Q340 772 420 792V820Q420 845 437.5 862.5Q455 880 480.0 880.0Q505 880 522.5 862.5Q540 845 540 820V792Q620 772 670.0 707.5Q720 643 720 560V280H800V200ZM480 500Q480 500 480.0 500.0Q480 500 480.0 500.0Q480 500 480.0 500.0Q480 500 480 500ZM480 80Q447 80 423.5 103.5Q400 127 400 160H560Q560 127 536.5 103.5Q513 80 480 80ZM320 280H640V560Q640 626 593.0 673.0Q546 720 480.0 720.0Q414 720 367.0 673.0Q320 626 320 560Z",
    open_in_new: "M200 120Q167 120 143.5 143.5Q120 167 120 200V760Q120 793 143.5 816.5Q167 840 200 840H480V760H200Q200 760 200.0 760.0Q200 760 200 760V200Q200 200 200.0 200.0Q200 200 200 200H760Q760 200 760.0 200.0Q760 200 760 200V480H840V200Q840 167 816.5 143.5Q793 120 760 120ZM388 332 332 388 704 760H560V840H840V560H760V704Z",
    radio_button_unchecked: "M480 80Q397 80 324.0 111.5Q251 143 197.0 197.0Q143 251 111.5 324.0Q80 397 80 480Q80 563 111.5 636.0Q143 709 197.0 763.0Q251 817 324.0 848.5Q397 880 480 880Q563 880 636.0 848.5Q709 817 763.0 763.0Q817 709 848.5 636.0Q880 563 880 480Q880 397 848.5 324.0Q817 251 763.0 197.0Q709 143 636.0 111.5Q563 80 480 80ZM480 160Q614 160 707.0 253.0Q800 346 800 480Q800 614 707.0 707.0Q614 800 480 800Q346 800 253.0 707.0Q160 614 160 480Q160 346 253.0 253.0Q346 160 480 160Z",
    refresh: "M480 160Q346 160 253.0 253.0Q160 346 160.0 480.0Q160 614 253.0 707.0Q346 800 480 800Q549 800 612.0 771.5Q675 743 720 690V800H800V520H520V600H688Q656 656 600.5 688.0Q545 720 480 720Q380 720 310.0 650.0Q240 580 240 480Q240 380 310.0 310.0Q380 240 480 240Q557 240 619.0 284.0Q681 328 706 400H790Q762 294 676.0 227.0Q590 160 480 160Z",
    schedule: "M612 292 668 348 520 496V680H440V464ZM480 80Q397 80 324.0 111.5Q251 143 197.0 197.0Q143 251 111.5 324.0Q80 397 80 480Q80 563 111.5 636.0Q143 709 197.0 763.0Q251 817 324.0 848.5Q397 880 480 880Q563 880 636.0 848.5Q709 817 763.0 763.0Q817 709 848.5 636.0Q880 563 880 480Q880 397 848.5 324.0Q817 251 763.0 197.0Q709 143 636.0 111.5Q563 80 480 80ZM480 480Q480 480 480.0 480.0Q480 480 480 480Q480 480 480.0 480.0Q480 480 480 480Q480 480 480.0 480.0Q480 480 480 480Q480 480 480.0 480.0Q480 480 480 480ZM480 160Q613 160 706.5 253.5Q800 347 800 480Q800 613 706.5 706.5Q613 800 480 800Q347 800 253.5 706.5Q160 613 160 480Q160 347 253.5 253.5Q347 160 480 160Z",
  };
  function icon(name) {
    const ns = "http://www.w3.org/2000/svg";
    const svg = document.createElementNS(ns, "svg");
    svg.setAttribute("viewBox", "0 0 960 960");
    svg.setAttribute("width", "16");
    svg.setAttribute("height", "16");
    svg.setAttribute("aria-hidden", "true");
    svg.setAttribute("class", "report-icon");
    const path = document.createElementNS(ns, "path");
    path.setAttribute("d", outlines[name]);
    path.setAttribute("transform", "translate(0 960) scale(1 -1)");
    path.setAttribute("fill", "currentColor");
    svg.append(path);
    return svg;
  }
  const attentionToggle = get("attention-toggle");
  attentionToggle.append(icon("notifications_none"));
  attentionToggle.onclick = () => {
    attention.hidden = !attention.hidden;
    divider.hidden = attention.hidden;
    attentionToggle.classList.toggle("active", !attention.hidden);
    attentionToggle.setAttribute("aria-expanded", String(!attention.hidden));
    content.classList.toggle("attention-collapsed", attention.hidden);
  };
  panel.querySelector("h1").prepend(icon("cloud_done"));
  get("global-refresh").prepend(icon("refresh"));
  get("global-download").prepend(icon("download"));
  get("global-time").before(icon("schedule"));
  const key = row => row.Deployment + "/" + row.Name;
  function close() {
    panel.hidden = true;
    document.body.classList.remove("global-report-open");
    get("environment-tabs").dispatchEvent(new Event("report-visibility"));
  }
  window.closeGlobalReport = close;
  window.updateGlobalReport = view => {
    state = view;
    get("global-tab").hidden = !view;
    if (!view) {
      clearInterval(refreshTimer);
      refreshTimer = null;
      generation++;
      loading = false;
      close(); rows = []; attention.replaceChildren(); stacks.replaceChildren(); scope.replaceChildren();
    } else if (refreshTimer === null) {
      refreshTimer = setInterval(() => load(true), 60_000);
      load(true);
    }
  };
  async function request(live) {
    const response = await fetch("/api/global-report?refresh=" + encodeURIComponent(live), {headers:authHeaders});
    if (!response.ok) throw new Error("Could not read the deployment registry.");
    return response.json();
  }
  async function load(live) {
    if (loading || !state) return;
    loading = true;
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
    finally { if (id === generation) loading = false; }
  }
  function open(live) {
    if (!state) return;
    panel.hidden = false;
    document.body.classList.add("global-report-open");
    get("environment-tabs").dispatchEvent(new Event("report-visibility"));
    if (live || !rows.length) load(live); else render();
  }
  window.openGlobalReportAfterDeletion = () => {
    // An in-flight refresh may have read the registry before teardown finished.
    loading = false;
    open(true);
  };
  function visible() {return rows.filter(row => !scope.value || scope.value === row.Deployment);}
  function render() {
    const list = visible(), issues = list.filter(row => row.Attention);
    attention.replaceChildren();
    stacks.replaceChildren();
    const heading = element("h2","Needs attention");
    heading.className = "panel-heading";
    heading.append(element("small",issues.length + (issues.length === 1 ? " issue" : " issues")));
    attention.append(heading);
    if (!issues.length) {
      const empty = element("p","No recorded issues.");
      empty.className = "report-clear";
      empty.prepend(icon("check_circle"));
      attention.append(empty);
    }
    for (const r of issues) {
      const b = element("button",r.Deployment + " / " + r.Name + " — " + r.Health + " · " + r.Publication);
      b.className = "report-issue";
      b.onclick = () => {selected = key(r); render(); content.querySelector(".report-selected")?.scrollIntoView({block:"nearest"});};
      attention.append(b);
    }
    const stacksTitle = element("h2","All stacks");
    stacksTitle.className = "stacks-title";
    stacksTitle.prepend(icon("layers"));
    stacksTitle.append(element("small",list.length + (list.length === 1 ? " stack" : " stacks")));
    stacks.append(stacksTitle);
    if (!list.length) stacks.append(element("p","No registered stacks in this scope."));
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
      groupLabel.append(icon("expand_more"),icon("folder_open"),heading);
      section.append(groupLabel);
      stacks.append(section);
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
        const region = element("small","AWS region · " + (r.Region || "Unrecorded"));
        region.prepend(icon("public"));
        const artifacts = element("small","Recorded artifacts · ");
        artifacts.prepend(icon("inventory_2"));
        artifacts.append(element("strong",r.ArtifactCount ?? (r.Apply === "Resources removed by teardown" ? "Managed resources removed" : "Unrecorded")));
        identity.append(region,artifacts);
        identity.firstElementChild.prepend(icon("deployed_code"));
        card.append(identity,summary);
        const history = element("div","");
        history.className = "stack-history";
        if (r.Attempt || r.Changes) card.append(history);
        if (r.Attempt) {
          const attempt = r.Attempt;
          const report = element("button","");
          const outcome = element("span",attempt.outcome);
          outcome.className = "report-status " + (attempt.outcome !== "succeeded" ? "warning" : attempt.operation === "destroy" ? "removed" : "good");
          outcome.prepend(icon(attempt.outcome === "succeeded" ? "check_circle" : "schedule"));
          report.append(attempt.operation === "destroy" ? "Last teardown · " : "Last deployment · ",element("time",new Date(attempt.finishedAt).toLocaleString()), " · ",outcome);
          if (attempt.applyStatus && attempt.operation !== "destroy") report.append(" · Apply " + attempt.applyStatus);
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
          const removed = ["Resources removed by teardown","Absent after teardown","Removed from discovery","Directory removed"].includes(value);
          const healthy = /^(Applied$|Directory valid$|ready$|Published ·|\d+ environments?$)/.test(value) ||
            (expected && value === "HTTP " + expected);
          const unknown = ["Unchecked","Unrecorded","checking"].includes(value);
          status.className = "report-status " + (removed ? "removed" : healthy ? "good" : unknown ? "unknown" : "warning");
          status.prepend(icon(removed || healthy ? "check_circle" : unknown ? "radio_button_unchecked" : "notifications_none"));
          field.append(status);
          const observed = label === "Endpoint" ? r.EndpointChecked : label === "Discovery" ? r.DiscoveryChecked : "";
          if (observed) field.append(element("small",new Date(observed).toLocaleString()));
          if (label === "Endpoint" && r.EndpointURL?.startsWith("https://")) {
            const link = element("a",r.Name === "Shared index" ? "Open directory" : "Open health endpoint");
            link.append(icon("open_in_new"));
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
              action.prepend(icon(topology ? "account_tree" : "open_in_new"));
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
    copy.querySelector(".attention-stripe").remove();
    copy.querySelector("#report-attention").hidden = false;
    copy.querySelector("#report-divider").remove();
    copy.querySelectorAll(".report-details").forEach(actions => actions.remove());
    for (const b of copy.querySelectorAll("button")) b.replaceWith(document.createTextNode(b.textContent === "Open stack" ? "" : b.textContent));
    const doc = document.implementation.createHTMLDocument("Global report");
    doc.body.append(element("h1","Global report"),element("p",(scope.value || "All registered deployments") + " · " + new Date().toLocaleString()),copy);
    const style = element("style","body{font:16px system-ui;margin:2rem}#global-content{display:grid;grid-template-columns:minmax(12rem,1fr) minmax(0,3fr);gap:1rem}.report-attention,.report-stacks{min-width:0}.report-attention h2 small{margin-left:1em;font-size:.7em}@media(max-width:850px){#global-content{grid-template-columns:1fr}}.stack-card{border:1px solid #aaa;border-radius:6px;padding:1rem;margin:.7rem 0;break-inside:avoid}.stack-summary{display:grid;grid-template-columns:repeat(4,1fr);gap:1rem;overflow-wrap:anywhere}.stack-summary small{display:block;color:#555}.stack-identity,.stack-history,.stacks-title{display:flex;align-items:center;gap:1rem;flex-wrap:wrap}.stack-identity h4{margin:0}.stack-history{margin-top:1rem}.stacks-title small{margin-left:auto;font-size:.8rem}@media(max-width:700px){.stack-summary{grid-template-columns:1fr 1fr}}");
    doc.head.append(style);
    const url = URL.createObjectURL(new Blob(["<!doctype html>",doc.documentElement.outerHTML],{type:"text/html"}));
    const a = element("a",""); a.href=url; a.download="global-report.html"; a.click();
    setTimeout(() => URL.revokeObjectURL(url),1000);
  };
})();
