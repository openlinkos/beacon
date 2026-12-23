// Builds the browser extension with the console's own toolchain (frontend/node_modules: Vite), with no
// dependency of its own: each script is bundled on its own as an IIFE (content scripts and Firefox's
// background cannot be modules), the pages, styles and locales are copied, the icons are drawn here, and
// the manifest is written for Chromium (Chrome, Edge) and for Firefox. Output: dist/chrome, dist/firefox
// and a zip of each. Run it through scripts/build-extension.sh, which type-checks first. A release passes
// its version (0.3.0-rc.63): the manifests carry its numbers, which is all a browser takes, and Chromium's
// shows the whole of it as version_name.

import { deflateRawSync, deflateSync } from 'node:zlib'
import { cpSync, mkdirSync, readFileSync, readdirSync, rmSync, statSync, writeFileSync } from 'node:fs'
import { dirname, join, relative } from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'

const here = dirname(fileURLToPath(import.meta.url))
const root = join(here, '..', '..')
const { build } = await import(pathToFileURL(join(root, 'frontend', 'node_modules', 'vite', 'dist', 'node', 'index.js')).href)

const dist = join(here, 'dist')
const stage = join(dist, '.stage')
rmSync(dist, { recursive: true, force: true })
mkdirSync(stage, { recursive: true })

// ---- scripts

for (const name of ['background', 'popup', 'options', 'content', 'offscreen', 'passkey', 'passkeys-page', 'passkeys-bridge']) {
  await build({
    configFile: false,
    root: here,
    logLevel: 'warn',
    publicDir: false,
    build: {
      outDir: stage,
      emptyOutDir: false,
      target: 'es2022',
      minify: false,
      sourcemap: false,
      copyPublicDir: false,
      reportCompressedSize: false,
      lib: { entry: join(here, 'src', name + '.ts'), formats: ['iife'], name: 'beacon_' + name.replace(/-/g, '_'), fileName: () => name + '.js' },
    },
  })
}

// ---- pages, styles, locales

for (const file of ['popup.html', 'options.html', 'offscreen.html', 'passkey.html', 'styles.css']) cpSync(join(here, file), join(stage, file))
cpSync(join(here, '_locales'), join(stage, '_locales'), { recursive: true })

// ---- icons: Beacon's mark, its rings in a grey that shows on a light and on a dark toolbar and its core
// in ember, drawn with 4x4 samples a pixel

const crcTable = Array.from({ length: 256 }, (_, n) => {
  let c = n
  for (let k = 0; k < 8; k++) c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1
  return c >>> 0
})
function crc32(buf) {
  let c = 0xffffffff
  for (const b of buf) c = crcTable[(c ^ b) & 0xff] ^ (c >>> 8)
  return (c ^ 0xffffffff) >>> 0
}

function png(size) {
  const ring = [0x82, 0x86, 0x8e], ember = [0xf0, 0x3e, 0x3c]
  // Shapes on the mark's 24-unit grid: rings (centre radius, half width, opacity) and the core.
  const rings = [[9.5, 0.8, 0.7], [5.5, 0.875, 1]]
  const core = 2.6
  const raw = Buffer.alloc((size * 4 + 1) * size)
  const n = 4
  for (let y = 0; y < size; y++) {
    raw[y * (size * 4 + 1)] = 0
    for (let x = 0; x < size; x++) {
      const cover = [0, 0, 0]
      for (let sy = 0; sy < n; sy++) {
        for (let sx = 0; sx < n; sx++) {
          const ux = ((x + (sx + 0.5) / n) / size) * 24 - 12
          const uy = ((y + (sy + 0.5) / n) / size) * 24 - 12
          const d = Math.hypot(ux, uy)
          rings.forEach(([rad, half], i) => { if (Math.abs(d - rad) <= half) cover[i]++ })
          if (d <= core) cover[2]++
        }
      }
      // the shapes do not overlap: a pixel's colour is theirs by how much of it each covers
      const grey = (cover[0] * rings[0][2] + cover[1] * rings[1][2]) / (n * n), red = cover[2] / (n * n), alpha = grey + red
      const o = y * (size * 4 + 1) + 1 + x * 4
      for (let i = 0; i < 3; i++) raw[o + i] = alpha ? Math.round((ring[i] * grey + ember[i] * red) / alpha) : 0
      raw[o + 3] = Math.round(alpha * 255)
    }
  }
  const chunk = (type, data) => {
    const len = Buffer.alloc(4)
    len.writeUInt32BE(data.length)
    const body = Buffer.concat([Buffer.from(type, 'ascii'), data])
    const crc = Buffer.alloc(4)
    crc.writeUInt32BE(crc32(body))
    return Buffer.concat([len, body, crc])
  }
  const ihdr = Buffer.alloc(13)
  ihdr.writeUInt32BE(size, 0)
  ihdr.writeUInt32BE(size, 4)
  ihdr.set([8, 6, 0, 0, 0], 8)
  return Buffer.concat([Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]), chunk('IHDR', ihdr), chunk('IDAT', deflateSync(raw)), chunk('IEND', Buffer.alloc(0))])
}

