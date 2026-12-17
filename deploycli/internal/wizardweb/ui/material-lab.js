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
  const modelTitles = {
    "aws/acm": "ACM certificate", "aws/acm-shield": "ACM certificate shield",
    "aws/acm-validation": "ACM certificate validation", "aws/route53": "Route 53",
    "aws/s3": "Amazon S3", "aws/ses": "SES certificate", "aws/iam": "IAM",
    "aws/s3-public-access-block": "S3 public access block",
    "aws/s3-bucket-encryption": "S3 bucket encryption",
    "aws/s3-bucket-versioning": "S3 bucket versioning",
    "aws/s3-bucket-policy": "S3 bucket policy",
    "aws/s3-object": "S3 object",
    "aws/cognito-user-pool-domain": "Cognito sign-in domain",
    "aws/secretsmanager": "Secrets Manager", "aws/dynamodb": "DynamoDB",
    "aws/cloudwatch": "CloudWatch", "aws/api-gateway": "API Gateway",
    "aws/cloudfront-distribution": "CloudFront distribution",
    "aws/cloudfront-origin-access-control": "CloudFront origin access control",
    "aws/cloudfront-response-headers-policy": "CloudFront response headers policy",
    "aws/eventbridge": "EventBridge", "aws/eventbridge-rule": "EventBridge rule",
    "aws/eventbridge-target": "EventBridge target", "aws/rds": "RDS",
    "cloudflare/dns": "Cloudflare DNS", "pulumi/component": "Pulumi component",
    "random/random-bytes": "Random bytes"
  };
  const catalog = [];
  const iconChoices = new Map();
  const models = new Map();
  const fields = new Map();
  const colorFields = new Map();
  const view = {...initialView};
  const canvas = el("model-canvas");
  let material = {...clear};
  let selectedIcon, activeModel, selectedMaterial;
  let original = false;
  let queued = false;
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
    const sync = value => {
      const finite = Number.isFinite(value);
      range.value = finite ? value : max;
      number.value = finite ? Number(value.toFixed(6)) : "";
      number.placeholder = finite ? "" : "∞";
      range.setAttribute("aria-valuetext", finite ? String(value) : "Unbounded");
    };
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
      if (Number.isFinite(number.valueAsNumber)) commit(number.valueAsNumber);
      else sync(state());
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
      editProperty(name, value);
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
        if (section === "lighting") { view[name] = value; schedule(); }
        else editProperty(name, value);
      });
    }
  }
  for (const spec of hslSpecs) {
    const name = spec[0];
    addRange("hsl", spec, () => hsl[name], value => {
      hsl[name] = value;
      const target = el("color-target").value;
      const color = new T.Color().setHSL(hsl.h/360, hsl.s/100, hsl.l/100, T.SRGBColorSpace);
      editProperty(target, "#" + color.getHexString(T.SRGBColorSpace).toUpperCase());
      colorFields.get(target)(material[target]);
      schedule();
    });
  }
  el("color-target").addEventListener("change", syncHSL);
  el("grid").addEventListener("change", () => { view.grid = el("grid").checked; schedule(); });

  function showOriginal(value) {
    original = value;
    el("original-mode").setAttribute("aria-pressed", String(value));
    schedule();
  }
  el("original-mode").addEventListener("click", () => showOriginal(!original));

  function editProperty(name, value) {
    if (!selectedMaterial) return;
    material[name] = value;
    const {source, changes} = selectedMaterial;
    if (Object.is(value, authoredValue(source, name))) changes.delete(name);
    else changes.set(name, value);
    for (const variant of selectedMaterial.variants.values()) {
      applyChanges(variant, changes);
    }
    el("status").textContent = "";
    showOriginal(false);
    syncMaterialChoice();
  }

  el("reset").addEventListener("click", () => {
    if (!selectedMaterial) return;
    selectedMaterial.changes.clear();
    for (const {target} of selectedMaterial.variants.values()) target.dispose();
    selectedMaterial.variants.clear();
    selectMaterial(selectedMaterial);
    el("status").textContent = "Restored " + selectedMaterial.title + ".";
  });

  el("copy").addEventListener("click", async () => {
    if (!selectedMaterial) return;
    const settings = JSON.stringify({
      model: selectedIcon.path || selectedIcon.id,
      material: {index: selectedMaterial.index, name: selectedMaterial.title},
      properties: Object.fromEntries(Object.entries(material).map(([key, value]) =>
        [key, value === Infinity ? "Infinity" : value])),
      edits: Object.fromEntries(selectedMaterial.changes),
      view
    }, null, 2);
    try {
      await navigator.clipboard.writeText(settings);
      el("status").textContent = "Settings copied.";
    } catch {
      const field = el("settings-json");
      field.value = settings;
      el("copy-dialog").showModal();
      field.select();
    }
  });

  function makeScene() {
    renderer = new T.WebGLRenderer({canvas, antialias: true, preserveDrawingBuffer: true});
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

  function authoredValue(source, name) {
    if (name === "baseColor") return "#" + source.color.getHexString().toUpperCase();
    if (name === "attenuationColor") return "#" + (source.attenuationColor?.getHexString() || "FFFFFF").toUpperCase();
    return source[name] ?? ({
      transmission: 0, ior: 1.5, thickness: 0, attenuationDistance: Infinity,
      clearcoat: 0, clearcoatRoughness: 0
    })[name];
  }

  function applyChanges({source, target}, changes) {
    const transmission = Boolean(target.transmission);
    const clearcoat = Boolean(target.clearcoat);
    const transparent = target.transparent;
    target.color.copy(source.color);
    target.attenuationColor.set(source.attenuationColor || 0xffffff);
    for (const [name] of [...specs.glass, ...specs.finish]) target[name] = authoredValue(source, name);
    for (const [name, value] of changes) {
      if (name === "baseColor") target.color.set(value);
      else if (name === "attenuationColor") target.attenuationColor.set(value);
      else target[name] = value;
    }
    target.transparent = source.transparent || target.opacity < 1;
    target.depthWrite = source.depthWrite && (!target.transparent || source.transparent);
    if (transmission !== Boolean(target.transmission) || clearcoat !== Boolean(target.clearcoat) ||
        transparent !== target.transparent) target.needsUpdate = true;
  }

  function variantFor(record, source) {
    if (original || !record.changes.size) return source;
    if (!record.variants.has(source)) {
      const target = source.isMeshPhysicalMaterial ? source.clone() : new T.MeshPhysicalMaterial();
      if (!source.isMeshPhysicalMaterial) {
        T.MeshStandardMaterial.prototype.copy.call(target, source);
        target.defines.PHYSICAL = "";
      }
      const variant = {source, target};
      applyChanges(variant, record.changes);
      record.variants.set(source, variant);
    }
    return record.variants.get(source).target;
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
  function iconFromPath(path) {
    const id = path.slice("models/".length, -".glb".length);
    const slug = id.split("/").pop();
    const title = modelTitles[id] || slug.split("-").map(word =>
      ["acm", "api", "iam", "jwt", "kms"].includes(word) ? word.toUpperCase()
        : word.charAt(0).toUpperCase() + word.slice(1)).join(" ");
    return {id, path, title};
  }

  async function loadCatalog() {
    const response = await fetch("/material-lab-catalog.json");
    if (!response.ok) throw new Error("Couldn’t load the icon catalog.");
    const paths = await response.json();
    catalog.push(...paths.map(iconFromPath).sort((a,b) => a.title.localeCompare(b.title)),
      {id: "square", title: "Square tile"}, {id: "sphere", title: "Sphere"});
    const fragment = document.createDocumentFragment();
    for (const icon of catalog) {
      const choice = document.createElement("button");
      choice.type = "button";
      choice.className = "choice";
      choice.textContent = icon.title;
      choice.setAttribute("aria-pressed", "false");
      choice.addEventListener("click", () => selectIcon(icon));
      iconChoices.set(icon, choice);
      fragment.append(choice);
    }
    el("catalog").append(fragment);
    el("icon-search").addEventListener("input", event => {
      const needle = event.target.value.toLowerCase().trim();
      for (const [icon, choice] of iconChoices) {
        choice.hidden = !(icon.title + " " + icon.id).toLowerCase().includes(needle);
      }
    });
  }

  async function buildModel(icon) {
    let model, associations;
    if (icon.path) {
      const gltf = await new GLTFLoader().loadAsync("/" + icon.path);
      model = gltf.scene;
      associations = gltf.parser.associations;
    } else {
      const geometry = icon.id === "square" ? new T.BoxGeometry(1.55,1.55,.14) : new T.SphereGeometry(.77,72,48);
      const source = new T.MeshPhysicalMaterial({
        name: "Clear glass", color: clear.baseColor, attenuationColor: clear.attenuationColor
      });
      for (const [name] of [...specs.glass, ...specs.finish]) source[name] = clear[name];
      model = new T.Mesh(geometry, source);
    }
    const materials = new Map();
    const meshes = [];
    model.traverse(mesh => {
      if (!mesh.isMesh) return;
      const authored = mesh.material;
      const list = Array.isArray(authored) ? authored : [authored];
      const parts = list.map(source => {
        const index = associations?.get(source)?.materials;
        const key = index ?? source;
        if (!materials.has(key)) {
          materials.set(key, {source, index: index ?? materials.size, changes: new Map(),
            variants: new Map(), title: source.name || "Material " + (materials.size + 1)});
        }
        return {source, record: materials.get(key)};
      });
      meshes.push({mesh, authored, parts});
    });
    const visual = normalizeModel(model);
    return {group: visual, visual, materials: [...materials.values()], meshes, previousMaterial: null};
  }

  function syncMaterialChoice() {
    for (const record of activeModel.materials) {
      record.choice.setAttribute("aria-pressed", String(record === selectedMaterial));
      record.choice.classList.toggle("edited", record.changes.size > 0);
      const color = record.changes.get("baseColor") || authoredValue(record.source, "baseColor");
      record.swatch.style.backgroundColor = color;
    }
    el("reset").disabled = !selectedMaterial.changes.size;
  }

  function selectMaterial(record) {
    selectedMaterial = record;
    activeModel.previousMaterial = record;
    material = {baseColor: authoredValue(record.source, "baseColor"),
      attenuationColor: authoredValue(record.source, "attenuationColor")};
    for (const [name] of [...specs.glass, ...specs.finish]) material[name] = authoredValue(record.source, name);
    for (const [name, value] of record.changes) material[name] = value;
    for (const [name, value] of Object.entries(material)) (fields.get(name) || colorFields.get(name))(value);
    syncHSL();
    el("active-material").textContent = record.title;
    el("material-controls").disabled = false;
    el("copy").disabled = false;
    el("status").textContent = "";
    syncMaterialChoice();
    schedule();
  }

  function showMaterials(model) {
    const fragment = document.createDocumentFragment();
    for (const record of model.materials) {
      const choice = document.createElement("button");
      choice.type = "button";
      choice.className = "choice";
      choice.addEventListener("click", () => selectMaterial(record));
      const swatch = document.createElement("span");
      swatch.className = "swatch";
      swatch.setAttribute("aria-hidden", "true");
      choice.append(swatch, document.createTextNode(record.title));
      record.choice = choice;
      record.swatch = swatch;
      fragment.append(choice);
    }
    el("materials").replaceChildren(fragment);
    const first = model.previousMaterial || model.materials[0];
    if (first) selectMaterial(first);
  }

  let selectionRequest = 0;
  async function selectIcon(icon) {
    if (selectedIcon === icon && activeModel) return;
    const request = ++selectionRequest;
    const previous = iconChoices.get(selectedIcon);
    previous?.setAttribute("aria-pressed", "false");
    selectedIcon = icon;
    iconChoices.get(icon).setAttribute("aria-pressed", "true");
    if (activeModel) scene.remove(activeModel.group);
    activeModel = selectedMaterial = null;
    el("materials").replaceChildren();
    el("active-material").textContent = "Select a material";
    el("material-controls").disabled = true;
    el("reset").disabled = el("copy").disabled = el("original-mode").disabled = true;
    el("preview-title").textContent = icon.title;
    el("preview").setAttribute("aria-busy", "true");
    el("error").hidden = true;
    el("status").textContent = "Loading " + icon.title + "…";
    showOriginal(false);
    try {
      if (!models.has(icon)) {
        models.set(icon, buildModel(icon).catch(error => { models.delete(icon); throw error; }));
      }
      const model = await models.get(icon);
      if (request !== selectionRequest) return;
      activeModel = model;
      scene.add(model.group);
      canvas.setAttribute("aria-label", icon.title + " 3D preview");
      el("original-mode").disabled = false;
      showMaterials(model);
    } catch (error) {
      if (request !== selectionRequest) return;
      el("error").textContent = "Couldn’t load " + icon.title + ". Select the icon to retry.";
      el("error").hidden = false;
      el("status").textContent = "";
    } finally {
      if (request === selectionRequest) el("preview").setAttribute("aria-busy", "false");
    }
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
    const rect = canvas.getBoundingClientRect();
    if (!rect.width || !rect.height) return;
    const scale = Math.min(devicePixelRatio || 1, 1.7);
    const width = Math.round(rect.width*scale), height = Math.round(rect.height*scale);
    if (canvas.width !== width || canvas.height !== height) renderer.setSize(width,height,false);
    scene.background = new T.Color(view.background);
    floor.material.uniforms.base.value.copy(scene.background);
    grid.visible = view.grid;
    scene.environmentIntensity = view.environmentIntensity;
    renderer.toneMappingExposure = view.exposure;
    key.intensity = view.keyIntensity;
    rim.intensity = view.rimIntensity;
    const theta = view.azimuth * Math.PI / 180;
    const phi = view.elevation * Math.PI / 180;
    camera.aspect = width/height;
    camera.updateProjectionMatrix();
    const length = 3.85 / (view.zoom * Math.min(1,camera.aspect));
    camera.position.set(length*Math.cos(phi)*Math.sin(theta), .85+length*Math.sin(phi), length*Math.cos(phi)*Math.cos(theta));
    camera.lookAt(0,.85,0);
    camera.updateMatrixWorld();
    if (activeModel) {
      for (const {mesh, authored, parts} of activeModel.meshes) {
        mesh.material = Array.isArray(authored)
          ? parts.map(({record,source}) => variantFor(record,source))
          : variantFor(parts[0].record, parts[0].source);
      }
    }
    glassRenderer.render(scene,camera,activeModel ? [activeModel] : []);
  }
  function schedule() {
    if (!renderer || queued) return;
    queued = true;
    requestAnimationFrame(render);
  }

  async function start() {
    try {
      makeScene();
      new ResizeObserver(schedule).observe(canvas);
      bindOrbit(canvas);
      canvas.addEventListener("wheel", event => {
        event.preventDefault();
        view.zoom = normalize(view.zoom * Math.exp(-event.deltaY*.001),.6,2.4,.01);
        fields.get("zoom")(view.zoom);
        schedule();
      }, {passive:false});
      await loadCatalog();
      await selectIcon(catalog.find(icon => icon.id === "aws/acm") || catalog[0]);
    } catch (error) {
      el("status").textContent = "";
      el("error").hidden = false;
      el("error").textContent = renderer
        ? "Couldn’t load the icon catalog. Reload to try again."
        : "Couldn’t start the 3D preview. Open this page in a browser with WebGL 2 enabled.";
      console.error(error);
    }
  }
  start();
})();
