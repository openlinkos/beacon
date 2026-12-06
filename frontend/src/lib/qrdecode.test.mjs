// Tests of the QR code reader: codes made by the console's own encoder (qr.ts), by an encoder of the
// tests' own below (every level, version, mask and segment mode, with codewords spoilt on purpose), and
// by an independent one (testdata/qr-boombuler.json, written by github.com/boombuler/barcode), drawn as
// pictures at several scales, turned, mirrored, inverted, blurred and set in a noisy page.
//
// Run with: node --experimental-strip-types --test src/lib/qrdecode.test.mjs (pnpm check does).

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'
import { decodeQR } from './qrdecode.ts'
import { encode } from './qr.ts'

// ---- an encoder for the tests: any level, version, mask and segments

const ECC = [
  [-1, 7, 10, 15, 20, 26, 18, 20, 24, 30, 18, 20, 24, 26, 30, 22, 24, 28, 30, 28, 28, 28, 28, 30, 30, 26, 28, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30],
  [-1, 10, 16, 26, 18, 24, 16, 18, 22, 22, 26, 30, 22, 22, 24, 24, 28, 28, 26, 26, 26, 26, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28],
  [-1, 13, 22, 18, 26, 18, 24, 18, 22, 20, 24, 28, 26, 24, 20, 30, 24, 28, 28, 26, 30, 28, 30, 30, 30, 30, 28, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30],
  [-1, 17, 28, 22, 16, 22, 28, 26, 26, 24, 28, 24, 28, 22, 24, 24, 30, 28, 28, 26, 28, 30, 24, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30],
]
const BLOCKS = [
  [-1, 1, 1, 1, 1, 1, 2, 2, 2, 2, 4, 4, 4, 4, 4, 6, 6, 6, 6, 7, 8, 8, 9, 9, 10, 12, 12, 12, 13, 14, 15, 16, 17, 18, 19, 19, 20, 21, 22, 24, 25],
  [-1, 1, 1, 1, 2, 2, 4, 4, 4, 5, 5, 5, 8, 9, 9, 10, 10, 11, 13, 14, 16, 17, 17, 18, 20, 21, 23, 25, 26, 28, 29, 31, 33, 35, 37, 38, 40, 43, 45, 47, 49],
  [-1, 1, 1, 2, 2, 4, 4, 6, 6, 8, 8, 8, 10, 12, 16, 12, 17, 16, 18, 21, 20, 23, 23, 25, 27, 29, 34, 34, 35, 38, 40, 43, 45, 48, 51, 53, 56, 59, 62, 65, 68],
  [-1, 1, 1, 2, 4, 4, 4, 5, 6, 8, 8, 11, 11, 16, 16, 18, 16, 19, 21, 25, 25, 25, 34, 30, 32, 35, 37, 40, 42, 45, 48, 51, 54, 57, 60, 63, 66, 70, 74, 77, 81],
]
const LEVEL = { L: 0, M: 1, Q: 2, H: 3 }
const FORMAT_BITS = { L: 1, M: 0, Q: 3, H: 2 }
const ALNUM = '0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ $%*+-./:'

function random(seed) {
  let s = seed >>> 0
  return () => {
    s = (s + 0x6d2b79f5) >>> 0
    let t = s
    t = Math.imul(t ^ (t >>> 15), t | 1)
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61)
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296
  }
}

function rawCodewords(ver) {
  let n = (16 * ver + 128) * ver + 64
  if (ver >= 2) {
    const align = Math.floor(ver / 7) + 2
    n -= (25 * align - 10) * align - 55
    if (ver >= 7) n -= 36
  }
  return Math.floor(n / 8)
}

function gfMul(x, y) {
  let z = 0
  for (let i = 7; i >= 0; i--) {
    z = (z << 1) ^ ((z >>> 7) * 0x11d)
    z ^= ((y >>> i) & 1) * x
  }
  return z
}

function rsRemainder(data, degree) {
  const div = new Array(degree).fill(0)
  div[degree - 1] = 1
  let root = 1
  for (let i = 0; i < degree; i++) {
    for (let j = 0; j < degree; j++) {
      div[j] = gfMul(div[j], root)
      if (j + 1 < degree) div[j] ^= div[j + 1]
    }
    root = gfMul(root, 2)
  }
  const out = new Array(degree).fill(0)
  for (const b of data) {
    const f = b ^ out.shift()
    out.push(0)
    div.forEach((d, i) => { out[i] ^= gfMul(d, f) })
  }
  return out
}

