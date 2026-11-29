import { useEffect, useState } from 'react'
import type { FormEvent, ReactNode } from 'react'
import type { AlertData, Filter, Label, Tone } from './api'
import { APIError, mutate } from './api'
import { Empty, Loading, Modal, PageHeading, PagerBar, Signal, useConfirm } from './components'
import { Icon } from './icons'
import { Link, navigate } from './navigation'
import { useResource } from './resources'

type AlertsPage = Omit<AlertData, 'views'> & {
  views: (Filter & { Key: string })[]
  drill: { active: boolean; ends?: string; canStart: boolean }
}

type OutcomeRow = {
  id: string
  group: string
  title: string
  service: string
  severity: string
  severityTone: Tone
  started: string
  resolved: string
  duration: string
  verification?: string
  participants?: string[]
  exercise?: boolean
}

type OutcomesData = {
  outcomes: OutcomeRow[]
  nextBefore: string
}

type OutcomeTime = { Text: string; ISO: string }

type OutcomeCheck = { Summary: string; By: string; Via: string; Kind: string; At: string; ISO: string; Phase: string }

type OutcomeDetail = {
  id: string
  title: string
  L: Record<string, string>
  Incident: {
    Service: string
    Severity: string
    SeverityTone: Tone
    Started: string
    Resolved: string
    Duration: string
    Exercise: boolean
    ExerciseRun: string
  }
  Alert: string
  Latest: OutcomeCheck | null
  PassingCheck: OutcomeCheck | null
  HumanAck: { By: string; Via: string; At: string; ISO: string } | null
  Participation: { By: string; Via: string; Kind: string; Action: string; At: string; ISO: string }[] | null
  Sessions: { ID: string; Href: string; Agent: string; Via: string; Machine: string; Started: string; Duration: string }[] | null
  Deliveries: {
    Hook: string
    Event: string
    Status: string
    Tone: Tone
    Delivery: OutcomeTime
    Started: OutcomeTime
    Report: OutcomeTime
    Run: { Title: string; Status: string; Tone: Tone; Exit: string } | null
  }[] | null
}

type SilencesData = {
  silences: {
    id: string
    matches: string
    comment: string
    by: string
    starts: string
    ends: string
    left?: string
    state: string
    tone: Tone
    alert?: string
    alertId?: string
    window?: string
    canExpire: boolean
  }[]
  error: string
  choices: { canCreate: boolean; services: string[]; alertNames: string[] }
}

const emptyAlerts: Record<string, string> = {
  firing: 'noFiringAlerts',
  unacknowledged: 'noUnacknowledgedAlerts',
  silenced: 'noSilencedAlerts',
}

