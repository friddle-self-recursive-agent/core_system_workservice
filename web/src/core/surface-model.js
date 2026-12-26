/* surface-model.js —— 轻量 3D 模型解析与软件渲染（OBJ / ASCII+binary STL / GLB / 内嵌 GLTF）。
 *
 * 纯解析函数（parseModel）零 DOM 可在 node 直测；mountModelViewer 用 Canvas 2D 做
 * 旋转/缩放/平面着色预览，不依赖外部 3D 引擎。未知格式/解析失败抛错，由界面页诚实提示。 */

function decodeBase64(text) {
  const clean = String(text || '').replace(/\s+/g, '');
  if (typeof atob === 'function') {
    const bin = atob(clean);
    const out = new Uint8Array(bin.length);
    for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
    return out;
  }
  return new Uint8Array(Buffer.from(clean, 'base64'));
}

function dataURIBytes(uri) {
  const m = /^data:[^,]*;base64,(.*)$/.exec(String(uri || ''));
  if (!m) throw new Error('仅支持内嵌 base64 数据缓冲');
  return decodeBase64(m[1]);
}

export function parseOBJ(text) {
  const positions = [];
  const indices = [];
  const lines = String(text || '').split(/\r?\n/);
  for (const line of lines) {
    const s = line.trim();
    if (!s || s.startsWith('#')) continue;
    if (s.startsWith('v ')) {
      const p = s.slice(2).trim().split(/\s+/).map(Number);
      if (p.length >= 3 && p.slice(0, 3).every(Number.isFinite)) positions.push(p[0], p[1], p[2]);
      continue;
    }
    if (s.startsWith('f ')) {
      const tokens = s.slice(2).trim().split(/\s+/);
      const ids = [];
      for (const tok of tokens) {
        const raw = parseInt(tok.split('/')[0], 10);
        if (!Number.isFinite(raw) || raw === 0) continue;
        const count = positions.length / 3;
        ids.push(raw > 0 ? raw - 1 : count + raw);
      }
      for (let i = 1; i + 1 < ids.length; i++) indices.push(ids[0], ids[i], ids[i + 1]);
    }
  }
  if (!positions.length || !indices.length) throw new Error('OBJ 中没有可显示的三角面');
  return { positions, indices };
}

export function parseSTL(bytes) {
  const len = bytes.length;
  if (len >= 84) {
    const dv = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
    const count = dv.getUint32(80, true);
    if (count > 0 && 84 + count * 50 === len) {
      const positions = new Float32Array(count * 9);
      const indices = new Uint32Array(count * 3);
      let off = 84;
      for (let i = 0; i < count; i++, off += 50) {
        for (let v = 0; v < 3; v++) {
          const base = off + 12 + v * 12;
          positions[i * 9 + v * 3] = dv.getFloat32(base, true);
          positions[i * 9 + v * 3 + 1] = dv.getFloat32(base + 4, true);
          positions[i * 9 + v * 3 + 2] = dv.getFloat32(base + 8, true);
        }
        indices[i * 3] = i * 3;
        indices[i * 3 + 1] = i * 3 + 1;
        indices[i * 3 + 2] = i * 3 + 2;
      }
      return { positions: Array.from(positions), indices: Array.from(indices) };
    }
  }
  const text = new TextDecoder().decode(bytes);
  const re = /vertex\s+([-+0-9.eE]+)\s+([-+0-9.eE]+)\s+([-+0-9.eE]+)/g;
  const positions = [];
  let m;
  while ((m = re.exec(text))) {
    positions.push(Number(m[1]), Number(m[2]), Number(m[3]));
  }
  if (!positions.length || positions.length % 9 !== 0) throw new Error('STL 中没有可显示的三角面');
  const indices = Array.from({ length: positions.length / 3 }, (_, i) => i);
  return { positions, indices };
}

function composeTransform(node) {
  // Column-major 4x4; supports matrix or translation/rotation/scale.
  if (Array.isArray(node?.matrix) && node.matrix.length === 16) return node.matrix.slice();
  const t = Array.isArray(node?.translation) ? node.translation : [0, 0, 0];
  const q = Array.isArray(node?.rotation) ? node.rotation : [0, 0, 0, 1];
  const s = Array.isArray(node?.scale) ? node.scale : [1, 1, 1];
  const [x, y, z, w] = q;
  const x2 = x + x, y2 = y + y, z2 = z + z;
  const xx = x * x2, xy = x * y2, xz = x * z2;
  const yy = y * y2, yz = y * z2, zz = z * z2;
  const wx = w * x2, wy = w * y2, wz = w * z2;
  return [
    (1 - (yy + zz)) * s[0], (xy + wz) * s[0], (xz - wy) * s[0], 0,
    (xy - wz) * s[1], (1 - (xx + zz)) * s[1], (yz + wx) * s[1], 0,
    (xz + wy) * s[2], (yz - wx) * s[2], (1 - (xx + yy)) * s[2], 0,
    t[0], t[1], t[2], 1,
  ];
}