function segmentBits(seg, ver) {
  const cls = ver < 10 ? 0 : ver < 27 ? 1 : 2
  const bits = []
  const put = (v, n) => { for (let i = n - 1; i >= 0; i--) bits.push((v >>> i) & 1) }
  if (seg.mode === 'numeric') {
    put(1, 4)
    put(seg.text.length, [10, 12, 14][cls])
    for (let i = 0; i < seg.text.length; i += 3) {
      const g = seg.text.slice(i, i + 3)
      put(Number(g), [0, 4, 7, 10][g.length])
    }
  } else if (seg.mode === 'alnum') {
    put(2, 4)
    put(seg.text.length, [9, 11, 13][cls])
    for (let i = 0; i < seg.text.length; i += 2) {
      const a = ALNUM.indexOf(seg.text[i])
      if (i + 1 < seg.text.length) put(a * 45 + ALNUM.indexOf(seg.text[i + 1]), 11)
      else put(a, 6)
    }
  } else if (seg.mode === 'eci') {
    put(7, 4)
    put(seg.value, 8)
  } else {
    const bytes = seg.bytes ?? new TextEncoder().encode(seg.text)
    put(4, 4)
    put(bytes.length, [8, 16, 16][cls])
    for (const b of bytes) put(b, 8)
  }
  return bits
}

function alignmentPositions(ver, size) {
  if (ver === 1) return []
  const n = Math.floor(ver / 7) + 2
  const step = ver === 32 ? 26 : Math.ceil((ver * 4 + 4) / (n * 2 - 2)) * 2
  const out = [6]
  for (let pos = size - 7; out.length < n; pos -= step) out.splice(1, 0, pos)
  return out
}

const MASKS = [
  (x, y) => (x + y) % 2 === 0,
  (_x, y) => y % 2 === 0,
  x => x % 3 === 0,
  (x, y) => (x + y) % 3 === 0,
  (x, y) => (Math.floor(x / 3) + Math.floor(y / 2)) % 2 === 0,
  (x, y) => ((x * y) % 2) + ((x * y) % 3) === 0,
  (x, y) => (((x * y) % 2) + ((x * y) % 3)) % 2 === 0,
  (x, y) => (((x + y) % 2) + ((x * y) % 3)) % 2 === 0,
]

