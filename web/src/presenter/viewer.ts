import {
  Box3,
  DirectionalLight,
  HemisphereLight,
  LoadingManager,
  Mesh,
  PerspectiveCamera,
  Scene,
  Sphere,
  Texture,
  WebGLRenderer,
} from 'three';
import { GLTFLoader } from 'three/addons/loaders/GLTFLoader.js';
import { OrbitControls } from 'three/addons/controls/OrbitControls.js';

// Render only on changes so an idle kiosk doesn't continuously drive the GPU.
export class Viewer {
  private renderer = new WebGLRenderer({ alpha: true, antialias: true });
  private scene = new Scene();
  private camera = new PerspectiveCamera(38, 1, 0.01, 100);
  private controls = new OrbitControls(this.camera, this.renderer.domElement);
  private observer: ResizeObserver;
  private render = () => this.renderer.render(this.scene, this.camera);

  constructor(
    private host: HTMLElement,
    private lost: () => void,
  ) {
    this.renderer.setPixelRatio(Math.min(devicePixelRatio, 1.5));
    this.renderer.domElement.addEventListener('webglcontextlost', this.lost);
    host.appendChild(this.renderer.domElement);
    const key = new DirectionalLight(0xffffff, 2.1);
    key.position.set(3, 5, 4);
    this.scene.add(key, new HemisphereLight(0xffffff, 0xc2d5e8, 2));
    this.controls.minDistance = 1.05;
    this.controls.maxDistance = 16;
    this.controls.addEventListener('change', this.render);
    this.observer = new ResizeObserver(() => this.reset());
    this.observer.observe(host);
  }

  async load(src: string, signal: AbortSignal) {
    const response = await fetch(src, { signal });
    if (!response.ok) throw new Error('Missing model');
    const buffer = await response.arrayBuffer();
    const manager = new LoadingManager();
    manager.setURLModifier((url) => {
      if (/^(blob:|data:)/.test(url)) return url;
      throw new Error('Only self-contained GLB files are supported');
    });
    const { scene } = await new GLTFLoader(manager).parseAsync(buffer, '');
    if (signal.aborted) {
      release(scene);
      return;
    }
    this.scene.add(scene);
    const bounds = new Box3().setFromObject(scene).getBoundingSphere(new Sphere());
    if (!Number.isFinite(bounds.radius) || bounds.radius <= 0) throw new Error('Empty model');
    scene.position.sub(bounds.center).divideScalar(bounds.radius);
    scene.scale.divideScalar(bounds.radius);
    this.reset();
  }

  reset() {
    const { clientWidth: w, clientHeight: h } = this.host;
    if (!w || !h) return;
    this.renderer.setSize(w, h);
    this.camera.aspect = w / h;
    this.camera.updateProjectionMatrix();
    this.controls.target.set(0, 0, 0);
    this.camera.position.set(1, 0.7, 1.5).setLength(3.4 / Math.min(1, w / h));
    this.controls.update();
    this.render();
  }

  dispose() {
    this.observer.disconnect();
    this.controls.dispose();
    release(this.scene);
    this.renderer.domElement.removeEventListener('webglcontextlost', this.lost);
    this.renderer.dispose();
    this.renderer.domElement.remove();
  }
}

function release(scene: Scene | import('three').Group) {
  scene.traverse((object) => {
    if (!(object instanceof Mesh)) return;
    object.geometry.dispose();
    for (const material of [object.material].flat()) {
      for (const value of Object.values(material)) if (value instanceof Texture) value.dispose();
      material.dispose();
    }
  });
}
