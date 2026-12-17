import {InstancedMesh, Matrix4} from "three";

// Batch only the visible, static leaves for one compositor pass. Keep the
// individual meshes as pick targets and for the selection/hover masks.
export class ArtifactInstances {
  constructor() {
    this.cache=new Map();
    this.inverse=new Matrix4();
    this.local=new Matrix4();
  }

  render(renderer,scene,camera,parts) {
    const groups=new Map();
    for(const mesh of parts){
      const material=mesh.material;
      if(material.transparent || material.visible===false || mesh.matrixWorld.determinant()<=0)continue;
      // Three's glass shader reads the model matrix for volume thickness.
      // Keep identical rotation and scale on the batch, varying only position.
      const key=[mesh.geometry.id,material.id,mesh.castShadow,mesh.receiveShadow,
        mesh.layers.mask,mesh.renderOrder,...mesh.matrixWorld.elements.slice(0,12)].join("/");
      if(!groups.has(key))groups.set(key,[]);
      groups.get(key).push(mesh);
    }
    const installed=[];
    try {
      for(const [key,meshes] of groups){
        if(meshes.length<2)continue;
        const first=meshes[0];
        let batch=this.cache.get(key);
        if(!batch || batch.instanceMatrix.count<meshes.length){
          batch?.dispose();
          batch=new InstancedMesh(first.geometry,first.material,meshes.length);
          batch.matrixAutoUpdate=batch.matrixWorldAutoUpdate=false;
          batch.castShadow=first.castShadow;
          batch.receiveShadow=first.receiveShadow;
          batch.layers.mask=first.layers.mask;
          batch.renderOrder=first.renderOrder;
          this.cache.set(key,batch);
        }
        batch.matrixWorld.copy(first.matrixWorld);
        this.inverse.copy(first.matrixWorld).invert();
        batch.count=meshes.length;
        for(const [index,mesh] of meshes.entries()){
          batch.setMatrixAt(index,this.local.multiplyMatrices(this.inverse,mesh.matrixWorld));
        }
        batch.instanceMatrix.needsUpdate=true;
        batch.computeBoundingSphere();
        installed.push({batch,meshes});
        for(const mesh of meshes)mesh.visible=false;
        scene.add(batch);
      }
      renderer.render(scene,camera);
    } finally {
      for(const {batch,meshes} of installed){
        scene.remove(batch);
        for(const mesh of meshes)mesh.visible=true;
      }
    }
  }

  dispose() {
    for(const batch of this.cache.values())batch.dispose();
    this.cache.clear();
  }
}
