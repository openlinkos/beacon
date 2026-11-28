// Zero-dependency VT100 / xterm-256color terminal emulator state machine.
// Supports ANSI 16/256/TrueColor SGR, cursor positioning, scroll regions,
// alternate screen buffer (?1049h/l), bracketed paste (?2004h/l), DECCKM
// application cursor keys (?1h/l), UTF-8 decoding and CJK double-width cells.

export type TermCell = {
  ch: string
  fg: string
  bg: string
  bold: boolean
  dim: boolean
  italic: boolean
  underline: boolean
  inverse: boolean
  wide: boolean
  continuation: boolean
}

const ANSI_PALETTE = [
  '#1e293b', '#ef4444', '#10b981', '#f59e0b', '#3b82f6', '#a855f7', '#06b6d4', '#e2e8f0',
  '#64748b', '#f87171', '#34d399', '#fbbf24', '#60a5fa', '#c084fc', '#22d3ee', '#f8fafc',
]

function color256(n: number): string {
  if (n < 0 || n > 255) return ''
  if (n < 16) return ANSI_PALETTE[n]
  if (n < 232) {
    const idx = n - 16
    const r = Math.floor(idx / 36)
    const g = Math.floor((idx % 36) / 6)
    const b = idx % 6
    const v = (x: number) => (x === 0 ? 0 : 55 + x * 40)
    return `rgb(${v(r)},${v(g)},${v(b)})`
  }
  const gray = 8 + (n - 232) * 10
  return `rgb(${gray},${gray},${gray})`
}

function isWideCodePoint(cp: number): boolean {
  return (
    cp >= 0x1100 && (
      cp <= 0x115f ||
      cp === 0x2329 || cp === 0x232a ||
      (cp >= 0x2e80 && cp <= 0xa4cf && cp !== 0x303f) ||
      (cp >= 0xac00 && cp <= 0xd7a3) ||
      (cp >= 0xf900 && cp <= 0xfaff) ||
      (cp >= 0xfe10 && cp <= 0xfe19) ||
      (cp >= 0xfe30 && cp <= 0xfe6f) ||
      (cp >= 0xff00 && cp <= 0xff60) ||
      (cp >= 0xffe0 && cp <= 0xffe6) ||
      (cp >= 0x1f300 && cp <= 0x1f9ff) ||
      (cp >= 0x20000 && cp <= 0x3fffd)
    )
  )
}

function blankCell(bg = ''): TermCell {
  return { ch: ' ', fg: '', bg, bold: false, dim: false, italic: false, underline: false, inverse: false, wide: false, continuation: false }
}

function blankRow(cols: number, bg = ''): TermCell[] {
  const row: TermCell[] = new Array(cols)
  for (let i = 0; i < cols; i++) row[i] = blankCell(bg)
  return row
}

export class VT100 {
  cols: number
  rows: number
  grid: TermCell[][]
  scrollback: TermCell[][] = []
  maxScrollback = 1500
  cx = 0
  cy = 0
  savedCx = 0
  savedCy = 0
  scrollTop = 0
  scrollBottom: number
  cursorVisible = true
  appCursorKeys = false
  bracketedPaste = false
  title = ''

  private altGrid: TermCell[][] | null = null
  private altCx = 0
  private altCy = 0
  private wrapPending = false

  // Current graphic rendition
  private fg = ''
  private bg = ''
  private bold = false
  private dim = false
  private italic = false
  private underline = false
  private inverse = false

  // Parser state
  private state: 'ground' | 'esc' | 'csi' | 'osc' | 'osc_esc' | 'charset' = 'ground'
  private csiBuf = ''
  private oscBuf = ''
  private decoder = new TextDecoder('utf-8', { fatal: false })

  constructor(cols = 100, rows = 30) {
    this.cols = Math.max(20, cols)
    this.rows = Math.max(5, rows)
    this.scrollBottom = this.rows - 1
    this.grid = Array.from({ length: this.rows }, () => blankRow(this.cols))
  }

