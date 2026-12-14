const test = require("node:test");
const assert = require("node:assert/strict");
const progress = require("../ui/action-progress");
const phases = ["settings","connect","prepare","preview","apply"].map(phase => ({phase,label:phase}));

test("build announces both tasks before work and credits each completed task once", () => {
  const view = {action:"build",phase:"settings",status:"running"};
  const start = progress(view, phases);
  assert.equal(start.percent, 0);
  assert.deepEqual(start.groups.flatMap(g => g.steps.map(s => s.title)), ["Configure deployment","Build deployment artifacts"]);
  view.substeps = [{phase:"settings",title:"Configure deployment",status:"complete"},
    {phase:"prepare",title:"Build deployment artifacts",status:"running"}];
  assert.equal(progress(view, phases).percent, 50);
  view.status = "failed";
  assert.equal(progress(view, phases).percent, 50);
  view.status = "complete";
  assert.equal(progress(view, phases).percent, 100);
});

test("idle panel shows five disabled phases and clears the previous run", () => {
  const result = progress({action:"deploy",prompt:{kind:"actions"},status:"running"}, phases);
  assert.equal(result.inactive, true);
  assert.equal(result.percent, 0);
  assert.equal(result.groups.length, 5);
  assert.ok(result.groups.every(g => !g.steps.length));
});

test("multiple subtasks in one phase advance the percentage before the phase ends", () => {
  const view = {action:"deploy",phase:"prepare",status:"running",substeps:[]};
  let previous = 0;
  for (const title of ["Verify deployment state","Prepare the Pulumi stack","Build deployment artifacts"]) {
    view.substeps.push({phase:"prepare",title,status:"complete"});
    const {percent} = progress(view, phases);
    assert.ok(percent > previous && percent < 100);
    previous = percent;
  }
});
