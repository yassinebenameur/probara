import {
  Color, DirectionalLight, Group, HemisphereLight, Mesh, MeshStandardMaterial,
  OrthographicCamera, Raycaster, Scene, Shape, ExtrudeGeometry, Vector2, WebGLRenderer,
} from 'three';
import { RoundedBoxGeometry } from 'three/examples/jsm/geometries/RoundedBoxGeometry.js';
import { mergeGeometries } from 'three/examples/jsm/utils/BufferGeometryUtils.js';

export function renderStack(canvas: HTMLCanvasElement, onSelect: (layer: number) => void) {
  const renderer = new WebGLRenderer({ canvas, alpha: true, antialias: true });
  const scene = new Scene();
  const camera = new OrthographicCamera(-3, 3, 3, -3, 0.1, 50);
  camera.position.set(6, 6.3, 8);
  camera.lookAt(0, 0, 0);
  scene.add(new HemisphereLight(0xfffcf8, 0xafb9c9, 1.65));
  const key = new DirectionalLight(0xfffcf8, 2.15);
  key.position.set(-4, 8, 5);
  const rim = new DirectionalLight(0xffffff, 1.25);
  rim.position.set(3, 4, -6);
  scene.add(key, rim);

  const stack = new Group();
  scene.add(stack);

  const silver = new MeshStandardMaterial({ color: 0xe7e9ec, metalness: 0.18, roughness: 0.33 });
  const white = new MeshStandardMaterial({ color: 0xf6f7fa, metalness: 0.13, roughness: 0.28 });
  const dark = new MeshStandardMaterial({ color: 0x25272a, metalness: 0.38, roughness: 0.36 });
  const shadow = new MeshStandardMaterial({ color: 0x101115 });
  const orange = new MeshStandardMaterial({
    color: 0xff5205, roughness: 0.26, metalness: 0.12, emissive: new Color(0xff3800), emissiveIntensity: 0.42,
  });
  const light = new MeshStandardMaterial({ color: 0xffae6d, emissive: 0xff6512, emissiveIntensity: 0.65 });
  const layerLights = Array.from({ length: 3 }, () => light.clone());

  // The colored casing follows the incident through the three layers.
  const casings = [white.clone(), orange.clone(), silver.clone()];
  const layers = layerLights.map((edge, index) => {
    const layer = new Group();
    layer.position.y = (1 - index) * 0.71;
    stack.add(layer);
    const parts = new Map<MeshStandardMaterial, RoundedBoxGeometry[]>();
    // Batch the repeated vents, indicator lights and chassis parts by finish.
    function box(material: MeshStandardMaterial, w: number, h: number, d: number,
      x: number, y: number, z: number, r = 0.02) {
      const geometry = new RoundedBoxGeometry(w, h, d, r > 0.08 ? 4 : 1, r);
      geometry.translate(x, y, z);
      const batch = parts.get(material);
      if (batch) batch.push(geometry);
      else parts.set(material, [geometry]);
    }

    const relay = index === 1;
    const finish = casings[index];
    box(finish, 3.64, 0.5, 3.64, 0, 0, 0, 0.125);
    box(relay ? shadow : silver, 3.53, 0.17, 3.53, 0, -0.247, 0, 0.058);
    box(edge, 3.49, 0.029, 3.49, 0, -0.325, 0);
    for (const sign of [-1, 1]) {
      for (let i = 0; i < 21; i++) {
        box(relay ? light : dark, 0.032, relay ? 0.173 : 0.203, 0.041,
          sign * 1.815, 0.012, -1.32 + i * 0.105);
      }
      box(dark, 0.032, 0.1, 0.35, sign * 1.823, 0.012, 1.28);
      box(dark, 0.92, 0.096, 0.025, 0.89, -0.019, sign * 1.815, 0.037);
      box(edge, 0.32, 0.036, 0.026, 0.66, -0.019, sign * 1.821);
      for (let i = 0; i < 3; i++) {
        box(i === 0 ? edge : dark, 0.081, 0.082, 0.035,
          -1.42 + i * 0.172, 0.014, sign * 1.818, 0.022);
      }
      // Fasteners and contact pads are visible once the layers separate.
      for (const x of [-1.4, 1.4]) {
        box(relay ? dark : silver, 0.16, 0.043, 0.16, x, 0.258, sign * 1.4, 0.045);
        box(edge, 0.067, 0.03, 0.067, x, 0.277, sign * 1.4);
      }
    }
    if (index > 0) {
      box(dark, 1.79, 0.07, 1.78, 0, 0.272, 0, 0.085);
      box(relay ? edge : silver, 1.43, 0.055, 1.44, 0, 0.328, 0, 0.074);
      for (let i = 0; i < 8; i++) {
        for (const sign of [-1, 1]) {
          box(relay ? light : orange, 0.07, 0.021, 0.33, -0.64 + i * 0.182, 0.278, sign * 1.03);
        }
      }
    }

    for (const [material, shapes] of parts) {
      const geometry = mergeGeometries(shapes);
      layer.add(new Mesh(geometry, material));
      shapes.forEach(shape => shape.dispose());
    }
    return layer;
  });

  // Raised heartbeat emblem on the lid.
  const pulse = new Shape();
  pulse.moveTo(-1.06, 0.12);
  for (const [x, y] of [[-0.64, 0], [-0.37, 0.68], [0.12, -0.65], [0.4, 0], [1.06, 0], [1.06, -0.16],
    [0.51, -0.16], [0.11, -1.06], [-0.38, 0.23], [-0.52, -0.16], [-1.06, -0.16]]) {
    pulse.lineTo(x, y + 0.12);
  }
  pulse.closePath();
  const emblem = orange.clone();
  const logo = new Mesh(new ExtrudeGeometry(pulse, {
    depth: 0.045, bevelThickness: 0.025, bevelSize: 0.028, bevelSegments: 4,
  }), emblem);
  logo.rotation.x = -Math.PI / 2;
  logo.position.y = 0.263;
  layers[0].add(logo);

  const linkMaterial = light.clone();
  linkMaterial.transparent = true;
  linkMaterial.opacity = 0.67;
  linkMaterial.depthWrite = false;
  const linkGeometry = new RoundedBoxGeometry(0.029, 1, 0.029, 1, 0.014);
  const links = Array.from({ length: 2 }, () => {
    const group = new Group();
    stack.add(group);
    for (const x of [-1.4, 1.4]) {
      for (const z of [-1.4, 1.4]) {
        const link = new Mesh(linkGeometry, linkMaterial);
        link.position.set(x, 0, z);
        group.add(link);
      }
    }
    return group;
  });

  const defaultGap = 1.12;
  const expandedGap = 1.44;
  const raycaster = new Raycaster();
  const pointer = new Vector2();
  const resources = new AbortController();
  const materials = new Set<MeshStandardMaterial>();
  const geometries = new Set<Mesh['geometry']>();
  stack.traverse(child => {
    if (child instanceof Mesh) {
      geometries.add(child.geometry);
      materials.add(child.material);
    }
  });

  let frame = 0;
  let previousTime = 0;
  let targetAngle = -0.22;
  let inclination = 0;
  let hovered = -1;
  let selected: number | null = null;
  let drag: { id: number; start: number; last: number; time: number; speed: number; moved: boolean } | null = null;
  stack.rotation.y = -0.43;

  function requestDraw() {
    if (!frame) {
      previousTime = 0;
      frame = requestAnimationFrame(draw);
    }
  }

  function draw(time: number) {
    const milliseconds = previousTime ? Math.min(time - previousTime, 40) : 16;
    previousTime = time;
    const blend = 1 - Math.exp(-milliseconds / 100);
    const viewAngle = targetAngle + inclination;
    let moving = false;
    function approach(value: number, target: number) {
      if (Math.abs(value - target) < 0.0007) return target;
      moving = true;
      return value + (target - value) * blend;
    }

    stack.rotation.y = approach(stack.rotation.y, viewAngle);
    function tint(material: MeshStandardMaterial, target: MeshStandardMaterial) {
      for (const channel of ['r', 'g', 'b'] as const) {
        material.color[channel] = approach(material.color[channel], target.color[channel]);
        material.emissive[channel] = approach(material.emissive[channel], target.emissive[channel]);
      }
      material.emissiveIntensity = approach(material.emissiveIntensity, target.emissiveIntensity);
    }
    tint(emblem, selected === 0 ? white : orange);
    const gap = selected === null ? defaultGap : expandedGap;
    for (const [index, layer] of layers.entries()) {
      layer.position.y = approach(layer.position.y, (1 - index) * gap);
      const highlighted = index === (selected ?? 1);
      tint(casings[index], highlighted ? orange : index === 0 ? white : silver);
      const emphasis = index === selected ? 2.35 : index === hovered ? 1.35 : 0.47;
      layerLights[index].emissiveIntensity = approach(layerLights[index].emissiveIntensity, emphasis);
    }
    for (const [index, group] of links.entries()) {
      const top = layers[index].position.y - 0.325;
      const bottom = layers[index + 1].position.y + 0.277;
      group.position.y = (top + bottom) / 2;
      group.scale.y = Math.max(0.001, top - bottom);
    }
    renderer.render(scene, camera);
    frame = moving ? requestAnimationFrame(draw) : 0;
  }

  function resize() {
    const { clientWidth, clientHeight } = canvas;
    if (!clientWidth || !clientHeight) return;
    const scale = Math.min(devicePixelRatio + 0.5, 2.5, 1320 / Math.max(clientWidth, clientHeight));
    const aspect = clientWidth / clientHeight;
    const halfHeight = Math.max(3.13, 2.98 / aspect);
    camera.left = -halfHeight * aspect;
    camera.right = halfHeight * aspect;
    camera.top = halfHeight;
    camera.bottom = -halfHeight;
    camera.updateProjectionMatrix();
    renderer.setSize(Math.round(clientWidth * scale), Math.round(clientHeight * scale), false);
    requestDraw();
  }

  function pick(event: PointerEvent) {
    const rect = canvas.getBoundingClientRect();
    pointer.set((event.clientX - rect.left) / rect.width * 2 - 1, 1 - (event.clientY - rect.top) / rect.height * 2);
    raycaster.setFromCamera(pointer, camera);
    const hit = raycaster.intersectObjects(layers, true)[0];
    return hit ? layers.findIndex(layer => layer === hit.object.parent) : -1;
  }

  function pointerDown(event: PointerEvent) {
    if (drag || !event.isPrimary || event.button !== 0) return;
    drag = { id: event.pointerId, start: event.clientX, last: event.clientX, time: event.timeStamp, speed: 0, moved: false };
    canvas.setPointerCapture(event.pointerId);
  }

  function pointerMove(event: PointerEvent) {
    if (event.pointerId === drag?.id) {
      if (!drag.moved && Math.abs(event.clientX - drag.start) < 5) return;
      const delta = event.clientX - drag.last;
      drag.speed = delta / Math.max(8, event.timeStamp - drag.time);
      drag.last = event.clientX;
      drag.time = event.timeStamp;
      drag.moved = true;
      hovered = -1;
      inclination = 0;
      targetAngle += delta * 0.013;
    } else if (event.pointerType === 'mouse') {
      hovered = pick(event);
      inclination = (0.5 - (event.clientX - canvas.getBoundingClientRect().left) / canvas.clientWidth) * 0.22;
    }
    requestDraw();
  }

  function pointerUp(event: PointerEvent) {
    if (event.pointerId !== drag?.id) return;
    if (drag.moved) {
      if (event.timeStamp - drag.time < 100) {
        targetAngle += Math.max(-1.15, Math.min(1.15, drag.speed * 0.63));
      }
    } else {
      const layer = pick(event);
      if (layer >= 0) onSelect(layer);
    }
    drag = null;
    requestDraw();
  }

  function pointerCancel(event: PointerEvent) {
    if (event.pointerId === drag?.id) drag = null;
  }

  function pointerLeave() {
    hovered = -1;
    inclination = 0;
    requestDraw();
  }

  const options = { signal: resources.signal };
  canvas.addEventListener('pointerdown', pointerDown, options);
  canvas.addEventListener('pointermove', pointerMove, options);
  canvas.addEventListener('pointerup', pointerUp, options);
  canvas.addEventListener('pointercancel', pointerCancel, options);
  canvas.addEventListener('lostpointercapture', pointerCancel, options);
  canvas.addEventListener('pointerleave', pointerLeave, options);
  const observer = new ResizeObserver(resize);
  observer.observe(canvas);
  resize();

  return {
    setLayer(layer: number | null) {
      if (layer !== null && layer !== selected) {
        targetAngle += layer === 1 ? -0.46 : 0.23;
      }
      selected = layer;
      requestDraw();
    },
    rotate(deltaRadians: number) {
      targetAngle += deltaRadians;
      inclination = 0;
      requestDraw();
    },
    reset() {
      const base = -0.22;
      const turn = 2 * Math.PI;
      targetAngle = base + Math.round((stack.rotation.y - base) / turn) * turn;
      inclination = 0;
      selected = null;
      requestDraw();
    },
    dispose() {
      observer.disconnect();
      resources.abort();
      cancelAnimationFrame(frame);
      geometries.forEach(geometry => geometry.dispose());
      materials.forEach(material => material.dispose());
      renderer.dispose();
    },
  };
}
