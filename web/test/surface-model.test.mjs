import assert from 'node:assert/strict';
import test from 'node:test';
import { parseModel, parseOBJ, parseSTL, parseGLB, modelStats } from '../src/core/surface-model.js';
import { parseScreenFrame } from '../src/core/surface-view.js';

test('OBJ parses vertices and triangle faces', () => {
  const model = parseOBJ('v 0 0 0\nv 1 0 0\nv 0 1 0\nvt 0 0\nf 1/1 2/1 3/1\n');
  assert.equal(model.positions.length, 9);
  assert.deepEqual(model.indices, [0, 1, 2]);
  assert.equal(modelStats(model).triangles, 1);
});

test('ASCII and binary STL parse triangles', () => {
  const ascii = 'solid t\nfacet normal 0 0 1\nouter loop\nvertex 0 0 0\nvertex 1 0 0\nvertex 0 1 0\nendloop\nendfacet\nendsolid\n';
  const a = parseSTL(new TextEncoder().encode(ascii));
  assert.equal(a.positions.length, 9);
  assert.deepEqual(a.indices, [0, 1, 2]);
  const buf = new ArrayBuffer(84 + 50);
  const dv = new DataView(buf);
  dv.setUint32(80, 1, true);
  const vals = [0, 0, 1, 0, 0, 0, 1, 0, 0, 0, 1, 0];
  vals.forEach((v, i) => dv.setFloat32(84 + i * 4, v, true));
  const b = parseSTL(new Uint8Array(buf));
  assert.equal(b.positions.length, 9);
  assert.equal(b.positions[3], 1);
});

test('GLB parses embedded POSITION and indices accessors', () => {
  const json = {
    asset: { version: '2.0' },
    scenes: [{ nodes: [0] }],
    nodes: [{ mesh: 0, translation: [1, 0, 0] }],
    meshes: [{ primitives: [{ attributes: { POSITION: 0 }, indices: 1 }] }],
    buffers: [{ byteLength: 48 }],
    bufferViews: [
      { buffer: 0, byteOffset: 0, byteLength: 36 },
      { buffer: 0, byteOffset: 36, byteLength: 6 },
    ],
    accessors: [
      { bufferView: 0, componentType: 5126, count: 3, type: 'VEC3' },
      { bufferView: 1, componentType: 5123, count: 3, type: 'SCALAR' },
    ],
  };
  const bin = new ArrayBuffer(48);
  const dv = new DataView(bin);
  [0, 0, 0, 1, 0, 0, 0, 1, 0].forEach((v, i) => dv.setFloat32(i * 4, v, true));
  [0, 1, 2].forEach((v, i) => dv.setUint16(36 + i * 2, v, true));
  const jsonBytes = new TextEncoder().encode(JSON.stringify(json));
  const padJson = (4 - (jsonBytes.length % 4)) % 4;
  const total = 12 + 8 + jsonBytes.length + padJson + 8 + 48;
  const glb = new Uint8Array(total);
  const gdv = new DataView(glb.buffer);
  gdv.setUint32(0, 0x46546c67, true);
  gdv.setUint32(4, 2, true);
  gdv.setUint32(8, total, true);
  gdv.setUint32(12, jsonBytes.length + padJson, true);
  gdv.setUint32(16, 0x4e4f534a, true);
  glb.set(jsonBytes, 20);
  for (let i = 0; i < padJson; i++) glb[20 + jsonBytes.length + i] = 0x20;
  const binOff = 20 + jsonBytes.length + padJson;
  gdv.setUint32(binOff, 48, true);
  gdv.setUint32(binOff + 4, 0x004e4942, true);
  glb.set(new Uint8Array(bin), binOff + 8);
  const model = parseGLB(glb);
  assert.equal(model.positions.length, 9);
  assert.deepEqual(model.indices, [0, 1, 2]);
  assert.equal(model.positions[0], 1, 'node translation applied');
  assert.equal(modelStats(model).triangles, 1);
  assert.equal(parseModel('obj', new TextEncoder().encode('v 0 0 0\nv 1 0 0\nv 0 1 0\nf 1 2 3\n')).indices.length, 3);
});

test('screen frame envelope parses codec and dimensions', () => {
  const raw = new Uint8Array(9 + 4);
  raw[0] = 1;
  const dv = new DataView(raw.buffer);
  dv.setUint32(1, 640, false);
  dv.setUint32(5, 360, false);
  raw.set([1, 2, 3, 4], 9);
  const frame = parseScreenFrame(raw);
  assert.equal(frame.mime, 'image/png');
  assert.equal(frame.width, 640);
  assert.equal(frame.height, 360);
  assert.deepEqual(Array.from(frame.bytes), [1, 2, 3, 4]);
  assert.equal(parseScreenFrame(new Uint8Array([9, 0, 0])), null);
});
