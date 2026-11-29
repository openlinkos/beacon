import { useEffect, useRef, useState } from 'react'
import type { Label } from './api'
import { PageHeading, Signal } from './components'
import { Icon } from './icons'
import { Link } from './navigation'
import { VT100, keyEventToSSHInput } from './vt100'
import type { TermCell } from './vt100'

function renderRowSegments(row: TermCell[], cursorCol: number, focused: boolean) {
  const nodes: React.ReactNode[] = []
  let i = 0
  while (i < row.length) {
    const cell = row[i]
    if (cell.continuation) {
      i++
      continue
    }
    const isCursor = i === cursorCol
    if (isCursor) {
      const fg = cell.inverse ? (cell.bg || '#0b1120') : (cell.fg || '#e2e8f0')
      const bg = cell.inverse ? (cell.fg || '#e2e8f0') : cell.bg
      nodes.push(
        <span
          key={i}
          className={`term-cursor${focused ? ' is-focused' : ''}`}
          style={{ color: fg, backgroundColor: bg || undefined }}
        >
          {cell.ch}
        </span>,
      )
      i += cell.wide ? 2 : 1
      continue
    }

    // Batch adjacent cells sharing identical styling into a single span for fast React reconciliation
    let text = cell.ch
    let next = i + (cell.wide ? 2 : 1)
    while (next < row.length && next !== cursorCol) {
      const c2 = row[next]
      if (c2.continuation) {
        next++
        continue
      }
      if (
        c2.fg !== cell.fg ||
        c2.bg !== cell.bg ||
        c2.bold !== cell.bold ||
        c2.dim !== cell.dim ||
        c2.italic !== cell.italic ||
        c2.underline !== cell.underline ||
        c2.inverse !== cell.inverse
      ) {
        break
      }
      text += c2.ch
      next += c2.wide ? 2 : 1
    }

    const hasStyle = cell.fg || cell.bg || cell.bold || cell.dim || cell.italic || cell.underline || cell.inverse
    if (!hasStyle) {
      nodes.push(text)
    } else {
      const fg = cell.inverse ? (cell.bg || '#090d16') : cell.fg
      const bg = cell.inverse ? (cell.fg || '#e2e8f0') : cell.bg
      nodes.push(
        <span
          key={i}
          style={{
            color: fg || undefined,
            backgroundColor: bg || undefined,
            fontWeight: cell.bold ? 700 : undefined,
            opacity: cell.dim ? 0.65 : undefined,
            fontStyle: cell.italic ? 'italic' : undefined,
            textDecoration: cell.underline ? 'underline' : undefined,
          }}
        >
          {text}
        </span>,
      )
    }
    i = next
  }
  return nodes
}

