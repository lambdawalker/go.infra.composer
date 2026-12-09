"use strict";
(() => {
  function appendLinks(container, heading, artifacts, emptyMessage, navigate, bindPreview) {
    const title = document.createElement("h3");
    title.className = "subartifact-heading";
    title.textContent = heading;
    container.append(title);
    if (artifacts.length === 0) {
      const empty = document.createElement("p");
      empty.className = "muted";
      empty.textContent = emptyMessage;
      container.append(empty);
      return;
    }
    const list = document.createElement("ul");
    list.className = "detail-tree";
    list.setAttribute("aria-label", heading);
    for (const artifact of artifacts) {
      const item = document.createElement("li");
      const button = document.createElement("button");
      button.type = "button";
      button.className = "detail-tree-entry";
      button.textContent = artifact.name || artifact.key;
      button.onclick = () => navigate(artifact);
      bindPreview(button, artifact);
      item.append(button);
      list.append(item);
    }
    container.append(list);
  }

  window.renderArtifactDependencies = (container, selected, nodes, navigate, preview = () => {}) => {
    let hovered = null, focused = null;
    const update = () => preview(hovered || focused);
    const bindPreview = (button, artifact) => {
      button.onpointerenter = () => { hovered = artifact; update(); };
      button.onpointerleave = () => { if (hovered === artifact) hovered = null; update(); };
      button.onfocus = () => { focused = artifact; update(); };
      button.onblur = () => { if (focused === artifact) focused = null; update(); };
    };
    const links = new Set(selected.dependencies || []);
    const dependencies = [];
    const users = [];
    for (const artifact of nodes) {
      if (artifact.key === selected.key) continue;
      if (links.has(artifact.key)) dependencies.push(artifact);
      if (artifact.dependencies?.includes(selected.key)) users.push(artifact);
    }
    appendLinks(container, "Depends on", dependencies, "No dependencies recorded.", navigate, bindPreview);
    appendLinks(container, "Used by", users, "No dependents recorded.", navigate, bindPreview);
    return () => { hovered = focused = null; update(); };
  };
})();
