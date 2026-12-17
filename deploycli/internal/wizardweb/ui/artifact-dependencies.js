"use strict";
(() => {
  function appendLinks(container, heading, artifacts, emptyMessage, navigate, bindPreview, files) {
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
    title.tabIndex = 0;
    title.title = "Highlight all listed artifacts";
    bindPreview(title, artifacts);
    const list = document.createElement("ul");
    list.className = "detail-tree";
    list.setAttribute("aria-label", heading);
    const grouped=files ? artifacts.filter(a=>files.has(a)) : [];
    const fileList=document.createElement("ul");
    for (const artifact of artifacts) {
      const item = document.createElement("li");
      const button = document.createElement("button");
      button.type = "button";
      button.className = "detail-tree-entry";
      button.textContent = artifact.name || artifact.key;
      button.onclick = event => navigate(artifact,event);
      bindPreview(button, artifact);
      item.append(button);
      (files?.has(artifact) ? fileList : list).append(item);
    }
    if(grouped.length) {
      const item=document.createElement("li"), group=document.createElement("details"), title=document.createElement("summary");
      title.textContent=grouped.length+" S3 files";
      group.append(title);group.append(fileList);item.append(group);list.append(item);
    }
    container.append(list);
  }

  window.renderArtifactDependencies = (container, selected, nodes, navigate, preview = () => {}) => {
    let hovered = null, focused = null;
    const update = () => preview((hovered || focused)?.artifacts || null);
    const bindPreview = (element, artifacts) => {
      const target = {artifacts};
      element.onpointerenter = () => { hovered = target; update(); };
      element.onpointerleave = () => { if (hovered === target) hovered = null; update(); };
      element.onfocus = () => { focused = target; update(); };
      element.onblur = () => { if (focused === target) focused = null; update(); };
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
    appendLinks(container, "Used by", users, "No dependents recorded.", navigate, bindPreview, selected.files);
    const children = selected.children || [];
    appendLinks(container, "Subartifacts (" + children.length + ")", children, "No subartifacts", navigate, bindPreview, selected.files);
    return () => { hovered = focused = null; update(); };
  };
})();
