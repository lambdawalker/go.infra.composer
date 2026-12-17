"use strict";

// AWS models are bundled locally. Labels and controls remain DOM elements
// so the inventory stays usable without WebGL and with a keyboard.
(() => {
  const categories = {
    component: {label:"Component group", shape:"sphere", color:[.42,.72,.83]},
    compute: {label:"Compute", shape:"pyramid", color:[.45,.67,1]},
    storage: {label:"Storage", shape:"cube", color:[.38,.77,.70]},
    network: {label:"API & DNS", shape:"sphere", color:[.68,.59,.94]},
    security: {label:"Identity & security", shape:"diamond", color:[.88,.72,.42]},
    message: {label:"Email & events", shape:"cone", color:[.93,.60,.42]},
    other: {label:"Other", shape:"cube", color:[.68,.72,.79]}
  };

  function categoryFor(type) {
    if (/lambda\/function|:Function$/i.test(type)) return "compute";
    if (/dynamodb|^aws:(?:rds|neptune)[/:]|s3\/|storage|:Bucket$|:Table$/i.test(type)) return "storage";
    if (/iam|cognito|kms|secretsmanager|:Authorizer$|lambda\/permission|:Permission$|random\/|:RandomBytes/i.test(type)) return "security";
    if (/apigateway|route53|cloudflare|acm\/|:Certificate|:DnsRecord|:DomainName/i.test(type)) return "network";
    if (/ses|cloudwatch\/event|:EmailIdentity|:EventRule|:EventTarget/i.test(type)) return "message";
    return "other";
  }

  // Both views consume this forest. Keep the original Pulumi parent available
  // for details even when an AWS attachment introduces another display level.
  function defaultHost(nodes){
    return nodes.find(n=>n.component&&!n.parent&&!n.attachment&&n.type?.split(":").at(-1).toLowerCase()==="testhost");
  }

  function hierarchy(artifacts) {
    const byKey = new Map(artifacts.map(a => [a.key,a]));
    const parents = new Map();
    for (const a of artifacts) {
      const key = byKey.has(a.attachment) ? a.attachment : a.parent;
      if (key && key !== a.key && byKey.has(key)) parents.set(a.key,key);
    }
    const done = new Set();
    for (const a of artifacts) {
      const path = new Set();
      let key = a.key;
      while (key && !done.has(key)) {
        if (path.has(key)) { parents.delete(key); break; }
        path.add(key);
        key = parents.get(key);
      }
      for (const visited of path) done.add(visited);
    }
    return parents;
  }

  const tileRadius = 1.8;
  const hexApothem = Math.sqrt(3)/2;

  // Siblings without descendants share one central tile. Pack large families
  // in concentric rings so a long list of permissions stays compact.
  function leafTile(members,scale) {
    const offsets = [];
    const spacing = 3.4*scale;
    if (members.length === 1 || members.length > 6) offsets.push([0,0]);
    let extent = 0;
    for (let ring=1; offsets.length<members.length; ring++) {
      const count = Math.min(6*ring,members.length-offsets.length);
      extent = members.length<=6 ? spacing/(2*Math.sin(Math.PI/count)) : spacing*ring;
      for (let i=0;i<count;i++) {
        const angle = Math.PI + i*2*Math.PI/count;
        offsets.push([extent*Math.cos(angle),extent*Math.sin(angle)]);
      }
    }
    // Keep equal types in neighboring angular sectors across concentric rings.
    if(members.length>7)offsets.sort(([ax,az],[bx,bz])=>Math.atan2(az,ax)-Math.atan2(bz,bx)||Math.hypot(ax,az)-Math.hypot(bx,bz));
    // The apothem must enclose the outermost model and its edge clearance.
    const radius = Math.max(tileRadius,(extent+1.3)/hexApothem);
    return {members,offsets,radius,x:0,z:0};
  }

  // Measure descendants first. Each branch has an angular sector wide enough
  // for its entire subtree, so a wider landing can move its parent outwards.
  function planBranch(item,scale,include) {
    const branchGap=1.25*scale;
    const children = item.children.filter(include).sort((a,b)=>a.type.localeCompare(b.type)||a.key.localeCompare(b.key));
    const leaves = children.filter(child=>!child.children.some(include));
    const branches = children.filter(child=>child.children.some(include));
    const center = leaves.length ? leafTile(leaves,scale) : null;
    const tiles = center ? [center] : [];
    let height = leaves.length ? 1 : 0;
    const plans = branches.map(child=>planBranch(child,scale,include));
    // Fit the branching families around a common inner circle. Wider families
    // take a larger angle instead of being pushed to a distant equal-width slot.
    const padded = plans.map(plan=>plan.radius+branchGap/2);
    let inner = center ? center.radius+branchGap/2 : 0;
    const halfAngle = (radius,innerRadius)=>Math.asin(radius/(innerRadius+radius));
    const angleSum = innerRadius=>padded.reduce((sum,r)=>sum+halfAngle(r,innerRadius),0);
    if (angleSum(inner)>Math.PI) {
      let low=inner, high=Math.max(...padded)*branches.length;
      for (let i=0;i<32;i++) {
        const mid=(low+high)/2;
        if (angleSum(mid)>Math.PI) low=mid;
        else high=mid;
      }
      inner=high;
    }
    const slack = branches.length ? (2*Math.PI-2*angleSum(inner))/branches.length : 0;
    let angle = Math.PI;
    for (const [index,child] of branches.entries()) {
      const plan=plans[index], half=halfAngle(padded[index],inner);
      if (index) angle+=halfAngle(padded[index-1],inner)+slack+half;
      const distance=branches.length===1 && !center ? 0 : inner+padded[index];
      tiles.push({members:[child],offsets:[[0,0]],radius:tileRadius,
        x:distance*Math.cos(angle),z:distance*Math.sin(angle),plan});
      height = Math.max(height,1+plan.height);
    }
    let radius = tileRadius;
    if (tiles.length) {
      // Center the parent over the actual outline of its immediate children's
      // floor, including split tiles of different sizes, in both ground axes.
      const cx=(Math.min(...tiles.map(t=>t.x-t.radius))+Math.max(...tiles.map(t=>t.x+t.radius)))/2;
      const cz=(Math.min(...tiles.map(t=>t.z-t.radius*hexApothem))+Math.max(...tiles.map(t=>t.z+t.radius*hexApothem)))/2;
      for (const t of tiles) {
        t.x-=cx; t.z-=cz;
        radius=Math.max(radius,Math.hypot(t.x,t.z)+(t.plan?.radius ?? t.radius));
      }
    }
    return {tiles,radius,height};
  }

  function placeTile(tile,x,storey,z,root=false) {
    const y=storey*3.6;
    const shelf={x,y,z,width:2*tile.radius,length:2*tile.radius*hexApothem,root};
    tile.members.forEach((item,i)=>{
      const [dx,dz]=tile.offsets[i];
      item.shelf=shelf;
      item.position=[x+dx,y,z+dz];
    });
    for(const child of tile.plan?.tiles ?? []) placeTile(child,x+child.x,storey-1,z+child.z);
  }

  function artifactTree(artifacts) {
    const parents = hierarchy(artifacts);
    const items = artifacts.map(a => ({
      key:a.key, name:String(a.name || a.key), type:String(a.type || "Resource"),
      dependencies:[...new Set(a.dependencies || [])], iconVariant:a.iconVariant, description:String(a.description || ""), action:String(a.action || "unknown"),
      component:a.component, presence:a.presence, checkFailed:a.checkFailed,
      parent:parents.get(a.key) || "", attachment:!!a.attachment && parents.get(a.key)===a.attachment,
      category:a.component ? "component" : categoryFor(String(a.type || "")), children:[]
    }));
    const byKey = new Map(items.map(a => [a.key,a]));
    for (const a of items) byKey.get(a.parent)?.children.push(a);
    return items;
  }

  // Size each tower from its widest shelf before reserving aisles. The lowest
  // occupied storey is at zero even when adjacent towers have different depths.
  function layoutArtifacts(artifacts,scale=1) {
    return layoutTree(artifactTree(artifacts),scale,()=>true);
  }

  function layoutTree(inventory,scale,include) {
    const items=inventory.filter(include);
    const byName = (a,b) => a.key.localeCompare(b.key);
    const towers = items.filter(a => !a.parent).sort(byName).map(root => {
      const plan=planBranch(root,scale,include);
      return {root,plan,width:2*plan.radius,length:2*plan.radius};
    });
    const columns = Math.ceil(Math.sqrt(towers.length));
    let z = 0;
    for (let i=0;i<towers.length;i+=columns) {
      const row = towers.slice(i,i+columns);
      const length = Math.max(...row.map(t=>t.length));
      let x = -(.5*row.reduce((sum,t)=>sum+t.width,0) + (row.length-1)*2.6);
      for (const tower of row) {
        const cx=x+tower.width/2, cz=z+length/2;
        placeTile({members:[tower.root],offsets:[[0,0]],radius:tileRadius,plan:tower.plan},
          cx,tower.plan.height,cz,true);
        x+=tower.width+5.2;
      }
      z+=length+5.2;
    }
    // Keep the complete grid centered on the ground and its shadow camera.
    const offset=(z-5.2)/2;
    for (const shelf of new Set(items.map(item=>item.shelf))) shelf.z-=offset;
    for (const item of items) item.position[2]-=offset;
    return items;
  }

  const changeMarks=new Map([["create","+"],["update","~"],["replace","±"],["delete","−"],
    ["create-replacement","±"],["delete-replaced","±"],["import","↓"],["import-replacement","±"]]);

  // A center and one ring fit seven objects. A page adds one more ring.
  // Only group leaf files whose display parent is a real S3 bucket. Keep
  // policies, versioning and other bucket resources visible independently.
  const filePageSize=19;
  function bucketFiles(bucket) {
    if(bucket.component || !/^aws:s3(?:\/bucket(?:v2)?)?:bucket(?:v2)?$/i.test(bucket.type))return [];
    const files=bucket.children.filter(a=>!a.component && !a.children.length &&
      /^aws:s3(?:\/bucketobject(?:v2)?)?:bucketobject(?:v2)?$/i.test(a.type));
    return files.length>7 ? files : [];
  }

  function fileSummary(files) {
    const counts={added:0,updated:0,replaced:0,removed:0,imported:0,missing:0,"checks failed":0};
    for(const file of files){
      if(file.action==="create")counts.added++;
      else if(file.action==="update")counts.updated++;
      else if(file.action==="delete")counts.removed++;
      else if(file.action==="import")counts.imported++;
      else if(changeMarks.get(file.action)==="±")counts.replaced++;
      if(file.presence==="absent")counts.missing++;
      if(file.checkFailed)counts["checks failed"]++;
    }
    return Object.entries(counts).filter(([,count])=>count)
      .map(([label,count])=>label==="checks failed"&&count===1 ? "1 check failed" : count+" "+label).join(" · ");
  }

  function previewKeys(items,byKey){
    const keys=new Set();
    for(const item of items)if(changeMarks.has(item.action)){
      for(let node=item;node&&!keys.has(node.key);node=byKey.get(node.parent))keys.add(node.key);
    }
    return keys;
  }

  function tracePairs(items,selected,mode){
    const links=[];
    if(!selected||!mode)return links;
    for(const other of items){
      if(other.key===selected.key)continue;
      if(mode==="out"&&selected.dependencies.includes(other.key))links.push([selected.key,other.key]);
      if(mode==="in"&&other.dependencies.includes(selected.key))links.push([other.key,selected.key]);
    }
    return links;
  }

  function selectionFamily(item,byKey) {
    if(!item)return null;
    const keys=new Set();
    for(let a=item;a;a=byKey.get(a.parent))keys.add(a.key);
    const pending=[...item.children];
    while(pending.length){
      const child=pending.pop();
      keys.add(child.key);pending.push(...child.children);
    }
    return keys;
  }

  // Project every shelf onto the base plane before taking the outer hull.
  function projectedPerimeter(shelves) {
    let bottom=Infinity;
    const points=[];
    for(const shelf of shelves){
      bottom=Math.min(bottom,shelf.y);
      const radius=shelf.width/2+.13;
      for(let i=0;i<6;i++){
        const angle=i*Math.PI/3;
        points.push([shelf.x+radius*Math.cos(angle),shelf.z+radius*Math.sin(angle)]);
      }
    }
    if(!points.length)return null;
    points.sort((a,b)=>a[0]-b[0]||a[1]-b[1]);
    function halfHull(sequence){
      const hull=[];
      for(const p of sequence){
        while(hull.length>=2){
          const [a,b]=hull.slice(-2);
          if((b[0]-a[0])*(p[1]-a[1])-(b[1]-a[1])*(p[0]-a[0])>1e-8)break;
          hull.pop();
        }
        hull.push(p);
      }
      hull.pop();return hull;
    }
    const ring=halfHull(points).concat(halfHull(points.reverse()));
    return {ring,y:bottom-1.025};
  }

  // Fifty is the authored glTF finish. Below it, reduce transmission.
  // Above it, fade the glass surfaces themselves, including their reflections.
  function applyGlassTransparency(visual,value,originals) {
    visual.traverse(object=>{
      if(!object.isMesh)return;
      for(const m of Array.isArray(object.material)?object.material:[object.material]){
        let base=originals.get(m);
        if(!base){
          if(!(m.transmission>0))continue;
          base={distance:m.attenuationDistance,visible:m.visible};
          originals.set(m,base);
        }
        if(base.value===value)continue;
        // Vary the light path through the pigment, retaining the authored
        // refractive surface and its chromatic absorption coefficients.
        if(Number.isFinite(base.distance))m.attenuationDistance=base.distance*2**((value-50)/65);
        m.visible=base.visible && value<100;
        base.value=value;
      }
    });
  }

  // Four concentric hexagons give each glass slab a narrow beveled rim.
  function shelfGeometry(T, shelf) {
    const radius=shelf.width/2;
    const perimeter=Array.from({length:6},(_,i)=>{
      const angle=Math.PI*i/3;
      return [radius*Math.cos(angle),radius*Math.sin(angle)];
    });
    const positions=[],indices=[],n=perimeter.length;
    for (const [y,inset] of [[0,.045],[.035,0],[.12,0],[.155,.045]]) {
      for (const [px,pz] of perimeter) positions.push(px*(1-inset/radius),y,pz*(1-inset/radius));
    }
    for(let ring=0;ring<3;ring++) for(let i=0;i<n;i++) {
      const a=ring*n+i,b=ring*n+(i+1)%n;
      indices.push(a,a+n,b,b,a+n,b+n);
    }
    for(let i=1;i<n-1;i++) indices.push(0,i,i+1,3*n,3*n+i+1,3*n+i);
    const geometry=new T.BufferGeometry();
    geometry.setAttribute("position",new T.Float32BufferAttribute(positions,3));
    geometry.setIndex(indices);
    geometry.computeVertexNormals();
    return geometry;
  }
  const dot = (a,b) => a[0]*b[0]+a[1]*b[1]+a[2]*b[2];
  const cross = (a,b) => [a[1]*b[2]-a[2]*b[1],a[2]*b[0]-a[0]*b[2],a[0]*b[1]-a[1]*b[0]];
  const normal = a => {const length=Math.hypot(...a)||1;return a.map(v=>v/length);};
  const subtract = (a,b) => a.map((v,i)=>v-b[i]);
  function perspective(aspect) {
    const f=1/Math.tan(Math.PI/8),near=.1,far=1000;
    return new Float32Array([f/aspect,0,0,0, 0,f,0,0, 0,0,(far+near)/(near-far),-1,
      0,0,2*far*near/(near-far),0]);
  }
  function lookAt(eye,target) {
    const z=normal(subtract(eye,target)),x=normal(cross([0,1,0],z)),y=cross(z,x);
    return new Float32Array([x[0],y[0],z[0],0, x[1],y[1],z[1],0, x[2],y[2],z[2],0,
      -dot(x,eye),-dot(y,eye),-dot(z,eye),1]);
  }
  function multiply(a,b) {
    const result=new Float32Array(16);
    for(let column=0;column<4;column++)for(let row=0;row<4;row++)for(let k=0;k<4;k++)
      result[column*4+row]+=a[k*4+row]*b[column*4+k];
    return result;
  }
  function project(point,matrix,width,height) {
    const [x,y,z]=point,w=matrix[3]*x+matrix[7]*y+matrix[11]*z+matrix[15];
    if(w<=0)return null;
    const px=(matrix[0]*x+matrix[4]*y+matrix[8]*z+matrix[12])/w;
    const py=(matrix[1]*x+matrix[5]*y+matrix[9]*z+matrix[13])/w;
    return {x:(px+1)*width/2,y:(1-py)*height/2,visible:Math.abs(px)<=1.05&&Math.abs(py)<=1.05};
  }

  function modelPathFor(type, iconFor, variant) {
    const icon = typeof iconFor === "function" ? iconFor(type, variant) : "";
    const match = /^\/icons\/((?:aws|cloudflare|random)\/[a-z0-9-]+)\.svg$/.exec(icon || "");
    return match ? "/models/" + match[1] + ".glb" : "";
  }

  function matchesArtifact(item, query) {
    return !query || item.name.toLowerCase().includes(query) || item.type.toLowerCase().includes(query);
  }

  function visibleEdges(items, query) {
    const visible = new Set(items.filter(item => matchesArtifact(item, query)).map(item => item.key));
    return items.filter(item => visible.has(item.key) && visible.has(item.parent)).map(item => [item.parent,item.key]);
  }

  // An opaque surface gives the glTF transmission pass something to sample.
  // The grid fades before the horizon and when it becomes smaller than a pixel.
  function createFloor(T) {
    const material=new T.ShaderMaterial({
      toneMapped:false,lights:true,
      uniforms:T.UniformsUtils.merge([T.UniformsLib.lights,{
        backdrop:{value:new T.Color()}, surface:{value:new T.Color()},
        grid:{value:new T.Color()}, radius:{value:24}
      }]),
      vertexShader:`
        #include <common>
        #include <shadowmap_pars_vertex>
        varying vec2 ground;
        void main() {
          vec4 world = modelMatrix * vec4(position, 1.0);
          ground = world.xz;
          #include <beginnormal_vertex>
          #include <defaultnormal_vertex>
          #include <begin_vertex>
          #include <project_vertex>
          #include <worldpos_vertex>
          #include <shadowmap_vertex>
        }`,
      fragmentShader:`
        #include <common>
        #include <bsdfs>
        #include <lights_pars_begin>
        #include <shadowmap_pars_fragment>
        #include <shadowmask_pars_fragment>
        uniform vec3 backdrop, surface, grid;
        uniform float radius;
        varying vec2 ground;
        void main() {
          vec2 cell = ground / 2.0;
          vec2 footprint = max(fwidth(cell), vec2(0.0001));
          vec2 line = abs(fract(cell + 0.5) - 0.5) / footprint;
          float ink = (1.0 - smoothstep(0.0, 1.1, min(line.x, line.y)))
                    * (1.0 - smoothstep(0.15, 0.6, max(footprint.x, footprint.y)));
          float falloff = 1.0 - smoothstep(0.0, radius, length(ground));
          vec3 litFloor = mix(surface, grid, ink) * mix(0.43, 1.0, getShadowMask());
          gl_FragColor = vec4(mix(backdrop, litFloor, falloff), 1.0);
          #include <colorspace_fragment>
        }`
    });
    const floor=new T.Mesh(new T.PlaneGeometry(2,2),material);
    floor.receiveShadow=true;
    floor.rotation.x=-Math.PI/2;
    floor.position.y=-1.05;
    return floor;
  }

  // Only interchangeable artwork belongs here. Provider variants and distinct
  // resource kinds keep their own catalog models.
  const certificateIcons=[
    {label:"TLS certificate",path:"/models/aws/acm.glb"},
    {label:"TLS shield",path:"/models/aws/acm-shield.glb"}
  ];
  const iconAlternatives=new Map([
    ["aws:acm/certificate:Certificate",certificateIcons],
    ["aws:acm:Certificate",certificateIcons],
    ["aws:acm/certificate",certificateIcons]
  ]);

  function createArtifactTopology({stage,canvas,tooltip,message,selectedLabel,fileControls,search,platformNumber,spacing,changesOnly,trace,relationship,frameButton,branchButton,labels,iconSettings,iconDialog,iconRows,arrows,focus,platformOpacity,glassTransparency,navigation,axes,box,onSelect,loadGLTF,emptyMessage="Select the deployment target to view its artifacts."}) {
    let inventory=[],items=[],byKey=new Map(),selectedKey="",active=false,drawQueued=false,pointer=null;
    let highlightKeys=new Set(),highlightPath=new Set();
    const highlightColors={edge:[1,.68,.2],halo:[.5,.24,.03]};
    const openingYaw=-.18,openingPitch=.24,pitchLimit=Math.PI/2-.00001;
    let mode="orbit",yaw=openingYaw,pitch=openingPitch,distance=30,target=[0,0,0],contextLost=false,disposed=false;
    // Normalized size and center offset of the viewport inside the full perspective frame.
    let cropSize=1,cropX=0,cropY=0;
    let layeredGlass=null,renderer=null,scene=null,camera=null,runtime=null,edges=null,outline=null,environment=null;
    let keyLight=null,floor=null,raycaster=null,mouse=null,edgesDirty=true;
    const nodes=new Map(),modelCache=new Map(),loadingModels=new Set(),failedModels=new Set();
    const fallbackGeometry=new Map(),fallbackMaterials=new Map();
    const listeners=[];
    let dependencyEdges=null,inspected=null,links=[],changeKeys=new Set();
    let attachmentEdges=null,shelfMaterial=null,rimMaterial=null,shelfSignature="";
    const shelves=new Map();
    const perimeters=new Map();
    const originalGlass=new WeakMap();
    let glassBlend=null,focusBlend=null,branchBlend=null,family=null,transition=null;
    const reducedMotion=window.matchMedia?.("(prefers-reduced-motion: reduce)");
    function listen(element,event,handler,options) {
      element.addEventListener(event,handler,options);
      listeners.push(()=>element.removeEventListener(event,handler,options));
    }
    const resizeObserver=typeof ResizeObserver!=="undefined"?new ResizeObserver(()=>requestDraw()):null;
    resizeObserver?.observe(stage);
    listen(window,"resize",()=>requestDraw());
    listen(document,"visibilitychange",()=>{if(!document.hidden)requestDraw();});
    const systemTheme=window.matchMedia?.("(prefers-color-scheme: light)");
    if(systemTheme)listen(systemTheme,"change",()=>requestDraw());
    const themeObserver=new MutationObserver(()=>requestDraw());
    themeObserver.observe(document.documentElement,{attributes:true,attributeFilter:["data-theme"]});

    const collapsed=new Set(),hiddenChildren=new Set();
    const controls={arrows,focus,platform:platformOpacity,glass:glassTransparency,spacing};
    let projectScope=null,pendingSave=Promise.resolve(),edited=new Set();
    function preferenceURL(scope){return "/api/topology-preferences?project="+encodeURIComponent(scope);}
    function savePreference(key,value){
      if(!projectScope)return;
      edited.add(key);
      const url=preferenceURL(projectScope);
      pendingSave=pendingSave.then(()=>post(url,{key,value:String(value)})).then(response=>{
        if(!response.ok)throw Error();
      }).catch(()=>showConnection("Could not save topology preferences."));
    }
    async function switchProject(scope){
      projectScope=scope;edited=new Set();const currentEdits=edited;
      iconChoices.clear();iconRowsSignature="";collapsed.clear();
      for(const [key,input] of Object.entries(controls)){
        if(key==="arrows"||key==="focus")input.checked=true;
        else {input.value=key==="platform"?"4.75":key==="spacing"?"100":"50";syncSlider(input);}
      }
      updateGlass();
      if(!scope)return;
      try{
        await pendingSave;
        const response=await fetch(preferenceURL(scope),{headers:authHeaders});
        if(!response.ok)throw Error();
        const values=await response.json();
        if(edited!==currentEdits)return;
        for(const [key,value] of Object.entries(values)){
          if(edited.has(key))continue;
          if(key.startsWith("icon:"))iconChoices.set(key.slice(5),value);
          else if(key==="arrows"||key==="focus")controls[key].checked=value==="true";
          else if(key==="glass"||key==="platform"||key==="spacing"){
            const slider=controls[key];slider.value=value;
            syncSlider(slider);
            slider.setAttribute("aria-valuetext",value+"%");
          }
        }
        iconRowsSignature="";syncIconSettings();relayout();syncArtifacts();updateGlass();updateSelection();
      }catch{if(edited===currentEdits)showConnection("Could not load topology preferences.");}
    }
    for(const [key,input] of Object.entries(controls))
      listen(input,"change",()=>savePreference(key,key==="arrows"||key==="focus"?input.checked:input.value));
    listen(arrows,"change",()=>requestDraw());
    listen(focus,"change",()=>requestDraw());
    function syncSlider(slider){
      if(slider===platformOpacity){
        if(platformNumber)platformNumber.value=slider.value;
      }else if(slider.nextElementSibling)slider.nextElementSibling.value=slider.value+"%";
    }
    if(platformNumber){
      const applyNumber=()=>{
        if(platformNumber.value==="")return;
        platformOpacity.value=platformNumber.value;
        platformOpacity.setAttribute("aria-valuetext",platformOpacity.value+"%");
        requestDraw();
      };
      listen(platformNumber,"input",applyNumber);
      listen(platformNumber,"change",()=>{
        applyNumber();syncSlider(platformOpacity);savePreference("platform",platformOpacity.value);
      });
    }
    for(const slider of [platformOpacity,glassTransparency,spacing]){
      listen(slider,"input",()=>{
        syncSlider(slider);
        slider.setAttribute("aria-valuetext",slider.value+"%");
        if(slider===spacing){
          edited.add("spacing");
          relayout();syncArtifacts();updateSelection();
        }else requestDraw();
      });
    }
    function updateGlass(){
      for(const node of nodes.values())applyGlassTransparency(node.visual,Number(glassTransparency.value),originalGlass);
      if(renderer)renderer.shadowMap.needsUpdate=true;
      requestDraw();
    }
    listen(glassTransparency,"input",updateGlass);

    const axisTips=[];
    for(const [index,axis] of ["X","Y","Z"].entries()){
      const arm=document.createElement("span");
      arm.className="axis-arm axis-"+axis.toLowerCase();
      axes.append(arm);
      for(const sign of [1,-1]){
        const tip=document.createElement("button"),label=(sign>0?"+":"−")+axis;
        tip.type="button";tip.className="axis-tip axis-"+axis.toLowerCase()+(sign<0?" negative":"");
        tip.textContent=sign>0?axis:"";tip.title="View from "+label;
        tip.setAttribute("aria-label",tip.title);axes.append(tip);
        axisTips.push({index,sign,tip,arm});
        listen(tip,"click",()=>{
          const direction=camera.matrixWorld.elements[8+index];
          const side=sign*direction>.99999?-sign:sign;
          yaw=index===0?side*Math.PI/2:index===2&&side<0?Math.PI:0;
          pitch=index===1?side*pitchLimit:0;
          requestDraw();
        });
      }
    }
    function orientAxes(){
      const basis=camera.matrixWorld.elements;
      for(const {index,sign,tip,arm} of axisTips){
        const x=32*sign*basis[index],y=-32*sign*basis[4+index];
        tip.style.left=(46+x)+"px";tip.style.top=(46+y)+"px";
        tip.style.zIndex=String(12+Math.round(10*sign*basis[8+index]));
        if(sign===1){
          arm.style.width=Math.hypot(x,y)+"px";
          arm.style.transform="rotate("+Math.atan2(y,x)+"rad)";
        }
      }
    }
    const navButtons=Array.from(navigation.querySelectorAll("button")).filter(button=>button.dataset.nav);
    function startBoxZoom(){
      cancelGesture();setMode("box");stage.focus({preventScroll:true});
    }
    function setMode(next){
      mode=next;stage.dataset.mode=next;
      for(const button of navButtons)if(["pan","box"].includes(button.dataset.nav))
        button.setAttribute("aria-pressed",String(next===button.dataset.nav));
      tooltip.hidden=true;
    }
    function zoom(factor){
      if(factor>1 && cropSize<1){
        const next=Math.min(1,cropSize*factor);
        const recenter=(1-next)/(1-cropSize);
        cropX*=recenter;cropY*=recenter;
        factor/=next/cropSize;cropSize=next;
      }
      if(Math.abs(factor-1)>1e-10)distance=Math.max(5,Math.min(500,distance*factor));
      requestDraw();
    }
    function resetView(){
      cancelGesture();collapsed.clear();filePages.clear();searchPages.clear();rebuildCollapsed();updateSelection();
      yaw=openingYaw;pitch=openingPitch;frame(items);
    }
    for(const button of navButtons)listen(button,"click",()=>{
      const action=button.dataset.nav;
      if(action==="home")resetView();
      else if(action==="in"||action==="out")zoom(action==="in"?.8:1.25);
      else {cancelGesture(false);setMode(mode===action?"orbit":action);}
      stage.focus({preventScroll:true});
    });
    const iconChoices=new Map();
    let iconRowsSignature="";
    function pathFor(item) {
      if (item.category === "component") return "/models/pulumi/component.glb";
      const options=iconAlternatives.get(item.type);
      if(options)return options.find(option=>option.path===iconChoices.get(item.key))?.path ?? options[0].path;
      return modelPathFor(item.type,window.wizardAWSIconFor,item.iconVariant);
    }
    function syncIconSettings() {
      const eligible=items.filter(item=>item.category!=="component" && iconAlternatives.get(item.type)?.length>1)
        .sort((a,b)=>a.name.localeCompare(b.name)||a.key.localeCompare(b.key));
      iconSettings.hidden=!eligible.length;
      if(!eligible.length && iconDialog.open)iconDialog.close();
      const signature=JSON.stringify(eligible.map(item=>[item.key,item.name,item.type]));
      if(signature===iconRowsSignature)return;
      iconRowsSignature=signature;
      iconRows.replaceChildren();
      for(const item of eligible){
        const row=document.createElement("tr"),name=document.createElement("th"),cell=document.createElement("td");
        name.scope="row";name.textContent=item.name;name.title=item.key;
        const select=document.createElement("select");
        select.setAttribute("aria-label","3D icon for "+item.name);
        for(const option of iconAlternatives.get(item.type)){
          const entry=document.createElement("option");
          entry.value=option.path;entry.textContent=option.label;select.append(entry);
        }
        select.value=pathFor(item);
        select.addEventListener("change",()=>{
          iconChoices.set(item.key,select.value);savePreference("icon:"+item.key,select.value);
          syncArtifacts();updateMessage();requestDraw();
        });
        cell.append(select);row.append(name,cell);iconRows.append(row);
      }
    }
    listen(iconSettings,"click",()=>iconDialog.showModal());

    function setMessage(text) {message.textContent=text;message.hidden=!text;}
    function updateMessage() {
      navigation.hidden=!items.length||!renderer||contextLost;
      if(!items.length)setMessage(emptyMessage);
      else if(contextLost)setMessage("3D view is temporarily unavailable. Use the artifact tree to select a resource.");
      else if(!renderer)setMessage("3D view is unavailable here. Use the artifact tree to select a resource.");
      else if(items.some(item=>loadingModels.has(pathFor(item))))setMessage("Loading resource models…");
      else if(items.some(item=>failedModels.has(pathFor(item))))setMessage("Some resource models could not be loaded. Those artifacts use basic shapes.");
      else setMessage("");
    }
    function initialize() {
      if(renderer)return true;
      if(disposed||contextLost)return false;
      try {
        runtime=window.WizardTopologyThree;
        if(!runtime?.THREE||!runtime.GLTFLoader||!runtime.RoomEnvironment)throw Error("3D runtime unavailable");
        const T=runtime.THREE;
        renderer=new T.WebGLRenderer({canvas,antialias:true,alpha:false});
        layeredGlass=new runtime.LayeredGlass(renderer);
        renderer.shadowMap.enabled=true;
        renderer.shadowMap.autoUpdate=false;
        renderer.outputColorSpace=T.SRGBColorSpace;
        renderer.toneMapping=T.ACESFilmicToneMapping;
        renderer.toneMappingExposure=1.0;
        scene=new T.Scene();camera=new T.PerspectiveCamera(45,1,.1,1000);
        raycaster=new T.Raycaster();mouse=new T.Vector2();
        const room=new runtime.RoomEnvironment(),generator=new T.PMREMGenerator(renderer);
        try {environment=generator.fromScene(room,.015);scene.environment=environment.texture;}
        finally {room.dispose?.();generator.dispose();}
        scene.environmentIntensity=.78;
        scene.add(new T.HemisphereLight(0xe8f2ff,0x44374a,.45));
        keyLight=new T.DirectionalLight(0xffead9,1.65);
        keyLight.castShadow=true;
        keyLight.shadow.mapSize.setScalar(Math.min(2048,renderer.capabilities.maxTextureSize));
        keyLight.shadow.bias=-.00015;
        keyLight.shadow.radius=1.5;
        const rim=new T.DirectionalLight(0xc3e1ff,2.0);
        rim.position.set(4,5,-6);
        floor=createFloor(T);
        scene.add(keyLight,rim,floor);
        edges=new runtime.DirectedConduits();
        attachmentEdges=new runtime.DirectedConduits();
        attachmentEdges.group.name="AWS attachment conduits";
        attachmentEdges.material.color.setHex(0xd5fbff);
        attachmentEdges.material.attenuationColor.setHex(0x62dbeb);
        attachmentEdges.material.attenuationDistance=.055;
        edges.material.attenuationDistance=.07;
        dependencyEdges=new runtime.DirectedConduits();
        dependencyEdges.group.name="Recorded Pulumi dependencies";
        dependencyEdges.material.color.setHex(0xdccafa);
        dependencyEdges.material.attenuationColor.setHex(0x9967e4);
        scene.add(edges.group,attachmentEdges.group,dependencyEdges.group);
        shelfMaterial=new T.MeshPhysicalMaterial({color:0xb4dded,roughness:.18,metalness:.08,
          clearcoat:.8,transparent:true,opacity:.095,depthWrite:false});
        rimMaterial=new T.LineBasicMaterial({color:0xa0cee4,transparent:true,opacity:.32,depthWrite:false});
        glassBlend=new runtime.SelectionFocus(renderer);
        focusBlend=new runtime.SelectionFocus(renderer);
        branchBlend=new runtime.SelectionFocus(renderer);
        outline=new runtime.SelectionOutline(renderer);
        edgesDirty=true;syncArtifacts();canvas.hidden=false;updateMessage();
        return true;
      } catch {
        releaseRenderer();canvas.hidden=true;updateMessage();return false;
      }
    }
    function releaseRenderer() {
      glassBlend?.dispose();glassBlend=null;
      transition=null;branchBlend?.dispose();branchBlend=null;
      nodes.clear();
      for(const geometry of fallbackGeometry.values())geometry.dispose();fallbackGeometry.clear();
      for(const material of fallbackMaterials.values())material.dispose();fallbackMaterials.clear();
      clearShelves();focusBlend?.dispose();focusBlend=null;shelfMaterial?.dispose();rimMaterial?.dispose();shelfSignature="";
      dependencyEdges?.dispose();dependencyEdges=null;attachmentEdges?.dispose();attachmentEdges=null;edges?.dispose();outline?.dispose();
      floor?.geometry.dispose();floor?.material.dispose();floor=null;
      keyLight?.shadow.dispose();keyLight=null;
      layeredGlass?.dispose();layeredGlass=null;
      environment?.dispose();renderer?.dispose();
      renderer=null;scene=null;camera=null;edges=null;outline=null;environment=null;raycaster=null;mouse=null;
    }
    function fallbackFor(category) {
      const T=runtime.THREE;
      if(!fallbackGeometry.has(category)) {
        const geometry=category==="compute"?new T.ConeGeometry(.95,1.8,4):
          category==="component"?new T.SphereGeometry(.85,32,24):
          category==="network"?new T.SphereGeometry(.85,16,10):
          category==="security"?new T.OctahedronGeometry(1):
          category==="message"?new T.ConeGeometry(.85,1.8,16):new T.BoxGeometry(1.7,1.7,1.7);
        fallbackGeometry.set(category,geometry);
        const tint=new T.Color(...categories[category].color);
        fallbackMaterials.set(category,new T.MeshPhysicalMaterial({
          color:tint.clone().lerp(new T.Color(0xffffff),.35),attenuationColor:tint,
          roughness:.105,transmission:1,ior:1.48,thickness:.16,attenuationDistance:.19,
          clearcoat:.28,clearcoatRoughness:.1
        }));
      }
      const mesh=new T.Mesh(fallbackGeometry.get(category),fallbackMaterials.get(category));
      mesh.castShadow=true;
      return mesh;
    }
    function loadModel(path) {
      if(!modelCache.has(path)) {
        loadingModels.add(path);
        const loader=new runtime.GLTFLoader();
        const pending=(loadGLTF ? loadGLTF(loader,path) : loader.loadAsync(path)).then(gltf=>{
          const T=runtime.THREE,template=new T.Group(),centered=new T.Group();
          const bounds=new T.Box3().setFromObject(gltf.scene),size=bounds.getSize(new T.Vector3());
          const extent=Math.max(size.x,size.y,size.z);
          if(!Number.isFinite(extent)||extent<=0)throw Error("Empty model");
          centered.position.copy(bounds.getCenter(new T.Vector3())).multiplyScalar(-1);
          gltf.scene.traverse(object=>{if(object.isMesh)object.castShadow=true;});
          const displaySize=path==="/models/aws/eventbridge.glb"?1.98:1.7;
          centered.add(gltf.scene);template.add(centered);template.scale.setScalar(displaySize/extent);
          template.position.y=-.895+size.y*displaySize/(2*extent);
          if(disposed){disposeTemplate(template);return null;}
          return template;
        }).catch(()=>{if(!disposed)failedModels.add(path);return null;}).finally(()=>{
          loadingModels.delete(path);
          if(!disposed){updateMessage();requestDraw();}
        });
        modelCache.set(path,pending);
      }
      return modelCache.get(path);
    }
    function clearShelves() {
      for (const {mesh,outline} of shelves.values()) {
        scene.remove(mesh);mesh.geometry.dispose();outline.geometry.dispose();
      }
      shelves.clear();
      for(const line of perimeters.keys()){scene.remove(line);line.geometry.dispose();line.material.dispose();}
      perimeters.clear();
    }
    function syncShelves() {
      const levels=new Map();
      for(const item of items){
        if(!levels.has(item.shelf)) levels.set(item.shelf,[]);
        levels.get(item.shelf).push(item.key);
      }
      const signature=JSON.stringify([[...levels],items.map(a=>[a.key,a.parent,a.category])]);
      if(signature===shelfSignature)return;
      shelfSignature=signature;
      clearShelves();
      const T=runtime.THREE;
      const rootColors=[0xffbc52,0x52dfc7,0xc996ff,0xff858d,0x88bdff,0xb5db66];
      const roots=items.filter(item=>!item.parent).sort((a,b)=>a.key.localeCompare(b.key));
      for(const [index,root] of roots.entries()){
        const members=[root,...descendants(root)].filter(n=>nodes.has(n.key));
        const boundary=projectedPerimeter(new Set(members.map(item=>item.shelf)));
        const points=[];
        boundary.ring.forEach(([x,z],i)=>{
          const next=boundary.ring[(i+1)%boundary.ring.length];
          points.push(x,boundary.y,z,next[0],boundary.y,next[1]);
        });
        const geometry=new T.BufferGeometry();
        geometry.setAttribute("position",new T.Float32BufferAttribute(points,3));
        const material=new T.LineBasicMaterial({color:rootColors[index%rootColors.length],transparent:true,depthWrite:false});
        const perimeter=new T.LineSegments(geometry,material);
        perimeter.name="Topology base perimeter";
        perimeter.userData.rootKey=root.key;
        scene.add(perimeter);
        perimeters.set(perimeter,members.map(item=>item.key));
      }
      for(const [level,keys] of levels){
        const geometry=shelfGeometry(T,level),mesh=new T.Mesh(geometry,shelfMaterial);
        const outline=new T.LineSegments(new T.EdgesGeometry(geometry,20),rimMaterial);
        mesh.name=level.root ? "Hexagonal root floor" : "Resource floor";
        mesh.position.set(level.x,level.y-1.05,level.z);
        mesh.add(outline);scene.add(mesh);shelves.set(level,{mesh,outline,keys});
      }
    }
    function updateHitBox(node){
      node.visual.updateWorldMatrix(true,true);
      node.hitBox.setFromObject(node.visual);
    }
    function syncArtifacts() {
      if(!scene)return;
      const T=runtime.THREE,keys=new Set(items.map(item=>item.key));
      for(const [key,node] of nodes)if(!keys.has(key)){scene.remove(node.group);nodes.delete(key);edgesDirty=true;}
      for(const item of items) {
        const path=pathFor(item);
        let node=nodes.get(item.key);
        if(node&&(node.path!==path||node.category!==item.category)){
          scene.remove(node.group);nodes.delete(item.key);node=null;
        }
        if(!node) {
          const group=new T.Group();group.userData.artifactKey=item.key;
          const visual=fallbackFor(item.category);applyGlassTransparency(visual,Number(glassTransparency.value),originalGlass);group.add(visual);scene.add(group);
          edgesDirty=true;node={group,visual,path,category:item.category,hitBox:new T.Box3()};nodes.set(item.key,node);
          if(path) {
            const current=node;
            loadModel(path).then(template=>{
              // A refreshed inventory or restored WebGL context may have replaced this node.
              if(!template||disposed||nodes.get(item.key)!==current)return;
              current.group.remove(current.visual);
              current.visual=template.clone(true);applyGlassTransparency(current.visual,Number(glassTransparency.value),originalGlass);current.group.add(current.visual); edgesDirty=true;
              updateHitBox(current);renderer.shadowMap.needsUpdate=true;requestDraw();
            });
          }
        }
        const p=node.group.position;
        if (node.attachment!==item.attachment || node.parent!==item.parent || p.x!==item.position[0] || p.y!==item.position[1] || p.z!==item.position[2]) {
          p.set(...item.position);node.parent=item.parent;node.attachment=item.attachment;updateHitBox(node);edgesDirty=true;
        }
      }
      syncShelves();
      const extent=items.reduce((r,item)=>Math.max(r,Math.hypot(...item.position)),0)*1.5+3;
      const radius=extent*1.1+18;
      floor.scale.set(radius,radius,1);
      floor.material.uniforms.radius.value=radius;
      // Include the floor projection of elevated nodes in the light camera.
      keyLight.position.set(-4,7,5).normalize().multiplyScalar(extent*2);
      const shadowCamera=keyLight.shadow.camera;
      Object.assign(shadowCamera,{left:-extent,right:extent,top:extent,bottom:-extent,far:extent*4});
      shadowCamera.updateProjectionMatrix();
      renderer.shadowMap.needsUpdate=true;
      updateVisibility();
    }
    function descendants(item){
      const result=[],pending=[...item.children];
      while(pending.length){const child=pending.pop();result.push(child);pending.push(...child.children);}
      return result;
    }
    function progressAt(now){
      const elapsed=Math.max(0,now-transition.started)/240;
      return transition.to===1 ? Math.min(1,transition.from+elapsed) : Math.max(0,transition.from-elapsed);
    }
    function rebuildCollapsed(animate=false){
      const before=new Set(hiddenChildren);
      hiddenChildren.clear();
      for(const key of collapsed){
        const item=byKey.get(key);
        if(!item?.children.length){collapsed.delete(key);continue;}
        for(const child of descendants(item))hiddenChildren.add(child.key);
      }
      const changed=[...new Set([...before,...hiddenChildren])].filter(k=>before.has(k)!==hiddenChildren.has(k));
      if(!changed.length)return;
      const to=hiddenChildren.has(changed[0])?0:1;
      if(animate && active && renderer && !reducedMotion?.matches && changed.every(k=>Number(!hiddenChildren.has(k))===to)){
        const now=performance.now();
        const reversing=transition && changed.length===transition.keys.size && changed.every(k=>transition.keys.has(k));
        transition={keys:new Set(changed),started:now,from:reversing?progressAt(now):1-to,to};
      }else transition=null;
      edgesDirty=true;
    }
    function frameSelection(){
      const item=byKey.get(selectedKey);
      if(!item)return;
      cancelGesture();
      const keys=new Set([item,...descendants(item)].map(n=>n.key));
      const branch=items.filter(n=>keys.has(n.key)&&!hiddenChildren.has(n.key));
      const points=[];
      for(const shelf of new Set(branch.map(n=>n.shelf))){
        for(let i=0;i<6;i++){
          const angle=i*Math.PI/3;
          points.push({position:[shelf.x+Math.cos(angle)*shelf.width/2,shelf.y-1.05,shelf.z+Math.sin(angle)*shelf.width/2]});
        }
      }
      points.push(...branch.map(n=>({position:[n.position[0],n.position[1]+1,n.position[2]]})));
      frame(points);
      const rect=canvas.getBoundingClientRect();distance/=Math.min(1,rect.width/Math.max(1,rect.height));
      requestDraw();
    }
    if(frameButton)listen(frameButton,"click",frameSelection);
    if(branchButton)listen(branchButton,"click",()=>{
      const group=fileGroups.get(selectedKey);
      if(group && group.files.length===group.bucket.children.length){
        setFilePage(selectedKey,group.expanded?null:0);return;
      }
      if(collapsed.has(selectedKey))collapsed.delete(selectedKey);else collapsed.add(selectedKey);
      rebuildCollapsed(true);updateSelection();
    });
    function updateVisibility() {
      if(!scene)return;
      for(const [line,keys] of perimeters)line.visible=keys.some(isVisible);
      for(const {mesh,keys} of shelves.values())mesh.visible=keys.some(isVisible);
      for(const item of items){
        const node=nodes.get(item.key),visible=isVisible(item.key);
        if(node && node.group.visible!==visible){node.group.visible=visible;edgesDirty=true;renderer.shadowMap.needsUpdate=true;}
      }
    }
    function isVisible(key){
      if(fileOwners.has(key)&&!shownFiles.has(key))return false;
      if(highlightPath.has(key))return true;
      return (!hiddenChildren.has(key)||transition?.keys.has(key)===true)&&(!changesOnly.checked||changeKeys.has(key))&&(fileGroups.get(key)?.matches>0||matchesArtifact(byKey.get(key),search.value.trim().toLowerCase()));
    }
    function fitView() {
      frame(items.filter(item=>isVisible(item.key)));
    }
    function frame(visible){
      cropSize=1;cropX=0;cropY=0;
      if(!visible.length){target=[0,0,0];distance=30;requestDraw();return;}
      const extents=[0,1,2].map(i=>[Math.min(...visible.map(a=>a.position[i])),Math.max(...visible.map(a=>a.position[i]))]);
      target=extents.map(([min,max])=>(min+max)/2);
      const radius=Math.max(...visible.map(a=>Math.hypot(...subtract(a.position,target))))+2;
      distance=Math.max(12,radius*2.7);requestDraw();
    }
    function draw() {
      drawQueued=false;
      if(disposed||!active||document.hidden||!items.length||contextLost||!initialize())return;
      const bounds=canvas.getBoundingClientRect();if(bounds.width<2||bounds.height<2)return;
      // Supersample fine edges on standard displays, within GPU and pixel budgets.
      const ratio=Math.min(Math.max(2,window.devicePixelRatio||1),
        Math.sqrt(4_194_304/(bounds.width*bounds.height)),
        renderer.capabilities.maxTextureSize/Math.max(bounds.width,bounds.height));
      if(canvas.width!==Math.floor(bounds.width*ratio)||canvas.height!==Math.floor(bounds.height*ratio)){
        renderer.setDrawingBufferSize(bounds.width,bounds.height,ratio);
      }
      const progress=transition && progressAt(performance.now());
      if(transition && (progress===transition.to || reducedMotion?.matches)){
        transition=null;edgesDirty=true;updateVisibility();
      }
      const color=getComputedStyle(stage).backgroundColor;
      scene.background=new runtime.THREE.Color(color);
      const theme=document.documentElement.dataset.theme;
      const lightTheme=theme?theme==="light":systemTheme?.matches;
      const uniforms=floor.material.uniforms;
      uniforms.backdrop.value.copy(scene.background);
      uniforms.surface.value.setHex(lightTheme?0xc2cfda:0x415061);
      uniforms.grid.value.setHex(lightTheme?0xa6b5c3:0x516174);
      const opacity=Number(platformOpacity.value)/100;
      shelfMaterial.opacity=opacity;
      rimMaterial.opacity=Math.min(1,opacity*.32/.095);
      for(const line of perimeters.keys())line.material.opacity=Math.min(1,opacity*16);
      edges.group.visible=attachmentEdges.group.visible=dependencyEdges.group.visible=arrows.checked;
      if (arrows.checked && edgesDirty) {
        const traced=links.filter(([a,b])=>isVisible(a)&&isVisible(b));
        // Use the traced relationship when two conduits would join the same artifacts.
        const tracedPeers=new Set(traced.map(([a,b])=>a===selectedKey?b:a));
        const hierarchyLinks=visibleEdges(items.filter(n=>isVisible(n.key)),"").filter(([a,b])=>
          !(a===selectedKey&&tracedPeers.has(b) || b===selectedKey&&tracedPeers.has(a)));
        dependencyEdges.update(nodes,traced);
        edges.update(nodes,hierarchyLinks.filter(([,key])=>!byKey.get(key).attachment));
        attachmentEdges.update(nodes,hierarchyLinks.filter(([,key])=>byKey.get(key).attachment));
        edgesDirty=false;
      }
      camera.aspect=bounds.width/bounds.height;
      if(cropSize!==1||cropX!==0||cropY!==0){
        camera.setViewOffset(bounds.width,bounds.height,
          (.5+cropX-cropSize/2)*bounds.width,(.5+cropY-cropSize/2)*bounds.height,
          cropSize*bounds.width,cropSize*bounds.height);
      }else camera.clearViewOffset();
      camera.position.set(target[0]+distance*Math.sin(yaw)*Math.cos(pitch),target[1]+distance*Math.sin(pitch),
        target[2]+distance*Math.cos(yaw)*Math.cos(pitch));
      camera.lookAt(...target);
      // Keep the orbit pivot on the center ray of an off-axis crop.
      const span=2*distance*Math.tan(camera.fov*Math.PI/360);
      camera.translateX(-cropX*span*camera.aspect);camera.translateY(cropY*span);
      camera.updateMatrixWorld();
      if(labels){
        for(const label of labels.children){
          const node=nodes.get(label.dataset.key);
          if(!node?.group.visible){label.hidden=true;continue;}
          const point=node.group.position.clone();point.y+=1;point.project(camera);
          label.hidden=Math.abs(point.x)>1||Math.abs(point.y)>1||Math.abs(point.z)>1;
          label.style.left=(point.x+1)*50+"%";label.style.top=(1-point.y)*50+"%";
        }
      }
      orientAxes();
      const context=[];
      if(focus.checked && family){
        const emphasized=new Set([...family,...highlightPath]);
        for(const line of perimeters.keys())if(line.visible&&!emphasized.has(line.userData.rootKey))context.push(line);
        for(const [key,node] of nodes)if(node.group.visible && !emphasized.has(key))context.push(node.group);
        for(const {mesh,keys} of shelves.values())if(mesh.visible && !keys.some(k=>emphasized.has(k)))context.push(mesh);
        for(const conduits of [edges,attachmentEdges,dependencyEdges]){
          if(!conduits.group.visible)continue;
          for(const edge of conduits.group.children){
            if(!emphasized.has(edge.userData.source)||!emphasized.has(edge.userData.destination))context.push(edge);
          }
        }
      }
      const drawGlass=()=>layeredGlass.render(scene,camera,nodes.values());
      const focusedScene=()=>focusBlend.render(context.filter(object=>object.visible),drawGlass);
      const clarity=Number(glassTransparency.value);
      // Composite the shaded glass once so nested shells, highlights and shadows
      // fade together. Non-glass pieces remain in both images at full strength.
      const renderScene=()=>{
        if(clarity<=50 || clarity>=100){focusedScene();return;}
        const glass=[];
        for(const {group,visual} of nodes.values())if(group.visible)visual.traverseVisible(mesh=>{
          if(mesh.isMesh && originalGlass.has(mesh.material) && mesh.material.visible)glass.push(mesh);
        });
        const clear=(clarity-50)/50;
        glassBlend.render(glass,focusedScene,1-clear**4);
      };
      if(transition){
        const strength=progress*progress*(3-2*progress);
        const moving=[],fading=[];
        for(const key of transition.keys){
          const group=nodes.get(key)?.group;
          if(group?.visible)moving.push(group);
        }
        for(const {mesh,keys} of shelves.values()){
          if(mesh.visible && keys.every(k=>transition.keys.has(k)))moving.push(mesh);
        }
        for(const bundle of [edges,attachmentEdges,dependencyEdges]){
          if(bundle.group.visible)for(const edge of bundle.group.children){
            if(transition.keys.has(edge.userData.source)||transition.keys.has(edge.userData.destination))fading.push(edge);
          }
        }
        const lift=(1-strength)*.42;
        const heights=moving.map(object=>object.position.y);
        try {
          for(const object of moving)object.position.y+=lift;
          renderer.shadowMap.needsUpdate=true;
          branchBlend.render([...moving,...fading],renderScene,strength);
        }finally{
          moving.forEach((object,i)=>{object.position.y=heights[i];});
          renderer.shadowMap.needsUpdate=true;
        }
        requestDraw();
      }else renderScene();
      const selected=nodes.get(selectedKey);
      if(selected?.group.visible)outline.render(scene,camera,selected.visual,bounds.width,bounds.height);
      const highlighted=[...highlightKeys].filter(key=>key!==selectedKey).map(key=>nodes.get(key)).filter(node=>node?.group.visible);
      if(highlighted.length)outline.render(scene,camera,highlighted.map(node=>node.visual),bounds.width,bounds.height,highlightColors);
    }
    function requestDraw() {
      if(disposed||!active||drawQueued||contextLost)return;
      drawQueued=true;requestAnimationFrame(draw);
    }
    // Keep the full forest for selection, search and dependency tracing. Only the
    // current page and directly inspected files take part in layout and rendering.
    const fileGroups=new Map(),fileOwners=new Map(),searchPages=new Map();
    let filePages=new Map(),shownFiles=new Set(),lastFileQuery="";
    function indexFiles(){
      fileGroups.clear();fileOwners.clear();
      for(const bucket of inventory){
        const files=bucketFiles(bucket);
        if(!files.length)continue;
        files.sort((a,b)=>a.name.localeCompare(b.name)||a.key.localeCompare(b.key));
        fileGroups.set(bucket.key,{bucket,files,summary:fileSummary(files)});
        for(const file of files)fileOwners.set(file.key,bucket.key);
      }
      for(const key of filePages.keys())if(!fileGroups.has(key))filePages.delete(key);
    }
    function projectFiles(){
      const query=search.value.trim().toLowerCase(),next=new Set();
      if(query!==lastFileQuery){lastFileQuery=query;searchPages.clear();}
      for(const [key,group] of fileGroups){
        const {files}=group;
        const matches=files.filter(a=>(!changesOnly.checked||changeKeys.has(a.key))&&matchesArtifact(a,query));
        group.matches=matches.length;
        const start=query ? searchPages.get(key) ?? (matches.length && !matchesArtifact(group.bucket,query) ? 0 : -1)
                          : filePages.get(key) ?? -1;
        group.expanded=start>=0;
        group.start=Math.min(start,Math.max(0,Math.floor((matches.length-1)/filePageSize)*filePageSize));
        if(group.expanded){
          for(const a of matches.slice(group.start,group.start+filePageSize))next.add(a.key);
        }
      }
      if(fileOwners.has(selectedKey))next.add(selectedKey);
      for(const key of highlightKeys)if(fileOwners.has(key))next.add(key);
      const changed=shownFiles.size!==next.size || [...next].some(key=>!shownFiles.has(key));
      shownFiles=next;
      return changed;
    }
    function setFilePage(key,start){
      const pages=search.value.trim()?searchPages:filePages;
      pages.set(key,start??-1);
      collapsed.delete(key);
      for(let n=byKey.get(key);n;n=byKey.get(n.parent))collapsed.delete(n.parent);
      rebuildCollapsed();
      if(selectedKey!==key)onSelect(key);
      updateSelection();fitView();
    }
    function renderFileControls(){
      if(!fileControls)return;
      const focus=fileControls.contains(document.activeElement)?document.activeElement.dataset.fileControl:null;
      fileControls.hidden=!fileGroups.size;
      fileControls.replaceChildren();
      for(const [key,{bucket,files,summary,matches,expanded,start}] of fileGroups){
        const row=document.createElement("div");
        let index=0;
        const button=(text,title,click)=>{
          const control=document.createElement("button");
          control.dataset.fileControl=key+"/"+index++;
          control.type="button";control.textContent=text;control.title=title;
          control.setAttribute("aria-label",title);control.onclick=click;
          row.append(control);return control;
        };
        const count=(matches===files.length?"":matches+" of ")+files.length+" files";
        const name=bucket.name+" · "+count;
        const toggle=button((expanded?"▾ ":"▸ ")+name,(expanded?"Collapse ":"Expand ")+name+(summary?" · "+summary:""),
          ()=>setFilePage(key,expanded?null:0));
        toggle.setAttribute("aria-expanded",String(expanded));
        if(summary){
          const status=document.createElement("small");status.textContent=summary;row.append(status);
        }
        if(expanded && matches>filePageSize){
          button("‹","Previous files in "+bucket.name,()=>setFilePage(key,start-filePageSize)).disabled=start===0;
          const range=document.createElement("small");
          range.textContent=(start+1)+"–"+Math.min(matches,start+filePageSize)+" / "+matches;
          row.append(range);
          button("›","Next files in "+bucket.name,()=>setFilePage(key,start+filePageSize)).disabled=start+filePageSize>=matches;
        }
        fileControls.append(row);
        if(focus){
          const button=[...row.children].find(el=>el.dataset.fileControl===focus);
          if(button)(button.disabled?toggle:button).focus({preventScroll:true});
        }
      }
    }
    function reveal(key){
      search.value="";
      if(changesOnly.checked&&!changeKeys.has(key))changesOnly.checked=false;
      onSelect(key);
      updateSelection();
      frameSelection();
    }
    function showRelationships(){
      relationship.replaceChildren();
      relationship.hidden=!inspected&&!trace.value;
      function endpoint(key){
        const button=document.createElement("button");
        button.type="button";button.textContent=byKey.get(key).name;
        button.onclick=()=>reveal(key);return button;
      }
      if(inspected){
        relationship.append(endpoint(inspected.source)," "+inspected.meaning+" → ",endpoint(inspected.destination));
        const close=document.createElement("button");close.type="button";close.textContent="Close";
        close.onclick=()=>{inspected=null;showRelationships();};relationship.append(" ",close);
      }else if(trace.value){
        relationship.append(trace.selectedOptions[0].textContent+" · recorded Pulumi dependencies ");
        if(!links.length)relationship.append("· None recorded");
        const grouped=new Map();
        for(const [source,destination] of links){
          const key=trace.value==="out"?destination:source;
          if(fileOwners.has(key)&&!shownFiles.has(key)){
            const owner=fileOwners.get(key);
            grouped.set(owner,(grouped.get(owner)||0)+1);
          }else relationship.append(" ",endpoint(key));
        }
        for(const [key,count] of grouped)relationship.append(" · "+count+" grouped files in ",endpoint(key));
      }
    }
    function updateSelection() {
      const selected=byKey.get(selectedKey);family=selectionFamily(selected,byKey);selectedLabel.hidden=!selected;
      if(projectFiles()){relayout();syncArtifacts();updateMessage();}
      renderFileControls();
      const nextLinks=tracePairs(inventory,selected,trace.value);
      if(JSON.stringify(nextLinks)!==JSON.stringify(links)){
        edgesDirty=true;links=nextLinks;
        for(const pair of links)for(const key of pair)for(let n=byKey.get(key);n;n=byKey.get(n.parent))collapsed.delete(n.parent);
        rebuildCollapsed();
      }
      for(const pair of links)for(const key of pair)family?.add(key);
      showRelationships();
      if(frameButton)frameButton.disabled=!selected;
      if(branchButton){
        branchButton.hidden=!selected?.children.length;
        const group=fileGroups.get(selectedKey);
        const expanded=group && group.files.length===selected.children.length ? group.expanded : !collapsed.has(selectedKey);
        branchButton.title=expanded?"Collapse branch":"Expand branch";
        branchButton.setAttribute("aria-label",branchButton.title);
        branchButton.setAttribute("aria-expanded",String(expanded));
      }
      if(labels){
        labels.replaceChildren();selectedLabel.replaceChildren();
        const path=[];
        for(let n=selected;n;n=byKey.get(n.parent))path.unshift(n);
        for(const n of path){
          if(n!==path[0])selectedLabel.append(" › ");
          const crumb=document.createElement("button");crumb.type="button";crumb.textContent=n.name;
          crumb.onclick=event=>onSelect(n.key,event);selectedLabel.append(crumb);
        }
        for(const n of new Set([...(changesOnly.checked?items.filter(n=>changeMarks.has(n.action)):[]),...path,...[...fileGroups.values()].map(g=>g.bucket),...[...collapsed].map(k=>byKey.get(k)).filter(Boolean)])){
          const label=document.createElement("span");label.dataset.key=n.key;label.textContent=changesOnly.checked&&changeMarks.has(n.action)?changeMarks.get(n.action)+" "+n.action+" · "+n.name:n.name;
          if(collapsed.has(n.key))label.textContent+=" · "+descendants(n).length+" hidden";
          else if(fileGroups.has(n.key))label.textContent+=" · "+fileGroups.get(n.key).files.length+" files";
          labels.append(label);
        }
      }else if(selected)selectedLabel.textContent=selected.name;
      updateVisibility();requestDraw();
    }
    function relayout(){
      items=layoutTree(inventory,Number(spacing.value)/100,a=>!fileOwners.has(a.key)||shownFiles.has(a.key));
    }
    const cameraViews=new Map();
    let cameraScope=null;
    function setArtifacts(snapshot,scope="",viewScope=scope) {
      const switched=cameraScope!==viewScope;
      if(switched){
        if(cameraScope!==null && items.length){
          cameraViews.set(cameraScope,{yaw,pitch,distance,target:[...target],cropSize,cropX,cropY,filePages});
        }
        cancelGesture();
        cameraScope=viewScope;filePages=cameraViews.get(viewScope)?.filePages||new Map();searchPages.clear();
      }
      highlightKeys.clear();highlightPath.clear();
      if(projectScope!==scope){transition=null;switchProject(scope);}
      const previousStructure=items.map(a=>a.key+"\0"+a.parent).join("\n");
      inventory=artifactTree(snapshot);
      byKey=new Map(inventory.map(a=>[a.key,a]));
      changeKeys=previewKeys(inventory,byKey);
      indexFiles();projectFiles();relayout();
      if(inspected){
        const destination=byKey.get(inspected.destination),source=byKey.get(inspected.source);
        if(!source||!destination||(inspected.meaning==="depends on (Pulumi)"?
          !source.dependencies.includes(destination.key):destination.parent!==source.key))inspected=null;
      }rebuildCollapsed();syncIconSettings();
      if(!byKey.has(selectedKey))selectedKey="";
      canvas.hidden=!items.length||!renderer;syncArtifacts();updateSelection();
      const saved=(switched || !previousStructure) && cameraViews.get(cameraScope);
      if(saved && items.length){
        ({yaw,pitch,distance,target,cropSize,cropX,cropY}=saved);
        requestDraw();
      }else if(switched){
        yaw=openingYaw;pitch=openingPitch;fitView();
      }else if(previousStructure!==items.map(a=>a.key+"\0"+a.parent).join("\n"))fitView();else requestDraw();
      if(!items.length||renderer)updateMessage();
    }
    function setSelection(key) {
      setHighlight();
      if(selectedKey!==key)inspected=null;
      selectedKey=key||"";
      if(hiddenChildren.has(key)){
        for(let n=byKey.get(key);n;n=byKey.get(n.parent))collapsed.delete(n.parent);
        rebuildCollapsed(true);
      }
      updateSelection();
    }
    // Preview related resources without changing selection, filters or collapsed branches.
    function setHighlight(keys) {
      const next=new Set((Array.isArray(keys)?keys:[keys]).filter(key=>byKey.has(key)));
      if(next.size===highlightKeys.size&&[...next].every(key=>highlightKeys.has(key)))return;
      // Hovering a whole dependency list should not recreate a large shelf.
      if(next.size>filePageSize)for(const key of [...next]){
        if(fileOwners.has(key)){next.delete(key);next.add(fileOwners.get(key));}
      }
      highlightKeys=next;highlightPath.clear();
      for(const key of next)for(let n=byKey.get(key);n;n=byKey.get(n.parent))highlightPath.add(n.key);
      if(projectFiles()){relayout();syncArtifacts();}
      edgesDirty=true;updateVisibility();requestDraw();
    }
    function activate() {if(disposed)return;active=true;if(items.length)initialize();requestDraw();}
    function deactivate() {if(iconDialog.open)iconDialog.close();active=false;cancelGesture();tooltip.hidden=true;}
    function near(clientX,clientY) {
      if(!active||!renderer||!camera||contextLost)return null;
      const rect=stage.getBoundingClientRect();if(!rect.width||!rect.height)return null;
      mouse.set((clientX-rect.left)/rect.width*2-1,-(clientY-rect.top)/rect.height*2+1);
      raycaster.setFromCamera(mouse,camera);scene.updateMatrixWorld(true);
      const visuals=[...nodes.values()].filter(node=>node.group.visible).map(node=>node.visual);
      for(const [bundle,meaning] of [[edges,"is Pulumi parent of"],[attachmentEdges,"has AWS attachment"],[dependencyEdges,"depends on (Pulumi)"]]){
        if(!bundle.group.visible)continue;
        visuals.push(...bundle.group.children);
        bundle.group.userData.meaning=meaning;
      }
      for(const hit of raycaster.intersectObjects(visuals,true)) {
        for(let o=hit.object;o;o=o.parent)if(o.userData.source){
          const {source,destination}=o.userData,meaning=o.parent.userData.meaning;
          return {source,destination,meaning,name:byKey.get(source).name+" → "+byKey.get(destination).name};
        }
        for(let object=hit.object;object;object=object.parent)if(object.userData.artifactKey)return byKey.get(object.userData.artifactKey)||null;
      }
      // Keep pick volumes outside the scene graph so they never affect glass, shadows or routing.
      const T=runtime.THREE,box=new T.Box3(),point=new T.Vector3();
      let closest=Infinity,selected=null;
      for(const [key,node] of nodes){
        if(!node.group.visible)continue;
        const depth=-camera.worldToLocal(node.hitBox.getCenter(point)).z;
        if(depth<=0)continue;
        const pixelSize=2*depth*cropSize*Math.tan(camera.fov*Math.PI/360)/rect.height;
        box.copy(node.hitBox).expandByScalar(Math.min(.55,Math.max(.09,6*pixelSize)));
        if(raycaster.ray.intersectBox(box,point)){
          const distance=raycaster.ray.origin.distanceToSquared(point);
          if(distance<closest){closest=distance;selected=byKey.get(key);}
        }
      }
      return selected;
    }
    // Screen deltas are in CSS pixels. Use the plane through the orbit target.
    function offsetTarget(origin,dx,dy){
      const scale=cropSize*2*distance*Math.tan(camera.fov*Math.PI/360)/canvas.getBoundingClientRect().height;
      const basis=camera.matrixWorld.elements;
      return origin.map((value,i)=>value+scale*(dx*basis[i]+dy*basis[4+i]));
    }
    function cancelGesture(clearMode=true){
      const id=pointer?.id;pointer=null;
      if(id!==undefined&&stage.hasPointerCapture?.(id))stage.releasePointerCapture(id);
      stage.classList.remove("dragging");box.hidden=true;
      if(clearMode)setMode("orbit");
    }
    function boxBounds(x,y){
      const rect=canvas.getBoundingClientRect();
      const clamp=(value,max)=>Math.max(0,Math.min(max,value));
      const x0=clamp(pointer.x-rect.left,rect.width),x1=clamp(x-rect.left,rect.width);
      const y0=clamp(pointer.y-rect.top,rect.height),y1=clamp(y-rect.top,rect.height);
      return {left:Math.min(x0,x1),top:Math.min(y0,y1),width:Math.abs(x1-x0),height:Math.abs(y1-y0)};
    }
    function applyBox(bounds){
      if(bounds.width<5||bounds.height<5)return;
      const rect=canvas.getBoundingClientRect();
      const x=(bounds.left+bounds.width/2)/rect.width-.5;
      const y=(bounds.top+bounds.height/2)/rect.height-.5;
      // Limit by the longer relative side so the entire rectangle stays in frame.
      const nextSize=Math.max(.0001,cropSize*Math.max(bounds.width/rect.width,bounds.height/rect.height));
      // Use the closest projected artifact center inside the box as the orbit depth.
      let closest=Infinity;
      for(const {group} of nodes.values()){
        if(!group.visible)continue;
        const p=group.position.clone().project(camera);
        if(p.z< -1||p.z>1)continue;
        const dx=((p.x/2)-x)*rect.width,dy=((-p.y/2)-y)*rect.height;
        if(Math.abs(dx)>bounds.width/2||Math.abs(dy)>bounds.height/2)continue;
        const separation=dx*dx+dy*dy;
        if(separation<closest){
          closest=separation;distance=-camera.worldToLocal(group.position.clone()).z;
        }
      }
      cropX+=cropSize*x;cropY+=cropSize*y;cropSize=nextSize;
      // Move the pivot along the chosen ray while leaving the eye fixed. A dolly
      // would magnify foreground models more than the rectangle requests.
      const span=2*distance*Math.tan(camera.fov*Math.PI/360);
      const pivot=new runtime.THREE.Vector3(cropX*span*camera.aspect,-cropY*span,-distance);
      target=camera.localToWorld(pivot).toArray();
      requestDraw();
    }
    listen(stage,"pointerdown",event=>{
      if(!active||navigation.hidden||pointer||navigation.contains(event.target)||selectedLabel.contains(event.target)||![0,1].includes(event.button))return;
      event.preventDefault();stage.focus({preventScroll:true});
      pointer={id:event.pointerId,x:event.clientX,y:event.clientY,yaw,pitch,target,mode:event.button===1?"pan":mode,dragged:false};
      stage.setPointerCapture?.(event.pointerId);tooltip.hidden=true;
    });
    listen(stage,"pointermove",event=>{
      if(pointer?.id===event.pointerId){
        const dx=event.clientX-pointer.x,dy=event.clientY-pointer.y;
        if(Math.hypot(dx,dy)>4)pointer.dragged=true;
        if(!pointer.dragged)return;
        if(pointer.mode==="box"){
          const bounds=boxBounds(event.clientX,event.clientY);
          for(const [key,value] of Object.entries(bounds))box.style[key]=value+"px";
          box.hidden=false;return;
        }
        stage.classList.add("dragging");
        if(pointer.mode==="pan")target=offsetTarget(pointer.target,-dx,dy);
        else {yaw=pointer.yaw+dx*.008;pitch=Math.max(-pitchLimit,Math.min(pitchLimit,pointer.pitch+dy*.008));}
        requestDraw();return;
      }
      if(navigation.contains(event.target)||mode!=="orbit"){tooltip.hidden=true;return;}
      const item=near(event.clientX,event.clientY);tooltip.hidden=!item;
      if(item){tooltip.replaceChildren();const title=document.createElement("strong"),kind=document.createElement("small");
        title.textContent=item.name;kind.textContent=item.meaning||categories[item.category].label;tooltip.append(title,kind);
        const rect=stage.getBoundingClientRect();tooltip.style.left=Math.max(8,Math.min(event.clientX-rect.left+12,rect.width-270))+"px";
        tooltip.style.top=Math.max(8,Math.min(event.clientY-rect.top+12,rect.height-65))+"px";}});
    listen(stage,"pointerup",event=>{
      if(pointer?.id!==event.pointerId)return;
      const gesture=pointer;
      if(gesture.mode==="box")applyBox(boxBounds(event.clientX,event.clientY));
      cancelGesture(gesture.mode==="box");
      if(gesture.mode==="orbit"&&!gesture.dragged){
        const item=near(event.clientX,event.clientY);if(item?.meaning){inspected=item;showRelationships();}else if(item)onSelect(item.key,event);
      }
    });
    for(const type of ["pointercancel","lostpointercapture"])
      listen(stage,type,event=>{if(pointer?.id===event.pointerId)cancelGesture();});
    listen(window,"blur",()=>cancelGesture());
    listen(stage,"pointerleave",()=>{if(!pointer)tooltip.hidden=true;});
    listen(stage,"wheel",event=>{
      if(!active||navigation.hidden)return;event.preventDefault();
      if(!pointer)zoom(Math.exp(event.deltaY*.001));
    },{passive:false});
    listen(stage,"keydown",event=>{
      if(!active||navigation.hidden)return;
      if(event.key==="Escape")cancelGesture();
      else if(event.ctrlKey&&event.key.toLowerCase()==="b")startBoxZoom();
      else if(event.key==="Home")resetView();
      else if(pointer)return;
      else if(event.key==="ArrowLeft")yaw-=.13;else if(event.key==="ArrowRight")yaw+=.13;
      else if(event.key==="ArrowUp")pitch=Math.min(pitchLimit,pitch+.13);else if(event.key==="ArrowDown")pitch=Math.max(-pitchLimit,pitch-.13);
      else if(event.key==="+"||event.key==="=")zoom(.85);else if(event.key==="-")zoom(1.15);else return;
      event.preventDefault();requestDraw();
    });
    // A pointer over the viewport can start box zoom immediately after opening the tab.
    listen(window,"keydown",event=>{
      if(active&&!navigation.hidden&&!event.defaultPrevented && event.key.toLowerCase()==="f" &&
        !event.ctrlKey&&!event.altKey&&!event.metaKey&&!iconDialog.open &&
        !event.target?.closest?.("input,textarea,select,[contenteditable=true],dialog")){
        event.preventDefault();frameSelection();return;
      }
      if(!active||navigation.hidden||event.defaultPrevented||!event.ctrlKey||event.key.toLowerCase()!=="b")return;
      if(!stage.matches(":hover")||event.target.closest?.("input,textarea,select,[contenteditable=true]"))return;
      event.preventDefault();startBoxZoom();
    });
    listen(canvas,"webglcontextlost",event=>{event.preventDefault();cancelGesture();contextLost=true;canvas.hidden=true;updateMessage();});
    listen(canvas,"webglcontextrestored",()=>{contextLost=false;releaseRenderer();if(active)initialize();requestDraw();});
    listen(trace,"change",()=>{
      inspected=null;edgesDirty=true;
      updateSelection();
    });
    listen(changesOnly,"change",()=>{
      inspected=null;edgesDirty=true;
      if(changesOnly.checked)for(const key of changeKeys)collapsed.delete(key);
      rebuildCollapsed();updateSelection();fitView();
    });
    listen(search,"keydown",event=>{
      if(event.key==="Enter"){const query=search.value.trim().toLowerCase();
        const first=query&&inventory.find(item=>matchesArtifact(item,query)&&(!changesOnly.checked||changeKeys.has(item.key)));
        if(first){event.preventDefault();reveal(first.key);}}
    });
    listen(search,"input",updateSelection);
    function disposeTemplate(template) {
      const geometries=new Set(),materials=new Set(),textures=new Set();
      template.traverse(object=>{if(object.geometry)geometries.add(object.geometry);
        for(const material of Array.isArray(object.material)?object.material:[object.material])if(material){materials.add(material);
          for(const value of Object.values(material))if(value?.isTexture)textures.add(value);}});
      for(const resource of [...geometries,...materials,...textures])resource.dispose();
    }
    function dispose() {
      if(disposed)return;disposed=true;active=false;
      resizeObserver?.disconnect();themeObserver.disconnect();listeners.splice(0).forEach(remove=>remove());
      releaseRenderer();for(const pending of modelCache.values())pending.then(template=>{if(template)disposeTemplate(template);});modelCache.clear();
    }
    listen(window,"pagehide",event=>{if(!event.persisted)dispose();});
    return {setArtifacts,setSelection,setHighlight,activate,deactivate,fitView,dispose};
  }

  if(typeof window!=="undefined"){
    window.createArtifactTopology=createArtifactTopology;
    window.artifactHierarchy=hierarchy;
    window.topologyBucketFiles=bucketFiles;
    window.defaultTopologyHost=defaultHost;
  }
  if(typeof module!=="undefined"&&module.exports)module.exports={tracePairs,previewKeys,categoryFor,layoutArtifacts,perspective,lookAt,multiply,project,modelPathFor,matchesArtifact,visibleEdges,selectionFamily,projectedPerimeter};
})();
