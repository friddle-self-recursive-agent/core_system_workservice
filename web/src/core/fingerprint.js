/* fingerprint.js —— 内容指纹（#380 同内容提案去重的跨端单点）：
 * proposalFingerprintOf(kind, scope, name, body) = sha256(kind + "/" + scope + "/" + name +
 * "\n" + body) 前 16 hex——与后端 approvaldiff.Fingerprint（internal/approvaldiff/dedup380.go）
 * 同算法同词形，「badge 同类 N 条」的合并域与后端减产判据同一把尺（不发明第二套哈希）。
 *
 * 纯 JS sha256（同步——审批屏渲染路径无 await）：审批中心是纯函数渲染域，WebCrypto 的
 * subtle.digest 是异步且 Node 直测环境无 window——不用。实现按 FIPS 180-4 标准流程，
 * UTF-8 编码后 64 字节块压缩；仅用于本系统的同类判定与留痕（非安全用途，无侧信道要求）。
 * 测试锚：web/test/issue380-dedup.test.mjs 与 Go 侧向量互证（same-input → same-fp）。 */

/* ── sha256（FIPS 180-4；UTF-8 输入；hex 输出）── */
const K = [
  0x428a2f98, 0x71374491, 0xb5c0fbcf, 0xe9b5dba5, 0x3956c25b, 0x59f111f1, 0x923f82a4, 0xab1c5ed5,
  0xd807aa98, 0x12835b01, 0x243185be, 0x550c7dc3, 0x72be5d74, 0x80deb1fe, 0x9bdc06a7, 0xc19bf174,
  0xe49b69c1, 0xefbe4786, 0x0fc19dc6, 0x240ca1cc, 0x2de92c6f, 0x4a7484aa, 0x5cb0a9dc, 0x76f988da,
  0x983e5152, 0xa831c66d, 0xb00327c8, 0xbf597fc7, 0xc6e00bf3, 0xd5a79147, 0x06ca6351, 0x14292967,
  0x27b70a85, 0x2e1b2138, 0x4d2c6dfc, 0x53380d13, 0x650a7354, 0x766a0abb, 0x81c2c92e, 0x92722c85,
  0xa2bfe8a1, 0xa81a664b, 0xc24b8b70, 0xc76c51a3, 0xd192e819, 0xd6990624, 0xf40e3585, 0x106aa070,
  0x19a4c116, 0x1e376c08, 0x2748774c, 0x34b0bcb5, 0x391c0cb3, 0x4ed8aa4a, 0x5b9cca4f, 0x682e6ff3,
  0x748f82ee, 0x78a5636f, 0x84c87814, 0x8cc70208, 0x90befffa, 0xa4506ceb, 0xbef9a3f7, 0xc67178f2,
];

function utf8Bytes(str) {
  // TextEncoder 浏览器/Node 全可用；缺席（极端老环境）= 手写 UTF-8 编码兜底。
  if (typeof TextEncoder !== 'undefined') return new TextEncoder().encode(String(str));
  const s = unescape(encodeURIComponent(String(str)));
  const out = new Uint8Array(s.length);
  for (let i = 0; i < s.length; i++) out[i] = s.charCodeAt(i) & 0xff;
  return out;
}

function rotr(x, n) { return (x >>> n) | (x << (32 - n)); }

/** sha256Hex(message) → 64 位小写 hex（utf8 输入）。 */
export function sha256Hex(message) {
  const msg = utf8Bytes(message);
  const bitLen = msg.length * 8;
  // padding: 0x80 + zeros + 8-byte big-endian bit length（总长 ≡ 0 mod 64）
  const withPad = ((msg.length + 8) >> 6) + 1;
  const words = new Uint32Array(withPad * 16);
  for (let i = 0; i < msg.length; i++) words[i >> 2] |= msg[i] << ((3 - (i & 3)) * 8);
  words[msg.length >> 2] |= 0x80 << ((3 - (msg.length & 3)) * 8);
  words[words.length - 1] = bitLen >>> 0;
  words[words.length - 2] = Math.floor(bitLen / 0x100000000); // 高 32 位（>512MB 才非零）
  let h0 = 0x6a09e667, h1 = 0xbb67ae85, h2 = 0x3c6ef372, h3 = 0xa54ff53a;
  let h4 = 0x510e527f, h5 = 0x9b05688c, h6 = 0x1f83d9ab, h7 = 0x5be0cd19;
  const w = new Uint32Array(64);
  for (let block = 0; block < words.length; block += 16) {
    for (let t = 0; t < 16; t++) w[t] = words[block + t];
    for (let t = 16; t < 64; t++) {
      const s0 = rotr(w[t - 15], 7) ^ rotr(w[t - 15], 18) ^ (w[t - 15] >>> 3);
      const s1 = rotr(w[t - 2], 17) ^ rotr(w[t - 2], 19) ^ (w[t - 2] >>> 10);
      w[t] = (w[t - 16] + s0 + w[t - 7] + s1) >>> 0;
    }
    let a = h0, b = h1, c = h2, d = h3, e = h4, f = h5, g = h6, h = h7;
    for (let t = 0; t < 64; t++) {
      const S1 = rotr(e, 6) ^ rotr(e, 11) ^ rotr(e, 25);
      const ch = (e & f) ^ (~e & g);
      const t1 = (h + S1 + ch + K[t] + w[t]) >>> 0;
      const S0 = rotr(a, 2) ^ rotr(a, 13) ^ rotr(a, 22);
      const maj = (a & b) ^ (a & c) ^ (b & c);
      const t2 = (S0 + maj) >>> 0;
      h = g; g = f; f = e; e = (d + t1) >>> 0;
      d = c; c = b; b = a; a = (t1 + t2) >>> 0;
    }
    h0 = (h0 + a) >>> 0; h1 = (h1 + b) >>> 0; h2 = (h2 + c) >>> 0; h3 = (h3 + d) >>> 0;
    h4 = (h4 + e) >>> 0; h5 = (h5 + f) >>> 0; h6 = (h6 + g) >>> 0; h7 = (h7 + h) >>> 0;
  }
  return [h0, h1, h2, h3, h4, h5, h6, h7].map((x) => ('00000000' + x.toString(16)).slice(-8)).join('');
}

/** proposalFingerprintOf 目标文档对象键 + 提案正文 → 内容指纹（16 hex；后端同词形）。
 * 输入空白按空串参与——零值指纹是合法指纹（与 Go 侧 Fingerprint 同纪律）。 */
export function proposalFingerprintOf(kind, scope, name, body) {
  const s = (v) => String(v == null ? '' : v).trim();
  return sha256Hex(s(kind) + '/' + s(scope) + '/' + s(name) + '\n' + s(body)).slice(0, 16);
}
