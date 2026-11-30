// The xterm.js half of Terminal, in its own chunk.
import { useEffect, useRef } from 'react'
import { Terminal as XTerm } from '@xterm/xterm'
import type { ITheme } from '@xterm/xterm'
import { FitAddon } from '@xterm/addon-fit'
import { SearchAddon } from '@xterm/addon-search'
import { WebLinksAddon } from '@xterm/addon-web-links'
import '@xterm/xterm/css/xterm.css'
import { useThemeVersion } from '../lib/theme-version'
import type { TerminalProps } from './Terminal'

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

function themeFor(mode: 'light' | 'dark'): ITheme {
  const css = getComputedStyle(document.documentElement)
  const v = (name: string) => css.getPropertyValue(name).trim()
  if (mode === 'dark') {
    return { ...darkPalette, background: v('--code-bg'), foreground: v('--code-ink'), cursor: v('--accent'), cursorAccent: v('--code-bg'), selectionBackground: 'rgba(96, 165, 250, 0.35)' }
  }
  return { ...lightPalette, background: v('--surface'), foreground: v('--ink'), cursor: v('--accent'), cursorAccent: v('--surface'), selectionBackground: 'rgba(37, 99, 235, 0.22)' }
}

type Server = { type?: string; sessionId?: string; user?: string; error?: string; code?: string; message?: string }

// A monospace stack with CJK monospace fallbacks, so that Chinese cells keep their width.
const cjkMono = '"Sarasa Mono SC", "Noto Sans Mono CJK SC", "Source Han Mono SC", "PingFang SC", "Microsoft YaHei UI", monospace'

export default function XTermView({ machine, watch, csrf, account, fontSize = 13, connectKey = 0, label, failedText, onEvent, onHandle }: TerminalProps) {
  const host = useRef<HTMLDivElement>(null)
  const term = useRef<XTerm | null>(null)
  const fit = useRef<FitAddon | null>(null)
  const socket = useRef<WebSocket | null>(null)
  const events = useRef(onEvent)
  events.current = onEvent
  const theme = useThemeVersion()

  // The terminal itself, once.
  useEffect(() => {
    const el = host.current
    if (!el) return
    allowStyleAttributes()
    const css = getComputedStyle(document.documentElement)
    const t = new XTerm({
      fontFamily: (css.getPropertyValue('--font-mono').trim() || 'monospace') + ', ' + cjkMono,
      fontSize,
      cursorBlink: true,
      scrollback: 5000,
      allowProposedApi: true,
      theme: themeFor(theme),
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
    const data = t.onData(text => send(encoder.encode(text)))
    const binary = t.onBinary(text => send(Uint8Array.from(text, c => c.charCodeAt(0) & 0xff)))
    const resize = t.onResize(({ cols, rows }) => {
      const ws = socket.current
      if (ws && ws.readyState === WebSocket.OPEN) ws.send(JSON.stringify({ type: 'resize', cols, rows }))
    })
    const observer = new ResizeObserver(() => {
      if (watch) return // a watched session keeps its own size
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
      paste: text => t.paste(text),
    })
    return () => {
      onHandle?.(null)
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

  useEffect(() => {
    if (term.current) term.current.options.theme = themeFor(theme)
  }, [theme])

  useEffect(() => {
    const t = term.current
    if (!t) return
    t.options.fontSize = fontSize
    try {
      fit.current?.fit()
    } catch {
      // Not laid out yet.
    }
  }, [fontSize])

  // Watching a live session: its output as it comes, at its size; nothing typed goes anywhere.
  useEffect(() => {
    const t = term.current
    if (!t || !watch) return
    t.reset()
    t.options.disableStdin = true
    const report = events.current ?? (() => undefined)
    report({ status: 'connecting' })
    const proto = location.protocol === 'https:' ? 'wss:' : 'ws:'
    const ws = new WebSocket(`${proto}//${location.host}/api/v1/sessions/${encodeURIComponent(watch)}/live`)
    let opened = false
    let ended = false
    ws.onopen = () => { opened = true }
    ws.onmessage = event => {
      let msg: { type?: string; data?: string; cols?: number; rows?: number }
      try {
        msg = JSON.parse(String(event.data))
      } catch {
        return
      }
      if (msg.type === 'header') {
        if (msg.cols && msg.rows) t.resize(msg.cols, msg.rows)
        report({ status: 'connected', sessionId: watch })
      } else if (msg.type === 'o' && msg.data) {
        t.write(msg.data)
      } else if (msg.type === 'r' && msg.data) {
        const [c, r] = msg.data.split('x').map(Number)
        if (c && r) t.resize(c, r)
      } else if (msg.type === 'end') {
        ended = true
        report({ status: 'closed', sessionId: watch })
      }
    }
    ws.onerror = () => {
      if (!opened) report({ status: 'error', error: { text: failedText } })
    }
    ws.onclose = () => {
      if (opened && !ended) report({ status: 'closed', sessionId: watch })
    }
    return () => {
      ws.onclose = null
      ws.onerror = null
      ws.close()
    }
  }, [watch, connectKey, failedText])

  // One connection per machine, account and connectKey.
  useEffect(() => {
    const t = term.current
    if (!t || watch) return
    try {
      fit.current?.fit()
    } catch {
      // Not laid out yet.
    }
    t.reset()
    const report = events.current ?? (() => undefined)
    report({ status: 'connecting' })
    const proto = location.protocol === 'https:' ? 'wss:' : 'ws:'
    const query = new URLSearchParams({ csrf, cols: String(t.cols), rows: String(t.rows) })
    if (account) query.set('account', account)
    const ws = new WebSocket(`${proto}//${location.host}/console/api/v1/machines/${encodeURIComponent(machine)}/terminal?${query}`)
    ws.binaryType = 'arraybuffer'
    socket.current = ws
    let opened = false
    let failed = false
    let session: string | undefined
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
        report({ status: 'connected', sessionId: session, user: msg.user })
        t.focus()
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
  }, [machine, watch, csrf, account, connectKey, failedText])

  return <div className="terminal" ref={host} />
}