function mulMat(a, b) {
  const out = new Array(16).fill(0);
  for (let c = 0; c < 4; c++) {
    for (let r = 0; r < 4; r++) {
      let sum = 0;
      for (let k = 0; k < 4; k++) sum += a[k * 4 + r] * b[c * 4 + k];
      out[c * 4 + r] = sum;
    }
  }
  return out;
}

function transformPoint(m, x, y, z) {
  const w = m[3] * x + m[7] * y + m[11] * z + m[15] || 1;
  return [
    (m[0] * x + m[4] * y + m[8] * z + m[12]) / w,
    (m[1] * x + m[5] * y + m[9] * z + m[13]) / w,
    (m[2] * x + m[6] * y + m[10] * z + m[14]) / w,
  ];
}

function readAccessor(gltf, buffers, index) {
  const acc = gltf.accessors?.[index];
  if (!acc) throw new Error('glTF accessor 缺席');
  const size = { SCALAR: 1, VEC2: 2, VEC3: 3, VEC4: 4 }[acc.type] || 1;
  const comps = { 5120: 1, 5121: 1, 5122: 2, 5123: 2, 5125: 4, 5126: 4 };
  const compSize = comps[acc.componentType];
  if (!compSize) throw new Error('不支持的 accessor componentType');
  const view = gltf.bufferViews?.[acc.bufferView];
  if (!view) throw new Error('glTF bufferView 缺席');
  const buf = buffers[view.buffer || 0];
  if (!buf) throw new Error('glTF buffer 缺席');
  const stride = view.byteStride || size * compSize;
  const base = (view.byteOffset || 0) + (acc.byteOffset || 0);
  const dv = new DataView(buf.buffer, buf.byteOffset, buf.byteLength);
  const count = acc.count || 0;
  const out = [];
  for (let i = 0; i < count; i++) {
    const off = base + i * stride;
    for (let c = 0; c < size; c++) {
      const p = off + c * compSize;
      if (p + compSize > dv.byteLength) throw new Error('glTF accessor 越界');
      switch (acc.componentType) {
        case 5126: out.push(dv.getFloat32(p, true)); break;
        case 5125: out.push(dv.getUint32(p, true)); break;
        case 5123: out.push(dv.getUint16(p, true)); break;
        case 5122: out.push(dv.getInt16(p, true)); break;
        case 5121: out.push(dv.getUint8(p)); break;
        case 5120: out.push(dv.getInt8(p)); break;
      }
    }
  }
  return out;
}

export function parseGLTF(gltf, binChunk) {
  if (!gltf || typeof gltf !== 'object') throw new Error('glTF JSON 非法');
  const buffers = (gltf.buffers || []).map((b, i) => {
    if (b.uri) return dataURIBytes(b.uri);
    if (i === 0 && binChunk) return binChunk;
    return new Uint8Array(0);
  });
  const positions = [];
  const indices = [];
  const visit = (nodeIndex, parent) => {
    const node = gltf.nodes?.[nodeIndex];
    if (!node) return;
    const world = mulMat(parent, composeTransform(node));
    if (node.mesh != null) {
      const mesh = gltf.meshes?.[node.mesh];
      for (const prim of mesh?.primitives || []) {
        const posIndex = prim.attributes?.POSITION;
        if (posIndex == null) continue;
        const raw = readAccessor(gltf, buffers, posIndex);
        const vertCount = raw.length / 3;
        const baseVertex = positions.length / 3;
        for (let i = 0; i < vertCount; i++) {
          const p = transformPoint(world, raw[i * 3], raw[i * 3 + 1], raw[i * 3 + 2]);
          positions.push(p[0], p[1], p[2]);
        }
        if (prim.indices != null) {
          const idx = readAccessor(gltf, buffers, prim.indices);
          for (const i of idx) indices.push(baseVertex + i);
        } else {
          for (let i = 0; i < vertCount; i++) indices.push(baseVertex + i);
        }
      }
    }
    for (const child of node.children || []) visit(child, world);
  };
  const scene = gltf.scenes?.[gltf.scene ?? 0];
  const roots = scene?.nodes || (gltf.nodes ? gltf.nodes.map((_, i) => i) : []);
  const ident = [1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1];
  for (const r of roots) visit(r, ident);
  if (!positions.length || !indices.length) throw new Error('glTF 中没有可显示的三角面');
  return { positions, indices };
}