  resize(cols: number, rows: number) {
    const nextCols = Math.max(20, cols)
    const nextRows = Math.max(5, rows)
    if (nextCols === this.cols && nextRows === this.rows) return
    const nextGrid: TermCell[][] = Array.from({ length: nextRows }, (_, r) => {
      const next = blankRow(nextCols)
      if (r < this.grid.length) {
        const src = this.grid[r]
        const limit = Math.min(src.length, nextCols)
        for (let c = 0; c < limit; c++) next[c] = { ...src[c] }
      }
      return next
    })
    this.cols = nextCols
    this.rows = nextRows
    this.grid = nextGrid
    this.scrollTop = 0
    this.scrollBottom = nextRows - 1
    this.cx = Math.min(this.cx, nextCols - 1)
    this.cy = Math.min(this.cy, nextRows - 1)
    this.wrapPending = false
  }

  writeBytes(chunk: Uint8Array) {
    const text = this.decoder.decode(chunk, { stream: true })
    if (text) this.write(text)
  }

  write(data: string) {
    for (const ch of data) {
      const code = ch.codePointAt(0) ?? 0
      switch (this.state) {
        case 'ground':
          this.handleGround(ch, code)
          break
        case 'esc':
          this.handleEsc(ch)
          break
        case 'charset':
          this.state = 'ground'
          break
        case 'csi':
          this.handleCSI(ch, code)
          break
        case 'osc':
          if (ch === '\x07') {
            this.finishOSC()
            this.state = 'ground'
          } else if (ch === '\x1b') {
            this.state = 'osc_esc'
          } else {
            this.oscBuf += ch
          }
          break
        case 'osc_esc':
          if (ch === '\\') {
            this.finishOSC()
            this.state = 'ground'
          } else {
            this.state = 'ground'
            this.handleEsc(ch)
          }
          break
      }
    }
  }

  private handleGround(ch: string, code: number) {
    if (ch === '\x1b') {
      this.state = 'esc'
      return
    }
    if (ch === '\r') {
      this.cx = 0
      this.wrapPending = false
      return
    }
    if (ch === '\n' || ch === '\x0b' || ch === '\x0c') {
      this.lineFeed()
      return
    }
    if (ch === '\b') {
      if (this.cx > 0) this.cx--
      this.wrapPending = false
      return
    }
    if (ch === '\t') {
      this.cx = Math.min(this.cols - 1, (Math.floor(this.cx / 8) + 1) * 8)
      this.wrapPending = false
      return
    }
    if (code < 0x20 || code === 0x7f) return

    const wide = isWideCodePoint(code)
    if (this.wrapPending || (wide && this.cx >= this.cols - 1)) {
      if (this.wrapPending) {
        this.cx = 0
        this.lineFeed()
      } else if (wide && this.cx === this.cols - 1) {
        this.grid[this.cy][this.cx] = blankCell(this.bg)
        this.cx = 0
        this.lineFeed()
      }
      this.wrapPending = false
    }

    const row = this.grid[this.cy]
    if (!row) return
    // Clear orphaned wide character halves when overwriting
    if (row[this.cx]?.continuation && this.cx > 0) {
      row[this.cx - 1] = blankCell(this.bg)
    }
    if (row[this.cx]?.wide && this.cx + 1 < this.cols) {
      row[this.cx + 1] = blankCell(this.bg)
    }

    row[this.cx] = {
      ch,
      fg: this.fg,
      bg: this.bg,
      bold: this.bold,
      dim: this.dim,
      italic: this.italic,
      underline: this.underline,
      inverse: this.inverse,
      wide,
      continuation: false,
    }
    if (wide && this.cx + 1 < this.cols) {
      row[this.cx + 1] = { ...blankCell(this.bg), fg: this.fg, inverse: this.inverse, continuation: true }
      if (this.cx + 2 >= this.cols) {
        this.cx = this.cols - 1
        this.wrapPending = true
      } else {
        this.cx += 2
      }
    } else if (this.cx + 1 >= this.cols) {
      this.wrapPending = true
    } else {
      this.cx++
    }
  }

