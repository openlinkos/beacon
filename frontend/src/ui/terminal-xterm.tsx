// The xterm.js half of Terminal, in its own chunk.
import { useEffect, useRef } from 'react'
import { Terminal as XTerm } from '@xterm/xterm'
import type { ITheme } from '@xterm/xterm'
import { FitAddon } from '@xterm/addon-fit'
import { SearchAddon } from '@xterm/addon-search'
import { WebLinksAddon } from '@xterm/addon-web-links'
import '@xterm/xterm/css/xterm.css'
import { addShell } from '../lib/panels'
import { terminalFonts } from '../lib/terminal-prefs'
import type { TerminalFont, TerminalTheme } from '../lib/terminal-prefs'
import { useThemeVersion } from '../lib/theme-version'
import { fitShown } from './terminal-fit'
import type { TerminalEvent, TerminalPerson, TerminalProps } from './Terminal'

// Beacon's pages allow no inline style (Content-Security-Policy style-src 'self'), and xterm's DOM
// renderer colours cells with style attributes and sets its theme and sizes in <style> elements, which
// it makes while it opens. So a style attribute is set through the CSSOM instead (element.style, which
// the policy allows and which means the same), and the <style> elements made while the terminal opens
// are inert stand-ins whose text goes into a constructed style sheet the document adopts.
let styleAttributesPatched = false

function allowStyleAttributes() {
  if (styleAttributesPatched) return
  styleAttributesPatched = true
  const setAttribute = Element.prototype.setAttribute
  Element.prototype.setAttribute = function (this: Element, name: string, value: string) {
    if (name === 'style' && this instanceof HTMLElement) {
      this.style.cssText = value
      return
    }
    setAttribute.call(this, name, value)
  }
}

// openWithAdoptedStyles runs open, giving the <style> elements it makes as <template>s (inert, never
// shown, never checked against the policy) whose text feeds one adopted style sheet; it returns the
// way to drop the sheet.
function openWithAdoptedStyles(open: () => void): () => void {
  const sheet = new CSSStyleSheet()
  document.adoptedStyleSheets = [...document.adoptedStyleSheets, sheet]
  const texts: string[] = []
  const createElement = document.createElement
  document.createElement = function (this: Document, tag: string, options?: ElementCreationOptions) {
    if (tag.toLowerCase() !== 'style') return createElement.call(this, tag, options)
    const stand = createElement.call(this, 'template', options)
    const at = texts.push('') - 1
    Object.defineProperty(stand, 'textContent', {
      configurable: true,
      get: () => texts[at],
      set: (value: unknown) => {
        texts[at] = String(value ?? '')
        sheet.replaceSync(texts.join('\n'))
      },
    })
    return stand
  } as typeof document.createElement
  try {
    open()
  } finally {
    document.createElement = createElement
  }
  return () => {
    document.adoptedStyleSheets = document.adoptedStyleSheets.filter(s => s !== sheet)
  }
}

const darkPalette = {
  black: '#2c2e32', red: '#f0795b', green: '#7fcfa6', yellow: '#e3bd74', blue: '#8fb8e8', magenta: '#c9a2e6', cyan: '#82cbd2', white: '#d6d7da',
  brightBlack: '#7d8086', brightRed: '#ff9b80', brightGreen: '#a5e3c3', brightYellow: '#f2d598', brightBlue: '#b3d1f5', brightMagenta: '#dfc1f5', brightCyan: '#a8e0e6', brightWhite: '#edeef0',
}
const lightPalette = {
  black: '#0f172a', red: '#b91c1c', green: '#047857', yellow: '#a16207', blue: '#1d4ed8', magenta: '#7e22ce', cyan: '#0e7490', white: '#cbd5e1',
  brightBlack: '#475569', brightRed: '#dc2626', brightGreen: '#059669', brightYellow: '#ca8a04', brightBlue: '#2563eb', brightMagenta: '#9333ea', brightCyan: '#0891b2', brightWhite: '#f1f5f9',
}

