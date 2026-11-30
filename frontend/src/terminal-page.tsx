// The browser terminal on one machine: a recorded SSH session as the signed-in person, with the way to
// the session's record, reconnecting, the font size, finding text and full screen.
import { useRef, useState } from 'react'
import { PageHeading, Signal } from './components'
import { Icon } from './icons'
import { useT } from './lib/i18n'
import { Link } from './navigation'
import { Terminal } from './ui/Terminal'
import type { TerminalEvent, TerminalHandle } from './ui/Terminal'

const fontSizes = [11, 12, 13, 14, 16, 18, 20]
const fontKey = 'beacon-terminal-font'

function storedFont(): number {
  const n = Number(localStorage.getItem(fontKey))
  return fontSizes.includes(n) ? n : 13
}

export function TerminalPage({ machine, csrf }: { machine: string; csrf: string }) {
  const t = useT()
  const handle = useRef<TerminalHandle | null>(null)
  const [state, setState] = useState<TerminalEvent>({ status: 'connecting' })
  const [connectKey, setConnectKey] = useState(0)
  const [fullscreen, setFullscreen] = useState(false)
  const [fontSize, setFontSize] = useState(storedFont)
  const [finding, setFinding] = useState(false)
  const [needle, setNeedle] = useState('')

  const { status, sessionId, user, error } = state
  const tone = status === 'connected' ? 'success' : status === 'connecting' ? 'info' : 'danger'
  const statusLabel = status === 'connected' ? t('Connected') : status === 'connecting' ? t('Connecting…') : t('Disconnected')

  function changeFont(step: number) {
    const next = fontSizes[Math.max(0, Math.min(fontSizes.length - 1, fontSizes.indexOf(fontSize) + step))]
    setFontSize(next)
    try {
      localStorage.setItem(fontKey, String(next))
    } catch {
      // The size lasts for this page only.
    }
  }

  return (
    <div className={`term-stage${fullscreen ? ' is-fullscreen' : ''}`}>
      <PageHeading
        title={user ? `${user}@${machine}` : machine}
        backHref={`/workspace/machines/${encodeURIComponent(machine)}`}
        backLabel={machine}
        crumb={t('Browser terminal')}
        badge={<Signal tone={tone} pulse={status === 'connected'}>{statusLabel}</Signal>}
        actions={
          <>
            {sessionId && (
              <Link className="button" href={`/workspace/sessions/${encodeURIComponent(sessionId)}`}>
                <Icon name="history" size="xs" />
                <span>{t('This session')}</span>
              </Link>
            )}
            {status !== 'connected' && status !== 'connecting' && (
              <button type="button" className="button primary" onClick={() => setConnectKey(n => n + 1)}>
                <Icon name="refresh-cw" size="xs" />
                <span>{t('Reconnect')}</span>
              </button>
            )}
            <div className="button-group" role="group" aria-label={t('Font size')}>
              <button type="button" className="button icon-only" onClick={() => changeFont(-1)} aria-label={t('Smaller text')} disabled={fontSize === fontSizes[0]}>
                <Icon name="minus" size="xs" />
              </button>
              <span className="button-group-value" aria-live="polite">{fontSize}px</span>
              <button type="button" className="button icon-only" onClick={() => changeFont(1)} aria-label={t('Larger text')} disabled={fontSize === fontSizes[fontSizes.length - 1]}>
                <Icon name="plus" size="xs" />
              </button>
            </div>
            <button type="button" className="button icon-only" aria-pressed={finding} aria-label={t('Find')} onClick={() => setFinding(f => !f)}>
              <Icon name="search" size="xs" />
            </button>
            <button type="button" className="button" onClick={() => setFullscreen(f => !f)}>
              <Icon name={fullscreen ? 'minimize' : 'maximize'} size="xs" />
              <span>{fullscreen ? t('Exit full screen') : t('Full screen')}</span>
            </button>
          </>
        }
      />

      {error && (
        <div className="operation-error terminal-error" role="alert">
          <strong>{error.text}</strong>
          {error.technical && <small className="error-technical">{error.technical}</small>}
        </div>
      )}

      {finding && (
        <form
          className="term-find"
          role="search"
          onSubmit={e => { e.preventDefault(); handle.current?.findNext(needle) }}
        >
          <input
            type="search"
            autoFocus
            value={needle}
            placeholder={t('Find in the terminal')}
            aria-label={t('Find in the terminal')}
            onChange={e => { setNeedle(e.target.value); handle.current?.findNext(e.target.value) }}
            onKeyDown={e => {
              if (e.key === 'Escape') {
                setFinding(false)
                handle.current?.clearSearch()
                handle.current?.focus()
              }
            }}
          />
          <button type="button" className="button btn-sm icon-only" aria-label={t('Previous match')} onClick={() => handle.current?.findPrevious(needle)}>
            <Icon name="chevron-up" size="xs" />
          </button>
          <button type="submit" className="button btn-sm icon-only" aria-label={t('Next match')}>
            <Icon name="chevron-down" size="xs" />
          </button>
        </form>
      )}

      <div className="term-viewport">
        <Terminal
          machine={machine}
          csrf={csrf}
          fontSize={fontSize}
          connectKey={connectKey}
          label={t('SSH terminal on {machine}', { machine })}
          failedText={t('The browser terminal could not open a session on the machine')}
          onEvent={setState}
          onHandle={h => { handle.current = h }}
        />
      </div>
    </div>
  )
}
