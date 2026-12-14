"use strict";
// Each row describes a stage emitted by the CLI. Conditional stages are
// announced up front and only earn completion credit when actually performed.
function actionProgress(view, phases) {
  const action = view.prompt?.kind === "actions" ? "" : view.action;
  const groups = phases.map(({phase, label}) => ({phase, label, steps: []}));
  const byPhase = new Map(groups.map(group => [group.phase, group]));
  if (!action) return {groups, inactive:true, percent:0, label:"Inactive · " + groups.length + " steps"};
  function add(phase, title, actions, optional = false) {
    if (!actions || actions.split(" ").includes(action)) {
      byPhase.get(phase).steps.push({title, optional, status:"pending"});
    }
  }
  const env = "setup deploy preview status report destroy github-setup github-teardown";
  const index = "deploy-index preview-index register-index status-index report-index destroy-index";
  const cloud = env + " " + index + " drift drift-index destroy-all";
  add("settings", "Configure deployment");
  add("settings", "Configure the deployment domain", "configure-domain");
  add("settings", "Review deployment settings", env, true);
  add("settings", "Finish AWS SSO setup in the terminal", env, true);
  add("connect", "Verify cloud access", cloud);
  add("connect", "Sign in to AWS", cloud, true);
  add("connect", "Sign in to GitHub", "setup deploy github-setup github-teardown", true);
  add("prepare", "Verify deployment state", "setup deploy preview report status destroy github-setup destroy-all");
  add("prepare", "Prepare GitHub deployment", "setup deploy github-setup", true);
  add("prepare", "Review GitHub deployment setup", "setup deploy github-setup", true);
  add("prepare", "Prepare the Pulumi stack", "setup deploy preview report status destroy destroy-all");
  add("prepare", "Clear the build cache", "clean-cache");
  add("prepare", "Read stack outputs", "status");
  add("prepare", "Generate environment artifact report", "report");
  add("prepare", "Build shared index artifacts", "preview-index deploy-index");
  add("prepare", "Build deployment artifacts", "setup build preview deploy");
  add("prepare", "Read current Pulumi state", "drift drift-index");
  add("prepare", "Generate shared index artifact report", "report-index");
  add("preview", "Preview changes with Pulumi", "deploy preview");
  add("preview", "Check for drift", "drift drift-index");
  add("preview", "Preview shared index", "deploy-index preview-index");
  add("apply", "Apply the saved plan", "deploy");
  add("apply", "Verify environment readiness", "deploy", true);
  add("apply", "Publish environment discovery", "deploy", true);
  add("apply", "Destroy the confirmed stack", "destroy destroy-all");
  add("apply", "Remove GitHub deployment configuration", "github-teardown");
  add("apply", "Remove shared discovery index", "destroy-all");
  add("apply", "Remove shared index", "destroy-index");
  add("apply", "Deploy shared index", "deploy-index");
  add("apply", "Verify shared index", "deploy-index register-index status-index");

  for (const event of view.substeps || []) {
    const group = byPhase.get(event.phase);
    if (!group) continue;
    let step = group.steps.find(s => s.title === event.title);
    if (!step) { step = {title:event.title}; group.steps.push(step); }
    step.status = event.status;
  }
  const shown = groups.filter(g => g.steps.length);
  const current = shown.findIndex(g => g.phase === view.phase);
  const finished = view.status === "complete";
  const steps = shown.flatMap(g => g.steps);
  for (const step of steps) {
    if (finished && step.status === "pending") step.status = "skipped";
  }
  const complete = steps.filter(s => s.status === "complete").length;
  const percent = finished ? 100 : Math.min(99, Math.floor(100 * complete / steps.length));
  const caption = current < 0 ? "Starting" : "Step " + (current + 1) + " of " + shown.length + " · " + shown[current].label;
  return {groups:shown, percent, label:finished ? "Complete" : caption, inactive:!["running","stopping"].includes(view.status)};
}
if (typeof module !== "undefined") module.exports = actionProgress;