  private handleEsc(ch: string) {
    switch (ch) {
      case '[':
        this.csiBuf = ''
        this.state = 'csi'
        return
      case ']':
        this.oscBuf = ''
        this.state = 'osc'
        return
      case '(':
      case ')':
      case '*':
      case '+':
        this.state = 'charset'
        return
      case '7':
        this.savedCx = this.cx
        this.savedCy = this.cy
        break
      case '8':
        this.cx = Math.min(this.cols - 1, this.savedCx)
        this.cy = Math.min(this.rows - 1, this.savedCy)
        this.wrapPending = false
        break
      case 'D':
        this.lineFeed()
        break
      case 'M':
        this.reverseIndex()
        break
      case 'E':
        this.cx = 0
        this.lineFeed()
        break
      case 'c':
        this.resetAttrs()
        this.scrollTop = 0
        this.scrollBottom = this.rows - 1
        this.grid = Array.from({ length: this.rows }, () => blankRow(this.cols))
        this.cx = 0
        this.cy = 0
        break
    }
    this.state = 'ground'
  }

  private handleCSI(ch: string, code: number) {
    if (code >= 0x40 && code <= 0x7e) {
      this.execCSI(this.csiBuf, ch)
      this.state = 'ground'
    } else if (this.csiBuf.length < 128) {
      this.csiBuf += ch
    } else {
      this.state = 'ground'
    }
  }

  private execCSI(raw: string, final: string) {
    const priv = raw.startsWith('?')
    const body = priv ? raw.slice(1) : raw.startsWith('>') ? raw.slice(1) : raw
    const parts = body === '' ? [] : body.split(';').map(s => (s === '' ? 0 : parseInt(s, 10) || 0))
    const p0 = (def = 1) => (parts[0] && parts[0] > 0 ? parts[0] : def)
    const p1 = (def = 1) => (parts[1] && parts[1] > 0 ? parts[1] : def)

    if (priv) {
      const set = final === 'h'
      if (final !== 'h' && final !== 'l') return
      for (const mode of parts) {
        switch (mode) {
          case 1:
            this.appCursorKeys = set
            break
          case 25:
            this.cursorVisible = set
            break
          case 2004:
            this.bracketedPaste = set
            break
          case 47:
          case 1047:
          case 1049:
            if (set && !this.altGrid) {
              this.altGrid = this.grid
              this.altCx = this.cx
              this.altCy = this.cy
              this.grid = Array.from({ length: this.rows }, () => blankRow(this.cols))
              this.cx = 0
              this.cy = 0
              this.wrapPending = false
            } else if (!set && this.altGrid) {
              this.grid = this.altGrid
              this.altGrid = null
              this.resize(this.cols, this.rows)
              this.cx = Math.min(this.cols - 1, this.altCx)
              this.cy = Math.min(this.rows - 1, this.altCy)
              this.wrapPending = false
            }
            break
        }
      }
      return
    }

    switch (final) {
      case 'A':
        this.cy = Math.max(0, this.cy - p0(1))
        this.wrapPending = false
        break
      case 'B':
      case 'e':
        this.cy = Math.min(this.rows - 1, this.cy + p0(1))
        this.wrapPending = false
        break
      case 'C':
      case 'a':
        this.cx = Math.min(this.cols - 1, this.cx + p0(1))
        this.wrapPending = false
        break
      case 'D':
        this.cx = Math.max(0, this.cx - p0(1))
        this.wrapPending = false
        break
      case 'E':
        this.cy = Math.min(this.rows - 1, this.cy + p0(1))
        this.cx = 0
        this.wrapPending = false
        break
      case 'F':
        this.cy = Math.max(0, this.cy - p0(1))
        this.cx = 0
        this.wrapPending = false
        break
      case 'G':
      case '`':
        this.cx = Math.min(this.cols - 1, Math.max(0, p0(1) - 1))
        this.wrapPending = false
        break
      case 'd':
        this.cy = Math.min(this.rows - 1, Math.max(0, p0(1) - 1))
        this.wrapPending = false
        break
      case 'H':
      case 'f':
        this.cy = Math.min(this.rows - 1, Math.max(0, p0(1) - 1))
        this.cx = Math.min(this.cols - 1, Math.max(0, p1(1) - 1))
        this.wrapPending = false
        break
      case 'J': {
        const mode = parts[0] ?? 0
        if (mode === 0) {
          this.clearRowRange(this.cy, this.cx, this.cols)
          for (let r = this.cy + 1; r < this.rows; r++) this.grid[r] = blankRow(this.cols, this.bg)
        } else if (mode === 1) {
          for (let r = 0; r < this.cy; r++) this.grid[r] = blankRow(this.cols, this.bg)
          this.clearRowRange(this.cy, 0, this.cx + 1)
        } else if (mode === 2 || mode === 3) {
          for (let r = 0; r < this.rows; r++) this.grid[r] = blankRow(this.cols, this.bg)
          if (mode === 3) this.scrollback = []
        }
        break
      }
      case 'K': {
        const mode = parts[0] ?? 0
        if (mode === 0) this.clearRowRange(this.cy, this.cx, this.cols)
        else if (mode === 1) this.clearRowRange(this.cy, 0, this.cx + 1)
        else if (mode === 2) this.grid[this.cy] = blankRow(this.cols, this.bg)
        break
      }
      case 'L': {
        const n = Math.min(this.scrollBottom - this.cy + 1, p0(1))
        for (let i = 0; i < n; i++) {
          this.grid.splice(this.scrollBottom, 1)
          this.grid.splice(this.cy, 0, blankRow(this.cols, this.bg))
        }
        break
      }
      case 'M': {
        const n = Math.min(this.scrollBottom - this.cy + 1, p0(1))
        for (let i = 0; i < n; i++) {
          this.grid.splice(this.cy, 1)
          this.grid.splice(this.scrollBottom, 0, blankRow(this.cols, this.bg))
        }
        break
      }
      case 'P': {
        const n = p0(1)
        const row = this.grid[this.cy]
        row.splice(this.cx, n)
        while (row.length < this.cols) row.push(blankCell(this.bg))
        break
      }
      case '@': {
        const n = p0(1)
        const row = this.grid[this.cy]
        for (let i = 0; i < n; i++) row.splice(this.cx, 0, blankCell(this.bg))
        row.length = this.cols
        break
      }
      case 'X':
        this.clearRowRange(this.cy, this.cx, Math.min(this.cols, this.cx + p0(1)))
        break
      case 'S':
        for (let i = 0; i < p0(1); i++) this.scrollUp()
        break
      case 'T':
        for (let i = 0; i < p0(1); i++) this.scrollDown()
        break
      case 'r': {
        const top = Math.max(0, p0(1) - 1)
        const bot = Math.min(this.rows - 1, (parts[1] && parts[1] > 0 ? parts[1] : this.rows) - 1)
        if (top < bot) {
          this.scrollTop = top
          this.scrollBottom = bot
          this.cx = 0
          this.cy = 0
          this.wrapPending = false
        }
        break
      }
      case 's':
        this.savedCx = this.cx
        this.savedCy = this.cy
        break
      case 'u':
        this.cx = Math.min(this.cols - 1, this.savedCx)
        this.cy = Math.min(this.rows - 1, this.savedCy)
        this.wrapPending = false
        break
      case 'm':
        this.applySGR(parts.length ? parts : [0])
        break
    }
  }

