"use strict";

const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

// Exercise the shipped renderer, without requiring npm packages at wizard runtime.
const context = {};
vm.runInNewContext(fs.readFileSync(path.join(__dirname,
  "../../../../internal/reportui/vendor/topology-three.js"), "utf8"), context);
const {THREE: T, SelectionOutline} = context.WizardTopologyThree;

function fixture(failAt = 0) {
  const scene = new T.Scene();
  scene.background = new T.Color(0x123456);
  const camera = new T.PerspectiveCamera();
  const visual = new T.Mesh(new T.BoxGeometry(), new T.MeshStandardMaterial());
  const foreground = new T.Mesh(new T.BoxGeometry(), new T.MeshStandardMaterial());
  const rim = new T.LineSegments(new T.EdgesGeometry(new T.BoxGeometry()),
    new T.LineBasicMaterial({color: 0xa0cee4}));
  rim.layers.enable(3);
  // Layer filtering must not hide a line's mesh children from the depth pass.
  rim.add(foreground);
  scene.add(visual, rim);

  const draws = [];
  const renderer = {
    capabilities: {maxSamples: 4}, autoClear: true,
    target: {name: "destination"}, color: new T.Color(0xabcdef), alpha: .5,
    getRenderTarget() { return this.target; },
    setRenderTarget(target) { this.target = target; },
    getClearColor(color) { return color.copy(this.color); },
    getClearAlpha() { return this.alpha; },
    setClearColor(color, alpha) { this.color.set(color); this.alpha = alpha; },
    getDrawingBufferSize(size) { return size.set(400, 300); },
    clear() {},
    render(currentScene, currentCamera) {
      const visible = [];
      currentScene.traverseVisible(object => {
        if (object.material && object.layers.test(currentCamera.layers)) {
          visible.push({object, material: object.material});
        }
      });
      draws.push(visible);
      if (draws.length === failAt) throw new Error("Rendering interrupted");
    }
  };
  const outline = new SelectionOutline(renderer);
  const original = {
    background: scene.background, cameraMask: camera.layers.mask,
    destination: renderer.target, color: renderer.color.getHex(),
    objects: [visual, foreground, rim].map(object =>
      ({object, material: object.material, mask: object.layers.mask, visible: object.visible}))
  };
  return {scene, camera, visual, foreground, rim, renderer, outline, draws, original};
}

function assertRestored(f) {
  assert.equal(f.scene.background, f.original.background);
  assert.equal(f.camera.layers.mask, f.original.cameraMask);
  assert.equal(f.renderer.target, f.original.destination);
  assert.equal(f.renderer.autoClear, true);
  assert.equal(f.renderer.color.getHex(), f.original.color);
  assert.equal(f.renderer.alpha, .5);
  for (const {object, material, mask, visible} of f.original.objects) {
    assert.equal(object.material, material);
    assert.equal(object.layers.mask, mask);
    assert.equal(object.visible, visible);
  }
}

test("selection and hover masks exclude platform rims while preserving mesh occlusion", () => {
  const f = fixture();
  try {
    for (const colors of [undefined, {edge: [1, .68, .2], halo: [.5, .24, .03]}]) {
      f.draws.length = 0;
      f.outline.render(f.scene, f.camera, f.visual, 400, 300, colors);
      assert.deepEqual(f.draws[0].map(draw => draw.object.uuid), [f.visual.uuid]);
      assert.deepEqual(f.draws[1].map(draw => draw.object.uuid), [f.foreground.uuid],
        "only meshes may write to the occlusion mask; lines must not create silhouettes");
      assert.equal(f.draws[0][0].material, f.outline.silhouette);
      assert.equal(f.draws[1][0].material, f.outline.occluder);
      assertRestored(f);
      // Platform outlines remain visible to the ordinary scene render.
      f.renderer.render(f.scene, f.camera);
      assert.ok(f.draws.at(-1).some(draw => draw.object === f.rim));
    }
  } finally { f.outline.dispose(); }
});

test("outline failures restore scene layers, materials and renderer state", () => {
  for (const failAt of [1, 2, 3]) {
    const f = fixture(failAt);
    try {
      assert.throws(() => f.outline.render(f.scene, f.camera, f.visual, 400, 300),
        /Rendering interrupted/);
      assertRestored(f);
    } finally { f.outline.dispose(); }
  }
});

test("group preview combines model silhouettes in one mask without including platform rims", () => {
  const f = fixture();
  try {
    f.outline.render(f.scene, f.camera, [f.visual, f.foreground, f.visual], 400, 300,
      {edge: [1, .68, .2], halo: [.5, .24, .03]});
    assert.equal(f.draws.length, 3, "group size must not multiply rendering passes");
    assert.deepEqual(f.draws[0].map(draw => draw.object.uuid), [f.visual.uuid, f.foreground.uuid]);
    assert.ok(f.draws[0].every(draw => draw.material === f.outline.silhouette));
    assert.deepEqual(f.draws[1], [], "all highlighted meshes share the silhouette pass; rims are excluded");
    assertRestored(f);
  } finally { f.outline.dispose(); }
});