// qr makes the modules of segments (or a text, in byte mode) at a level, in the smallest version that
// holds them or the one given, with a mask; spoil changes that many codewords of every block.
function qr(segments, { level = 'M', version, mask = 3, spoil = 0, seed = 7 } = {}) {
  if (typeof segments === 'string') segments = [{ mode: 'byte', text: segments }]
  const lv = LEVEL[level]
  const dataLen = ver => rawCodewords(ver) - ECC[lv][ver] * BLOCKS[lv][ver]
  let ver = version ?? 1
  while (segments.flatMap(s => segmentBits(s, ver)).length > dataLen(ver) * 8) {
    if (version) throw new Error('too long for the version')
    ver++
  }
  const size = ver * 4 + 17
  const bits = segments.flatMap(s => segmentBits(s, ver))
  const capacity = dataLen(ver) * 8
  bits.push(...new Array(Math.min(4, capacity - bits.length)).fill(0))
  bits.push(...new Array((8 - (bits.length % 8)) % 8).fill(0))
  const data = []
  for (let i = 0; i < bits.length; i += 8) data.push(bits.slice(i, i + 8).reduce((a, b) => (a << 1) | b, 0))
  for (let pad = 0xec; data.length < capacity / 8; pad ^= 0xec ^ 0x11) data.push(pad)

  const blocks = BLOCKS[lv][ver], eccLen = ECC[lv][ver], raw = rawCodewords(ver)
  const shortBlocks = blocks - (raw % blocks), shortLen = Math.floor(raw / blocks)
  const parts = []
  for (let i = 0, k = 0; i < blocks; i++) {
    const dat = data.slice(k, k + shortLen - eccLen + (i < shortBlocks ? 0 : 1))
    k += dat.length
    const ecc = rsRemainder(dat, eccLen)
    if (i < shortBlocks) dat.push(0)
    parts.push(dat.concat(ecc))
  }
  const codewords = []
  for (let i = 0; i < parts[0].length; i++) {
    parts.forEach((p, j) => { if (i !== shortLen - eccLen || j >= shortBlocks) codewords.push(p[i]) })
  }
  const rnd = random(seed)
  for (let i = 0; i < spoil * blocks; i++) codewords[i] ^= 1 + Math.floor(rnd() * 255)

  const dark = Array.from({ length: size }, () => new Array(size).fill(false))
  const fixed = Array.from({ length: size }, () => new Array(size).fill(false))
  const set = (x, y, v) => { dark[y][x] = v; fixed[y][x] = true }
  for (let i = 0; i < size; i++) { set(6, i, i % 2 === 0); set(i, 6, i % 2 === 0) }
  for (const [cx, cy] of [[3, 3], [size - 4, 3], [3, size - 4]]) {
    for (let dy = -4; dy <= 4; dy++) for (let dx = -4; dx <= 4; dx++) {
      const d = Math.max(Math.abs(dx), Math.abs(dy)), x = cx + dx, y = cy + dy
      if (x >= 0 && x < size && y >= 0 && y < size) set(x, y, d !== 2 && d !== 4)
    }
  }
  const align = alignmentPositions(ver, size)
  align.forEach((ax, i) => align.forEach((ay, j) => {
    if ((i === 0 && j === 0) || (i === 0 && j === align.length - 1) || (i === align.length - 1 && j === 0)) return
    for (let dy = -2; dy <= 2; dy++) for (let dx = -2; dx <= 2; dx++) set(ax + dx, ay + dy, Math.max(Math.abs(dx), Math.abs(dy)) !== 1)
  }))
  const data5 = (FORMAT_BITS[level] << 3) | mask
  let rem = data5
  for (let i = 0; i < 10; i++) rem = (rem << 1) ^ ((rem >>> 9) * 0x537)
  const f = ((data5 << 10) | rem) ^ 0x5412
  const fb = i => ((f >>> i) & 1) !== 0
  for (let i = 0; i <= 5; i++) set(8, i, fb(i))
  set(8, 7, fb(6)); set(8, 8, fb(7)); set(7, 8, fb(8))
  for (let i = 9; i < 15; i++) set(14 - i, 8, fb(i))
  for (let i = 0; i < 8; i++) set(size - 1 - i, 8, fb(i))
  for (let i = 8; i < 15; i++) set(8, size - 15 + i, fb(i))
  set(8, size - 8, true)
  if (ver >= 7) {
    let r = ver
    for (let i = 0; i < 12; i++) r = (r << 1) ^ ((r >>> 11) * 0x1f25)
    const v = (ver << 12) | r
    for (let i = 0; i < 18; i++) {
      const b = ((v >>> i) & 1) !== 0, a = size - 11 + (i % 3), c = Math.floor(i / 3)
      set(a, c, b); set(c, a, b)
    }
  }
  let n = 0
  for (let right = size - 1; right >= 1; right -= 2) {
    if (right === 6) right = 5
    for (let vert = 0; vert < size; vert++) for (let j = 0; j < 2; j++) {
      const x = right - j, upward = ((right + 1) & 2) === 0, y = upward ? size - 1 - vert : vert
      if (fixed[y][x]) continue
      const bit = n < codewords.length * 8 && ((codewords[n >>> 3] >>> (7 - (n & 7))) & 1) !== 0
      n++
      dark[y][x] = bit !== MASKS[mask](x, y)
    }
  }
  return dark
}

// ---- drawing a code as a picture

function rotate90(m) {
  const n = m.length
  return m.map((row, y) => row.map((_, x) => m[n - 1 - x][y]))
}

