// A small QR code reader (ISO/IEC 18004), enough for an otpauth:// URI in a picture: a screenshot of a
// site's two-step sign-in set-up, or a photo of one. No dependency and no browser API, so that it runs in
// a page, an extension's service worker and the tests alike. Its detector follows ZXing's in outline: a
// local threshold, the three finder patterns, the version from their spacing, the alignment pattern, a
// perspective transform. Then the format and version information with their BCH correction, the mask,
// the blocks with Reed-Solomon correction, and numeric, alphanumeric, byte, kanji and ECI segments.

export type RGBAImage = { data: Uint8ClampedArray | Uint8Array; width: number; height: number }

type Point = { x: number; y: number }
type Centre = Point & { size: number; count: number }

// decodeQR answers the text of a QR code in the picture (RGBA pixels, as ImageData holds them), or null.
// It also reads light-on-dark codes and mirrored ones.
export function decodeQR(image: RGBAImage): string | null {
  const { data, width: w, height: h } = image
  if (w < 21 || h < 21 || data.length < w * h * 4) return null
  const lum = new Uint8Array(w * h)
  for (let i = 0, j = 0; i < lum.length; i++, j += 4) {
    const y = (data[j] * 77 + data[j + 1] * 150 + data[j + 2] * 29) >> 8
    const a = data[j + 3]
    lum[i] = a === 255 ? y : (y * a + 255 * (255 - a)) / 255 // a transparent pixel is the page behind it: white
  }
  for (const binarise of [localThreshold, globalThreshold]) {
    const bits = binarise(lum, w, h)
    for (let pass = 0; pass < 2; pass++) {
      if (pass === 1) for (let i = 0; i < bits.length; i++) bits[i] ^= 1 // light on dark
      const text = detect(bits, w, h)
      if (text !== null) return text
    }
  }
  return null
}

// ---- binarising: 1 is dark

// localThreshold is ZXing's hybrid binariser: each 8x8 block's black point, smoothed over the 5x5 blocks
// around it, so that shading and glare across a photo do not matter.
function localThreshold(lum: Uint8Array, w: number, h: number): Uint8Array {
  if (w < 40 || h < 40) return globalThreshold(lum, w, h)
  const sw = Math.ceil(w / 8), sh = Math.ceil(h / 8)
  const black = new Uint8Array(sw * sh)
  for (let by = 0; by < sh; by++) {
    const yo = Math.min(by * 8, h - 8)
    for (let bx = 0; bx < sw; bx++) {
      const xo = Math.min(bx * 8, w - 8)
      let sum = 0, min = 255, max = 0
      for (let y = yo; y < yo + 8; y++) {
        for (let i = y * w + xo, end = i + 8; i < end; i++) {
          const v = lum[i]
          sum += v
          if (v < min) min = v
          if (v > max) max = v
        }
      }
      let point = sum >> 6
      if (max - min <= 24) {
        // A flat block is taken as background, unless its neighbours say it is darker than that.
        point = min >> 1
        if (by > 0 && bx > 0) {
          const around = (black[(by - 1) * sw + bx] + 2 * black[by * sw + bx - 1] + black[(by - 1) * sw + bx - 1]) >> 2
          if (min < around) point = around
        }
      }
      black[by * sw + bx] = point
    }
  }
  const bits = new Uint8Array(w * h)
  for (let by = 0; by < sh; by++) {
    const yo = Math.min(by * 8, h - 8)
    const top = Math.min(Math.max(by, 2), sh - 3)
    for (let bx = 0; bx < sw; bx++) {
      const xo = Math.min(bx * 8, w - 8)
      const left = Math.min(Math.max(bx, 2), sw - 3)
      let sum = 0
      for (let y = top - 2; y <= top + 2; y++) for (let x = left - 2; x <= left + 2; x++) sum += black[y * sw + x]
      const t = sum / 25
      for (let y = yo; y < yo + 8; y++) {
        for (let i = y * w + xo, end = i + 8; i < end; i++) bits[i] = lum[i] <= t ? 1 : 0
      }
    }
  }
  return bits
}

// globalThreshold is one threshold for the whole picture (Otsu's), for small or very clean pictures.
function globalThreshold(lum: Uint8Array, w: number, h: number): Uint8Array {
  const hist = new Float64Array(256)
  for (let i = 0; i < lum.length; i++) hist[lum[i]]++
  const total = w * h
  let all = 0
  for (let v = 0; v < 256; v++) all += v * hist[v]
  let below = 0, sumBelow = 0, best = -1, threshold = 127
  for (let t = 0; t < 256; t++) {
    below += hist[t]
    sumBelow += t * hist[t]
    const above = total - below
    if (below === 0 || above === 0) continue
    const d = sumBelow / below - (all - sumBelow) / above
    const between = below * above * d * d
    if (between > best) { best = between; threshold = t }
  }
  const bits = new Uint8Array(total)
  for (let i = 0; i < total; i++) bits[i] = lum[i] <= threshold ? 1 : 0
  return bits
}