// The solarized palette (Ethan Schoonover's), as terminals map it.
const solarized = {
  black: '#073642', red: '#dc322f', green: '#859900', yellow: '#b58900', blue: '#268bd2', magenta: '#d33682', cyan: '#2aa198', white: '#eee8d5',
  brightBlack: '#002b36', brightRed: '#cb4b16', brightGreen: '#586e75', brightYellow: '#657b83', brightBlue: '#839496', brightMagenta: '#6c71c4', brightCyan: '#93a1a1', brightWhite: '#fdf6e3',
}

// The themes a person may choose instead of following the console's.
const fixedThemes: Record<Exclude<TerminalTheme, ''>, ITheme> = {
  'dark': { ...darkPalette, background: '#0c0d0f', foreground: '#d6d7da', cursor: '#edeef0', cursorAccent: '#0c0d0f', selectionBackground: 'rgba(237, 238, 240, 0.2)' },
  'light': { ...lightPalette, background: '#ffffff', foreground: '#0f172a', cursor: '#2563eb', cursorAccent: '#ffffff', selectionBackground: 'rgba(37, 99, 235, 0.22)' },
  'solarized-dark': { ...solarized, background: '#002b36', foreground: '#839496', cursor: '#93a1a1', cursorAccent: '#002b36', selectionBackground: 'rgba(147, 161, 161, 0.3)' },
  'solarized-light': { ...solarized, background: '#fdf6e3', foreground: '#657b83', cursor: '#586e75', cursorAccent: '#fdf6e3', selectionBackground: 'rgba(88, 110, 117, 0.25)' },
  'high-contrast': {
    black: '#000000', red: '#ff6b6b', green: '#5dff5d', yellow: '#ffff55', blue: '#6cb6ff', magenta: '#ff79ff', cyan: '#5dffff', white: '#ffffff',
    brightBlack: '#bfbfbf', brightRed: '#ff9e9e', brightGreen: '#a8ffa8', brightYellow: '#ffffa8', brightBlue: '#a8d4ff', brightMagenta: '#ffb3ff', brightCyan: '#a8ffff', brightWhite: '#ffffff',
    background: '#000000', foreground: '#ffffff', cursor: '#ffff00', cursorAccent: '#000000', selectionBackground: '#ffff00', selectionForeground: '#000000',
  },
}

function themeFor(mode: 'light' | 'dark', chosen?: TerminalTheme): ITheme {
  if (chosen) return fixedThemes[chosen] ?? themeFor(mode)
  const css = getComputedStyle(document.documentElement)
  const v = (name: string) => css.getPropertyValue(name).trim()
  if (mode === 'dark') {
    return { ...darkPalette, background: v('--code-bg'), foreground: v('--ink'), cursor: v('--accent'), cursorAccent: v('--code-bg'), selectionBackground: 'rgba(96, 165, 250, 0.35)' }
  }
  return { ...lightPalette, background: v('--surface'), foreground: v('--ink'), cursor: v('--accent'), cursorAccent: v('--surface'), selectionBackground: 'rgba(37, 99, 235, 0.22)' }
}

type Server = {
  type?: string; sessionId?: string; user?: string; error?: string; code?: string; message?: string
  participants?: TerminalPerson[]
}

// Followed is what the live view and a shared session's WebSocket send: the header, the session's
// events, and for a share the person's own place, or why they could not join.
type Followed = {
  type?: string; data?: string; cols?: number; rows?: number; code?: string; error?: string
  participants?: TerminalPerson[]; you?: TerminalPerson
  session?: { machine: string; account?: string; agent: string; principal?: string; pty?: boolean }
}

// A monospace stack with CJK monospace fallbacks, so that Chinese cells keep their width.
const cjkMono = '"Sarasa Mono SC", "Noto Sans Mono CJK SC", "Source Han Mono SC", "PingFang SC", "Microsoft YaHei UI", monospace'