// picture draws modules as RGBA pixels: scale pixels a module (any real number), a quiet zone, turned by
// angle degrees about its centre, in perspective (keystone), each pixel the share of it the dark modules cover (antialiased), in a
// canvas of width x height (just the code by default) with the code's centre at (x, y); page fills the
// rest with lines of "text"; then light on dark, a blur, noise, or transparency for the light parts.
function picture(m, { scale = 4, quiet = 4, angle = 0, keystone = 0, mirror = false, invert = false, width, height, x, y, page = false, blur = false, noise = 0, transparent = false, seed = 1 } = {}) {
  if (mirror) m = m.map(row => row.slice().reverse())
  const n = m.length, side = (n + 2 * quiet) * scale
  const rad = (angle * Math.PI) / 180, cos = Math.cos(rad), sin = Math.sin(rad)
  const span = Math.ceil(side * (Math.abs(cos) + Math.abs(sin)))
  const W = width ?? span + 2, H = height ?? span + 2
  const cx = x ?? W / 2, cy = y ?? H / 2
  const rnd = random(seed)
  const g = new Float32Array(W * H).fill(page ? 236 : 255)
  const cover = new Float32Array(W * H).fill(-1)
  if (page) {
    for (let line = 12; line < H - 12; line += 22) {
      for (let at = 16; at < W - 16;) {
        const word = 10 + Math.floor(rnd() * 60)
        const lx = at + word / 2, ly = line + 6
        if (Math.hypot(lx - cx, ly - cy) > span * 0.75) {
          for (let yy = line; yy < line + 12; yy++) for (let xx = at; xx < Math.min(at + word, W); xx++) if (rnd() < 0.55) g[yy * W + xx] = 40
        }
        at += word + 8
      }
    }
  }
  const ss = 3
  const x0 = Math.max(0, Math.floor(cx - span / 2) - 1), x1 = Math.min(W, Math.ceil(cx + span / 2) + 1)
  const y0 = Math.max(0, Math.floor(cy - span / 2) - 1), y1 = Math.min(H, Math.ceil(cy + span / 2) + 1)
  for (let py = y0; py < y1; py++) for (let px = x0; px < x1; px++) {
    let inside = 0, dark = 0
    for (let sy = 0; sy < ss; sy++) for (let sx = 0; sx < ss; sx++) {
      const dx = px + (sx + 0.5) / ss - cx, dy = py + (sy + 0.5) / ss - cy
      let u = dx * cos + dy * sin, v = -dx * sin + dy * cos
      if (keystone) {
        // a perspective: the top seen from nearer than the bottom
        const k = 1 - (keystone * v) / side
        u /= k
        v /= k
      }
      if (Math.abs(u) > side / 2 || Math.abs(v) > side / 2) continue
      inside++
      const mu = Math.floor(u / scale + n / 2), mv = Math.floor(v / scale + n / 2)
      if (mu >= 0 && mv >= 0 && mu < n && mv < n && m[mv][mu]) dark++
    }
    if (!inside) continue
    const share = inside / (ss * ss)
    cover[py * W + px] = dark / (ss * ss)
    g[py * W + px] = g[py * W + px] * (1 - share) + 255 * share - 255 * (dark / (ss * ss))
  }
  if (blur) {
    const src = g.slice()
    for (let py = 1; py < H - 1; py++) for (let px = 1; px < W - 1; px++) {
      let s = 0
      for (let dy = -1; dy <= 1; dy++) for (let dx = -1; dx <= 1; dx++) s += src[(py + dy) * W + px + dx]
      g[py * W + px] = s / 9
    }
  }
  const data = new Uint8ClampedArray(W * H * 4)
  for (let i = 0; i < W * H; i++) {
    let v = g[i] + (noise ? (rnd() * 2 - 1) * noise : 0)
    if (invert) v = 255 - v
    if (transparent) {
      data[i * 4 + 3] = Math.max(0, cover[i]) * 255
    } else {
      data[i * 4] = data[i * 4 + 1] = data[i * 4 + 2] = v
      data[i * 4 + 3] = 255
    }
  }
  return { data, width: W, height: H }
}

const otpauth = 'otpauth://totp/Example:alice@example.com?secret=JBSWY3DPEHPK3PXP&issuer=Example&algorithm=SHA1&digits=6&period=30'
const utf8 = 'otpauth://totp/Bëacon%20Ops:zoë@example.com?secret=GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ&issuer=Bëacon — \u904b\u7528&algorithm=SHA256&digits=8&period=60'

