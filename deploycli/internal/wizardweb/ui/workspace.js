"use strict";
// The preview workspace consumes only the safe session inventory and saved plan.
(() => {
  const $ = id => document.getElementById(id);
  const el = (tag, text, cls) => { const n = document.createElement(tag); n.textContent = text || ""; if (cls) n.className = cls; return n; };
  const icon = symbol => { const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg"); svg.classList.add("icon"); svg.setAttribute("aria-hidden", "true"); const use = document.createElementNS(svg.namespaceURI, "use"); use.setAttribute("href", "#ws-" + symbol); svg.append(use); return svg; };
  const operation = value => (value || "unknown").toLowerCase();
  const badge = action => el("span", action === "same" ? "Unchanged" : action === "unknown" ? "Not planned" : action.replaceAll("-", " "), "badge " + (action.includes("delete") || action.includes("replace") ? "delete" : action.includes("create") ? "create" : action.includes("update") ? "update" : action === "unknown" ? "unknown" : "same"));
  const symbolFor = type => /route53|cloudflare|acm|domain|apiGateway/i.test(type) ? "globe" : /dynamodb|s3|storage/i.test(type) ? "database" : /iam|secret|cognito|kms|authorizer/i.test(type) ? "shield" : /ses|email/i.test(type) ? "mail" : /lambda|eventRule|eventTarget/i.test(type) ? "bolt" : "layers";
  const awsIconFor = window.wizardAWSIconFor || (() => "");
  const artifactIcon = a => {
    const source = a.component ? "/icons/pulumi/component.svg" : awsIconFor(a.type || "", a.iconVariant);
    if (!source) return icon(a.symbol || symbolFor(a.type || ""));
    const img = document.createElement("img");
    img.className = "service-icon";
    img.src = source;
    img.alt = "";
    img.setAttribute("aria-hidden", "true");
    return img;
  };
  const typeLabelFor = type => {
    const [provider, resource = ""] = type.split(":");
    const service = resource.split("/")[0];
    const kind = (type.split(":").at(-1) || "Resource").split("/").at(-1)
      .replace(/([a-z0-9])([A-Z])/g, "$1 $2").replace(/[_-]+/g, " ").toLowerCase();
    const labels = {apigatewayv2:"API Gateway", cloudfront:"CloudFront", dynamodb:"DynamoDB", lambda:"Lambda", cognito:"Cognito", ses:"SES", kms:"KMS", iam:"IAM", acm:"Certificate Manager", s3:"S3", route53:"Route 53", secretsmanager:"Secrets Manager", random:"Random", "email-verification":"Email verification"};
    const family = provider === "aws" && service === "cloudwatch" ? (/event/i.test(kind) ? "EventBridge" : "CloudWatch") :
      provider === "cloudflare" ? "Cloudflare" : labels[provider === "aws" ? service : provider === "apexfission" ? service : provider];
    return family ? family + " · " + kind : kind;
  };
  window.wizardArtifactVisuals = Object.freeze({symbolFor,typeLabelFor,awsIconFor});
  const purposeFor = type => ({
    Function:"Runs backend code", Permission:"Allows a service to invoke the Lambda function",
    Table:"Stores application data", Bucket:"Stores deployment files or state",
    Key:"Signs or encrypts data", RandomBytes:"Generates cryptographic key material",
    EmailIdentity:"Identifies the SES sender", Api:"Exposes the application API",
    Stage:"Publishes an API deployment", Route:"Connects a request path to the API",
    Integration:"Connects the API to its backend", ApiMapping:"Maps a custom domain to the API",
    DomainName:"Gives the API a custom HTTPS hostname", DnsRecord:"Publishes a DNS record",
    Certificate:"Secures the public endpoint", CertificateValidation:"Verifies ownership of the certificate domain",
    UserPool:"Manages demo identities", UserPoolClient:"Allows the demo client to use the user pool",
    Authorizer:"Checks authorization for API requests", Role:"Grants service access",
    RolePolicy:"Defines the service's AWS permissions", Secret:"Stores a protected configuration value",
    SecretVersion:"Sets the protected configuration value", LogGroup:"Stores diagnostic logs",
    EventRule:"Schedules or responds to background events", EventTarget:"Routes a background event to its handler"
  })[type.split(":").at(-1)] || "Deployment resource for this application";
  let selectionExplicit=false;
  let dependencyPreview = new Set(), clearDependencyPreview = () => {}, previewScroll = null;
  const state = { selected:null, expanded:new Set(), filterKey:null, detailOpen:true, progressOpen:true, progressKey:null, progressTarget:null, deploymentView:"application", inventory:null, plan:[], nodes:[], roots:[], reportRun:null };
  const ownerLabel = artifact => artifact.feature || artifact.owner?.split("/").at(-1) || state.inventory?.repository?.split("/").at(-1) || "Project";
  let ownerFilter = "", ownerScope = "", ownerCounts = new Map(), driftRenderKey = "";
  const workspace = $("preview-workspace"), wizard = $("wizard"), slot = $("preview-interaction-slot"), panel = $("panel"), signIn = $("sign-in"), originalParent = panel.parentNode;
  const topology = window.createArtifactTopology({
    navigation:$("topology-navigation"),axes:$("topology-axes"),box:$("topology-box"),
    stage:$("topology-stage"),canvas:$("topology-canvas"),tooltip:$("topology-tooltip"),
    message:$("topology-message"),selectedLabel:$("topology-selected"),fileControls:$("topology-files"),
    platformNumber:$("topology-opacity-number"),search:$("topology-search"),spacing:$("topology-spacing"),arrows:$("topology-arrows"),focus:$("topology-focus"),platformOpacity:$("topology-opacity"),glassTransparency:$("topology-glass"),
    changesOnly:$("topology-changes"),trace:$("topology-trace"),relationship:$("topology-relationship"),
    frameButton:$("topology-frame"),branchButton:$("topology-branch"),labels:$("topology-labels"),
    iconSettings:$("topology-icon-settings"),iconDialog:$("topology-icon-dialog"),iconRows:$("topology-icon-rows"),
    onSelect:(key,event)=>{const artifact=state.nodes.find(a=>a.key===key);if(artifact)select(artifact,true,event);}
  });
  const dialog = $("workspace-dialog"), dialogContent = $("dialog-content"), promptActions = $("prompt-actions"), signInActions = $("sign-in-actions"), countdown = $("countdown"), stop = $("stop"), lockPanel = document.querySelector("#vault-lock .lock-panel");
  const actionHome = promptActions.parentNode, signInActionHome = signInActions.parentNode, countdownHome = countdown.parentNode, stopHome = stop.parentNode, lockHome = $("vault-lock");
  let routeKey = null;
  let workspaceKey = null;
  let canSwitchWorkspace = false;
  let switchedRun = null;
  let finishedRun = null;
  let lastResult = null;
  const selectedTabs = new Map();
  dialog.addEventListener("cancel", event => {
    event.preventDefault();
    if (dialog.dataset.mode === "teardown") stop.click();
  });
  function setDialog(mode) {
    if ((mode || "") === (dialog.dataset.mode || "") && (!mode || dialog.open)) return;
    if (dialog.open) dialog.close();
    lockHome.append(lockPanel);
    if (panel.parentNode === dialogContent) slot.prepend(panel);
    if (signIn.parentNode === dialogContent) slot.append(signIn);
    countdownHome.prepend(countdown);
    stopHome.prepend(stop);
    signInActionHome.append(signInActions);
    actionHome.append(promptActions);
    dialog.dataset.mode = mode || "";
    if (!mode) { dialog.prepend($("workspace-target")); return; }
    $(mode === "vault" ? "vault-heading" : mode === "signIn" ? "signin-heading" : "wizard-panel-heading").append($("workspace-target"));
    dialog.setAttribute("aria-labelledby", mode === "vault" ? "vault-lock-title" : mode === "signIn" ? "sign-in-title" : "panel-title");
    if (mode === "vault") {
      dialogContent.append(lockPanel);
    } else if (mode === "signIn") {
      dialogContent.append(signIn);
      $("dialog-actions").append(stop, signInActions);
    } else {
      dialogContent.append(panel);
      $("dialog-countdown").append(countdown);
      $("dialog-actions").append(stop, promptActions);
    }
    dialog.showModal();
    if (mode === "signIn") {signIn.tabIndex = -1;signIn.focus();}
  }
  window.setWizardDialog = setDialog;
  function showWorkspace(view) {
    const show = !view.closed;
    if (!show) setDialog(null);
    if (show && !workspace.contains(panel) && panel.parentNode !== dialogContent) slot.prepend(panel);
    if (show && !workspace.contains(signIn) && signIn.parentNode !== dialogContent) slot.append(signIn);
    if (!show && signIn.parentNode !== originalParent) originalParent.prepend(signIn);
    if (!show && panel.parentNode !== originalParent) originalParent.insertBefore(panel, signIn);
    wizard.hidden = show; workspace.hidden = !show;
    if(!show){clearDependencyPreview();topology.deactivate();}
    return show;
  }
  bindIssueCopy($("issues-panel"));
  let issueSnapshot;
  function renderIssues(inventory) {
    const cards = inventory?.issues || [];
    const key = JSON.stringify([inventory?.stack, cards]);
    if (key === issueSnapshot) return;
    issueSnapshot = key;
    $("issue-copy-status").textContent = "";
    $("issues-tab").textContent = "Issues (" + cards.length + ")";
    $("copy-all-issues").disabled = !cards.length;
    const list = $("stack-issues");
    list.replaceChildren();
    if (!cards.length) list.append(el("p", "No issues recorded for this stack."));
    for (const {Title, Log} of cards) {
      const card = el("article","","issue-card"), details = el("details");
      details.append(el("summary",Title), el("pre",Log));
      const copy = el("button","Copy","copy-issue");
      copy.type = "button";
      copy.setAttribute("aria-label","Copy issue: " + Title);
      card.append(details,copy);
      list.append(card);
    }
  }
  function buildInventory(view) {
    const inventory = view.inventory || {artifacts:[]};
    const scope = [inventory.repository, inventory.project, inventory.environment, inventory.account, inventory.region, inventory.backend, inventory.stack].join("\0");
    if (scope !== ownerScope) {ownerFilter = "";selectionExplicit=false;}
    ownerScope = scope;
    const resources = new Map();
    const nodes = (inventory.artifacts || []).map((raw, id) => ({...raw, id, children:[], parentNode:null, action:view.reviewed ? "same" : operation(raw.action), symbol:symbolFor(raw.type || "")}));
    for (const a of nodes) resources.set(a.key, a);
    const stack = view.indexSelected && nodes.find(a => a.component && a.type === "pulumi:pulumi:Stack");
    if (stack && !state.nodes.some(previous => previous.key === stack.key)) state.expanded.add(stack.key);

    state.inventory = inventory;
    state.filterKey = null;
    state.nodes = nodes;

    state.plan = (view.changes || []).map(change => ({...change, node:resources.get(change.resource)}));
    for (const change of state.plan) if (!change.node) { // Some Pulumi plan entries are not managed artifacts in the report.
      const resource = change.resource, name = resource.split("::").at(-1);
      const type = resource.split("::").at(-2)?.split("$").at(-1) || "Resource";
      const a = resources.get(resource) || {key:resource, name, type, id:nodes.length, parent:stack?.key || "", children:[], parentNode:null, owner:inventory.repository, feature:change.feature, description:change.description || purposeFor(type), presence:"unknown", planOnly:true, action:operation(change.operation), symbol:symbolFor(type)};
      if (!resources.has(resource)) { nodes.push(a); resources.set(resource,a); }
      change.node = a;
    }
    const hierarchy = window.artifactHierarchy(nodes);
    for (const a of nodes) {
      a.parentNode = resources.get(hierarchy.get(a.key)) || null;
      if (a.parentNode) a.parentNode.children.push(a);
    }
    for(const a of nodes) {
      const files = window.topologyBucketFiles?.(a) || [];
      if(files.length) {
        a.files = new Set(files);
        for(const file of files) file.bucket = a;
      }
    }
    state.roots = nodes.filter(a => !a.parentNode);
    // Prefer the saved plan's operation when its event log was not available.
    for (const change of state.plan) change.node.action = operation(change.operation);
    ownerCounts = new Map();
    for (const node of nodes) {
      const label = ownerLabel(node);
      if (!ownerCounts.has(label)) ownerCounts.set(label, {artifacts:0, changes:0});
      ownerCounts.get(label).artifacts++;
    }
    if (view.changeCountsByOwner) {
      for (const [owner, changes] of Object.entries(view.changeCountsByOwner)) {
        if (!ownerCounts.has(owner)) ownerCounts.set(owner, {artifacts:0, changes:0});
        ownerCounts.get(owner).changes = changes;
      }
    } else {
      for (const change of state.plan) ownerCounts.get(ownerLabel(change.node)).changes++;
    }
    if (!ownerCounts.has(ownerFilter)) ownerFilter = "";
    const previous=resources.get(state.selected?.key);
    selectionExplicit=selectionExplicit&&Boolean(previous);
    const initial = window.defaultTopologyHost(state.roots) || previous || state.plan[0]?.node || nodes[0];
    state.selected = (selectionExplicit && previous) || initial?.bucket || initial || null;
    const project = inventory.project || inventory.repository || "";
    const cameraScope = JSON.stringify([workspaceKey, scope]);
    topology.setArtifacts(nodes, project, cameraScope);
    topology.setSelection(state.selected?.key);
  }
  function setOwnerFilter(owner) {
    ownerFilter = owner;
    renderOwnerFilters(ownerFilter);
    details();
    tree();
    changes();
  }
  function ownerButton(owner, text, cls) {
    const button = el("button", text, cls + " owner-filter-button");
    button.type = "button";
    button.setAttribute("aria-pressed", String(owner === ownerFilter));
    button.onclick = () => setOwnerFilter(ownerFilter === owner ? "" : owner);
    return button;
  }
  function renderOwnerFilters(focusOwner) {
    const group = $("owner-filters");
    const focused = group.contains(document.activeElement) ? document.activeElement.dataset.owner : undefined;
    group.replaceChildren();
    group.hidden = ownerCounts.size < 2;
    if (group.hidden) return;
    const total = ownerButton("", "All owners", "owner-filter-chip");
    total.dataset.owner = "";
    group.append(total);
    for (const owner of [...ownerCounts.keys()].sort()) {
      const {artifacts, changes} = ownerCounts.get(owner);
      const button = ownerButton(owner, owner + " · " + artifacts + (changes ? " (" + changes + " changes)" : ""), "owner-filter-chip");
      button.dataset.owner = owner;
      button.setAttribute("aria-label", owner + ", " + artifacts + " artifacts, " + changes + " proposed changes");
      group.append(button);
    }
    if (focusOwner !== undefined || focused !== undefined) {
      ([...group.children].find(button => button.dataset.owner === (focusOwner ?? focused)) || total).focus();
    }
  }
  function artifactOwnerBadge(artifact, cls) {
    const owner = ownerLabel(artifact);
    if (ownerCounts.size < 2) return el("span", owner, cls);
    const button = ownerButton(owner, owner, cls);
    button.setAttribute("aria-label", "Filter by owner " + owner);
    return button;
  }
  function details() {
    clearDependencyPreview();
    const box = $("detail-content"); box.replaceChildren();
    const a = state.selected;
    if (!a) { box.append(el("p", "No artifacts loaded. Connect to a deployment stack to check.", "muted")); return; }
    const identity = el("div", "", "detail-identity"), glyph = el("span", "", "detail-symbol"), names = el("div", "", "detail-heading");
    glyph.append(artifactIcon(a));
    names.append(el("div", a.name || a.key, "detail-name"), el("span", a.component ? "Component group" : typeLabelFor(a.type || ""), "resource-type"));
    identity.append(glyph, names);
    names.onclick = event => openModifiedConsole(a, event);
    glyph.onclick = event => openModifiedConsole(a, event);
    if (a.consoleURL) {
      const link = el("a", "↗", "artifact-console-link");
      link.href = a.consoleURL;
      link.target = "_blank";
      link.rel = "noopener noreferrer";
      link.title = "Open " + (a.name || "artifact") + " in AWS Console (new tab)";
      link.setAttribute("aria-label", link.title);
      identity.append(link);
    }
    if (a.declarationURL) {
      const source = el("a", "GitHub ↗", "artifact-declaration-link");
      source.href = a.declarationURL;
      source.target = "_blank";
      source.rel = "noopener noreferrer";
      source.title = "Open the Pulumi declaration on GitHub (new tab)";
      source.setAttribute("aria-label", source.title);
      identity.append(source);
    }
    box.append(identity, el("div", a.type || "Resource", "kind"));
    const purpose = a.description || purposeFor(a.type || "");
    for (const paragraph of purpose.split("\n\n")) {
      box.append(el("p", paragraph, "artifact-description"));
    }
    const tags = el("div", "", "detail-actions"); tags.append(badge(a.action), artifactOwnerBadge(a, "depth-label")); box.append(tags);
    const dl = el("dl", "", "data-grid");
    for (const [label, value] of [["Presence", ({present:"Live check: present",recorded:"Recorded in Pulumi state",absent:"Live check: absent",unknown:"Not checked"})[a.presence] || "Not checked"], ["Pulumi identity",a.key], ["Repository",a.owner || state.inventory?.repository || "Unknown"]]) {
      dl.append(el("dt",label),el("dd",value));
    }
    for (const [label,key] of [["Pulumi group",a.parent],["AWS attachment",a.attachment]]) {
      const owner=state.nodes.find(node=>node.key===key);
      if (owner && (label!=="Pulumi group" || owner.component)) {
        const value=el("dd"),button=el("button",owner.name || owner.key,"detail-tree-entry");
        button.type="button";button.onclick=event=>select(owner,false,event);
        value.append(button);dl.append(el("dt",label),value);
      }
    }
    box.append(dl);
    window.renderWizardPreviewChange?.(box, state.plan.find(change => change.resource === a.key));
    clearDependencyPreview = window.renderArtifactDependencies?.(box, a, state.nodes, navigateToArtifact, previewDependency) || (() => {});
  }
  function openModifiedConsole(artifact, event) {
    if (!artifact.consoleURL || !(event?.ctrlKey || event?.metaKey)) return false;
    window.open(artifact.consoleURL, "_blank", "noopener,noreferrer");
    return true;
  }
  function select(a, reveal=false, event) { if (openModifiedConsole(a, event)) return; selectionExplicit=true;state.selected=a; for(let p=a.parentNode;p;p=p.parentNode) state.expanded.add(p.key); if(reveal) toggleDetails(true); details(); tree(); changes(); topology.setSelection(a.key); }
  function navigateToArtifact(artifact,event) {
    if (openModifiedConsole(artifact,event)) return;
    if (ownerFilter && ownerLabel(artifact) !== ownerFilter) {
      ownerFilter = "";
      renderOwnerFilters();
    }
    select(artifact, true);
    const title = $("detail-content").querySelector(".detail-name");
    if (title) {
      title.tabIndex = -1;
      title.focus();
    }
  }
  function matches(a,q,filter) { return (!ownerFilter || ownerLabel(a) === ownerFilter) && (a.name || a.key).toLowerCase().includes(q) && (filter==="all" || filter==="changed" && a.action!=="same" && a.action!=="unknown" || filter==="unchanged" && a.action==="same" || filter==="unknown" && !a.planOnly && a.presence==="unknown"); }
  function previewDependency(artifacts) {
    const keys = new Set((Array.isArray(artifacts) ? artifacts : [artifacts]).map(a => a?.key));
    const next = new Set(state.nodes.filter(a => keys.has(a.key)).map(a => keys.size>1 && a.bucket ? a.bucket : a));
    if (next.size === dependencyPreview.size && [...next].every(a => dependencyPreview.has(a))) return;
    if (!dependencyPreview.size && next.size) previewScroll = $("list").scrollTop;
    dependencyPreview = next;
    topology.setHighlight([...next].map(a => a.key));
    tree();
    if (next.size) $("list").querySelector(".dependency-preview")?.scrollIntoView({block:"nearest"});
    else { if (previewScroll !== null) $("list").scrollTop = previewScroll; previewScroll = null; }
  }
  window.addEventListener("blur", () => clearDependencyPreview());
  function tree() {
    const q=$("search").value.trim().toLowerCase(), filter=$("filter").value;
    const filterKey=[q, filter, ownerFilter].join("\0"), filterChanged=state.filterKey!==filterKey;
    state.filterKey=filterKey;
    const matching=state.nodes.filter(a=>matches(a,q,filter)); $("count").textContent=matching.length+" of "+state.nodes.length;
    const included=new Set(); for(const a of matching) for(let p=a;p;p=p.parentNode) {included.add(p);if(filterChanged&&(q||filter!=="all"||ownerFilter)) state.expanded.add(p.key);}
    const previewParents=new Set();
    for(const a of dependencyPreview)for(let p=a;p;p=p.parentNode){included.add(p);if(p!==a)previewParents.add(p.key);}
    const revealed=[...dependencyPreview].filter(a=>!matching.includes(a)).length;
    if(revealed)$("count").textContent+=" · "+revealed+" related artifact"+(revealed===1?"":"s")+" shown";
    const box=$("list");box.replaceChildren(); if(!included.size) {box.append(el("p",state.nodes.length ? "No artifacts match." : "No artifacts loaded. Connect to a deployment stack to check.","muted"));return;}
    const list=el("ul","","artifact-tree");
    function appendNode(parent,a) {
      const item=el("li","","tree-node"), row=el("div","","tree-row"), children=a.children.filter(c=>included.has(c));
      const expanded=children.length>0 && (state.expanded.has(a.key)||previewParents.has(a.key));
      item.classList.toggle("expanded",expanded);
      if(children.length) {
        const toggle=el("button","","branch-toggle");toggle.type="button";toggle.id="artifact-toggle-"+a.id;
        toggle.setAttribute("aria-label",(expanded?"Collapse ":"Expand ")+(a.name || a.key));
        toggle.setAttribute("aria-expanded",String(expanded));
        if(expanded)toggle.setAttribute("aria-controls","artifact-children-"+a.id);
        const chevron=el("span","","chevron");chevron.setAttribute("aria-hidden","true");toggle.append(chevron);
        toggle.onclick=()=>{expanded?state.expanded.delete(a.key):state.expanded.add(a.key);tree();$(toggle.id)?.focus();};row.append(toggle);
      } else row.append(el("span","","branch-spacer"));
      const card = el("div", "", "tree-card");
      card.classList.toggle("dependency-preview", a !== state.selected && dependencyPreview.has(a));
      card.dataset.artifactKey = a.key;
      const entry = el("button", "", "tree-entry");
      entry.type = "button";
      entry.append(artifactIcon(a), el("span", a.name || a.key, "artifact-name"));
      entry.setAttribute("aria-current", String(state.selected === a));
      entry.onclick = event => select(a,false,event);
      const meta = el("div", "", "tree-meta");
      meta.append(badge(a.action), artifactOwnerBadge(a, "tree-owner"));
      if(a.files)meta.append(el("span",a.files.size+" files","badge same"));
      card.classList.toggle("tree-context", Boolean(ownerFilter) && ownerLabel(a) !== ownerFilter);
      card.append(entry, meta);
      row.append(card);
      item.append(row);
      if(expanded) {const sub=el("ul");sub.id="artifact-children-"+a.id;for(const child of children)appendNode(sub,child);item.append(sub);}parent.append(item);
    }
    for(const a of state.roots)if(included.has(a))appendNode(list,a);box.append(list);
  }
  function changes() {
    const box=$("changes");box.replaceChildren();
    const shown = state.plan.filter(change => !ownerFilter || ownerLabel(change.node) === ownerFilter);
    if (ownerFilter && !shown.length && state.plan.length) {
      const empty = ownerCounts.get(ownerFilter).changes ?
        "This owner has changes beyond the display limit." : "No proposed changes for this owner.";
      box.append(el("p", empty, "section-note"));
    }
    for (const change of shown) {
      const a = change.node, row = el("div", "", "change-card"), card = el("button", "", "change-row");
      card.type = "button";
      card.setAttribute("aria-current", String(a === state.selected));
      const top = el("span", "", "change-top");
      top.append(artifactIcon(a), el("strong", a.name || a.key));
      const meta = el("span", "", "change-meta");
      meta.append(el("small", a.type), badge(operation(change.operation)));
      card.append(top, meta);
      card.onclick = event => select(a,true,event);
      row.append(card, artifactOwnerBadge(a, "change-owner depth-label"));
      box.append(row);
    }
  }
  $("filter-unchecked").onclick = () => {
    clearDependencyPreview();
    $("search").value = "";
    $("filter").value = "unknown";
    state.filterKey = null;
    setOwnerFilter("");
    $("filter").focus();
    $("filter").scrollIntoView({block:"nearest"});
  };
  const driftButtons = [$("check-drift"), $("overview-check-drift")];
  for (const button of driftButtons) button.onclick = () => window.requestDriftCheck?.();
  function renderDrift(view) {
    for (const button of driftButtons) button.disabled = !view.canCheckDrift;
    const drift = view.drift;
    const running = ["drift","drift-index"].includes(view.action) && ["running", "stopping"].includes(view.status);
    const renderKey = ownerScope + state.reportRun + JSON.stringify(drift) + running;
    if (renderKey === driftRenderKey) return;
    driftRenderKey = renderKey;
    const summary = $("drift-summary"), results = $("drift-results");
    results.replaceChildren();
    if (!drift) {
      summary.textContent = running ? "Checking the selected stack…" : "No drift check recorded.";
      return;
    }
    const timestamp = new Date(drift.checkedAt);
    let message = Number.isNaN(timestamp.getTime()) ? "Drift check completed." : "Last checked " + timestamp.toLocaleString();
    if (drift.incomplete) message += " · Incomplete";
    if (running) message += " · Checking again…";
    summary.textContent = message;
    const counts = el("div", "", "drift-counts");
    const groups = [
      ["Changed outside Pulumi", drift.changed, "update"],
      ["Missing", drift.missing, "delete"],
      ["Couldn’t verify", drift.unverified, "unknown"],
      ["Unchanged", drift.unchanged, "same"]
    ];
    for (const [label, artifacts, tone] of groups) {
      const entries = artifacts || [];
      counts.append(el("span", entries.length + " " + label.toLowerCase(), "badge " + tone));
      if (!entries.length || tone === "same") continue;
      const group = el("details", "", "drift-group");
      group.append(el("summary", label + " (" + entries.length + ")"));
      const list = el("ul", "", "detail-tree");
      for (const artifact of entries) {
        const item = el("li");
        const node = state.nodes.find(candidate => candidate.key === artifact.key);
        if (node) {
          const link = el("button", artifact.name || artifact.key, "detail-tree-entry");
          link.type = "button";
          link.onclick = event => navigateToArtifact(state.nodes.find(candidate => candidate.key === artifact.key) || node,event);
          item.append(link);
        } else item.append(el("span", artifact.name || artifact.key));
        list.append(item);
      }
      group.append(list);
      results.append(group);
    }
    results.prepend(counts);
  }
  function context(view) {
    const i=state.inventory || {};
    $("deployment-context").textContent=i.stack || "";
    const app=$("application-view");app.replaceChildren();
    if (!view.inventory) {
      app.append(el("p", "Application details appear after the target is configured.", "muted"));
    } else {
      const table=el("table","","feature-table"),head=el("thead"),row=el("tr");
      for(const label of ["Application / Feature","Repository"]) row.append(el("th",label));
      head.append(row);table.append(head);
      const body=el("tbody"),tr=el("tr");
      tr.append(el("td",i.project || view.title),el("td",i.repository || "Unknown"));body.append(tr);
      for(const feature of [...new Set(state.nodes.map(a=>a.feature).filter(Boolean))]) {
        const row=el("tr");row.append(el("td",feature),el("td",i.repository || ""));body.append(row);
      }
      table.append(body);app.append(table);
    }
    const panel=$("deployment-details-view");panel.replaceChildren();const dl=el("dl");for(const [label,value] of [["Environment",i.environment],["Account",i.account],["Region",i.region],["Backend",i.backend],["Project",i.project],["Stack",i.stack],["Revision",i.revision]])if(value){dl.append(el("dt",label),el("dd",value));}panel.append(dl);
    $("artifact-total").textContent=String(i.artifacts?.length || 0);
    $("change-total").textContent=view.reviewed ? String(view.total || 0) : "—";
    $("unknown-total").textContent=String((i.artifacts || []).filter(a=>a.presence==="unknown").length);
    const planningActions = ["preview", "deploy", "preview-index", "deploy-index"];
    const replanning = i.source === "teardown" && view.status === "running" && planningActions.includes(view.action);
    const teardownStatus = i.source === "teardown" && !replanning;
    $("plan-state").classList.toggle("teardown-status", teardownStatus);
    $("plan-state").textContent=teardownStatus ? "Resources removed" : i.source==="drift" ? (view.drift?.incomplete ? "Drift check incomplete" : "Drift checked") : view.reviewed ? "Plan ready" : view.action === "report-index" && view.status === "complete" ? "Report generated" : ["report", "report-index"].includes(view.action) ? "Artifact report" : planningActions.includes(view.action) ? "Preparing plan" : (i.artifacts?.length ? "Recorded state" : "Awaiting inventory");
    $("changes").dataset.state = view.reviewed ? "ready" : "pending";
    $("preview-summary").hidden = false;
    $("proposed-changes").hidden = !["preview", "deploy", "report", "preview-index", "deploy-index"].includes(view.action);
    const planLimit = $("plan-limit");
    planLimit.hidden = !view.reviewed || state.plan.length >= view.total;
    planLimit.textContent = planLimit.hidden ? "" : "Showing " + state.plan.length + " of " + view.total + " changes. Owner counts include the full plan.";
    renderDrift(view);
    window.renderDeploymentHistory?.(view);
    $("inventory-source").textContent = ({
      teardown:replanning ? "Artifact counts are from the previous teardown." : "Teardown removed the stack-managed resources. Any remaining artifacts are retained deployment infrastructure.",
      drift:"Presence reflects the latest read-only drift check. Unverified items remain unchecked.",
      repository:"Project manifest loaded. Choose a target to inspect its deployment.",
      "selected-target":"Target selected. Connect to check its recorded artifacts.",
      "saved-target":"Saved deployment target loaded. Connect to check its artifacts.",
      "saved-report":"Previously recorded artifacts are shown; their current presence has not been checked.",
      "pulumi-state":"Artifacts recorded in the selected Pulumi stack. This is not a live cloud check."
    })[i.source] || "Choose a target to inspect its recorded artifacts. Cloud presence has not been checked.";
    $("console-status").textContent=view.status === "complete" ? "Complete" : view.status === "failed" ? "Failed" : "In progress";
    const output=$("console-output"),atBottom=output.scrollHeight-output.scrollTop-output.clientHeight<35;
    const lines=view.activity || [];output.replaceChildren(...lines.map(line=>el("div",line,"log-line")));$("line-count").textContent=String(lines.length);if(atBottom)output.scrollTop=output.scrollHeight;
  }
  function toggleDetails(open) { if(!open)clearDependencyPreview();state.detailOpen=open;const body=$("detail-content");body.hidden=!open;const pane=$("right"),toggle=$("toggle-details"),stripe=$("stripe-details");toggle.textContent=open?"−":"+";for(const b of [toggle,stripe]){b.setAttribute("aria-expanded",String(open));b.setAttribute("aria-label",(open?"Collapse":"Expand")+" artifact details");}pane.dataset.detailsCollapsed=String(!open);pane.style.gridTemplateRows=open?(pane.dataset.openRows||""):"36px 0 minmax(225px,1fr)";stripe.classList.toggle("active",open); }
  function revealProgress(target) {
    const body=$("progress-body");
    if(!target || !target.isConnected || body.hidden || !body.clientHeight || getComputedStyle(body).overflowY==="visible")return;
    const frame=body.getBoundingClientRect(), item=target.getBoundingClientRect();
    const visibleTop=body.querySelector(".progress-summary").getBoundingClientRect().bottom+8;
    if(item.bottom>frame.bottom-8)body.scrollTop+=item.bottom-(frame.bottom-8);
    else if(item.top<visibleTop)body.scrollTop+=item.top-visibleTop;
  }
  function toggleProgress(open) {state.progressOpen=open;const pane=$("sidebar"),toggle=$("toggle-progress"),stripe=$("stripe-progress");$("progress-body").hidden=!open;toggle.textContent=open?"−":"+";for(const b of [toggle,stripe]){b.setAttribute("aria-expanded",String(open));b.setAttribute("aria-label",(open?"Collapse":"Expand")+" progress");}pane.dataset.progressCollapsed=String(!open);pane.style.gridTemplateRows=open?(pane.dataset.openRows||""):"36px 0 minmax(225px,1fr)";stripe.classList.toggle("active",open);if(open)requestAnimationFrame(()=>revealProgress(state.progressTarget)); }
  $("toggle-details").onclick=()=>toggleDetails(!state.detailOpen);$("stripe-details").onclick=()=>toggleDetails(!state.detailOpen);
  $("toggle-progress").onclick=()=>toggleProgress(!state.progressOpen);$("stripe-progress").onclick=()=>toggleProgress(!state.progressOpen);
  function setDeployment(which) {state.deploymentView=which;const app=which==="application";$("application-view").hidden=!app;$("deployment-details-view").hidden=app;$("deployment-title").textContent=app?"Application & features":"Deployment details";$("stripe-application").classList.toggle("active",app);$("stripe-deployment-details").classList.toggle("active",!app);$("stripe-application").setAttribute("aria-pressed",String(app));$("stripe-deployment-details").setAttribute("aria-pressed",String(!app));}
  $("stripe-application").onclick=()=>setDeployment("application");$("stripe-deployment-details").onclick=()=>setDeployment("details");
  $("search").oninput=tree;$("filter").onchange=tree;
  const tabs=[$("overview-tab"),$("history-tab"),$("actions-tab"),$("inputs-tab"),$("folders-tab"),$("topology-tab"),$("console-tab"),$("issues-tab")], tablist=workspace.querySelector(".tabs");
  const defaultOrder = [...tablist.querySelectorAll(".tab")];
  const stackOrders = new Map();
  let orderScope;
  function applyOrder(order) {
    const ordered = order.split(",").map(id => tabs.find(tab => tab.id === id)).filter(Boolean);
    for (const tab of [...new Set([...ordered,...defaultOrder])]) tablist.append(tab);
  }
  function switchOrder(scope) {
    if (scope === orderScope) return;
    if (tabDrag) { tabDrag.tab.classList.remove("dragging"); tabDrag = null; }
    orderScope = scope;
    const defaults = defaultOrder.map(tab => tab.id).join(",");
    if (!scope) { applyOrder(defaults); return; }
    if (!stackOrders.has(scope)) {
      const entry = {order:defaults, edited:false, preference:layoutPreferences(scope,"tab-order")};
      stackOrders.set(scope,entry);
      entry.preference.read().then(saved => {
        if (!saved || entry.edited) return;
        entry.order = saved;
        if (orderScope === scope && !tabDrag) applyOrder(saved);
      });
    }
    applyOrder(stackOrders.get(scope).order);
  }
  function saveOrder() {
    const entry = stackOrders.get(orderScope);
    if (!entry) return;
    entry.edited = true;
    entry.order = [...tablist.querySelectorAll(".tab")].map(tab => tab.id).join(",");
    entry.preference.save(entry.order);
  }
  function activate(tab,focus=false){for(const t of tabs){const selected=t===tab;t.setAttribute("aria-selected",String(selected));t.tabIndex=selected?0:-1;$(t.getAttribute("aria-controls")).hidden=!selected;}if(tab===$("topology-tab"))topology.activate();else topology.deactivate();if(focus)tab.focus();}
  function selectTab(tab, focus = false) {
    if (workspaceKey !== null) selectedTabs.set(workspaceKey, tab);
    activate(tab, focus);
    if (tab.id === "history-tab") window.recheckVisibleHistory?.();
  }
  for(const tab of tabs) {tab.onclick=()=>selectTab(tab);tab.onkeydown=e=>{const order=[...tablist.querySelectorAll(".tab")],index=order.indexOf(tab);if(e.altKey&&e.shiftKey&&["ArrowLeft","ArrowRight"].includes(e.key)){e.preventDefault();const neighbor=order[index+(e.key==="ArrowLeft"?-1:1)];if(neighbor){tablist.insertBefore(tab,e.key==="ArrowLeft"?neighbor:neighbor.nextSibling);saveOrder();tab.focus();}return;}const next=e.key==="ArrowRight"?order[(index+1)%order.length]:e.key==="ArrowLeft"?order[(index+order.length-1)%order.length]:e.key==="Home"?order[0]:e.key==="End"?order.at(-1):null;if(next){e.preventDefault();selectTab(next,true);}};}
  let tabDrag=null;tablist.addEventListener("pointerdown",e=>{const tab=e.target.closest(".tab");if(tab&&e.button===0)tabDrag={tab,x:e.clientX,y:e.clientY,id:e.pointerId,started:false};});window.addEventListener("pointermove",e=>{if(!tabDrag||e.pointerId!==tabDrag.id)return;if(!tabDrag.started&&Math.hypot(e.clientX-tabDrag.x,e.clientY-tabDrag.y)<6)return;tabDrag.started=true;tabDrag.tab.classList.add("dragging");e.preventDefault();const before=[...tablist.querySelectorAll(".tab")].filter(t=>t!==tabDrag.tab).find(t=>e.clientX<t.getBoundingClientRect().left+t.getBoundingClientRect().width/2);tablist.insertBefore(tabDrag.tab,before||null);});window.addEventListener("pointerup",e=>{if(tabDrag?.id===e.pointerId){tabDrag.tab.classList.remove("dragging");if(tabDrag.started)saveOrder();tabDrag=null;}});
  $("wrap-output").onclick=e=>{const pressed=e.currentTarget.getAttribute("aria-pressed")!=="true";e.currentTarget.setAttribute("aria-pressed",String(pressed));$("console-output").classList.toggle("wrapped",pressed);};
  const ws=$("workspace");let drag=null;const clamp=(n,min,max)=>Math.min(max,Math.max(min,n));
  for(const s of workspace.querySelectorAll('[role="separator"]')){
    s.onpointerdown=e=>{drag={s,x:e.clientX,y:e.clientY};s.setPointerCapture?.(e.pointerId);};
    s.onpointermove=e=>{if(drag?.s!==s)return;const side=s.dataset.side,dx=e.clientX-drag.x,dy=e.clientY-drag.y;if(side==="left"||side==="right"){const key=side==="left"?"--left":"--right",fallback=side==="left"?290:380,min=side==="left"?245:320,max=side==="left"?430:700;ws.style.setProperty(key,clamp((parseFloat(getComputedStyle(ws).getPropertyValue(key))||fallback)+(side==="left"?dx:-dx),min,max)+"px");}else{const pane=$(side==="sidebar-height"?"sidebar":"right"),minimum=side==="sidebar-height"?180:195;const first=parseFloat(getComputedStyle(pane).gridTemplateRows)||minimum;const next=clamp(first+dy,minimum,pane.getBoundingClientRect().height-225);pane.style.gridTemplateRows=next+"px 6px minmax(225px,1fr)";pane.dataset.openRows=pane.style.gridTemplateRows;const stripe=workspace.querySelector(side==="sidebar-height"?".left-stripe":".right-stripe");stripe.style.gridTemplateRows=pane.style.gridTemplateRows;}drag.x=e.clientX;drag.y=e.clientY;};
    s.onpointerup=()=>{drag=null;};s.onkeydown=e=>{if(["ArrowLeft","ArrowRight","ArrowUp","ArrowDown"].includes(e.key)){e.preventDefault();const horizontal=s.dataset.side==="left"||s.dataset.side==="right",sign=["ArrowRight","ArrowDown"].includes(e.key)?1:-1;const base=horizontal?{clientX:0,clientY:0}:{clientX:0,clientY:0};drag={s,x:0,y:0};s.onpointermove({...base,clientX:horizontal?sign*16:0,clientY:horizontal?0:sign*16});drag=null;}};
  }
  let clockStart, clockInterval;
  function renderReadinessClock(start) {
    const clock = $("readiness-elapsed");
    clock.hidden = !start;
    if (start === clockStart) return;
    clearInterval(clockInterval);
    clockStart = start;
    if (!start) return;
    const tick = () => {
      const seconds = Math.max(0, Math.floor((Date.now() - Date.parse(start)) / 1000));
      clock.textContent = [Math.floor(seconds / 60), seconds % 60].map(n => String(n).padStart(2, "0")).join(":");
    };
    tick();
    clockInterval = setInterval(tick, 1000);
  }
  function renderOverviewStatus(view, progress) {
    const resultLabel = $("overview-status-result");
    resultLabel.classList.toggle("teardown-status", false);
    const check = view.readiness;
    $("readiness-check").hidden = !check;
    renderReadinessClock(check?.startedAt);
    const active = Boolean(check) || !progress.inactive;
    $("overview-action-icon").hidden = !active;
    $("overview-action-meter").hidden = !active;
    $("overview-percent").hidden = !active;
    $("overview-action-meter").value = progress.percent;
    $("overview-percent").textContent = progress.percent + "%";
    resultLabel.hidden = $("overview-progress-content").hidden;
    resultLabel.classList.toggle("operation-running", active);
    if (check) {
      const indexCheck = view.indexSelected;
      $("probe-title").textContent = indexCheck ? "Verifying shared index" : "Verifying environment readiness";
      $("probe-expectation").textContent = indexCheck ? "Waiting for a valid environment directory" : "Stack applied · Waiting for HTTP " + check.expected;
      $("probe-attempt").textContent = "Attempt " + check.attempt;
      $("readiness-method").textContent = check.method;
      $("readiness-url").href = check.url;
      $("readiness-url").textContent = check.url;
      $("readiness-observation").textContent = check.observation ? "Last observation · " + check.observation : "Waiting for a response…";
      $("readiness-observation").classList.toggle("probe-warning", Boolean(check.observation));
      $("stop-readiness").onclick = async () => {
        try {
          const response = await post("/api/stop-readiness", {id:check.id});
          if (!response.ok && response.status !== 409) throw new Error("Could not stop the readiness check.");
          await refresh();
        } catch (error) { showConnection(error.message); }
      };
    }
    $("overview-status-title").textContent = active ? "Current action" : "Latest deployment";
    let result, detail;
    if (active) {
      const action = view.actionOptions?.find(option => option.value === view.action);
      result = (action?.label || view.action) + (view.status === "stopping" ? " · Stopping" : " · In progress");
      detail = view.phaseTitle || progress.label;
    } else {
      const latest = (view.deploymentHistory || []).filter(record => !record.operation || ["deploy","destroy"].includes(record.operation))
        .sort((a,b) => Date.parse(b.finishedAt) - Date.parse(a.finishedAt))[0];
      if (view.indexSelected && view.sharedIndex?.status === "removed" && (!latest || latest.operation !== "destroy") && view.inventory?.source === "teardown") {
        $("overview-status-title").textContent = "Shared index status";
        resultLabel.classList.toggle("teardown-status", true);
        resultLabel.textContent = "Resources removed by teardown";
        $("overview-status-detail").textContent = "Recorded in shared index settings";
        return;
      }
      if (latest?.operation === "destroy") {
        $("overview-status-title").textContent = "Latest teardown";
        resultLabel.classList.toggle("teardown-status", latest.outcome === "succeeded");
      }
      result = latest ? latest.outcome[0].toUpperCase() + latest.outcome.slice(1) : "No deployment recorded";
      if (latest?.outcome === "inconclusive") result = "Complete with inconclusive checks";
      detail = latest?.pendingVerification || (latest ? (latest.operation === "destroy" && latest.applyStatus === "succeeded" ? "Resources removed · " : "") + new Date(latest.finishedAt).toLocaleString() : "");
    }
    $("overview-status-result").textContent = result;
    $("overview-status-detail").textContent = detail;
  }
  window.updatePreviewWorkspace = view => {
    if(!showWorkspace(view)) {renderReadinessClock(undefined);state.reportRun=null;return;}
    const kind=view.prompt?.kind;
    const choosingTarget=kind==="actions" || kind==="environment";
    const finished = !kind && ["complete","failed","cancelled"].includes(view.status);
    $("overview-controls").hidden = Boolean(view.readiness) && !finished;
    $("overview-progress-content").hidden = finished;
    const target=finished ? $("overview-action-outcome") : choosingTarget?$("actions-slot"):kind==="form"?$("inputs-slot"):slot;
    const modal=kind && kind!=="finish-deletion" && !choosingTarget && (kind!=="form" || view.prompt?.modal || view.action==="destroy-all") ? (kind==="teardown" ? "teardown" : "prompt") :
      view.signIn ? "signIn" : null;
    setDialog(modal);
    const settingsActive = !modal && kind === "form";
    const bottom = $("settings-controls-bottom");
    bottom.hidden = !settingsActive;
    if (!settingsActive) $("settings-controls-top").hidden = true;
    if (!modal) {
      const controls = settingsActive ? bottom : $("overview-controls");
      if (stop.parentNode !== controls) controls.append(stop);
      if (promptActions.parentNode !== controls) controls.append(promptActions);
      if (settingsActive && countdown.parentNode !== bottom) bottom.prepend(countdown);
    }
    if(!modal && panel.parentNode!==target) target.prepend(panel);
    // A running stage is already represented by its progress substep. Keep
    // the center panel for forms, questions, outcomes, and diagnostics.
    panel.hidden=kind==="finish-deletion" || !kind && Boolean(view.action) && ["running","stopping"].includes(view.status);
    window.renderStandbyWorkspace?.(view);
    const nextWorkspace = view.indexSelected ? "shared-index" : view.environment ? "environment:" + view.environment : null;
    const switchedWorkspace = canSwitchWorkspace && workspaceKey !== null && nextWorkspace !== null && workspaceKey !== nextWorkspace;
    switchOrder(nextWorkspace && JSON.stringify([view.inventory?.project || "",nextWorkspace]));
    workspaceKey = nextWorkspace;
    canSwitchWorkspace = choosingTarget || ["complete", "failed", "cancelled"].includes(view.status);
    if (switchedWorkspace) {
      if (window.matchMedia?.("(prefers-reduced-motion: no-preference)")?.matches) {
        workspace.querySelector(".main")?.animate?.([{opacity:.65},{opacity:1}], {duration:140,easing:"ease-out"});
      }
      const selectedTab = selectedTabs.get(workspaceKey);
      if (selectedTab) activate(selectedTab);
      switchedRun = view.run;
    }
    if (finished && view.action) {
      finishedRun = view.run;
      lastResult = {scope:workspaceKey, action:view.action, status:view.status,
        detail:view.pendingVerification || view.error || "", diagnostics:view.diagnostics};
    }
    const nextRoute=view.run+":"+(view.prompt?.id||view.phase+":"+view.status);
    if(routeKey!==nextRoute || switchedWorkspace) {
      routeKey=nextRoute;
      // Switching targets can publish a new action prompt immediately or on the next update.
      const preserveTab = kind === "actions" && switchedRun === view.run;
      if(choosingTarget) {
        if(!preserveTab && (finishedRun === null || view.run !== finishedRun + 1)) activate($("actions-tab"));
      }
      else if(kind==="form" && !modal) activate($("inputs-tab"));
      else if(!modal && view.action) activate($("overview-tab"));
      if(kind || view.action || view.status !== "running") switchedRun = null;
      if(modal) (modal==="signIn" ? signIn : dialog.querySelector("input:not([type=hidden])") || dialog.querySelector("button"))?.focus();
    }
    const key=JSON.stringify(workspaceKey)+":"+view.run+":"+JSON.stringify(view.inventory)+":"+JSON.stringify(view.changes)+":"+JSON.stringify(view.changeCountsByOwner);
    if(key!==state.reportRun) {state.reportRun=key;buildInventory(view);renderOwnerFilters();details();tree();changes();}
    context(view);
    renderIssues(view.inventory);
    const source=[...$("phases").children], progressBody=$("progress-body"), previousScroll=progressBody.scrollTop;
    const latest=(view.substeps||[]).at(-1), progressKey=[view.run,view.phase,view.phaseTitle,(view.substeps||[]).length,view.status].join(":");
    let progressTarget=null;
    const progress=actionProgress(view,source.map(n=>({phase:n.dataset.phase,label:n.textContent})));
    const diagnostics = $("previous-run-diagnostics");
    diagnostics.hidden = true;
    if (finished) {
      $("overview-status-title").textContent = "Action result";
      $("overview-status-result").hidden = true;
      $("overview-action-icon").hidden = true;
    } else {
      renderOverviewStatus(view, progress);
      if (choosingTarget && !view.action && lastResult && lastResult.scope === workspaceKey && view.run === finishedRun + 1) {
        const label = view.actionOptions?.find(option => option.value === lastResult.action)?.label || lastResult.action;
        $("overview-status-title").textContent = "Action result";
        $("overview-status-result").textContent = label + " · " + lastResult.status;
        $("overview-status-detail").textContent = lastResult.detail;
        if (lastResult.diagnostics) {
          if (diagnostics.dataset.run !== String(finishedRun)) {
            diagnostics.dataset.run = String(finishedRun);
            diagnostics.replaceChildren();
            addCopyDiagnostics(diagnostics, diagnostics, lastResult.diagnostics);
          }
          diagnostics.hidden = false;
        }
      }
    }
    $("progress-panel").classList.toggle("inactive",progress.inactive);
    progressBody.setAttribute("aria-disabled",String(progress.inactive));
    $("progress-caption").textContent=progress.label;
    $("progress-percent").textContent=progress.percent+"%";
    $("action-progress").value=progress.percent;
    $("progress-panel").classList.toggle("is-working", !progress.inactive && view.status === "running");
    const layoutKey = JSON.stringify([progress.groups, progress.inactive, source.map(n => [n.className,n.getAttribute("aria-current")]), latest?.title, latest?.phase]);
    if (layoutKey !== state.phaseLayoutKey) {
      state.phaseLayoutKey = layoutKey;
      $("workspace-phases").replaceChildren(...progress.groups.map(({phase,label,steps:entries})=>{
        const n=source.find(node=>node.dataset.phase===phase);
        const li=el("li","",progress.inactive && !entries.length ? "" : n.className);
        li.append(el("div",label,"phase-row"));
        if(entries.length) {
          li.classList.add("has-substeps");
          const steps=el("ol","","substeps");
          for(const step of entries) {
            const item=el("li","","substep "+(step.status||"running"));
            item.append(el("span","","substep-marker"),el("span",step.title+(step.status==="skipped" ? " · Skipped" : step.optional && step.status==="pending" ? " · If needed" : ""),"substep-title"));
            if(step.status==="running" || step.status==="stopping")item.setAttribute("aria-current","step");
            if(latest?.phase===phase && latest.title===step.title)progressTarget=item;
            steps.append(item);
          }
          li.append(steps);
        } else if(!progress.inactive && n.getAttribute("aria-current"))li.setAttribute("aria-current","step");
        return li;
      }));
      progressBody.scrollTop=previousScroll;
      state.progressTarget=progressTarget || progressBody.querySelector('[aria-current="step"]');
    }
    if(progressKey!==state.progressKey) {
      state.progressKey=progressKey;
      const target=state.progressTarget;
      if(target)requestAnimationFrame(()=>{if(state.progressKey===progressKey)revealProgress(target);});
    }
  };
})();