// fontFor is the CSS font stack of a chosen font: the font, then the console's monospace.
function fontFor(chosen?: TerminalFont): string {
  const css = getComputedStyle(document.documentElement)
  const base = (css.getPropertyValue('--font-mono').trim() || 'monospace') + ', ' + cjkMono
  const font = terminalFonts.find(f => f.value === chosen)
  return font ? font.stack + ', ' + base : base
}

// Kubernetes' channels, as a pod's exec speaks them: the first byte of each binary message.
const chanStdin = 0
const chanStdout = 1
const chanStderr = 2
const chanError = 3
const chanResize = 4

// kubeFrame is data on channel ch.
function kubeFrame(ch: number, data: Uint8Array): Uint8Array {
  const out = new Uint8Array(data.length + 1)
  out[0] = ch
  out.set(data, 1)
  return out
}

// exitOf reads the error channel's Status: the exit status, or why the command failed.
function exitOf(text: string): { exit?: number; message?: string } {
  try {
    const st = JSON.parse(text) as { status?: string; message?: string; details?: { causes?: { reason?: string; message?: string }[] } }
    if (st.status === 'Success') return { exit: 0 }
    const code = st.details?.causes?.find(c => c.reason === 'ExitCode')?.message
    if (code !== undefined && !Number.isNaN(Number(code))) return { exit: Number(code) }
    return { message: st.message }
  } catch {
    return { message: text.trim() }
  }
}