// ---- finding the code

function detect(bits: Uint8Array, w: number, h: number): string | null {
  for (const [tl, tr, bl] of triples(finderCentres(bits, w, h))) {
    const text = decodeAt(bits, w, h, tl, tr, bl)
    if (text !== null) return text
  }
  return null
}

// finderRatio reports whether five runs are a finder pattern's 1:1:3:1:1, each within a module divided
// by div.
function finderRatio(c: number[], div: number): boolean {
  const total = c[0] + c[1] + c[2] + c[3] + c[4]
  if (total < 7) return false
  const m = total / 7, v = m / div
  return Math.abs(m - c[0]) < v && Math.abs(m - c[1]) < v && Math.abs(3 * m - c[2]) < 3 * v && Math.abs(m - c[3]) < v && Math.abs(m - c[4]) < v
}

// finderCentres scans the rows for 1:1:3:1:1 runs, checks each down, across and diagonally, and gathers
// the centres found more than once.
function finderCentres(bits: Uint8Array, w: number, h: number): Centre[] {
  const out: Centre[] = []
  const starts = new Int32Array(w + 1), lens = new Int32Array(w + 1)
  const step = Math.max(1, Math.floor(h / 1000))
  for (let y = 0; y < h && out.length < 300; y += step) {
    const row = y * w
    let n = 0
    for (let x = 0; x < w; n++) {
      const v = bits[row + x]
      let e = x + 1
      while (e < w && bits[row + e] === v) e++
      starts[n] = x
      lens[n] = e - x
      x = e
    }
    for (let k = bits[row] ? 0 : 1; k + 4 < n; k += 2) {
      const runs = [lens[k], lens[k + 1], lens[k + 2], lens[k + 3], lens[k + 4]]
      if (finderRatio(runs, 2)) confirm(bits, w, h, out, starts[k + 2] + runs[2] / 2, y, runs)
    }
  }
  return out
}

function confirm(bits: Uint8Array, w: number, h: number, out: Centre[], x0: number, y0: number, runs: number[]): void {
  const total = runs[0] + runs[1] + runs[2] + runs[3] + runs[4]
  const down = cross(bits, w, h, Math.floor(x0), y0, 0, 1, runs[2], total, 2)
  if (!down) return
  const across = cross(bits, w, h, Math.floor(x0), Math.floor(down.at), 1, 0, runs[2], total, 2)
  if (!across || !cross(bits, w, h, Math.floor(across.at), Math.floor(down.at), 1, 1, w + h, 0, 4 / 3)) return
  const x = across.at, y = down.at, size = (across.total + down.total) / 14
  for (const c of out) {
    if (Math.abs(c.y - y) <= size && Math.abs(c.x - x) <= size && (Math.abs(size - c.size) <= 1 || Math.abs(size - c.size) <= c.size)) {
      const n = c.count + 1
      c.x = (c.x * c.count + x) / n
      c.y = (c.y * c.count + y) / n
      c.size = (c.size * c.count + size) / n
      c.count = n
      return
    }
  }
  out.push({ x, y, size, count: 1 })
}

// cross counts the five runs of a finder pattern through pixel (x, y) along (dx, dy), none of the outer
// four longer than max, and answers the middle of the centre run along the line (x for a horizontal line,
// y otherwise) with the runs' total; null when they are not a finder's. total, when not 0, is the total
// they must be close to.
function cross(bits: Uint8Array, w: number, h: number, x: number, y: number, dx: number, dy: number, max: number, total: number, div: number): { at: number; total: number } | null {
  const at = (i: number): number => {
    const px = x + i * dx, py = y + i * dy
    return px < 0 || py < 0 || px >= w || py >= h ? 2 : bits[py * w + px]
  }
  const c = [0, 0, 0, 0, 0]
  let i = 0
  while (at(-i) === 1) { c[2]++; i++ }
  if (at(-i) === 2) return null
  while (at(-i) === 0 && c[1] <= max) { c[1]++; i++ }
  if (at(-i) === 2 || c[1] > max) return null
  while (at(-i) === 1 && c[0] <= max) { c[0]++; i++ }
  if (c[0] > max) return null
  const back = c[2]
  i = 1
  while (at(i) === 1) { c[2]++; i++ }
  if (at(i) === 2) return null
  const forth = c[2] - back
  while (at(i) === 0 && c[3] <= max) { c[3]++; i++ }
  if (at(i) === 2 || c[3] > max) return null
  while (at(i) === 1 && c[4] <= max) { c[4]++; i++ }
  if (c[4] > max) return null
  const sum = c[0] + c[1] + c[2] + c[3] + c[4]
  if (total > 0 && 5 * Math.abs(sum - total) >= 2 * total) return null
  if (!finderRatio(c, div)) return null
  return { at: (dx ? x : y) + (forth - back) / 2 + 1, total: sum }
}

