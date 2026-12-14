"use strict";

(() => {
  let rendered;
  const applyStatus = {
    "not-started": "Apply did not start",
    failed: "Apply failed. Some changes may have reached AWS.",
    succeeded: "Apply completed",
  };

  async function downloadReport(record, control, status) {
    control.disabled = true;
    status.textContent = "";
    try {
      const path = "/api/deployment-history/report?id=" + encodeURIComponent(record.id);
      const response = await fetch(path, {headers: authHeaders});
      if (!response.ok) throw new Error("Report unavailable");
      const reportURL = URL.createObjectURL(await response.blob());
      const link = node("a");
      link.href = reportURL;
      link.download = "deployment-" + record.id + ".html";
      link.click();
      setTimeout(() => URL.revokeObjectURL(reportURL), 30000);
    } catch {
      status.textContent = "Could not download the artifact report.";
    } finally {
      control.disabled = false;
    }
  }

  function changesText(record) {
    const counts = [
      [record.created, "create"], [record.updated, "update"],
      [record.replaced, "replace"], [record.deleted, "delete"], [record.other, "other"],
    ].filter(([count]) => count > 0);
    return counts.length ? "Plan changes · " + counts.map(([count, label]) => count + " " + label).join(" · ") :
      "No plan changes recorded.";
  }

  function historyItem(record) {
    const failed = record.outcome === "failed";
    const card = node("article", "", "deployment-history-entry");
    const teardown = record.operation === "destroy";
    const title = record.outcome === "inconclusive" ? "Deployment complete with inconclusive checks" : teardown ? "Teardown · " + record.outcome : record.outcome === "cancelled" ? "Latest cancelled deployment" : record.outcome === "incomplete" ? "Deployment incomplete" : failed ? "Latest failed attempt" : "Last successful deployment";
    card.append(node("h3", title, teardown && record.outcome === "succeeded" ? "teardown-status" : ""));
    const date = node("time", new Date(record.finishedAt).toLocaleString());
    date.dateTime = record.finishedAt;
    card.append(date);
    if (record.pendingVerification) card.append(node("p", record.pendingVerification));
    if (record.revision) {
      const revision = node("p", "Commit ");
      const code = node("code", record.revision.slice(0, 12));
      code.title = record.revision;
      revision.append(code);
      if (record.dirty) revision.append(" · Working tree had changes");
      card.append(revision);
    }
    if (!teardown) card.append(node("p", changesText(record)));
    if (!teardown && (failed || record.outcome === "incomplete")) {
      let status = applyStatus[record.applyStatus] || "Apply status unavailable for this report.";
      if (record.outcome === "incomplete") status += " · Report incomplete";
      card.append(node("p", status));
    }
    if (record.readinessVerified) card.append(node("p", "Endpoint verified after deployment."));
    if (record.publicationSkipped) card.append(node("p", "Discovery publication was skipped."));
    const download = button("Download artifact report", "outline");
    download.setAttribute("aria-label", download.textContent + " for " + title);
    const feedback = node("p");
    feedback.setAttribute("role", "status");
    download.onclick = () => downloadReport(record, download, feedback);
    card.append(download, feedback);
    return card;
  }

  window.renderDeploymentHistory = view => {
    const history = get("deployment-history");
    const records = view.deploymentHistory || [];
    const environment = view.environment || view.inventory?.environment;
    const key = JSON.stringify([environment, records]);
    const latest = records.reduce((last, record) => !last || record.id > last.id ? record : last, null);
    window.recheckVisibleHistory = () => {
      if (latest?.outcome === "inconclusive") post("/api/deployment-history/recheck", {id:latest.id})
        .then(response => response.status === 204 && refresh()).catch(() => {});
    };
    if (key === rendered) return;
    window.recheckVisibleHistory();
    rendered = key;
    const heading = node("div", "", "section-title");
    heading.append(node("h2", "Deployment and teardown history"));
    history.replaceChildren(heading);
    if (records.length === 0) {
      history.append(node("p", environment ? "No deployment reports for this environment yet." :
        "Select an environment to view deployment history.", "muted"));
      return;
    }
    const prune = button("Clear older history", "clear-history");
    const keyRecord = records.find(record => record.pruneKey);
    prune.disabled = !keyRecord;
    const status = node("p");
    status.setAttribute("role", "status");
    prune.onclick = async () => {
      const stack = view.inventory?.stack || (view.indexSelected ? "Shared index" : environment);
      if (!(await confirmTarget(deploymentTarget(view, ""), "Delete older reports for " + stack + "?", "Only the latest result and its report will be kept."))) return;
      prune.disabled = true;
      try {
        const response = await post("/api/deployment-history/prune", {key:keyRecord.pruneKey});
        if (!response.ok) throw new Error((await response.text()).trim());
        await refresh();
      } catch (error) {
        status.textContent = error.message || "Could not clear older history.";
        prune.disabled = false;
      }
    };
    heading.append(prune);
    history.append(status);
    const list = node("div", "", "deployment-history-list");
    list.append(...records.map(historyItem));
    history.append(list);
  };
})();