// ---- the tests

test('the console encoder: otpauth URIs', () => {
  for (const text of [otpauth, utf8, 'otpauth://totp/a?secret=JBSWY3DPEHPK3PXP']) {
    assert.equal(decodeQR(picture(encode(text))), text)
  }
})

test('every level', () => {
  for (const level of ['L', 'M', 'Q', 'H']) assert.equal(decodeQR(picture(qr(otpauth, { level }))), otpauth, level)
})

test('versions 1 to 12, and 27 and 40', () => {
  for (let version = 1; version <= 12; version++) {
    for (const level of ['L', 'H']) {
      const text = 'v' + version + level
      assert.equal(decodeQR(picture(qr(text, { level, version }), { scale: 3 })), text, `version ${version}, level ${level}`)
    }
  }
  const long = (otpauth + '&').repeat(9)
  assert.equal(decodeQR(picture(qr(long, { level: 'M', version: 27 }), { scale: 3 })), long, 'version 27')
  assert.equal(decodeQR(picture(qr(long, { level: 'Q', version: 40 }), { scale: 3 })), long, 'version 40')
})

test('every mask', () => {
  for (let mask = 0; mask < 8; mask++) assert.equal(decodeQR(picture(qr(otpauth, { mask }))), otpauth, `mask ${mask}`)
})

test('numeric, alphanumeric, ECI and mixed segments', () => {
  const cases = [
    [[{ mode: 'numeric', text: '0123456789012345678' }], '0123456789012345678'],
    [[{ mode: 'numeric', text: '7' }], '7'],
    [[{ mode: 'numeric', text: '42' }], '42'],
    [[{ mode: 'alnum', text: 'OTPAUTH://TOTP/EXAMPLE: $%*+-./' }], 'OTPAUTH://TOTP/EXAMPLE: $%*+-./'],
    [[{ mode: 'alnum', text: 'A' }], 'A'],
    [[{ mode: 'eci', value: 26 }, { mode: 'byte', text: 'zoë \u904b\u7528' }], 'zoë \u904b\u7528'],
    [[{ mode: 'eci', value: 3 }, { mode: 'byte', bytes: [0x7a, 0x6f, 0xeb] }], 'zoë'],
    [[{ mode: 'alnum', text: 'OTPAUTH://TOTP/' }, { mode: 'byte', text: 'Example:alice?secret=' }, { mode: 'alnum', text: 'JBSWY3DPEHPK3PXP' }, { mode: 'numeric', text: '30' }],
      'OTPAUTH://TOTP/Example:alice?secret=JBSWY3DPEHPK3PXP30'],
  ]
  for (const [segments, want] of cases) assert.equal(decodeQR(picture(qr(segments, { level: 'Q' }))), want)
  // bytes that are not UTF-8 and no ECI: read as ISO 8859-1
  assert.equal(decodeQR(picture(qr([{ mode: 'byte', bytes: [0x63, 0x61, 0x66, 0xe9] }]))), 'café')
})

test('scales', () => {
  for (const scale of [2, 3, 4.7, 7.3, 12]) assert.equal(decodeQR(picture(qr(otpauth), { scale })), otpauth, `scale ${scale}`)
})

test('in a noisy page', () => {
  const img = picture(qr(otpauth, { level: 'L' }), { scale: 3, width: 1280, height: 800, x: 900, y: 420, page: true, noise: 12, seed: 3 })
  assert.equal(decodeQR(img), otpauth)
  const none = picture([[false]], { width: 1280, height: 800, page: true, noise: 12, seed: 4, quiet: 0, scale: 1 })
  assert.equal(decodeQR(none), null)
})

test('light on dark, mirrored, transparent', () => {
  const m = qr(otpauth)
  assert.equal(decodeQR(picture(m, { invert: true })), otpauth)
  assert.equal(decodeQR(picture(m, { mirror: true })), otpauth)
  assert.equal(decodeQR(picture(m, { mirror: true, invert: true, scale: 3 })), otpauth)
  assert.equal(decodeQR(picture(m, { transparent: true })), otpauth)
})