// Alerts lists the firing alerts, all of them, those nobody has acknowledged, or those silenced: one
// filter row and a search. Resolved alerts are incidents, kept in the incident history. An owner
// starts a drill from here, and sees it while it runs.
export function Alerts({ query, csrf, t }: { query: string; csrf: string; t: Label }) {
  const params = new URLSearchParams(query)
  params.delete('tab')
  params.delete('outcome')
  const legacyState = params.get('state')
  const qs = params.toString() ? '?' + params.toString() : ''
  const [rev, setRev] = useState(0)
  const resource = useResource<AlertsPage>('/alerts' + qs, rev)
  const data = resource.data
  const [confirm, confirmDialog] = useConfirm(t)
  const [drillBusy, setDrillBusy] = useState(false)
  const [drillError, setDrillError] = useState('')

  // Resolved and "all" alerts were filters here once; they are the incident history now.
  useEffect(() => {
    if (legacyState === 'resolved' || legacyState === 'all') navigate('/workspace/incidents', true)
  }, [legacyState])

  async function drill(duration: string) {
    await mutate('POST', '/drill', csrf, { duration })
    setRev(n => n + 1)
  }

  function startDrill() {
    setDrillError('')
    confirm({
      title: t('startDrillTitle'),
      consequence: t('startDrillConfirm'),
      confirmLabel: t('startDrill'),
      danger: false,
      run: () => drill('5m'),
    })
  }

  async function endDrill() {
    setDrillBusy(true)
    setDrillError('')
    try {
      await drill('off')
    } catch (err) {
      setDrillError(err instanceof APIError ? err.message : t('failed'))
    } finally {
      setDrillBusy(false)
    }
  }

  function search(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const next = new URLSearchParams(qs)
    next.delete('page')
    const q = new FormData(event.currentTarget).get('q')
    if (typeof q === 'string' && q.trim()) next.set('q', q.trim())
    else next.delete('q')
    const queryStr = next.toString()
    navigate('/workspace/alerts' + (queryStr ? '?' + queryStr : ''))
  }

  let body: ReactNode
  if (resource.error) body = <Empty icon="triangle-alert">{t('loadError')}</Empty>
  else if (!data) body = <Loading t={t} />
  else {
    const alerts = data.alerts ?? []
    const list = data.list
    const active = data.views.find(view => view.On)?.Key || 'firing'
    const filtered = !!list.Query || !!list.Tags?.length
    body = (
      <>
        {data.drill.active && (
          <div className="notice drill-notice" role="status">
            <Signal tone="warning" pulse>{t('drillRunningUntil').replace('{time}', data.drill.ends || '')}</Signal>
            {data.drill.canStart && (
              <button type="button" className="button btn-sm" disabled={drillBusy} onClick={() => void endDrill()}>
                {t('endDrill')}
              </button>
            )}
          </div>
        )}
        {drillError && <div className="operation-error" role="alert">{drillError}</div>}

        <div className="toolbar-row">
          <nav className="segmented-tabs" aria-label={t('filters')}>
            {data.views.map(view => (
              <Link key={view.Key} href={view.Href} aria-current={view.On ? 'page' : undefined}>
                <span>{view.Label}</span>
                {view.Count && view.Count !== '0' && <span className="tab-count">{view.Count}</span>}
              </Link>
            ))}
          </nav>

          <form className="search-bar" role="search" onSubmit={search} key={list.Query}>
            <div className="search-input-wrap">
              <Icon name="search" size="xs" />
              <input type="search" name="q" defaultValue={list.Query} placeholder={list.SearchHint || t('search')} aria-label={t('search')} />
            </div>
            <button className="button" type="submit">{t('search')}</button>
          </form>
        </div>

        {list.Tags?.length ? (
          <div className="filter-tags">
            {list.Tags.map(tag => (
              <Link key={tag.Href} href={tag.Href}>{tag.Label} ×</Link>
            ))}
          </div>
        ) : null}

        {alerts.length ? (
          <div className="panel table-panel">
            <div className="table-scroll">
              <table className="resource-table">
                <thead>
                  <tr>
                    <th scope="col">{t('title')}</th>
                    <th scope="col">{t('severity')}</th>
                    <th scope="col">{t('state')}</th>
                    <th scope="col">{t('service')}</th>
                    <th scope="col">{t('since')}</th>
                    <th scope="col">{t('duration')}</th>
                  </tr>
                </thead>
                <tbody>
                  {alerts.map(row => (
                    <tr key={row.Href}>
                      <td><Link className="row-title" href={row.Href}>{row.Title}</Link></td>
                      <td data-label={t('severity')}><Signal tone={row.SeverityTone}>{row.Severity}</Signal></td>
                      <td data-label={t('state')}>
                        <div className="cell-signals">
                          <Signal tone={row.StateTone} pulse={row.StateTone === 'danger' && !row.Acked && !row.Silenced}>{row.State}</Signal>
                          {row.Acked && <Signal tone="info">{t('acknowledged')}</Signal>}
                          {row.DeviceResponse && <Signal tone="warning">{row.DeviceResponse}</Signal>}
                          {row.Silenced && <Signal>{t('silenced')}</Signal>}
                        </div>
                      </td>
                      <td data-label={t('service')}>{row.Service ? <code className="mono-chip">{row.Service}</code> : '—'}</td>
                      <td data-label={t('since')} className="cell-when">{row.Since}</td>
                      <td data-label={t('duration')} className="cell-when">{row.When || '—'}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
        ) : (
          <Empty icon={active !== 'silenced' && !filtered ? 'check-circle' : 'search'}>
            {t(filtered ? 'noMatches' : emptyAlerts[active] || 'noFiringAlerts')}
          </Empty>
        )}

        <PagerBar list={list} t={t} />
      </>
    )
  }

  return (
    <div className="page-stack">
      <PageHeading
        title={t('alerts')}
        actions={data?.drill.canStart && !data.drill.active ? (
          <button type="button" className="button" onClick={startDrill}>
            <Icon name="zap" size="xs" />
            <span>{t('startDrill')}</span>
          </button>
        ) : undefined}
      />
      {body}
      {confirmDialog}
    </div>
  )
}

// IncidentsView is the history of resolved incidents, newest first.
export function IncidentsView({ query, t }: { query: string; t: Label }) {
  const params = new URLSearchParams(query)
  const severity = params.get('severity') || ''
  const since = params.get('since') || ''
  const before = params.get('before') || ''
  const qs = new URLSearchParams()
  if (severity) qs.set('severity', severity)
  if (since) qs.set('since', since)
  if (before) qs.set('before', before)
  const resource = useResource<OutcomesData>('/incident-outcomes' + (qs.toString() ? '?' + qs.toString() : ''))

  function go(next: Record<string, string>) {
    const out = new URLSearchParams()
    const merged = { severity, since, ...next }
    for (const [k, v] of Object.entries(merged)) if (v) out.set(k, v)
    navigate('/workspace/incidents' + (out.toString() ? '?' + out.toString() : ''))
  }

  let body: ReactNode
  if (resource.error) body = <Empty icon="triangle-alert">{t('loadError')}</Empty>
  else if (!resource.data) body = <Loading t={t} />
  else {
    const rows = resource.data.outcomes ?? []
    const filtered = !!severity || !!since
    body = rows.length ? (
      <div className="panel table-panel">
        <div className="table-scroll">
          <table className="resource-table">
            <thead>
              <tr>
                <th scope="col">{t('incident')}</th>
                <th scope="col">{t('severity')}</th>
                <th scope="col">{t('service')}</th>
                <th scope="col">{t('resolvedAt')}</th>
                <th scope="col">{t('duration')}</th>
                <th scope="col">{t('latestRecheck')}</th>
              </tr>
            </thead>
            <tbody>
              {rows.map(row => (
                <tr key={row.id}>
                  <td>
                    <Link className="row-title" href={`/workspace/incidents/${encodeURIComponent(row.id)}`}>{row.title}</Link>
                    {row.exercise && <span className="row-sub"><Signal tone="info">{t('exercise')}</Signal></span>}
                  </td>
                  <td data-label={t('severity')}><Signal tone={row.severityTone}>{row.severity}</Signal></td>
                  <td data-label={t('service')}>{row.service ? <code className="mono-chip">{row.service}</code> : '—'}</td>
                  <td data-label={t('resolvedAt')} className="cell-when">{row.resolved}</td>
                  <td data-label={t('duration')} className="cell-when">{row.duration}</td>
                  <td data-label={t('latestRecheck')}>{row.verification || <span className="muted-dash">—</span>}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </div>
    ) : (
      <Empty icon="history">{t(filtered ? 'noMatches' : 'noIncidentHistory')}</Empty>
    )
  }

  const next = resource.data?.nextBefore || ''
  return (
    <div className="page-stack">
      <PageHeading title={t('incidents')} />
      <div className="toolbar-row">
        <div className="inline-filters">
          <select value={severity} onChange={e => go({ severity: e.target.value })} aria-label={t('severity')}>
            <option value="">{t('allSeverities')}</option>
            <option value="critical">{t('severityCritical')}</option>
            <option value="warning">{t('severityWarning')}</option>
            <option value="info">{t('severityInfo')}</option>
          </select>
          <select value={since} onChange={e => go({ since: e.target.value })} aria-label={t('resolvedWithin')}>
            <option value="">{t('allRetained')}</option>
            <option value="7d">{t('last7Days')}</option>
            <option value="30d">{t('last30Days')}</option>
          </select>
        </div>
      </div>
      {body}
      {(before || next) && (
        <nav className="pager" aria-label={t('incidents')}>
          <span />
          <div className="pager-btns">
            {before && <button type="button" className="button btn-sm" onClick={() => go({ before: '' })}>{t('newestIncidents')}</button>}
            {next && <button type="button" className="button btn-sm" onClick={() => go({ before: next })}>{t('olderIncidents')}</button>}
          </div>
        </nav>
      )}
    </div>
  )
}

function CheckBlock({ check }: { check: OutcomeCheck }) {
  return (
    <div className="outcome-check">
      <strong>{check.Summary}</strong>
      <span>
        {check.By}
        {check.Via && <span className="muted-text"> · {check.Via}</span>}
        {check.Kind && <> <Signal>{check.Kind}</Signal></>}
      </span>
      {check.At && <span className="muted-text">{check.Phase} · <time dateTime={check.ISO}>{check.At}</time></span>}
    </div>
  )
}

// IncidentDetailView is one resolved incident: what happened, who took part and what was checked.
export function IncidentDetailView({ id, t }: { id: string; t: Label }) {
  const resource = useResource<OutcomeDetail>(`/incident-outcomes/${encodeURIComponent(id)}`)
  if (resource.error) {
    return (
      <div className="page-stack">
        <PageHeading title={t('incidents')} backHref="/workspace/incidents" backLabel={t('incidents')} />
        <Empty icon="triangle-alert">{t(resource.error.status === 404 ? 'incidentGone' : 'loadError')}</Empty>
      </div>
    )
  }
  const data = resource.data
  if (!data) return <Loading t={t} />
  const L = data.L
  const inc = data.Incident

  return (
    <div className="page-stack">
      <PageHeading
        title={data.title}
        backHref="/workspace/incidents"
        backLabel={t('incidents')}
        badge={<Signal tone={inc.SeverityTone}>{inc.Severity}</Signal>}
        actions={data.Alert ? (
          <Link className="button" href={data.Alert}>
            <Icon name="triangle-alert" size="xs" />
            <span>{L.Alert}</span>
          </Link>
        ) : undefined}
      />

      <dl className="fact-grid">
        {inc.Service && <div><dt>{L.Service}</dt><dd><code className="mono-chip">{inc.Service}</code></dd></div>}
        <div><dt>{L.Started}</dt><dd>{inc.Started}</dd></div>
        <div><dt>{L.Resolved}</dt><dd>{inc.Resolved} <span className="muted-text">· {inc.Duration}</span></dd></div>
        <div><dt>{L.Origin}</dt><dd>{inc.Exercise ? <Signal tone="info">{L.Exercise}</Signal> : L.UnknownOrigin}</dd></div>
        {data.HumanAck && (
          <div>
            <dt>{L.Acknowledgement}</dt>
            <dd>{data.HumanAck.By} <span className="muted-text">· {data.HumanAck.Via} · <time dateTime={data.HumanAck.ISO}>{data.HumanAck.At}</time></span></dd>
          </div>
        )}
      </dl>

      <section className="panel">
        <div className="panel-head"><h2>{L.Verification}</h2></div>
        {data.Latest ? <CheckBlock check={data.Latest} /> : <p className="muted-text">{L.NoVerification}</p>}
        {data.PassingCheck && (
          <>
            <h3 className="subsection-title">{L.PassingCheck}</h3>
            <CheckBlock check={data.PassingCheck} />
          </>
        )}
      </section>

      {data.Deliveries?.length ? (
        <section className="panel">
          <div className="panel-head"><h2>{L.Deliveries}</h2></div>
          <ul className="evidence-list">
            {data.Deliveries.map((d, i) => (
              <li key={`${d.Hook}-${i}`} className="outcome-delivery">
                <div>
                  <strong>{d.Hook}</strong>
                  {d.Event && <span className="muted-text"> · {d.Event}</span>}
                </div>
                <div className="cell-signals">
                  <span className="muted-text">{L.Delivery}</span>
                  {d.Status && <Signal tone={d.Tone}>{d.Status}</Signal>}
                  {d.Delivery.Text && <time className="muted-text" dateTime={d.Delivery.ISO}>{d.Delivery.Text}</time>}
                </div>
                <div className="cell-signals">
                  <span className="muted-text">{L.Programme}</span>
                  {d.Run ? (
                    <>
                      <Signal tone={d.Run.Tone}>{d.Run.Status}</Signal>
                      {d.Run.Exit && <span>{d.Run.Exit}</span>}
                      {d.Report.Text && <time className="muted-text" dateTime={d.Report.ISO}>{d.Report.Text}</time>}
                    </>
                  ) : <span className="muted-text">{L.NoProgramme}</span>}
                </div>
              </li>
            ))}
          </ul>
        </section>
      ) : null}

      <section className="panel">
        <div className="panel-head"><h2>{L.Participation}</h2></div>
        {data.Participation?.length ? (
          <ul className="evidence-list">
            {data.Participation.map((p, i) => (
              <li key={`${p.ISO}-${i}`}>
                <div className="note-head">
                  <strong>{p.By} <Signal>{p.Kind}</Signal></strong>
                  <time dateTime={p.ISO}>{p.At}</time>
                </div>
                <p>{[p.Action, p.Via].filter(Boolean).join(' · ')}</p>
              </li>
            ))}
          </ul>
        ) : <p className="muted-text">{L.NoParticipants}</p>}
        <p className="muted-text small-text">{L.Detail}</p>
      </section>

      {data.Sessions?.length ? (
        <section className="panel">
          <div className="panel-head"><h2>{L.Sessions}</h2></div>
          <ul className="evidence-list">
            {data.Sessions.map(session => (
              <li key={session.ID} className="evidence-row">
                <div>
                  <Link href={session.Href}><strong>{session.Agent}</strong> · {session.Machine}</Link>
                  <p>{[session.Started, session.Via, session.Duration].filter(Boolean).join(' · ')}</p>
                </div>
                <Link className="button btn-sm" href={session.Href}>
                  <Icon name="terminal" size="xs" />
                  <span>{t('replay')}</span>
                </Link>
              </li>
            ))}
          </ul>
        </section>
      ) : null}
    </div>
  )
}

type SilenceForm = { by: 'service' | 'alertname'; value: string; duration: string; comment: string }

// SilencesView lists the silences in force, and makes one for a service or an alert name; a single
// alert is also silenced from its own page.
export function SilencesView({ csrf, t }: { csrf: string; t: Label }) {
  const [rev, setRev] = useState(0)
  const resource = useResource<SilencesData>('/silences', rev)
  const [confirm, confirmDialog] = useConfirm(t)
  const [form, setForm] = useState<SilenceForm | null>(null)
  const [busy, setBusy] = useState(false)
  const [formError, setFormError] = useState('')
  const choices = resource.data?.choices

  function expire(id: string) {
    confirm({
      title: t('endSilenceTitle'),
      consequence: t('endSilenceConfirm'),
      confirmLabel: t('endSilence'),
      run: async () => {
        await mutate<void>('DELETE', `/silences/${encodeURIComponent(id)}`, csrf)
        setRev(n => n + 1)
      },
    })
  }

  function openNew() {
    setFormError('')
    setForm({ by: 'service', value: choices?.services[0] || '', duration: '2h', comment: '' })
  }

  async function create(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!form) return
    setBusy(true)
    setFormError('')
    try {
      await mutate('POST', '/silences', csrf, {
        [form.by]: form.value.trim(),
        duration: form.duration,
        comment: form.comment.trim(),
      })
      setForm(null)
      setRev(n => n + 1)
    } catch (err) {
      setFormError(err instanceof APIError ? err.message : t('failed'))
    } finally {
      setBusy(false)
    }
  }

  let body: ReactNode
  if (resource.error) body = <Empty icon="triangle-alert">{t('loadError')}</Empty>
  else if (!resource.data) body = <Loading t={t} />
  else {
    const rows = resource.data.silences ?? []
    body = (
      <>
        {resource.data.error && <div className="operation-error" role="alert">{resource.data.error}</div>}
        {rows.length ? (
          <div className="panel table-panel">
            <div className="table-scroll">
              <table className="resource-table">
                <thead>
                  <tr>
                    <th scope="col">{t('silenceWhat')}</th>
                    <th scope="col">{t('state')}</th>
                    <th scope="col">{t('reason')}</th>
                    <th scope="col">{t('createdBy')}</th>
                    <th scope="col">{t('endsAt')}</th>
                    <th scope="col" className="cell-actions"><span className="sr-only">{t('actions')}</span></th>
                  </tr>
                </thead>
                <tbody>
                  {rows.map(row => (
                    <tr key={row.id}>
                      <td>
                        {row.alertId ? (
                          <Link className="row-title" href={`/workspace/alerts/${encodeURIComponent(row.alertId)}`}>
                            {row.alert || row.matches}
                          </Link>
                        ) : (
                          <code className="mono-text">{row.matches}</code>
                        )}
                      </td>
                      <td data-label={t('state')}><Signal tone={row.tone}>{row.state}</Signal></td>
                      <td data-label={t('reason')}>{row.comment || '—'}</td>
                      <td data-label={t('createdBy')}>{row.by || '—'}</td>
                      <td data-label={t('endsAt')} className="cell-when">
                        {row.ends}
                        {row.left && <span className="row-sub">{row.left}</span>}
                      </td>
                      <td className="cell-actions">
                        {row.canExpire ? (
                          <button type="button" className="button btn-sm danger" onClick={() => expire(row.id)}>
                            {t('endSilence')}
                          </button>
                        ) : (
                          <span className="muted-text small-text">{row.window || ''}</span>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
        ) : (
          <div className="empty">
            <Icon name="timer" size="md" className="empty-icon" />
            <span>{t('noSilencesYet')}</span>
            {choices?.canCreate && (
              <button type="button" className="link-btn empty-link" onClick={openNew}>{t('newSilence')}</button>
            )}
          </div>
        )}
      </>
    )
  }

  return (
    <div className="page-stack">
      <PageHeading
        title={t('silencesNav')}
        actions={choices?.canCreate ? (
          <button type="button" className="button primary" onClick={openNew}>
            <Icon name="plus" size="xs" />
            <span>{t('newSilence')}</span>
          </button>
        ) : undefined}
      />
      {body}

      <Modal open={!!form} title={t('newSilence')} onClose={() => setForm(null)}>
        {form && (
          <form className="ws-form" onSubmit={e => void create(e)}>
            {formError && <p className="operation-error" role="alert">{formError}</p>}
            <p className="form-note">{t('newSilenceHelp')}</p>
            <div className="form-grid">
              <label className="field">
                <span>{t('silenceWhat')}</span>
                <select
                  value={form.by}
                  onChange={e => {
                    const by = e.target.value === 'alertname' ? 'alertname' : 'service'
                    setForm({ ...form, by, value: by === 'service' ? choices?.services[0] || '' : choices?.alertNames[0] || '' })
                  }}
                >
                  <option value="service">{t('silenceByService')}</option>
                  <option value="alertname">{t('silenceByAlertname')}</option>
                </select>
              </label>
              <label className="field">
                <span>{form.by === 'service' ? t('service') : t('alertName')}</span>
                <input
                  list={form.by === 'service' ? 'silence-services' : 'silence-alertnames'}
                  value={form.value}
                  onChange={e => setForm({ ...form, value: e.target.value })}
                  placeholder={form.by === 'service' ? 'api.example.com' : 'ServiceDown'}
                  required
                />
              </label>
            </div>
            <datalist id="silence-services">
              {(choices?.services || []).map(name => <option key={name} value={name} />)}
            </datalist>
            <datalist id="silence-alertnames">
              {(choices?.alertNames || []).map(name => <option key={name} value={name} />)}
            </datalist>
            <label className="field">
              <span>{t('silenceFor')}</span>
              <select value={form.duration} onChange={e => setForm({ ...form, duration: e.target.value })}>
                <option value="1h">{t('hour1')}</option>
                <option value="2h">{t('hours2')}</option>
                <option value="4h">{t('hours4')}</option>
                <option value="8h">{t('hours8')}</option>
                <option value="24h">{t('hours24')}</option>
              </select>
            </label>
            <label className="field">
              <span>{t('reason')}</span>
              <input value={form.comment} onChange={e => setForm({ ...form, comment: e.target.value })} maxLength={500} required />
            </label>
            <div className="modal-actions">
              <button type="button" className="button" onClick={() => setForm(null)}>{t('cancel')}</button>
              <button type="submit" className="button primary" disabled={busy}>{t('silence')}</button>
            </div>
          </form>
        )}
      </Modal>
      {confirmDialog}
    </div>
  )
}
