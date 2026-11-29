import { useState } from 'react'
import type { FormEvent, ReactNode } from 'react'
import type { AlertData, Filter, Label, Tone } from './api'
import { mutate } from './api'
import { Empty, Loading, PageHeading, PagerBar, Signal } from './components'
import { Icon } from './icons'
import { Link, navigate } from './navigation'
import { useResource } from './resources'

type AlertsPage = Omit<AlertData, 'views'> & { views: (Filter & { Key: string })[] }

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
}

const emptyAlerts: Record<string, string> = {
  firing: 'noFiringAlerts',
  unacknowledged: 'noUnacknowledgedAlerts',
  resolved: 'noResolvedAlerts',
  all: 'noAlerts',
}

// Alerts lists the alert groups in one state at a time: one filter row and a search.
export function Alerts({ query, t }: { query: string; t: Label }) {
  const params = new URLSearchParams(query)
  params.delete('tab')
  params.delete('outcome')
  const qs = params.toString() ? '?' + params.toString() : ''
  const resource = useResource<AlertsPage>('/alerts' + qs)
  const data = resource.data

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
    const active = data.views.find(view => view.On)?.Key || 'all'
    const filtered = !!list.Query || !!list.Tags?.length
    body = (
      <>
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
                      <td><Signal tone={row.SeverityTone}>{row.Severity}</Signal></td>
                      <td>
                        <div className="cell-signals">
                          <Signal tone={row.StateTone} pulse={row.StateTone === 'danger' && !row.Acked && !row.Silenced}>{row.State}</Signal>
                          {row.Acked && <Signal tone="info">{t('acknowledged')}</Signal>}
                          {row.DeviceResponse && <Signal tone="warning">{row.DeviceResponse}</Signal>}
                          {row.Silenced && <Signal>{t('silenced')}</Signal>}
                        </div>
                      </td>
                      <td>{row.Service ? <code className="mono-chip">{row.Service}</code> : '—'}</td>
                      <td className="cell-when">{row.Since}</td>
                      <td className="cell-when">{row.When || '—'}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
        ) : (
          <Empty icon={active === 'firing' && !filtered ? 'check-circle' : 'search'}>
            {t(filtered ? 'noMatches' : emptyAlerts[active] || 'noAlerts')}
          </Empty>
        )}

        <PagerBar list={list} t={t} />
      </>
    )
  }

  return (
    <div className="page-stack">
      <PageHeading title={t('alerts')} />
      {body}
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
                  <td><Signal tone={row.severityTone}>{row.severity}</Signal></td>
                  <td>{row.service ? <code className="mono-chip">{row.service}</code> : '—'}</td>
                  <td className="cell-when">{row.resolved}</td>
                  <td className="cell-when">{row.duration}</td>
                  <td>{row.verification || <span className="muted-dash">—</span>}</td>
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

// SilencesView lists the silences in force; an alert is silenced from its own page.
export function SilencesView({ csrf, t }: { csrf: string; t: Label }) {
  const [rev, setRev] = useState(0)
  const [busyId, setBusyId] = useState('')
  const resource = useResource<SilencesData>('/silences', rev)

  async function expire(id: string) {
    setBusyId(id)
    try {
      await mutate<void>('DELETE', `/silences/${encodeURIComponent(id)}`, csrf)
      setRev(n => n + 1)
    } finally {
      setBusyId('')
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
                    <th scope="col">{t('title')}</th>
                    <th scope="col">{t('state')}</th>
                    <th scope="col">{t('reason')}</th>
                    <th scope="col">{t('createdBy')}</th>
                    <th scope="col">{t('endsAt')}</th>
                    <th scope="col">{t('actions')}</th>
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
                          <code>{row.matches}</code>
                        )}
                      </td>
                      <td><Signal tone={row.tone}>{row.state}</Signal></td>
                      <td>{row.comment || '—'}</td>
                      <td>{row.by || '—'}</td>
                      <td className="cell-when">
                        {row.ends}
                        {row.left && <span className="row-sub">{row.left}</span>}
                      </td>
                      <td className="cell-actions">
                        {row.canExpire ? (
                          <button
                            type="button"
                            className="button btn-sm danger"
                            disabled={busyId === row.id}
                            onClick={() => void expire(row.id)}
                          >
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
          <div className="empty empty-action">
            <Icon name="timer" size="md" className="empty-icon" />
            <span>{t('noSilencesYet')}</span>
            <Link className="button" href="/workspace/alerts">{t('viewAlerts')}</Link>
          </div>
        )}
      </>
    )
  }

  return (
    <div className="page-stack">
      <PageHeading title={t('silencesNav')} />
      {body}
    </div>
  )
}