  private applySGR(codes: number[]) {
    for (let i = 0; i < codes.length; i++) {
      const c = codes[i]
      if (c === 0) {
        this.resetAttrs()
      } else if (c === 1) {
        this.bold = true
      } else if (c === 2) {
        this.dim = true
      } else if (c === 3) {
        this.italic = true
      } else if (c === 4) {
        this.underline = true
      } else if (c === 7) {
        this.inverse = true
      } else if (c === 22) {
        this.bold = false
        this.dim = false
      } else if (c === 23) {
        this.italic = false
      } else if (c === 24) {
        this.underline = false
      } else if (c === 27) {
        this.inverse = false
      } else if (c >= 30 && c <= 37) {
        this.fg = ANSI_PALETTE[c - 30 + (this.bold ? 8 : 0)]
      } else if (c === 39) {
        this.fg = ''
      } else if (c >= 40 && c <= 47) {
        this.bg = ANSI_PALETTE[c - 40]
      } else if (c === 49) {
        this.bg = ''
      } else if (c >= 90 && c <= 97) {
        this.fg = ANSI_PALETTE[c - 90 + 8]
      } else if (c >= 100 && c <= 107) {
        this.bg = ANSI_PALETTE[c - 100 + 8]
      } else if (c === 38 || c === 48) {
        const isFg = c === 38
        const mode = codes[i + 1]
        if (mode === 5 && i + 2 < codes.length) {
          const col = color256(codes[i + 2])
          if (isFg) this.fg = col
          else this.bg = col
          i += 2
        } else if (mode === 2 && i + 4 < codes.length) {
          const col = `rgb(${codes[i + 2]},${codes[i + 3]},${codes[i + 4]})`
          if (isFg) this.fg = col
          else this.bg = col
          i += 4
        }
      }
    }
  }

