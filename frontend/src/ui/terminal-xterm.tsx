// The xterm.js half of Terminal, in its own chunk.
import { useEffect, useRef, useState } from 'react'
import { Terminal as XTerm } from '@xterm/xterm'
import type { ITheme } from '@xterm/xterm'
import { FitAddon } from '@xterm/addon-fit'
import { SearchAddon } from '@xterm/addon-search'
import { WebLinksAddon } from '@xterm/addon-web-links'
import '@xterm/xterm/css/xterm.css'
import { useI18n } from '../lib/i18n'
import { terminalFonts } from '../lib/terminal-prefs'
import type { TerminalFont, TerminalTheme } from '../lib/terminal-prefs'
import { useThemeVersion } from '../lib/theme-version'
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
  black: '#1e293b', red: '#f87171', green: '#34d399', yellow: '#fbbf24', blue: '#60a5fa', magenta: '#c084fc', cyan: '#22d3ee', white: '#e2e8f0',
  brightBlack: '#64748b', brightRed: '#fca5a5', brightGreen: '#6ee7b7', brightYellow: '#fde68a', brightBlue: '#93c5fd', brightMagenta: '#d8b4fe', brightCyan: '#67e8f9', brightWhite: '#f8fafc',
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
  'dark': { ...darkPalette, background: '#0f172a', foreground: '#e2e8f0', cursor: '#60a5fa', cursorAccent: '#0f172a', selectionBackground: 'rgba(96, 165, 250, 0.35)' },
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
    return { ...darkPalette, background: v('--code-bg'), foreground: v('--code-ink'), cursor: v('--accent'), cursorAccent: v('--code-bg'), selectionBackground: 'rgba(96, 165, 250, 0.35)' }
  }
  return { ...lightPalette, background: v('--surface'), foreground: v('--ink'), cursor: v('--accent'), cursorAccent: v('--surface'), selectionBackground: 'rgba(37, 99, 235, 0.22)' }
}

type Server = {
  type?: string; sessionId?: string; user?: string; error?: string; code?: string; message?: string; copy?: boolean; paste?: boolean; watermark?: string; by?: string; reason?: string
  participants?: TerminalPerson[]
}

// Followed is what the live view and a shared session's WebSocket send: the header, the session's
// events, and for a share the person's own place and what they may do, or why they could not join.
type Followed = {
  type?: string; data?: string; cols?: number; rows?: number; code?: string; error?: string
  participants?: TerminalPerson[]; you?: TerminalPerson; copy?: boolean; paste?: boolean; watermark?: string
  locked?: { by: string; reason?: string }
  session?: { machine: string; account?: string; agent: string; principal?: string }
}

// Watermark is the person's name, the session and the time, faint over the terminal: whoever photographs
// the screen photographs who it was. It takes no clicks and no selection.
function Watermark({ name, session }: { name: string; session: string }) {
  const { format } = useI18n()
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    const id = window.setInterval(() => setNow(Date.now()), 30_000)
    return () => window.clearInterval(id)
  }, [])
  const text = [name, format.dateTime(now), session].filter(Boolean).join(' · ')
  return (
    <div className="terminal-watermark" aria-hidden="true">
      {Array.from({ length: 24 }, (_, i) => <span key={i}>{text}</span>)}
    </div>
  )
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