// triples are the likely sets of three finder patterns, best first, each as top left, top right and
// bottom left: nearly a right isosceles triangle, of patterns of about one size.
function triples(found: Centre[]): [Centre, Centre, Centre][] {
  let pool = found.filter(c => c.count >= 2)
  if (pool.length < 3) pool = found.slice()
  pool = pool.sort((a, b) => b.count - a.count).slice(0, 16)
  const scored: { t: [Centre, Centre, Centre]; score: number }[] = []
  const d2 = (p: Point, q: Point) => (p.x - q.x) ** 2 + (p.y - q.y) ** 2
  for (let i = 0; i < pool.length; i++) for (let j = i + 1; j < pool.length; j++) for (let k = j + 1; k < pool.length; k++) {
    const a = pool[i], b = pool[j], c = pool[k]
    const sizes = [a.size, b.size, c.size]
    if (Math.max(...sizes) > 1.5 * Math.min(...sizes)) continue
    const ab = d2(a, b), bc = d2(b, c), ca = d2(c, a)
    // the corner is opposite the longest side
    let corner = a, p = b, q = c, hyp = bc, l1 = ab, l2 = ca
    if (ca > bc && ca >= ab) [corner, p, q, hyp, l1, l2] = [b, a, c, ca, ab, bc]
    else if (ab > bc && ab > ca) [corner, p, q, hyp, l1, l2] = [c, a, b, ab, ca, bc]
    const m = (a.size + b.size + c.size) / 3
    if (Math.sqrt(Math.min(l1, l2)) < 10 * m || Math.sqrt(Math.max(l1, l2)) > 200 * m) continue
    const score = Math.abs(l1 - l2) / Math.max(l1, l2) + Math.abs(hyp - l1 - l2) / hyp
    if (score > 0.5) continue
    const turn = (p.x - corner.x) * (q.y - corner.y) - (p.y - corner.y) * (q.x - corner.x)
    scored.push({ t: turn > 0 ? [corner, p, q] : [corner, q, p], score })
  }
  return scored.sort((x, y) => x.score - y.score).slice(0, 8).map(s => s.t)
}

// ---- the module size, as ZXing measures it: the finder's black-white-black run towards another

function run(bits: Uint8Array, w: number, x0: number, y0: number, x1: number, y1: number): number {
  const steep = Math.abs(y1 - y0) > Math.abs(x1 - x0)
  if (steep) [x0, y0, x1, y1] = [y0, x0, y1, x1]
  const dx = Math.abs(x1 - x0), dy = Math.abs(y1 - y0)
  const xs = x0 < x1 ? 1 : -1, ys = y0 < y1 ? 1 : -1
  let err = -dx >> 1, state = 0
  for (let x = x0, y = y0; x !== x1 + xs; x += xs) {
    const dark = bits[(steep ? x : y) * w + (steep ? y : x)] === 1
    if ((state === 1) === dark) {
      if (state === 2) return Math.hypot(x - x0, y - y0)
      state++
    }
    err += dy
    if (err > 0) {
      if (y === y1) break
      y += ys
      err -= dx
    }
  }
  return state === 2 ? Math.hypot(x1 + xs - x0, y1 - y0) : NaN
}

function runBothWays(bits: Uint8Array, w: number, h: number, x0: number, y0: number, x1: number, y1: number): number {
  let out = run(bits, w, x0, y0, x1, y1)
  let scale = 1
  let ox = x0 - (x1 - x0)
  if (ox < 0) { scale = x0 / (x0 - ox); ox = 0 } else if (ox >= w) { scale = (w - 1 - x0) / (ox - x0); ox = w - 1 }
  let oy = Math.floor(y0 - (y1 - y0) * scale)
  scale = 1
  if (oy < 0) { scale = y0 / (y0 - oy); oy = 0 } else if (oy >= h) { scale = (h - 1 - y0) / (oy - y0); oy = h - 1 }
  ox = Math.floor(x0 + (ox - x0) * scale)
  out += run(bits, w, x0, y0, ox, oy)
  return out - 1
}