export default function XTermView({ machine, watch, join, pod, csrf, account, fontSize = 13, fontFamily, theme: chosenTheme, copyOnSelect = false, connectKey = 0, label, failedText, onEvent, onHandle, onInput }: TerminalProps) {
  const host = useRef<HTMLDivElement>(null)
  const frame = useRef<HTMLDivElement>(null)
  const term = useRef<XTerm | null>(null)
  const fit = useRef<FitAddon | null>(null)
  const socket = useRef<WebSocket | null>(null)
  const channels = useRef(false) // the socket speaks Kubernetes' channels (a shell in a pod)
  const events = useRef(onEvent)
  events.current = onEvent
  const failure = useRef(failedText) // its words change with the language, which must not end a session
  failure.current = failedText
  const inputs = useRef(onInput)
  inputs.current = onInput
  const copying = useRef(copyOnSelect)
  copying.current = copyOnSelect
  // follows: a session someone else opened, watched or joined, at its own size; readOnly: nothing typed
  // here goes anywhere (watching, or a share the person may only watch through)
  const follows = useRef(!!(watch || join))
  follows.current = !!(watch || join)
  const readOnly = useRef(follows.current)
  const theme = useThemeVersion()

  // The terminal itself, once.
  useEffect(() => {
    const el = host.current
    if (!el) return
    allowStyleAttributes()
    const t = new XTerm({
      fontFamily: fontFor(fontFamily),
      fontSize,
      cursorBlink: true,
      scrollback: 5000,
      allowProposedApi: true,
      theme: themeFor(theme, chosenTheme),
      screenReaderMode: false,
    })
    const fitAddon = new FitAddon()
    const search = new SearchAddon()
    t.loadAddon(fitAddon)
    t.loadAddon(search)
    t.loadAddon(new WebLinksAddon((_e, uri) => { window.open(uri, '_blank', 'noopener,noreferrer') }))
    const dropStyles = openWithAdoptedStyles(() => t.open(el))
    t.textarea?.setAttribute('aria-label', label)
    term.current = t
    fit.current = fitAddon
    const encoder = new TextEncoder()
    const send = (bytes: Uint8Array) => {
      const ws = socket.current
      if (ws && ws.readyState === WebSocket.OPEN && bytes.length) ws.send(channels.current ? kubeFrame(chanStdin, bytes) : bytes)
    }
    const pasteText = (text: string) => {
      if (!readOnly.current) t.paste(text) // bracketed when the program asked for it; onData sends it
    }
    const data = t.onData(text => {
      send(encoder.encode(text))
      inputs.current?.(text)
    })
    const binary = t.onBinary(text => send(Uint8Array.from(text, c => c.charCodeAt(0) & 0xff)))
    // With copy on select, what is selected goes to the clipboard, and a right click pastes, as PuTTY does;
    // the browser's own menu stays where the clipboard cannot be read (an address without https).
    const selected = t.onSelectionChange(() => {
      const text = copying.current ? t.getSelection() : ''
      if (text) void navigator.clipboard?.writeText(text).catch(() => undefined)
    })
    const rightClick = (e: MouseEvent) => {
      if (!copying.current || readOnly.current || !navigator.clipboard?.readText) return
      e.preventDefault()
      navigator.clipboard.readText().then(pasteText).catch(() => undefined)
    }
    el.addEventListener('contextmenu', rightClick)
    const resize = t.onResize(({ cols, rows }) => {
      const ws = socket.current
      if (!ws || ws.readyState !== WebSocket.OPEN) return
      if (channels.current) ws.send(kubeFrame(chanResize, encoder.encode(JSON.stringify({ Width: cols, Height: rows }))))
      else ws.send(JSON.stringify({ type: 'resize', cols, rows }))
    })
    // A tab put in the background has no size: it keeps its own until shown, and is fitted then.
    const observer = new ResizeObserver(() => {
      if (follows.current) return // a watched or joined session keeps its own size
      fitShown(fitAddon, el)
    })
    observer.observe(el)
    onHandle?.({
      focus: () => t.focus(),
      findNext: text => search.findNext(text),
      findPrevious: text => search.findPrevious(text),
      clearSearch: () => search.clearDecorations(),
      paste: text => pasteText(text),
      send: text => {
        if (!readOnly.current) send(encoder.encode(text))
      },
    })
    return () => {
      onHandle?.(null)
      observer.disconnect()
      data.dispose()
      binary.dispose()
      selected.dispose()
      el.removeEventListener('contextmenu', rightClick)
      resize.dispose()
      t.dispose()
      dropStyles()
      term.current = null
      fit.current = null
    }
  }, [])

  // A theme of the person's own paints the frame too (the console's own leaves it to the page).
  useEffect(() => {
    const th = themeFor(theme, chosenTheme)
    if (term.current) term.current.options.theme = th
    const el = frame.current
    if (!el) return
    el.style.backgroundColor = chosenTheme ? th.background ?? '' : ''
  }, [theme, chosenTheme])

  useEffect(() => {
    const t = term.current
    if (!t) return
    t.options.fontSize = fontSize
    t.options.fontFamily = fontFor(fontFamily)
    if (!follows.current) fitShown(fit.current, host.current)
  }, [fontSize, fontFamily])

  // Watching a live session, or joining one someone shared: its output as it comes, at its size, from the
  // current screen, with a line when someone joins or leaves. Watching, nothing typed goes anywhere;
  // joined through a share to type, with a shell of one's own there, what is typed goes to the machine.
  const joinSession = join?.session ?? ''
  const joinShare = join?.share ?? ''
  const joinCode = join?.code ?? ''
  useEffect(() => {
    const t = term.current
    const live = watch || joinSession
    if (!t || !live) return
    t.reset()
    t.options.disableStdin = true
    readOnly.current = true
    const report = events.current ?? (() => undefined)
    report({ status: 'connecting' })
    const proto = location.protocol === 'https:' ? 'wss:' : 'ws:'
    const path = watch
      ? `/api/v1/sessions/${encodeURIComponent(watch)}/live`
      : `/api/v1/sessions/${encodeURIComponent(joinSession)}/shares/${encodeURIComponent(joinShare)}/join?` +
        new URLSearchParams(joinCode ? { csrf, code: joinCode } : { csrf })
    const ws = new WebSocket(`${proto}//${location.host}${path}`)
    ws.binaryType = 'arraybuffer'
    if (!watch) socket.current = ws // what a participant types goes up this socket
    let opened = false
    let ended = false
    let failed = false
    let state: TerminalEvent = { status: 'connected', sessionId: live }
    ws.onopen = () => { opened = true }
    ws.onmessage = event => {
      let msg: Followed
      try {
        msg = JSON.parse(String(event.data)) as Followed
      } catch {
        return
      }
      if (msg.type === 'header') {
        if (msg.cols && msg.rows) t.resize(msg.cols, msg.rows)
        const s = msg.session
        t.options.convertEol = !!s && !s.pty // without a terminal on the machine, a line ends with a line feed alone
        state = {
          status: 'connected', sessionId: live, participants: msg.participants ?? [], you: msg.you,
          session: s ? { machine: s.machine, account: s.account, agent: s.agent, principal: s.principal } : undefined,
        }
        if (msg.you) {
          if (msg.you.mode === 'type') {
            readOnly.current = false
            t.options.disableStdin = false
            t.focus()
          }
        }
        report(state)
      } else if (msg.type === 'o' && msg.data) {
        t.write(msg.data)
      } else if (msg.type === 'r' && msg.data) {
        const [c, r] = msg.data.split('x').map(Number)
        if (c && r) t.resize(c, r)
      } else if (msg.type === 'n' && msg.data) {
        t.write('\r\n' + msg.data + '\r\n')
      } else if (msg.type === 'p') {
        state = { ...state, participants: msg.participants ?? [] }
        report(state)
      } else if (msg.type === 'end') {
        ended = true
        readOnly.current = true
        t.options.disableStdin = true
        report({ ...state, status: 'closed' })
      } else if (msg.type === 'error') {
        failed = true
        report({ status: 'error', sessionId: live, error: { text: failure.current, code: msg.code, technical: msg.error } })
      }
    }
    ws.onerror = () => {
      if (!opened && !failed) {
        failed = true
        report({ status: 'error', error: { text: failure.current } })
      }
    }
    ws.onclose = () => {
      readOnly.current = true
      t.options.disableStdin = true
      if (opened && !ended && !failed) report({ ...state, status: 'closed' })
    }
    return () => {
      ws.onclose = null
      ws.onerror = null
      ws.close()
      if (socket.current === ws) socket.current = null
    }
  }, [watch, joinSession, joinShare, joinCode, csrf, connectKey])

  // A shell in a pod: one exec per pod, container, command and connectKey, recorded by Beacon's proxy.
  const podKey = pod ? JSON.stringify(pod) : ''
  useEffect(() => {
    const t = term.current
    if (!t || !pod || watch || joinSession) return
    readOnly.current = false
    t.options.disableStdin = false
    fitShown(fit.current, host.current)
    t.reset()
    const report = events.current ?? (() => undefined)
    report({ status: 'connecting' })
    const proto = location.protocol === 'https:' ? 'wss:' : 'ws:'
    const query = new URLSearchParams({ stdin: 'true', stdout: 'true', stderr: 'true', tty: 'true', csrf })
    if (pod.container) query.set('container', pod.container)
    for (const word of pod.command) query.append('command', word)
    const path = `/api/v1/kubernetes/clusters/${encodeURIComponent(pod.cluster)}/proxy/api/v1/namespaces/${encodeURIComponent(pod.namespace)}` +
      `/pods/${encodeURIComponent(pod.pod)}/exec?${query}`
    const ws = new WebSocket(`${proto}//${location.host}${path}`, ['v5.channel.k8s.io', 'v4.channel.k8s.io'])
    ws.binaryType = 'arraybuffer'
    socket.current = ws
    channels.current = true
    const encoder = new TextEncoder()
    const decoder = new TextDecoder()
    let opened = false
    let failed = false
    let exit: number | undefined
    let ended = () => {}
    ws.onopen = () => {
      opened = true
      ended = addShell()
      ws.send(kubeFrame(chanResize, encoder.encode(JSON.stringify({ Width: t.cols, Height: t.rows }))))
      report({ status: 'connected' })
      t.focus()
    }
    ws.onmessage = event => {
      if (!(event.data instanceof ArrayBuffer)) return
      const bytes = new Uint8Array(event.data)
      if (bytes.length === 0) return
      const data = bytes.subarray(1)
      switch (bytes[0]) {
        case chanStdout:
        case chanStderr:
          t.write(data)
          break
        case chanError: {
          const st = exitOf(decoder.decode(data))
          if (st.exit !== undefined) exit = st.exit
          else if (st.message) {
            failed = true
            report({ status: 'error', error: { text: st.message } })
          }
        }
      }
    }
    ws.onerror = () => {
      if (!opened && !failed) {
        failed = true
        report({ status: 'error', error: { text: failure.current } })
      }
    }
    ws.onclose = () => {
      ended()
      readOnly.current = true
      t.options.disableStdin = true
      if (!failed) report({ status: 'closed', exit })
    }
    return () => {
      ended()
      ws.onclose = null
      ws.onerror = null
      ws.close()
      if (socket.current === ws) socket.current = null
      channels.current = false
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [podKey, watch, joinSession, csrf, connectKey])

  // One connection per machine, account and connectKey.
  useEffect(() => {
    const t = term.current
    if (!t || pod || watch || joinSession) return
    readOnly.current = false
    fitShown(fit.current, host.current)
    t.reset()
    const report = events.current ?? (() => undefined)
    report({ status: 'connecting' })
    const proto = location.protocol === 'https:' ? 'wss:' : 'ws:'
    const query = new URLSearchParams({ csrf, cols: String(t.cols), rows: String(t.rows) })
    if (account) query.set('account', account)
    const ws = new WebSocket(`${proto}//${location.host}/api/v1/machines/${encodeURIComponent(machine)}/terminal?${query}`)
    ws.binaryType = 'arraybuffer'
    socket.current = ws
    let opened = false
    let failed = false
    let session: string | undefined
    let ready: TerminalEvent = { status: 'connected' } // as it was when ready, for who joined to change
    let people: TerminalPerson[] | undefined
    const now = (): TerminalEvent => ({ ...ready, participants: people })
    let ended = () => {}
    ws.onopen = () => { opened = true }
    ws.onmessage = event => {
      if (event.data instanceof ArrayBuffer) {
        t.write(new Uint8Array(event.data))
        return
      }
      let msg: Server
      try {
        msg = JSON.parse(String(event.data)) as Server
      } catch {
        return
      }
      session = msg.sessionId ?? session
      if (msg.type === 'ready') {
        ended = addShell()
        ready = { status: 'connected', sessionId: session, user: msg.user }
        report(now())
        t.focus()
      } else if (msg.type === 'participants') {
        people = msg.participants ?? []
        report(now())
      } else if (msg.type === 'error') {
        failed = true
        report({ status: 'error', sessionId: session, error: { text: msg.message || failure.current, code: msg.code, technical: msg.error } })
      } else if (msg.type === 'exit') {
        report({ status: 'closed', sessionId: session })
      }
    }
    ws.onerror = () => {
      // Refused before it opened (signed out, or no permission): say so rather than show a blank screen.
      if (!opened && !failed) {
        failed = true
        report({ status: 'error', error: { text: failure.current } })
      }
    }
    ws.onclose = () => {
      ended()
      if (!failed) report({ status: 'closed', sessionId: session })
    }
    return () => {
      ended()
      ws.onclose = null
      ws.onerror = null
      ws.close()
      if (socket.current === ws) socket.current = null
    }
  }, [machine, podKey, watch, joinSession, csrf, account, connectKey])

  return (
    <div className="terminal-frame" ref={frame}>
      <div className="terminal" ref={host} />
    </div>
  )
}