mkdirSync(join(stage, 'icons'))
for (const size of [16, 32, 48, 128]) writeFileSync(join(stage, 'icons', `${size}.png`), png(size))

// ---- a manifest for each browser

const manifest = JSON.parse(readFileSync(join(here, 'manifest.json'), 'utf8'))
const release = (process.argv[2] ?? '').replace(/^v/, '')
if (release) {
  const numbers = /^(\d+)\.(\d+)\.(\d+)/.exec(release)
  if (!numbers) throw new Error(`the version ${release} does not start with three numbers`)
  manifest.version = numbers.slice(1).join('.')
}
const firefox = structuredClone(manifest)
if (release && release !== manifest.version) manifest.version_name = release
firefox.background = { scripts: ['background.js'] }
firefox.permissions = firefox.permissions.filter(p => p !== 'offscreen')
firefox.browser_specific_settings = { gecko: { id: 'browser-extension@beacon.openlinkos.com', strict_min_version: '128.0' } }

for (const [browser, m] of [['chrome', manifest], ['firefox', firefox]]) {
  const out = join(dist, browser)
  cpSync(stage, out, { recursive: true })
  if (browser === 'firefox') rmSync(join(out, 'offscreen.html')), rmSync(join(out, 'offscreen.js'))
  writeFileSync(join(out, 'manifest.json'), JSON.stringify(m, null, 2) + '\n')
  writeFileSync(join(dist, `beacon-extension-${browser}.zip`), zip(out))
}
rmSync(stage, { recursive: true })

// ---- a zip of a directory, with fixed times so that a build is repeatable

function files(dir) {
  return readdirSync(dir).sort().flatMap(name => {
    const path = join(dir, name)
    return statSync(path).isDirectory() ? files(path) : [path]
  })
}

function zip(dir) {
  const local = []
  const central = []
  let offset = 0
  const time = 0, date = (2026 - 1980) << 9 | 1 << 5 | 1
  for (const path of files(dir)) {
    const name = Buffer.from(relative(dir, path).split('\\').join('/'))
    const data = readFileSync(path)
    const packed = deflateRawSync(data, { level: 9 })
    const crc = crc32(data)
    const head = Buffer.alloc(30)
    head.writeUInt32LE(0x04034b50, 0)
    head.writeUInt16LE(20, 4)
    head.writeUInt16LE(0x0800, 6)
    head.writeUInt16LE(8, 8)
    head.writeUInt16LE(time, 10)
    head.writeUInt16LE(date, 12)
    head.writeUInt32LE(crc, 14)
    head.writeUInt32LE(packed.length, 18)
    head.writeUInt32LE(data.length, 22)
    head.writeUInt16LE(name.length, 26)
    local.push(head, name, packed)
    const entry = Buffer.alloc(46)
    entry.writeUInt32LE(0x02014b50, 0)
    entry.writeUInt16LE(20, 4)
    entry.writeUInt16LE(20, 6)
    entry.writeUInt16LE(0x0800, 8)
    entry.writeUInt16LE(8, 10)
    entry.writeUInt16LE(time, 12)
    entry.writeUInt16LE(date, 14)
    entry.writeUInt32LE(crc, 16)
    entry.writeUInt32LE(packed.length, 20)
    entry.writeUInt32LE(data.length, 24)
    entry.writeUInt16LE(name.length, 28)
    entry.writeUInt32LE(offset, 42)
    central.push(entry, name)
    offset += head.length + name.length + packed.length
  }
  const size = central.reduce((n, b) => n + b.length, 0)
  const end = Buffer.alloc(22)
  end.writeUInt32LE(0x06054b50, 0)
  end.writeUInt16LE(central.length / 2, 8)
  end.writeUInt16LE(central.length / 2, 10)
  end.writeUInt32LE(size, 12)
  end.writeUInt32LE(offset, 16)
  return Buffer.concat([...local, ...central, end])
}

console.log(`built ${relative(root, join(dist, 'chrome'))}, ${relative(root, join(dist, 'firefox'))} and their zips`)