function moduleSizeOneWay(bits: Uint8Array, w: number, h: number, p: Point, q: Point): number {
  const a = runBothWays(bits, w, h, Math.floor(p.x), Math.floor(p.y), Math.floor(q.x), Math.floor(q.y))
  const b = runBothWays(bits, w, h, Math.floor(q.x), Math.floor(q.y), Math.floor(p.x), Math.floor(p.y))
  if (Number.isNaN(a)) return b / 7
  if (Number.isNaN(b)) return a / 7
  return (a + b) / 14
}

// ---- reading the code at three finder patterns

function decodeAt(bits: Uint8Array, w: number, h: number, tl: Centre, tr: Centre, bl: Centre): string | null {
  let size = (moduleSizeOneWay(bits, w, h, tl, tr) + moduleSizeOneWay(bits, w, h, tl, bl)) / 2
  if (!(size >= 1)) size = (tl.size + tr.size + bl.size) / 3
  const across = Math.round(Math.hypot(tr.x - tl.x, tr.y - tl.y) / size)
  const down = Math.round(Math.hypot(bl.x - tl.x, bl.y - tl.y) / size)
  const estimate = Math.floor((across + down) / 2) + 7
  // the valid sizes (17 + 4 * version) nearest the estimate, nearest first
  const dims: number[] = []
  for (let v = 1; v <= 40; v++) if (Math.abs(17 + 4 * v - estimate) <= 6) dims.push(17 + 4 * v)
  dims.sort((a, b) => Math.abs(a - estimate) - Math.abs(b - estimate))
  for (let dim of dims.slice(0, 3)) {
    let grid = sample(bits, w, h, tl, tr, bl, dim, size)
    if (!grid) continue
    if (dim >= 45) {
      // From version 7 the code says its version itself, more surely than the spacing does.
      const named = versionOf(grid, dim)
      if (named > 0 && 17 + 4 * named !== dim) {
        dim = 17 + 4 * named
        grid = sample(bits, w, h, tl, tr, bl, dim, size)
        if (!grid) continue
      }
    }
    const text = readSymbol(grid, dim) ?? readSymbol(transpose(grid, dim), dim) // transposed: a mirrored picture
    if (text !== null) return text
  }
  return null
}

function transpose(g: Uint8Array, dim: number): Uint8Array {
  const out = new Uint8Array(g.length)
  for (let y = 0; y < dim; y++) for (let x = 0; x < dim; x++) out[x * dim + y] = g[y * dim + x]
  return out
}

// sample reads every module's centre through the perspective the finder patterns and the bottom right
// alignment pattern (when the version has one) give.
function sample(bits: Uint8Array, w: number, h: number, tl: Centre, tr: Centre, bl: Centre, dim: number, size: number): Uint8Array | null {
  const n = dim - 7
  let br: Point = { x: tr.x - tl.x + bl.x, y: tr.y - tl.y + bl.y }
  let at = dim - 3.5
  if (dim > 21) {
    const k = 1 - 3 / n
    const u = { x: (tr.x - tl.x) / n, y: (tr.y - tl.y) / n }, v = { x: (bl.x - tl.x) / n, y: (bl.y - tl.y) / n }
    // In a photo taken at an angle the modules there are smaller or larger than at the top left: about
    // as the other two finders' sizes say.
    const far = (tr.size * bl.size) / (tl.size * tl.size)
    const found = alignment(bits, w, h, { x: tl.x + k * (br.x - tl.x), y: tl.y + k * (br.y - tl.y) }, u, v, size, Math.abs(far - 1) > 0.08 ? [1, far] : [1])
    if (found) {
      br = found
      at = dim - 6.5
    }
  }
  const t = quadToQuad([3.5, 3.5, dim - 3.5, 3.5, at, at, 3.5, dim - 3.5], [tl.x, tl.y, tr.x, tr.y, br.x, br.y, bl.x, bl.y])
  const grid = new Uint8Array(dim * dim)
  for (let r = 0; r < dim; r++) {
    for (let c = 0; c < dim; c++) {
      const X = c + 0.5, Y = r + 0.5
      const d = t[6] * X + t[7] * Y + t[8]
      let x = Math.floor((t[0] * X + t[1] * Y + t[2]) / d), y = Math.floor((t[3] * X + t[4] * Y + t[5]) / d)
      if (!(x >= -size && y >= -size && x < w + size && y < h + size)) return null
      x = Math.min(Math.max(x, 0), w - 1)
      y = Math.min(Math.max(y, 0), h - 1)
      grid[r * dim + c] = bits[y * w + x]
    }
  }
  return grid
}

