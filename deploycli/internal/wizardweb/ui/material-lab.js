(() => {
  "use strict";
  const el = id => document.getElementById(id);
  const {THREE: T, GLTFLoader, RoomEnvironment, LayeredGlass} = WizardTopologyThree;
  const specs = {
    glass: [
      ["transmission", "Transmission", 0, 1, .001],
      ["roughness", "Roughness", 0, 1, .001],
      ["ior", "Index of refraction", 1, 2.333, .001],
      ["thickness", "Optical thickness", 0, 3, .001],
      ["attenuationDistance", "Absorption distance", .001, 10, .001]
    ],
    finish: [
      ["metalness", "Metalness", 0, 1, .001],
      ["clearcoat", "Clearcoat", 0, 1, .001],
      ["clearcoatRoughness", "Coat roughness", 0, 1, .001],
      ["opacity", "Surface opacity", 0, 1, .001]
    ],
    lighting: [
      ["environmentIntensity", "Environment", 0, 3, .01],
      ["exposure", "Exposure", .1, 3, .01],
      ["keyIntensity", "Key light", 0, 5, .01],
      ["rimIntensity", "Rim light", 0, 5, .01],
      ["azimuth", "Azimuth (°)", -180, 180, 1],
      ["elevation", "Elevation (°)", -10, 75, 1],
      ["zoom", "Zoom", .6, 2.4, .01]
    ]
  };
  const hslSpecs = [
    ["h", "Hue (°)", 0, 360, 1],
    ["s", "Saturation (%)", 0, 100, .1],
    ["l", "Lightness (%)", 0, 100, .1]
  ];
  const initialView = {
    environmentIntensity: .78, exposure: 1, keyIntensity: 1.65, rimIntensity: 2,
    azimuth: 17, elevation: 15, zoom: 1, background: "#344553", grid: true
  };
  const clear = {
    baseColor: "#FFFFFF", attenuationColor: "#FFFFFF", transmission: 1, roughness: .045,
    ior: 1.48, thickness: .11, attenuationDistance: 1,
    metalness: 0, clearcoat: .28, clearcoatRoughness: .10, opacity: 1
  };
  const catalog = [
    {id: "acm", title: "ACM certificate", material: "Sapphire ribbon glass"},
    {id: "s3", title: "Amazon S3", material: "Green optical glass"},
    {id: "route53", title: "Route 53", material: "Violet optical glass"}
  ];
  const previews = [];
  const fields = new Map();
  const colorFields = new Map();
  const presets = new Map([["clear", clear]]);
  const view = {...initialView};
  let material = {...clear};
  let mode = "test";
  let queued = false;
  let ready = false;
  let renderer, scene, camera, glassRenderer, floor, grid, key, rim;

  function normalize(value, min, max, step) {
    return Number((Math.max(min, Math.min(max, Math.round((value-min)/step)*step+min))).toFixed(6));
  }
  function addRange(section, spec, state, onInput) {
    const [name, title, min, max, step] = spec;
    const row = document.createElement("div");
    row.className = "field";
    const label = document.createElement("label");
    label.htmlFor = name + "-range";
    label.textContent = title;
    const range = document.createElement("input");
    const number = document.createElement("input");
    range.type = "range";
    number.type = "number";
    range.id = label.htmlFor;
    number.setAttribute("aria-label", title + " exact value");
    for (const control of [range, number]) Object.assign(control, {min, max, step});
    const sync = value => { range.value = value; number.value = value; };
    fields.set(name, sync);
    sync(state());
    const commit = value => {
      const precise = normalize(value, min, max, step);
      sync(precise);
      onInput(precise);
    };
    range.addEventListener("input", () => commit(range.valueAsNumber));
    number.addEventListener("input", () => {
      if (number.validity.valid && Number.isFinite(number.valueAsNumber)) {
        range.value = number.value;
        onInput(number.valueAsNumber);
      }
    });
    number.addEventListener("change", () => {
      commit(Number.isFinite(number.valueAsNumber) ? number.valueAsNumber : state());
    });
    number.addEventListener("blur", () => { if (!number.validity.valid || !number.value) sync(state()); });
    row.append(label, range, number);
    el(section).append(row);
  }

  function wireColor(name, picker, field, read, update) {
    const sync = value => {
      field.value = value.toUpperCase();
      picker.value = value.toLowerCase();
      field.removeAttribute("aria-invalid");
    };
    colorFields.set(name, sync);
    const changed = value => { sync(value); update(value.toUpperCase()); };
    picker.addEventListener("input", () => changed(picker.value));
    function readField() {
      const hex = field.value.trim().replace(/^#/, "");
      if (/^[0-9a-f]{6}$/i.test(hex)) changed("#" + hex);
      else field.setAttribute("aria-invalid", "true");
    }
    field.addEventListener("change", readField);
    field.addEventListener("keydown", event => {
      if (event.key === "Enter") { event.preventDefault(); readField(); }
      if (event.key === "Escape") sync(read());
    });
    sync(read());
  }
  function addColor(name, title) {
    const row = document.createElement("div");
    row.className = "colorfield";
    const label = document.createElement("label");
    label.htmlFor = name + "-hex";
    label.textContent = title;
    const picker = document.createElement("input");
    picker.type = "color";
    picker.setAttribute("aria-label", title + " color picker");
    const field = document.createElement("input");
    field.type = "text";
    field.id = label.htmlFor;
    field.maxLength = 7;
    field.spellcheck = false;
    row.append(label, picker, field);
    el("colors").append(row);
    wireColor(name, picker, field, () => material[name], value => {
      material[name] = value;
      syncHSL();
      schedule();
    });
  }
  function readHSL() {
    const {h, s, l} = new T.Color(material[el("color-target").value]).getHSL({}, T.SRGBColorSpace);
    return {h: Math.round(h*360), s: Number((s*100).toFixed(1)), l: Number((l*100).toFixed(1))};
  }
  let hsl = readHSL();
  function syncHSL() {
    hsl = readHSL();
    for (const [name] of hslSpecs) fields.get(name)(hsl[name]);
  }
  addColor("baseColor", "Surface color");
  addColor("attenuationColor", "Absorption tint");
  wireColor("background", el("background-picker"), el("background-hex"), () => view.background, value => {
    view.background = value;
    schedule();
  });
  for (const section of ["glass", "finish", "lighting"]) {
    for (const spec of specs[section]) {
      const name = spec[0];
      const target = () => section === "lighting" ? view : material;
      addRange(section, spec, () => target()[name], value => {
        target()[name] = value;
        schedule();
      });
    }
  }
  for (const spec of hslSpecs) {
    const name = spec[0];
    addRange("hsl", spec, () => hsl[name], value => {
      hsl[name] = value;
      const target = el("color-target").value;
      const color = new T.Color().setHSL(hsl.h/360, hsl.s/100, hsl.l/100, T.SRGBColorSpace);
      material[target] = "#" + color.getHexString(T.SRGBColorSpace).toUpperCase();
      colorFields.get(target)(material[target]);
      schedule();
    });
  }
  el("color-target").addEventListener("change", syncHSL);
  el("all-glass").addEventListener("change", schedule);
  el("grid").addEventListener("change", () => { view.grid = el("grid").checked; schedule(); });

  function setMode(value) {
    mode = value;
    el("test-mode").setAttribute("aria-pressed", String(mode === "test"));
    el("original-mode").setAttribute("aria-pressed", String(mode === "original"));
    schedule();
  }
  el("test-mode").addEventListener("click", () => setMode("test"));
  el("original-mode").addEventListener("click", () => setMode("original"));
  function loadPreset(name) {
    material = {...presets.get(name)};
    for (const key of ["baseColor", "attenuationColor"]) colorFields.get(key)(material[key]);
    for (const [key] of [...specs.glass, ...specs.finish]) fields.get(key)(material[key]);
    syncHSL();
    setMode("test");
  }
  el("preset").addEventListener("change", () => loadPreset(el("preset").value));
  el("reset").addEventListener("click", () => {
    Object.assign(view, initialView);
    for (const [key] of specs.lighting) fields.get(key)(view[key]);
    colorFields.get("background")(view.background);
    el("grid").checked = view.grid;
    el("all-glass").checked = false;
    el("color-target").value = "baseColor";
    el("preset").value = "acm";
    loadPreset("acm");
    el("status").textContent = "Reset to ACM sapphire glass.";
  });

  el("copy").addEventListener("click", async () => {
    const settings = JSON.stringify({
      preset: el("preset").options[el("preset").selectedIndex].textContent,
      material, application: el("all-glass").checked ? "all glass parts" : "primary glass parts",
      preview: mode, view
    }, null, 2);
    try {
      await navigator.clipboard.writeText(settings);
      el("status").textContent = "Settings copied. Paste them back into the chat.";
    } catch {
      const field = el("settings-json");
      field.value = settings;
      el("copy-dialog").showModal();
      field.select();
    }
  });

  function makeScene() {
    renderer = new T.WebGLRenderer({antialias: true, preserveDrawingBuffer: true});
    renderer.outputColorSpace = T.SRGBColorSpace;
    renderer.toneMapping = T.ACESFilmicToneMapping;
    scene = new T.Scene();
    camera = new T.PerspectiveCamera(34, 1, .1, 50);
    const room = new RoomEnvironment();
    const generator = new T.PMREMGenerator(renderer);
    const environment = generator.fromScene(room, .015);
    room.dispose();
    generator.dispose();
    scene.environment = environment.texture;
    glassRenderer = new LayeredGlass(renderer);
    key = new T.DirectionalLight(0xffead9);
    key.position.set(-4,7,5);
    rim = new T.DirectionalLight(0xc3e1ff);
    rim.position.set(4,5,-6);
    scene.add(key, rim, new T.HemisphereLight(0xe8f2ff,0x44374a,.45));
    const floorMaterial = new T.ShaderMaterial({
      uniforms: {base: {value: new T.Color()}},
      vertexShader: `
        varying vec2 ground;
        void main() {
          ground = position.xy;
          gl_Position = projectionMatrix * modelViewMatrix * vec4(position, 1.0);
        }`,
      fragmentShader: `
        uniform vec3 base;
        varying vec2 ground;
        void main() {
          float nearGround = 1.0 - smoothstep(2.0, 11.0, length(ground));
          gl_FragColor = vec4(base * (0.90 + 0.24 * nearGround), 1.0);
          #include <colorspace_fragment>
        }`
    });
    floor = new T.Mesh(new T.PlaneGeometry(50,50), floorMaterial);
    floor.rotation.x = -Math.PI/2;
    const points = [];
    for (let tick=-36;tick<=36;tick++) {
      const p = tick*.4;
      points.push(-14.4,.002,p, 14.4,.002,p, p,.002,-14.4, p,.002,14.4);
    }
    const geometry = new T.BufferGeometry();
    geometry.setAttribute("position", new T.Float32BufferAttribute(points,3));
    grid = new T.LineSegments(geometry,new T.LineBasicMaterial({color:0xa2b8ca,transparent:true,opacity:.16}));
    scene.add(floor, grid);
  }

  function valuesFrom(source) {
    const result = {baseColor: "#" + source.color.getHexString().toUpperCase(),
      attenuationColor: "#" + source.attenuationColor.getHexString().toUpperCase()};
    for (const [key,,min,max,step] of [...specs.glass, ...specs.finish]) {
      result[key] = normalize(source[key],min,max,step);
    }
    return result;
  }
  function makePreview(id, visual, primary) {
    const affected = [];
    const variants = new Map();
    visual.traverse(part => {
      if (!part.isMesh) return;
      const original = part.material;
      const authored = Array.isArray(original) ? original : [original];
      const edits = authored.map(source => {
        if (!(source.transmission > 0) && primary) return source;
        if (!variants.has(source)) variants.set(source, source.clone());
        return variants.get(source);
      });
      affected.push({part, original, authored, edits, array: Array.isArray(original)});
    });
    const group = new T.Group();
    group.add(visual);
    const canvas = el(id);
    previews.push({group, visual, primary, affected, variants, canvas, ctx: canvas.getContext("2d")});
    bindOrbit(canvas);
  }

  function applyMaterial(item) {
    const useAll = el("all-glass").checked;
    for (const [source, test] of item.variants) {
      if (item.primary && source !== item.primary && !useAll) continue;
      test.color.set(material.baseColor);
      test.attenuationColor.set(material.attenuationColor);
      const changesShader = Boolean(test.transmission) !== Boolean(material.transmission)
        || test.transparent !== (material.opacity < 1 || source.transparent)
        || Boolean(test.clearcoat) !== Boolean(material.clearcoat);
      for (const [name] of [...specs.glass, ...specs.finish]) test[name] = material[name];
      test.transparent = material.opacity < 1 || source.transparent;
      test.depthWrite = !test.transparent && source.depthWrite;
      if (changesShader) test.needsUpdate = true;
    }
    for (const {part, original, authored, edits, array} of item.affected) {
      if (mode === "original" && item.primary) { part.material = original; continue; }
      const select = (source, index) => (!item.primary || useAll || source === item.primary) ? edits[index] : source;
      part.material = array ? authored.map(select) : select(authored[0],0);
    }
  }
  function normalizeModel(visual) {
    const box = new T.Box3().setFromObject(visual);
    const size = box.getSize(new T.Vector3());
    const center = box.getCenter(new T.Vector3());
    const normalized = new T.Group();
    visual.position.set(-center.x,-box.min.y,-center.z);
    normalized.add(visual);
    normalized.scale.setScalar(1.7/Math.max(size.x,size.y,size.z));
    normalized.position.y = .013;
    return normalized;
  }
  async function loadCatalog() {
    const loader = new GLTFLoader();
    const models = await Promise.all(catalog.map(async item => {
      const {scene: model} = await loader.loadAsync("/models/aws/" + item.id + ".glb");
      let primary;
      model.traverse(part => {
        if (!part.isMesh) return;
        const materials = Array.isArray(part.material) ? part.material : [part.material];
        primary ||= materials.find(surface => surface.name === item.material);
      });
      if (!primary) throw new Error("Missing catalog material for " + item.title);
      return {...item, model, primary};
    }));
    for (const {id, model, primary} of models) {
      presets.set(id, valuesFrom(primary));
      makePreview(id, normalizeModel(model), primary);
    }
    const glass = new T.MeshPhysicalMaterial({transmission: 1});
    makePreview("square", normalizeModel(new T.Mesh(new T.BoxGeometry(1.55,1.55,.14),glass)), null);
    makePreview("sphere", normalizeModel(new T.Mesh(new T.SphereGeometry(.77,72,48),glass)), null);
  }

  function bindOrbit(canvas) {
    canvas.addEventListener("pointerdown", event => {
      if (event.button !== 0) return;
      canvas.setPointerCapture(event.pointerId);
    });
    canvas.addEventListener("pointermove", event => {
      if (!canvas.hasPointerCapture(event.pointerId)) return;
      view.azimuth = ((Math.round(view.azimuth - event.movementX*.75) + 540) % 360) - 180;
      view.elevation = normalize(view.elevation + event.movementY*.55,-10,75,1);
      fields.get("azimuth")(view.azimuth);
      fields.get("elevation")(view.elevation);
      schedule();
    });
  }
  function render() {
    queued = false;
    scene.background = new T.Color(view.background);
    floor.material.uniforms.base.value.copy(scene.background);
    grid.visible = view.grid;
    scene.environmentIntensity = view.environmentIntensity;
    renderer.toneMappingExposure = view.exposure;
    key.intensity = view.keyIntensity;
    rim.intensity = view.rimIntensity;
    const theta = view.azimuth * Math.PI / 180;
    const phi = view.elevation * Math.PI / 180;
    for (const item of previews) {
      const rect = item.canvas.getBoundingClientRect();
      if (!rect.width || !rect.height) continue;
      const factor = Math.min(devicePixelRatio || 1, 1.7);
      const width = Math.round(rect.width*factor), height = Math.round(rect.height*factor);
      if (item.canvas.width !== width) item.canvas.width = width;
      if (item.canvas.height !== height) item.canvas.height = height;
      if (renderer.domElement.width !== width || renderer.domElement.height !== height) renderer.setSize(width,height,false);
      camera.aspect = width/height;
      camera.updateProjectionMatrix();
      const length = 3.85 / (view.zoom * Math.min(1,camera.aspect));
      camera.position.set(length*Math.cos(phi)*Math.sin(theta), .85+length*Math.sin(phi), length*Math.cos(phi)*Math.cos(theta));
      camera.lookAt(0,.85,0);
      camera.updateMatrixWorld();
      applyMaterial(item);
      scene.add(item.group);
      glassRenderer.render(scene,camera,[item]);
      item.ctx.drawImage(renderer.domElement,0,0);
      scene.remove(item.group);
    }
  }
  function schedule() {
    if (!ready || queued) return;
    queued = true;
    requestAnimationFrame(render);
  }

  async function start() {
    try {
      makeScene();
      await loadCatalog();
      loadPreset("acm");
      const observer = new ResizeObserver(schedule);
      previews.forEach(item => observer.observe(item.canvas));
      el("preset").disabled = false;
      el("copy").disabled = false;
      el("reset").disabled = false;
      el("status").textContent = "";
      ready = true;
      schedule();
    } catch (error) {
      el("status").textContent = "";
      el("error").hidden = false;
      el("error").textContent = "Couldn’t start the 3D previews. Open this file in a browser with WebGL 2 enabled.";
      console.error(error);
    }
  }
  start();
})();
