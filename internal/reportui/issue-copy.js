function bindIssueCopy(panel) {
  panel.addEventListener("click", async event => {
    const button = event.target.closest(".copy-issue,.copy-all-issues");
    if (!button) return;
    const all = button.classList.contains("copy-all-issues");
    const cards = all ? Array.from(panel.querySelectorAll(".issue-card")) : [button.closest(".issue-card")];
    const text = cards.map(card => card.querySelector("summary").textContent + "\n" + card.querySelector("pre").textContent).join("\n\n");
    let copied = false;
    try {
      await navigator.clipboard.writeText(text);
      copied = true;
    } catch {
      const field = document.createElement("textarea");
      field.value = text;
      document.body.append(field);
      field.select();
      try { copied = document.execCommand("copy"); }
      finally { field.remove(); button.focus(); }
    }
    panel.querySelector(".copy-status").textContent = copied ? (all ? "All issues copied" : "Issue copied") : "Copy unavailable";
  });
}