// alignment looks around estimate for the 5x5 alignment pattern, in the code's own axes (u and v, one
// module each, times each of scales), nearest first; it answers its centre, or null.
function alignment(bits: Uint8Array, w: number, h: number, estimate: Point, u: Point, v: Point, size: number, scales: number[]): Point | null {
  let f = 1
  const score = (px: number, py: number): number => {
    let s = 0
    for (let dv = -2; dv <= 2; dv++) for (let du = -2; du <= 2; du++) {
      const x = Math.floor(px + f * (du * u.x + dv * v.x)), y = Math.floor(py + f * (du * u.y + dv * v.y))
      const dark = x >= 0 && y >= 0 && x < w && y < h && bits[y * w + x] === 1
      if (dark === (Math.max(Math.abs(du), Math.abs(dv)) !== 1)) s++
    }
    return s
  }
  for (const allowance of [4, 8, 16]) for (f of scales) {
    const reach = allowance * size, step = Math.max(1, Math.floor((f * size) / 4))
    let best: Point | null = null, bestScore = 0, bestDistance = Infinity
    for (let dy = -reach; dy <= reach; dy += step) for (let dx = -reach; dx <= reach; dx += step) {
      const s = score(estimate.x + dx, estimate.y + dy), d = dx * dx + dy * dy
      if (s > bestScore || (s === bestScore && d < bestDistance)) { best = { x: estimate.x + dx, y: estimate.y + dy }; bestScore = s; bestDistance = d }
    }
    if (best && bestScore >= 24) {
      // the middle of the positions around it that score as well
      let sx = 0, sy = 0, k = 0
      for (let dy = -step; dy <= step; dy++) for (let dx = -step; dx <= step; dx++) {
        if (score(best.x + dx, best.y + dy) >= bestScore) { sx += best.x + dx; sy += best.y + dy; k++ }
      }
      return { x: sx / k, y: sy / k }
    }
  }
  return null
}

// quadToQuad is the perspective transform taking the first quadrilateral to the second (ZXing's), as
// [a11, a21, a31, a12, a22, a32, a13, a23, a33]: x' = (a11 x + a21 y + a31) / (a13 x + a23 y + a33).
function quadToQuad(from: number[], to: number[]): number[] {
  const a = squareToQuad(to), b = adjoint(squareToQuad(from))
  return [
    a[0] * b[0] + a[1] * b[3] + a[2] * b[6], a[0] * b[1] + a[1] * b[4] + a[2] * b[7], a[0] * b[2] + a[1] * b[5] + a[2] * b[8],
    a[3] * b[0] + a[4] * b[3] + a[5] * b[6], a[3] * b[1] + a[4] * b[4] + a[5] * b[7], a[3] * b[2] + a[4] * b[5] + a[5] * b[8],
    a[6] * b[0] + a[7] * b[3] + a[8] * b[6], a[6] * b[1] + a[7] * b[4] + a[8] * b[7], a[6] * b[2] + a[7] * b[5] + a[8] * b[8],
  ]
}

function squareToQuad([x0, y0, x1, y1, x2, y2, x3, y3]: number[]): number[] {
  const dx3 = x0 - x1 + x2 - x3, dy3 = y0 - y1 + y2 - y3
  if (dx3 === 0 && dy3 === 0) return [x1 - x0, x2 - x1, x0, y1 - y0, y2 - y1, y0, 0, 0, 1]
  const dx1 = x1 - x2, dx2 = x3 - x2, dy1 = y1 - y2, dy2 = y3 - y2
  const den = dx1 * dy2 - dx2 * dy1
  const a13 = (dx3 * dy2 - dx2 * dy3) / den, a23 = (dx1 * dy3 - dx3 * dy1) / den
  return [x1 - x0 + a13 * x1, x3 - x0 + a23 * x3, x0, y1 - y0 + a13 * y1, y3 - y0 + a23 * y3, y0, a13, a23, 1]
}

// The matrix layout here is ZXing's: indices 0..8 are a11, a21, a31, a12, a22, a32, a13, a23, a33, and
// products and adjoints are written as it writes them.
function adjoint(m: number[]): number[] {
  const [a11, a21, a31, a12, a22, a32, a13, a23, a33] = m
  return [
    a22 * a33 - a23 * a32, a23 * a31 - a21 * a33, a21 * a32 - a22 * a31,
    a13 * a32 - a12 * a33, a11 * a33 - a13 * a31, a12 * a31 - a11 * a32,
    a12 * a23 - a13 * a22, a13 * a21 - a11 * a23, a11 * a22 - a12 * a21,
  ]
}

// ---- reading the modules