export function TerminalPage({ machine, csrf, t }: { machine: string; csrf: string; t: Label }) {
  const viewportRef = useRef<HTMLDivElement>(null)
  const inputRef = useRef<HTMLTextAreaElement>(null)
  const measureRef = useRef<HTMLSpanElement>(null)
  const wsRef = useRef<WebSocket | null>(null)
  const vtRef = useRef<VT100>(new VT100(100, 30))
  const composingRef = useRef(false)

  const [, setTick] = useState(0)
  const [status, setStatus] = useState<'connecting' | 'connected' | 'closed' | 'error'>('connecting')
  const [errorMsg, setErrorMsg] = useState<{ text: string; technical?: string } | null>(null)
  const [sessionId, setSessionId] = useState('')
  const [osUser, setOsUser] = useState('')
  const [focused, setFocused] = useState(true)
  const [fullscreen, setFullscreen] = useState(false)
  const [connectSeq, setConnectSeq] = useState(0)

  function computeDimensions(): { cols: number; rows: number } {
    const vp = viewportRef.current
    const probe = measureRef.current
    if (!vp || !probe) return { cols: 100, rows: 30 }
    const rect = probe.getBoundingClientRect()
    const charW = rect.width / 10 || 8.4
    const lineH = rect.height || 19
    const padX = 28
    const padY = 24
    const cols = Math.max(40, Math.min(300, Math.floor((vp.clientWidth - padX) / charW)))
    const rows = Math.max(12, Math.min(120, Math.floor((vp.clientHeight - padY) / lineH)))
    return { cols, rows }
  }

  function sendText(text: string) {
    const ws = wsRef.current
    if (!ws || ws.readyState !== WebSocket.OPEN || !text) return
    ws.send(new TextEncoder().encode(text))
  }

  useEffect(() => {
    const { cols, rows } = computeDimensions()
    const vt = new VT100(cols, rows)
    vtRef.current = vt
    setStatus('connecting')
    setErrorMsg(null)
    setSessionId('')

    const proto = location.protocol === 'https:' ? 'wss:' : 'ws:'
    const wsURL = `${proto}//${location.host}/console/api/v1/machines/${encodeURIComponent(machine)}/terminal?csrf=${encodeURIComponent(csrf)}&cols=${cols}&rows=${rows}`
    const ws = new WebSocket(wsURL)
    ws.binaryType = 'arraybuffer'
    wsRef.current = ws

    let raf = 0
    const scheduleRender = () => {
      if (raf) return
      raf = requestAnimationFrame(() => {
        raf = 0
        setTick(n => n + 1)
      })
    }

    ws.onmessage = event => {
      if (event.data instanceof ArrayBuffer) {
        vt.writeBytes(new Uint8Array(event.data))
        scheduleRender()
        return
      }
      if (typeof event.data === 'string') {
        try {
          // The server names the session sessionId and says what failed in error (terminal.go).
          const msg = JSON.parse(event.data) as { type?: string; sessionId?: string; user?: string; error?: string; message?: string }
          if (msg.type === 'ready') {
            setStatus('connected')
            if (msg.sessionId) setSessionId(msg.sessionId)
            if (msg.user) setOsUser(msg.user)
            inputRef.current?.focus()
          } else if (msg.type === 'error') {
            setStatus('error')
            if (msg.sessionId) setSessionId(msg.sessionId)
            setErrorMsg({ text: msg.message || t('terminalFailed'), technical: msg.error })
          } else if (msg.type === 'exit') {
            if (msg.sessionId) setSessionId(msg.sessionId)
            setStatus('closed')
          }
        } catch {
          // Ignore malformed control payloads
        }
      }
    }

    let opened = false
    ws.onopen = () => { opened = true }
    ws.onerror = () => {
      // Refused before it opened (signed out, or no permission): say so rather than show a blank screen.
      if (!opened) setErrorMsg(cur => cur || { text: t('terminalFailed') })
      setStatus(prev => (prev === 'connected' ? 'closed' : 'error'))
    }
    ws.onclose = () => {
      setStatus(prev => (prev === 'error' ? 'error' : 'closed'))
    }

    const observer = new ResizeObserver(() => {
      const next = computeDimensions()
      if (next.cols !== vt.cols || next.rows !== vt.rows) {
        vt.resize(next.cols, next.rows)
        if (ws.readyState === WebSocket.OPEN) {
          ws.send(JSON.stringify({ type: 'resize', cols: next.cols, rows: next.rows }))
        }
        scheduleRender()
      }
    })
    if (viewportRef.current) observer.observe(viewportRef.current)

    return () => {
      if (raf) cancelAnimationFrame(raf)
      observer.disconnect()
      ws.close()
    }
  }, [machine, csrf, connectSeq])

  const vt = vtRef.current
  const tone = status === 'connected' ? 'success' : status === 'connecting' ? 'info' : 'danger'
  const statusLabel = status === 'connected' ? t('terminalConnected') : status === 'connecting' ? t('terminalConnecting') : t('terminalClosed')

  return (
    <div className={`term-stage${fullscreen ? ' is-fullscreen' : ''}`}>
      <PageHeading
        title={osUser ? `${osUser}@${machine}` : machine}
        backHref={`/workspace/machines/${encodeURIComponent(machine)}`}
        backLabel={machine}
        crumb={t('browserTerminal')}
        badge={<Signal tone={tone} pulse={status === 'connected'}>{statusLabel}</Signal>}
        actions={
          <>
            {sessionId && (
              <Link className="button" href={`/workspace/sessions/${encodeURIComponent(sessionId)}`}>
                <Icon name="history" size="xs" />
                <span>{t('thisSession')}</span>
              </Link>
            )}
            {status !== 'connected' && status !== 'connecting' && (
              <button type="button" className="button primary" onClick={() => setConnectSeq(n => n + 1)}>
                <Icon name="refresh-cw" size="xs" />
                <span>{t('terminalReconnect')}</span>
              </button>
            )}
            <button type="button" className="button" onClick={() => setFullscreen(f => !f)}>
              <Icon name={fullscreen ? 'minimize' : 'maximize'} size="xs" />
              <span>{fullscreen ? t('exitFullscreen') : t('terminalFullscreen')}</span>
            </button>
          </>
        }
      />

      {errorMsg && (
        <div className="operation-error terminal-error" role="alert">
          <strong>{errorMsg.text}</strong>
          {errorMsg.technical && <small className="error-technical">{errorMsg.technical}</small>}
        </div>
      )}

      <div
        ref={viewportRef}
        className="term-viewport"
        onClick={() => {
          const sel = window.getSelection()?.toString()
          if (!sel) inputRef.current?.focus()
        }}
      >
        <span ref={measureRef} className="term-measure" aria-hidden="true">MMMMMMMMMM</span>
        <textarea
          ref={inputRef}
          className="term-hidden-input"
          aria-label={`SSH terminal ${machine}`}
          autoCapitalize="off"
          autoComplete="off"
          autoCorrect="off"
          spellCheck={false}
          onFocus={() => setFocused(true)}
          onBlur={() => setFocused(false)}
          onCompositionStart={() => { composingRef.current = true }}
          onCompositionEnd={e => {
            composingRef.current = false
            if (e.data) sendText(e.data)
            e.currentTarget.value = ''
          }}
          onChange={e => {
            if (composingRef.current) return
            const val = e.currentTarget.value
            if (val) {
              sendText(val)
              e.currentTarget.value = ''
            }
          }}
          onKeyDown={e => {
            if (composingRef.current) return
            if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'c' && window.getSelection()?.toString()) {
              return
            }
            const seq = keyEventToSSHInput(e, vt.appCursorKeys)
            if (seq !== null) {
              e.preventDefault()
              sendText(seq)
            }
          }}
          onPaste={e => {
            e.preventDefault()
            const pasted = e.clipboardData.getData('text')
            if (!pasted) return
            if (vt.bracketedPaste) {
              sendText(`\x1b[200~${pasted}\x1b[201~`)
            } else {
              sendText(pasted)
            }
          }}
        />
        <pre className="term-screen" aria-live="off">
          {vt.grid.map((row, rIdx) => (
            <div className="term-row" key={rIdx}>
              {renderRowSegments(row, vt.cursorVisible && status === 'connected' && rIdx === vt.cy ? vt.cx : -1, focused)}
            </div>
          ))}
        </pre>
      </div>
    </div>
  )
}