test('turned', () => {
  let m = qr(otpauth, { level: 'Q' })
  for (const quarter of [90, 180, 270]) {
    m = rotate90(m)
    assert.equal(decodeQR(picture(m)), otpauth, `${quarter} degrees`)
  }
  for (const angle of [10, -7, 23, 45]) {
    assert.equal(decodeQR(picture(qr(otpauth), { angle, scale: 4.7 })), otpauth, `${angle} degrees`)
  }
  assert.equal(decodeQR(picture(qr((otpauth + '&').repeat(3), { version: 15 }), { angle: 10, scale: 4 })), (otpauth + '&').repeat(3), 'version 15, 10 degrees')
})

test('in perspective, as a photo', () => {
  for (const [version, keystone] of [[4, 0.3], [10, 0.25], [7, -0.3]]) {
    const text = otpauth.slice(0, 40)
    assert.equal(decodeQR(picture(qr(text, { version }), { scale: 5, keystone, angle: 6 })), text, `version ${version}, keystone ${keystone}`)
  }
})

test('blurred and noisy', () => {
  assert.equal(decodeQR(picture(qr(otpauth), { scale: 4, blur: true })), otpauth)
  assert.equal(decodeQR(picture(qr(otpauth), { scale: 5, blur: true, noise: 30, angle: 4 })), otpauth)
})

test('damage within the correction, and beyond it', () => {
  for (const level of ['L', 'M', 'Q', 'H']) {
    for (const version of [1, 4, 7, 10]) {
      const ecc = ECC[LEVEL[level]][version]
      const t = Math.floor(ecc / 2)
      assert.equal(decodeQR(picture(qr('otp-1', { level, version, spoil: t, seed: version }), { scale: 3 })), 'otp-1', `${level}${version}: ${t} codewords a block`)
    }
  }
  for (const level of ['L', 'M', 'Q', 'H']) {
    const ecc = ECC[LEVEL[level]][5]
    const m = qr('otp-1', { level, version: 5, spoil: Math.floor(ecc / 2) + 4, seed: 11 })
    assert.equal(decodeQR(picture(m, { scale: 3 })), null, `${level}: beyond the correction`)
  }
})

test('an independent encoder (boombuler/barcode)', () => {
  const { fixtures } = JSON.parse(readFileSync(new URL('./testdata/qr-boombuler.json', import.meta.url), 'utf8'))
  assert.ok(fixtures.length >= 9)
  for (const f of fixtures) {
    const m = f.rows.map(r => Array.from(r, c => c === '#'))
    assert.equal(decodeQR(picture(m, { scale: 3 })), f.text, `${f.level} ${f.mode}`)
    assert.equal(decodeQR(picture(m, { scale: 4.2, angle: 12 })), f.text, `${f.level} ${f.mode}, turned`)
  }
})

test('nothing to read', () => {
  assert.equal(decodeQR({ data: new Uint8ClampedArray(10 * 10 * 4), width: 10, height: 10 }), null)
  assert.equal(decodeQR(picture([[false]], { width: 300, height: 200, quiet: 0, scale: 1 })), null)
  // a code's finder patterns without a code between them
  const m = qr(otpauth)
  for (let y = 9; y < m.length - 9; y++) for (let x = 9; x < m.length - 9; x++) m[y][x] = false
  assert.equal(decodeQR(picture(m)), null)
})

test('a 4K screenshot reads quickly', () => {
  const img = picture(qr(otpauth), { scale: 4, width: 3840, height: 2160, x: 2600, y: 1200, page: true, seed: 9 })
  decodeQR(img) // warm up
  const start = performance.now()
  assert.equal(decodeQR(img), otpauth)
  const took = performance.now() - start
  console.log(`a 3840x2160 screenshot read in ${took.toFixed(0)} ms`)
  assert.ok(took < 800, `took ${took} ms`)
  // and one without a code, which tries every way before it gives up
  const blank = picture([[false]], { width: 3840, height: 2160, quiet: 0, scale: 1, page: true, seed: 10 })
  const again = performance.now()
  assert.equal(decodeQR(blank), null)
  const gaveUp = performance.now() - again
  console.log(`a 3840x2160 screenshot without a code given up in ${gaveUp.toFixed(0)} ms`)
  assert.ok(gaveUp < 1500, `took ${gaveUp} ms`)
})