// Per version (index 1 to 40) and level (L, M, Q, H): error correction codewords per block, and blocks.
const ECC_PER_BLOCK = [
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
// The level each format's two bits name (01 L, 00 M, 11 Q, 10 H), as an index of the tables above.
const LEVEL_OF_BITS = [1, 0, 3, 2]

function bch(value: number, poly: number, bits: number): number {
  let rem = value
  for (let i = 0; i < bits; i++) rem = (rem << 1) ^ ((rem >>> (bits - 1)) * poly)
  return (value << bits) | rem
}

// The 32 format words (level and mask, BCH(15, 5), masked) and the version words of versions 7 to 40.
const FORMATS = Array.from({ length: 32 }, (_, d) => bch(d, 0x537, 10) ^ 0x5412)
const VERSIONS = Array.from({ length: 41 }, (_, v) => (v >= 7 ? bch(v, 0x1f25, 12) : -1))

function ones(x: number): number {
  let n = 0
  for (; x; x &= x - 1) n++
  return n
}

// nearest is the index of the word closest to any of the read ones, at most three bits away; -1 if none.
function nearest(words: number[], read: number[]): number {
  let best = -1, bestDistance = 4
  words.forEach((word, i) => {
    if (word < 0) return
    for (const r of read) {
      const d = ones(word ^ r)
      if (d < bestDistance) { best = i; bestDistance = d }
    }
  })
  return best
}

function versionOf(g: Uint8Array, dim: number): number {
  let a = 0, b = 0
  for (let i = 0; i < 18; i++) {
    const p = dim - 11 + (i % 3), q = Math.floor(i / 3)
    a |= g[q * dim + p] << i
    b |= g[p * dim + q] << i
  }
  return nearest(VERSIONS, [a, b])
}

function alignmentPositions(ver: number, size: number): number[] {
  if (ver === 1) return []
  const n = Math.floor(ver / 7) + 2
  const step = ver === 32 ? 26 : Math.ceil((ver * 4 + 4) / (n * 2 - 2)) * 2
  const out = [6]
  for (let pos = size - 7; out.length < n; pos -= step) out.splice(1, 0, pos)
  return out
}

// functionModules marks what is not data: finders with their separators and the format areas, timing,
// alignment patterns and the version areas.
function functionModules(ver: number): Uint8Array {
  const size = ver * 4 + 17
  const m = new Uint8Array(size * size)
  const mark = (x0: number, y0: number, wd: number, ht: number) => {
    for (let y = y0; y < y0 + ht; y++) for (let x = x0; x < x0 + wd; x++) m[y * size + x] = 1
  }
  mark(0, 0, 9, 9)
  mark(size - 8, 0, 8, 9)
  mark(0, size - 8, 9, 8)
  mark(6, 0, 1, size)
  mark(0, 6, size, 1)
  const align = alignmentPositions(ver, size)
  align.forEach((ax, i) => align.forEach((ay, j) => {
    if ((i === 0 && j === 0) || (i === 0 && j === align.length - 1) || (i === align.length - 1 && j === 0)) return
    mark(ax - 2, ay - 2, 5, 5)
  }))
  if (ver >= 7) {
    mark(size - 11, 0, 3, 6)
    mark(0, size - 11, 6, 3)
  }
  return m
}

function rawCodewords(ver: number): number {
  let n = (16 * ver + 128) * ver + 64
  if (ver >= 2) {
    const align = Math.floor(ver / 7) + 2
    n -= (25 * align - 10) * align - 55
    if (ver >= 7) n -= 36
  }
  return Math.floor(n / 8)
}

const MASKS: ((x: number, y: number) => boolean)[] = [
  (x, y) => (x + y) % 2 === 0,
  (_x, y) => y % 2 === 0,
  x => x % 3 === 0,
  (x, y) => (x + y) % 3 === 0,
  (x, y) => (Math.floor(x / 3) + Math.floor(y / 2)) % 2 === 0,
  (x, y) => ((x * y) % 2) + ((x * y) % 3) === 0,
  (x, y) => (((x * y) % 2) + ((x * y) % 3)) % 2 === 0,
  (x, y) => (((x + y) % 2) + ((x * y) % 3)) % 2 === 0,
]

// readSymbol reads a sampled grid (1 is dark, row by row): its format, its codewords, corrected, and its
// segments.
function readSymbol(g: Uint8Array, dim: number): string | null {
  const ver = (dim - 17) / 4
  const at = (x: number, y: number) => g[y * dim + x]
  let f1 = 0, f2 = 0
  for (let i = 0; i <= 5; i++) f1 |= at(8, i) << i
  f1 |= (at(8, 7) << 6) | (at(8, 8) << 7) | (at(7, 8) << 8)
  for (let i = 9; i < 15; i++) f1 |= at(14 - i, 8) << i
  for (let i = 0; i < 8; i++) f2 |= at(dim - 1 - i, 8) << i
  for (let i = 8; i < 15; i++) f2 |= at(8, dim - 15 + i) << i
  const format = nearest(FORMATS, [f1, f2])
  if (format < 0) return null
  const level = LEVEL_OF_BITS[format >> 3], mask = MASKS[format & 7]

  // the codewords, in the zigzag, unmasked
  const fixed = functionModules(ver)
  const raw = rawCodewords(ver)
  const bytes = new Uint8Array(raw)
  let n = 0
  for (let right = dim - 1; right >= 1; right -= 2) {
    if (right === 6) right = 5
    const upward = ((right + 1) & 2) === 0
    for (let vert = 0; vert < dim; vert++) for (let j = 0; j < 2; j++) {
      const x = right - j, y = upward ? dim - 1 - vert : vert
      if (fixed[y * dim + x] || n >= raw * 8) continue
      if (at(x, y) ^ (mask(x, y) ? 1 : 0)) bytes[n >> 3] |= 0x80 >> (n & 7)
      n++
    }
  }

  // the blocks, de-interleaved and corrected: short blocks have one data codeword fewer
  const blocks = BLOCKS[level][ver], ecc = ECC_PER_BLOCK[level][ver]
  const shortBlocks = blocks - (raw % blocks), shortLen = Math.floor(raw / blocks)
  const parts = Array.from({ length: blocks }, () => new Uint8Array(shortLen + 1))
  let k = 0
  for (let i = 0; i <= shortLen; i++) for (let j = 0; j < blocks; j++) {
    if (i !== shortLen - ecc || j >= shortBlocks) parts[j][i] = bytes[k++]
  }
  const data: number[] = []
  for (let j = 0; j < blocks; j++) {
    let block = parts[j]
    if (j < shortBlocks) block = Uint8Array.of(...block.subarray(0, shortLen - ecc), ...block.subarray(shortLen - ecc + 1))
    if (!correct(block, ecc)) return null
    for (let i = 0; i < block.length - ecc; i++) data.push(block[i])
  }
  return segments(data, ver)
}

// ---- Reed-Solomon over GF(256) with the polynomial 0x11d, the generator's roots from 2^0

const EXP = new Uint8Array(512), LOG = new Uint8Array(256)
for (let i = 0, x = 1; i < 255; i++) {
  EXP[i] = x
  LOG[x] = i
  x <<= 1
  if (x & 0x100) x ^= 0x11d
}
for (let i = 255; i < 512; i++) EXP[i] = EXP[i - 255]
const mul = (a: number, b: number) => (a && b ? EXP[LOG[a] + LOG[b]] : 0)
const div = (a: number, b: number) => (a ? EXP[LOG[a] + 255 - LOG[b]] : 0)

// evaluate is p(x) for p lowest degree first.
function evaluate(p: ArrayLike<number>, x: number): number {
  let v = 0
  for (let i = p.length - 1; i >= 0; i--) v = mul(v, x) ^ p[i]
  return v
}

// syndromes are the block (highest degree first) at 2^0 .. 2^(n-1).
function syndromes(r: Uint8Array, n: number): Uint8Array {
  const s = new Uint8Array(n)
  for (let i = 0; i < n; i++) {
    let v = 0
    for (let j = 0; j < r.length; j++) v = mul(v, EXP[i]) ^ r[j]
    s[i] = v
  }
  return s
}

// correct puts right up to n/2 wrong codewords of a block in place (Berlekamp-Massey, Chien, Forney);
// false when there are more than it can correct.
function correct(r: Uint8Array, n: number): boolean {
  const S = syndromes(r, n)
  if (S.every(s => s === 0)) return true
  // the error locator, lowest degree first
  let C = [1], B = [1], L = 0, m = 1, b = 1
  for (let k = 0; k < n; k++) {
    let d = S[k]
    for (let i = 1; i <= L; i++) d ^= mul(C[i] ?? 0, S[k - i])
    if (d === 0) { m++; continue }
    const next = C.slice()
    while (next.length < B.length + m) next.push(0)
    const coef = div(d, b)
    for (let i = 0; i < B.length; i++) next[i + m] ^= mul(coef, B[i])
    if (2 * L <= k) {
      B = C
      L = k + 1 - L
      b = d
      m = 1
    } else {
      m++
    }
    C = next
  }
  if (2 * L > n) return false
  const where: number[] = []
  for (let p = 0; p < r.length; p++) if (evaluate(C, EXP[(255 - p) % 255]) === 0) where.push(p)
  if (where.length !== L) return false
  // the error evaluator: S(x) C(x) mod x^n
  const O = new Uint8Array(n)
  for (let i = 0; i < n; i++) for (let j = 0; j <= i && j < C.length; j++) O[i] ^= mul(S[i - j], C[j])
  // the locator's formal derivative: its odd terms, one degree down
  const D = C.map((c, i) => (i % 2 === 1 ? c : 0)).slice(1)
  for (const p of where) {
    const inv = EXP[(255 - p) % 255]
    const den = evaluate(D, inv)
    if (den === 0) return false
    r[r.length - 1 - p] ^= mul(EXP[p], div(evaluate(O, inv), den))
  }
  return syndromes(r, n).every(s => s === 0)
}

// ---- segments

const ALPHANUMERIC = '0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ $%*+-./:'

// segments reads the data codewords: numeric, alphanumeric, byte (UTF-8 unless an ECI says otherwise),
// kanji (Shift JIS) and ECI segments; null when they do not read.
function segments(data: number[], ver: number): string | null {
  const total = data.length * 8
  let pos = 0
  const take = (n: number): number => {
    if (pos + n > total) throw new RangeError('past the end')
    let v = 0
    for (let i = 0; i < n; i++, pos++) v = (v << 1) | ((data[pos >> 3] >> (7 - (pos & 7))) & 1)
    return v
  }
  const sizeClass = ver < 10 ? 0 : ver < 27 ? 1 : 2
  let charset = ''
  let out = ''
  try {
    while (pos + 4 <= total) {
      const mode = take(4)
      if (mode === 0) break
      if (mode === 1) {
        let count = take([10, 12, 14][sizeClass])
        for (; count >= 3; count -= 3) out += digits(take(10), 3)
        if (count === 2) out += digits(take(7), 2)
        else if (count === 1) out += digits(take(4), 1)
      } else if (mode === 2) {
        let count = take([9, 11, 13][sizeClass])
        for (; count >= 2; count -= 2) {
          const v = take(11)
          if (v >= 45 * 45) return null
          out += ALPHANUMERIC[Math.floor(v / 45)] + ALPHANUMERIC[v % 45]
        }
        if (count === 1) {
          const v = take(6)
          if (v >= 45) return null
          out += ALPHANUMERIC[v]
        }
      } else if (mode === 4) {
        const count = take([8, 16, 16][sizeClass])
        const bytes = new Uint8Array(count)
        for (let i = 0; i < count; i++) bytes[i] = take(8)
        out += text(bytes, charset)
      } else if (mode === 8) {
        const count = take([8, 10, 12][sizeClass])
        const bytes = new Uint8Array(count * 2)
        for (let i = 0; i < count; i++) {
          const v = take(13)
          let c = (Math.floor(v / 0xc0) << 8) | v % 0xc0
          c += c < 0x1f00 ? 0x8140 : 0xc140
          bytes[2 * i] = c >> 8
          bytes[2 * i + 1] = c & 0xff
        }
        out += text(bytes, 'shift_jis')
      } else if (mode === 7) {
        const first = take(8)
        const eci = (first & 0x80) === 0 ? first : (first & 0xc0) === 0x80 ? ((first & 0x3f) << 8) | take(8) : (first & 0xe0) === 0xc0 ? ((first & 0x1f) << 16) | take(16) : -1
        if (eci < 0) return null
        charset = eci === 26 ? 'utf-8' : eci === 1 || eci === 3 ? 'iso-8859-1' : eci === 20 ? 'shift_jis' : eci === 4 ? 'iso-8859-2' : ''
      } else if (mode === 3) {
        take(16) // structured append: this symbol's place in a sequence
      } else if (mode === 9) {
        take(8) // FNC1 in second position: the application's indicator
      } else if (mode !== 5) {
        return null
      }
    }
  } catch {
    return null
  }
  return out
}

function digits(v: number, n: number): string {
  if (v >= 10 ** n) throw new RangeError('not digits')
  return String(v).padStart(n, '0')
}

// text decodes bytes in the charset an ECI named, or UTF-8 (falling back to ISO 8859-1) when none did.
function text(bytes: Uint8Array, charset: string): string {
  if (charset && charset !== 'utf-8') {
    try {
      return new TextDecoder(charset).decode(bytes)
    } catch {
      // a charset this runtime does not have: try UTF-8
    }
  }
  try {
    return new TextDecoder('utf-8', { fatal: true }).decode(bytes)
  } catch {
    return String.fromCharCode(...bytes)
  }
}