export function parseGLB(bytes) {
  const dv = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
  if (bytes.length < 20 || dv.getUint32(0, true) !== 0x46546c67) throw new Error('不是有效的 GLB 文件');
  let off = 12;
  let json = null;
  let bin = null;
  while (off + 8 <= bytes.length) {
    const len = dv.getUint32(off, true);
    const type = dv.getUint32(off + 4, true);
    off += 8;
    if (off + len > bytes.length) throw new Error('GLB chunk 越界');
    const chunk = bytes.slice(off, off + len);
    if (type === 0x4e4f534a) json = JSON.parse(new TextDecoder().decode(chunk));
    else if (type === 0x004e4942) bin = chunk;
    off += len;
  }
  if (!json) throw new Error('GLB 缺少 JSON chunk');
  return parseGLTF(json, bin);
}

/** parseModel 按扩展名/格式解析模型。 */
export function parseModel(format, input) {
  const bytes = input instanceof Uint8Array ? input : new Uint8Array(input);
  const fmt = String(format || '').toLowerCase().replace(/^\./, '');
  switch (fmt) {
    case 'obj': return parseOBJ(new TextDecoder().decode(bytes));
    case 'stl': return parseSTL(bytes);
    case 'glb': return parseGLB(bytes);
    case 'gltf': return parseGLTF(JSON.parse(new TextDecoder().decode(bytes)), null);
    default: throw new Error('不支持的 3D 格式：' + fmt);
  }
}

/** modelStats 轻量统计（测试/空态提示用）。 */
export function modelStats(model) {
  const positions = model?.positions || [];
  const indices = model?.indices || [];
  let minX = Infinity, minY = Infinity, minZ = Infinity;
  let maxX = -Infinity, maxY = -Infinity, maxZ = -Infinity;
  for (let i = 0; i + 2 < positions.length; i += 3) {
    const x = positions[i], y = positions[i + 1], z = positions[i + 2];
    if (x < minX) minX = x; if (x > maxX) maxX = x;
    if (y < minY) minY = y; if (y > maxY) maxY = y;
    if (z < minZ) minZ = z; if (z > maxZ) maxZ = z;
  }
  return { triangles: Math.floor(indices.length / 3), vertices: Math.floor(positions.length / 3),
    bounds: positions.length ? { min: [minX, minY, minZ], max: [maxX, maxY, maxZ] } : null };
}