  private resetAttrs() {
    this.fg = ''
    this.bg = ''
    this.bold = false
    this.dim = false
    this.italic = false
    this.underline = false
    this.inverse = false
  }

  private clearRowRange(r: number, from: number, to: number) {
    const row = this.grid[r]
    if (!row) return
    for (let c = Math.max(0, from); c < Math.min(this.cols, to); c++) {
      row[c] = blankCell(this.bg)
    }
  }

  private lineFeed() {
    if (this.cy === this.scrollBottom) {
      this.scrollUp()
    } else if (this.cy < this.rows - 1) {
      this.cy++
    }
  }

  private reverseIndex() {
    if (this.cy === this.scrollTop) {
      this.scrollDown()
    } else if (this.cy > 0) {
      this.cy--
    }
  }

  private scrollUp() {
    const topRow = this.grid[this.scrollTop]
    if (this.scrollTop === 0 && !this.altGrid && topRow) {
      this.scrollback.push(topRow)
      if (this.scrollback.length > this.maxScrollback) this.scrollback.shift()
    }
    this.grid.splice(this.scrollTop, 1)
    this.grid.splice(this.scrollBottom, 0, blankRow(this.cols, this.bg))
  }

  private scrollDown() {
    this.grid.splice(this.scrollBottom, 1)
    this.grid.splice(this.scrollTop, 0, blankRow(this.cols, this.bg))
  }

  private finishOSC() {
    const semi = this.oscBuf.indexOf(';')
    if (semi < 0) return
    const cmd = this.oscBuf.slice(0, semi)
    const val = this.oscBuf.slice(semi + 1)
    if (cmd === '0' || cmd === '2') this.title = val
  }
}

export function keyEventToSSHInput(e: React.KeyboardEvent, appCursor: boolean): string | null {
  if (e.metaKey && !e.ctrlKey && !e.altKey) return null
  if (e.ctrlKey && !e.altKey && !e.metaKey) {
    const k = e.key.toLowerCase()
    if (k.length === 1 && k >= 'a' && k <= 'z') {
      return String.fromCharCode(k.charCodeAt(0) - 96)
    }
    if (e.key === '[' || e.key === 'Escape') return '\x1b'
    if (e.key === '\\') return '\x1c'
    if (e.key === ']') return '\x1d'
    if (e.key === '^' || e.key === '6') return '\x1e'
    if (e.key === '_' || e.key === '/') return '\x1f'
    if (e.key === ' ') return '\x00'
  }
  const arrowPrefix = appCursor ? '\x1bO' : '\x1b['
  switch (e.key) {
    case 'Enter': return '\r'
    case 'Backspace': return '\x7f'
    case 'Tab': return e.shiftKey ? '\x1b[Z' : '\t'
    case 'Escape': return '\x1b'
    case 'ArrowUp': return arrowPrefix + 'A'
    case 'ArrowDown': return arrowPrefix + 'B'
    case 'ArrowRight': return arrowPrefix + 'C'
    case 'ArrowLeft': return arrowPrefix + 'D'
    case 'Home': return appCursor ? '\x1bOH' : '\x1b[H'
    case 'End': return appCursor ? '\x1bOF' : '\x1b[F'
    case 'Delete': return '\x1b[3~'
    case 'Insert': return '\x1b[2~'
    case 'PageUp': return '\x1b[5~'
    case 'PageDown': return '\x1b[6~'
    case 'F1': return '\x1bOP'
    case 'F2': return '\x1bOQ'
    case 'F3': return '\x1bOR'
    case 'F4': return '\x1bOS'
    case 'F5': return '\x1b[15~'
    case 'F6': return '\x1b[17~'
    case 'F7': return '\x1b[18~'
    case 'F8': return '\x1b[19~'
    case 'F9': return '\x1b[20~'
    case 'F10': return '\x1b[21~'
    case 'F11': return '\x1b[23~'
    case 'F12': return '\x1b[24~'
  }
  if (e.altKey && e.key.length === 1) {
    return '\x1b' + e.key
  }
  return null
}
