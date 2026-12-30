// The Feishu app, created by scanning. Feishu gives a page for it, shown as a QR code and a link; once a person has
// confirmed there, Beacon has the app and its first recipient, checks it, and says what is left to do in Feishu. The
// server waits, not the page: the dialog may be closed meanwhile. REST: /settings/alerting/feishu-app (POST starts it,
// GET says how far it is, DELETE ends it) and /check, for an app that is there.
import { useEffect, useRef, useState } from 'react'
import { Icon } from '../../icons'
import { api, errorText, say, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { href, Link } from '../../lib/router'
import { copyText, QRCode } from '../../ui'
import { lastAnswer } from './feishu-answer'

type AppStep = { id: string; state: 'done' | 'todo' | 'unknown' | 'optional'; title: string; url?: string; page?: string; error?: string }

type Creation = {
  state: 'none' | 'waiting' | 'connected' | 'denied' | 'expired' | 'failed'
  url?: string // only for whoever started it
  expires?: string
  last_answer?: string // Feishu's, while it waits
  last_answer_at?: string
  started_by?: string
  recipient?: string
  app_id?: string
  error?: string
  checking?: boolean
  steps?: AppStep[]
}

const path = '/settings/alerting/feishu-app'

// useAppCreation is the app being created, followed while the dialog shows it (on). One that was started before and
// still waits is taken up again; how an earlier one ended is not told.
export function useAppCreation(on: boolean, onConnected: () => unknown) {
  const { t } = useI18n()
  const [mine, setMine] = useState(false)
  const [follow, setFollow] = useState(false)
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState('')
  const state = useResource<Creation>(on ? path : null, { interval: follow ? 2000 : undefined })
  const now = state.data
  const open = now?.state === 'waiting' || !!now?.checking
  useEffect(() => setFollow(open), [open])
  const ours = mine || (now?.state === 'waiting' && !!now.url)
  useEffect(() => { if (ours) setMine(true) }, [ours])
  const connected = ours && now?.state === 'connected'
  const told = useRef(onConnected)
  told.current = onConnected
  useEffect(() => { if (connected) void told.current() }, [connected])

  // act does one thing with it, and shows what became of it.
  async function act(call: () => Promise<Creation>, then: boolean) {
    setBusy(true)
    setProblem('')
    try {
      state.setData(await call())
      setMine(then)
    } catch (err) {
      setProblem(errorText(err))
    } finally {
      setBusy(false)
    }
  }
  const ended = !ours ? '' : now?.state === 'denied' ? t('Creation was cancelled in Feishu.')
    : now?.state === 'expired' ? t('Nobody confirmed in time.')
      : now?.state === 'failed' ? say(now.error ?? '') : ''
  return {
    busy, connected,
    problem: problem || ended,
    waiting: ours && now?.state === 'waiting' && !!now.url ? now : undefined,
    other: !ours && now?.state === 'waiting' ? now.started_by : undefined, // who else creates one
    now: ours ? now : undefined,
    start: (body: { domain: string; recipient: string; replace?: boolean }) => act(() => api.post<Creation>(path, body), true),
    stop: () => act(() => api.del<Creation>(path), false),
    check: () => act(() => api.post<Creation>(path + '/check'), true),
  }
}

// AppPage is Feishu's page to confirm on, as a QR code and as a link, and under it what Feishu last answered and when.
// The time changes every few seconds, so it is outside of what a screen reader reads out: a new answer is, the time not.
export function AppPage({ now }: { now: Creation }) {
  const { t, format } = useI18n()
  const url = now.url ?? ''
  const answer = lastAnswer(t, now.last_answer)
  return (
    <>
      <div className="qr-block app-page" role="status">
        <QRCode text={url} label={t('QR code to create the app')} />
        <div className="qr-secret">
          <p>{t('Scan with Feishu and confirm there.')}</p>
          <a className="button btn-sm" href={url} target="_blank" rel="noopener noreferrer"><Icon name="external-link" size="xs" /><span>{t('Open in browser')}</span></a>
          <button type="button" className="button btn-sm" onClick={() => void copyText(url, t('Copied'))}><Icon name="copy" size="xs" /><span>{t('Copy link')}</span></button>
          {now.expires && <small>{t('Valid until {when}', { when: format.time(now.expires) })}</small>}
        </div>
      </div>
      {answer && <p className="app-answer muted-text"><span role="status">{answer}</span>{' · ' + format.moment(now.last_answer_at)}</p>}
    </>
  )
}

// AppSteps are what the app needs, each as Beacon found it, with the page where a person does it.
export function AppSteps({ steps }: { steps: AppStep[] }) {
  const { t } = useI18n()
  return (
    <ol className="app-steps">
      {steps.map((s, i) => (
        <li key={s.id} data-state={s.state}>
          {s.state === 'done'
            ? <span className="mon-step-done"><Icon name="check-circle" size="sm" /><span className="sr-only">{t('Done')}</span></span>
            : <span className="mon-step-mark" aria-hidden="true">{i + 1}</span>}
          <span className="app-step">
            <span>{s.state === 'optional' ? t('{field} (optional)', { field: s.title }) : s.title}</span>
            {s.error && <small>{say(s.error)}</small>}
          </span>
          {s.url && <a className="button btn-sm" href={s.url} target="_blank" rel="noopener noreferrer" aria-label={t('Open {name}', { name: s.title })}><Icon name="external-link" size="xs" /><span>{t('Open')}</span></a>}
          {s.page && <Link className="button btn-sm" href={href(s.page)} aria-label={t('Open {name}', { name: s.title })}>{t('Open')}</Link>}
        </li>
      ))}
    </ol>
  )
}