/** mountModelViewer 用 Canvas 2D 绘制可拖拽旋转/滚轮缩放的着色模型。 */
export function mountModelViewer(canvas, model) {
  const stats = modelStats(model);
  const b = stats.bounds;
  const cx = (b.min[0] + b.max[0]) / 2, cy = (b.min[1] + b.max[1]) / 2, cz = (b.min[2] + b.max[2]) / 2;
  const extent = Math.max(b.max[0] - b.min[0], b.max[1] - b.min[1], b.max[2] - b.min[2], 1e-6);
  const pos = model.positions, idx = model.indices;
  let rotX = -0.45, rotY = 0.65, zoom = 1;
  let dragging = false, lastX = 0, lastY = 0;
  const light = [0.35, 0.55, 0.75];
  const ll = Math.hypot(...light);
  const ln = light.map(v => v / ll);

  const draw = () => {
    const dpr = globalThis.devicePixelRatio || 1;
    const rect = canvas.getBoundingClientRect();
    const w = Math.max(320, Math.floor(rect.width || 640));
    const h = Math.max(240, Math.floor(rect.height || 420));
    if (canvas.width !== Math.floor(w * dpr) || canvas.height !== Math.floor(h * dpr)) {
      canvas.width = Math.floor(w * dpr);
      canvas.height = Math.floor(h * dpr);
    }
    const ctx = canvas.getContext('2d');
    if (!ctx) return;
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    ctx.clearRect(0, 0, w, h);
    ctx.fillStyle = '#10161f';
    ctx.fillRect(0, 0, w, h);
    const cosY = Math.cos(rotY), sinY = Math.sin(rotY);
    const cosX = Math.cos(rotX), sinX = Math.sin(rotX);
    const scale = (Math.min(w, h) * 0.72 * zoom) / extent;
    const rotate = (x, y, z) => {
      const x1 = x * cosY + z * sinY;
      const z1 = -x * sinY + z * cosY;
      const y2 = y * cosX - z1 * sinX;
      const z2 = y * sinX + z1 * cosX;
      return [x1, y2, z2];
    };
    const pts = new Array(pos.length / 3);
    for (let i = 0; i < pos.length; i += 3) {
      const r = rotate(pos[i] - cx, pos[i + 1] - cy, pos[i + 2] - cz);
      const factor = 1 / (1 + r[2] / extent * 0.35);
      pts[i / 3] = [w / 2 + r[0] * scale * factor, h / 2 - r[1] * scale * factor, r[2]];
    }
    const tris = [];
    for (let i = 0; i + 2 < idx.length; i += 3) {
      const a = pts[idx[i]], b2 = pts[idx[i + 1]], c = pts[idx[i + 2]];
      if (!a || !b2 || !c) continue;
      tris.push({ a, b: b2, c, z: (a[2] + b2[2] + c[2]) / 3, idx: i });
    }
    tris.sort((p, q) => p.z - q.z);
    const step = Math.max(1, Math.ceil(tris.length / 120000));
    for (let t = 0; t < tris.length; t += step) {
      const tri = tris[t];
      const ia = idx[tri.idx], ib = idx[tri.idx + 1], ic = idx[tri.idx + 2];
      const p0 = rotate(pos[ia * 3] - cx, pos[ia * 3 + 1] - cy, pos[ia * 3 + 2] - cz);
      const p1 = rotate(pos[ib * 3] - cx, pos[ib * 3 + 1] - cy, pos[ib * 3 + 2] - cz);
      const p2 = rotate(pos[ic * 3] - cx, pos[ic * 3 + 1] - cy, pos[ic * 3 + 2] - cz);
      const ux = p1[0] - p0[0], uy = p1[1] - p0[1], uz = p1[2] - p0[2];
      const vx = p2[0] - p0[0], vy = p2[1] - p0[1], vz = p2[2] - p0[2];
      const nx = uy * vz - uz * vy, ny = uz * vx - ux * vz, nz = ux * vy - uy * vx;
      const nl = Math.hypot(nx, ny, nz) || 1;
      const shade = Math.max(0.12, Math.min(1, Math.abs((nx * ln[0] + ny * ln[1] + nz * ln[2]) / nl) * 0.85 + 0.15));
      const cval = Math.round(70 + shade * 165);
      ctx.fillStyle = 'rgb(' + Math.round(cval * 0.62) + ',' + Math.round(cval * 0.82) + ',' + cval + ')';
      ctx.beginPath();
      ctx.moveTo(tri.a[0], tri.a[1]);
      ctx.lineTo(tri.b[0], tri.b[1]);
      ctx.lineTo(tri.c[0], tri.c[1]);
      ctx.closePath();
      ctx.fill();
    }
    ctx.fillStyle = 'rgba(255,255,255,.75)';
    ctx.font = '12px system-ui,sans-serif';
    ctx.fillText(stats.triangles + ' triangles · drag rotate · wheel zoom', 10, h - 10);
  };
  canvas.addEventListener('pointerdown', (e) => {
    dragging = true; lastX = e.clientX; lastY = e.clientY;
    canvas.setPointerCapture?.(e.pointerId);
  });
  canvas.addEventListener('pointermove', (e) => {
    if (!dragging) return;
    rotY += (e.clientX - lastX) * 0.01;
    rotX += (e.clientY - lastY) * 0.01;
    rotX = Math.max(-1.5, Math.min(1.5, rotX));
    lastX = e.clientX; lastY = e.clientY;
    draw();
  });
  canvas.addEventListener('pointerup', (e) => {
    dragging = false;
    canvas.releasePointerCapture?.(e.pointerId);
  });
  canvas.addEventListener('wheel', (e) => {
    e.preventDefault();
    zoom = Math.max(0.25, Math.min(4, zoom * (e.deltaY > 0 ? 0.9 : 1.1)));
    draw();
  }, { passive: false });
  canvas.addEventListener('dblclick', () => { rotX = -0.45; rotY = 0.65; zoom = 1; draw(); });
  draw();
  return { draw, stats };
}