export default function XTermView({ machine, watch, join, csrf, account, fontSize = 13, fontFamily, theme: chosenTheme, connectKey = 0, label, failedText, onEvent, onHandle, onInput, onRefused }: TerminalProps) {
  const host = useRef<HTMLDivElement>(null)
  const frame = useRef<HTMLDivElement>(null)
  const term = useRef<XTerm | null>(null)
  const fit = useRef<FitAddon | null>(null)
  const socket = useRef<WebSocket | null>(null)
  const events = useRef(onEvent)
  events.current = onEvent
  const inputs = useRef(onInput)
  inputs.current = onInput
  const refused = useRef(onRefused)
  refused.current = onRefused
  const allow = useRef({ copy: true, paste: true }) // as the server says when the session is ready
  // follows: a session someone else opened, watched or joined, at its own size; readOnly: nothing typed
  // here goes anywhere (watching, or a share the person may only watch through)
  const follows = useRef(!!(watch || join))
  follows.current = !!(watch || join)
  const readOnly = useRef(follows.current)
  const [mark, setMark] = useState<{ name: string; session: string } | null>(null)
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
      if (ws && ws.readyState === WebSocket.OPEN && bytes.length) ws.send(bytes)
    }
    // A paste goes as a message of its own, which the server lets through only when the rules allow it.
    const sendPaste = (text: string) => {
      const ws = socket.current
      if (ws && ws.readyState === WebSocket.OPEN && text) ws.send(JSON.stringify({ type: 'paste', data: text }))
    }
    let pasting = false
    const pasteText = (text: string) => {
      if (!allow.current.paste) {
        refused.current?.('paste')
        return
      }
      pasting = true
      try {
        t.paste(text) // bracketed when the program asked for it; onData sends it, as a paste
      } finally {
        pasting = false
      }
    }
    const data = t.onData(text => {
      if (pasting) sendPaste(text)
      else send(encoder.encode(text))
      inputs.current?.(text, pasting)
    })
    const onPaste = (e: ClipboardEvent) => {
      if (readOnly.current) return
      e.preventDefault()
      e.stopPropagation()
      const text = e.clipboardData?.getData('text/plain') ?? ''
      if (text) pasteText(text)
      else if (!allow.current.paste) refused.current?.('paste')
    }
    const onCopy = (e: ClipboardEvent) => {
      if (allow.current.copy) return
      e.preventDefault()
      e.stopPropagation()
      refused.current?.('copy')
    }
    el.addEventListener('paste', onPaste, true)
    el.addEventListener('copy', onCopy, true)
    el.addEventListener('cut', onCopy, true)
    const binary = t.onBinary(text => send(Uint8Array.from(text, c => c.charCodeAt(0) & 0xff)))
    const resize = t.onResize(({ cols, rows }) => {
      const ws = socket.current
      if (ws && ws.readyState === WebSocket.OPEN) ws.send(JSON.stringify({ type: 'resize', cols, rows }))
    })
    const observer = new ResizeObserver(() => {
      if (follows.current) return // a watched or joined session keeps its own size
      try {
        fitAddon.fit()
      } catch {
        // Not laid out yet.
      }
    })
    observer.observe(el)
    onHandle?.({
      focus: () => t.focus(),
      findNext: text => search.findNext(text),
      findPrevious: text => search.findPrevious(text),
      clearSearch: () => search.clearDecorations(),
      paste: text => pasteText(text),
      send: (text, paste) => {
        if (readOnly.current) return
        if (!paste) send(encoder.encode(text))
        else if (allow.current.paste) sendPaste(text)
        else refused.current?.('paste')
      },
    })
    return () => {
      onHandle?.(null)
      el.removeEventListener('paste', onPaste, true)
      el.removeEventListener('copy', onCopy, true)
      el.removeEventListener('cut', onCopy, true)
      observer.disconnect()
      data.dispose()
      binary.dispose()
      resize.dispose()
      t.dispose()
      dropStyles()
      term.current = null
      fit.current = null
    }
  }, [])

  // A theme of the person's own paints the frame too (the console's own leaves it to the page), and the
  // watermark in its ink, so that it stays faint but legible on it.
  useEffect(() => {
    const th = themeFor(theme, chosenTheme)
    if (term.current) term.current.options.theme = th
    const el = frame.current
    if (!el) return
    el.style.backgroundColor = chosenTheme ? th.background ?? '' : ''
    if (chosenTheme && th.foreground) el.style.setProperty('--terminal-ink', th.foreground)
    else el.style.removeProperty('--terminal-ink')
  }, [theme, chosenTheme])

  useEffect(() => {
    const t = term.current
    if (!t) return
    t.options.fontSize = fontSize
    t.options.fontFamily = fontFor(fontFamily)
    try {
      fit.current?.fit()
    } catch {
      // Not laid out yet.
    }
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
    allow.current = { copy: true, paste: true }
    setMark(null)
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
        state = {
          status: 'connected', sessionId: live, participants: msg.participants ?? [], you: msg.you,
          locked: msg.locked ? { by: msg.locked.by, reason: msg.locked.reason } : undefined,
          session: s ? { machine: s.machine, account: s.account, agent: s.agent, principal: s.principal } : undefined,
        }
        if (msg.you) {
          allow.current = { copy: msg.copy !== false, paste: msg.paste === true }
          state = { ...state, copy: allow.current.copy, paste: allow.current.paste }
          setMark(msg.watermark ? { name: msg.watermark, session: live } : null)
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
      } else if (msg.type === 'l') {
        state = { ...state, locked: msg.locked ? { by: msg.locked.by, reason: msg.locked.reason } : undefined }
        report(state)
      } else if (msg.type === 'end') {
        ended = true
        readOnly.current = true
        t.options.disableStdin = true
        report({ ...state, status: 'closed' })
      } else if (msg.type === 'error') {
        failed = true
        report({ status: 'error', sessionId: live, error: { text: failedText, code: msg.code, technical: msg.error } })
      }
    }
    ws.onerror = () => {
      if (!opened && !failed) {
        failed = true
        report({ status: 'error', error: { text: failedText } })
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
  }, [watch, joinSession, joinShare, joinCode, csrf, connectKey, failedText])

  // One connection per machine, account and connectKey.
  useEffect(() => {
    const t = term.current
    if (!t || watch || joinSession) return
    readOnly.current = false
    try {
      fit.current?.fit()
    } catch {
      // Not laid out yet.
    }
    t.reset()
    allow.current = { copy: true, paste: true }
    setMark(null)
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
    let ready: TerminalEvent = { status: 'connected' } // as it was when ready, for the lock and who joined to change
    let locked: TerminalEvent['locked']
    let people: TerminalPerson[] | undefined
    const now = (): TerminalEvent => ({ ...ready, locked, participants: people })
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
        allow.current = { copy: msg.copy !== false, paste: msg.paste !== false }
        setMark(msg.watermark ? { name: msg.watermark, session: session ?? '' } : null)
        ready = { status: 'connected', sessionId: session, user: msg.user, copy: allow.current.copy, paste: allow.current.paste }
        report(now())
        t.focus()
      } else if (msg.type === 'locked') {
        locked = { by: msg.by ?? '', reason: msg.reason }
        report(now())
      } else if (msg.type === 'unlocked') {
        locked = undefined
        report(now())
      } else if (msg.type === 'participants') {
        people = msg.participants ?? []
        report(now())
      } else if (msg.type === 'error') {
        failed = true
        report({ status: 'error', sessionId: session, error: { text: msg.message || failedText, code: msg.code, technical: msg.error } })
      } else if (msg.type === 'exit') {
        report({ status: 'closed', sessionId: session })
      }
    }
    ws.onerror = () => {
      // Refused before it opened (signed out, or no permission): say so rather than show a blank screen.
      if (!opened && !failed) {
        failed = true
        report({ status: 'error', error: { text: failedText } })
      }
    }
    ws.onclose = () => {
      if (!failed) report({ status: 'closed', sessionId: session })
    }
    return () => {
      ws.onclose = null
      ws.onerror = null
      ws.close()
      if (socket.current === ws) socket.current = null
    }
  }, [machine, watch, joinSession, csrf, account, connectKey, failedText])

  return (
    <div className="terminal-frame" ref={frame}>
      <div className="terminal" ref={host} />
      {mark && <Watermark name={mark.name} session={mark.session} />}
    </div>
  )
}
