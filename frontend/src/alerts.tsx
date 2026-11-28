import { useState } from 'react'
import type { FormEvent } from 'react'
import type { AlertData, Label, Tone } from './api'
import { mutate } from './api'
import { Empty, Loading, Modal, PageHeading, PagerBar, Signal, Tabs } from './components'
import { Icon } from './icons'
import { Link, navigate } from './navigation'
import { useResource } from './resources'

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

function ActiveAlertsTab({ query, t }: { query: string; t: Label }) {
  const params = new URLSearchParams(query)
  params.delete('tab')
  params.delete('outcome')
  const qs = params.toString() ? '?' + params.toString() : ''
  const resource = useResource<AlertData>('/alerts' + qs)
  if (resource.error) return <Empty icon="triangle-alert">{t('loadError')}</Empty>
  const data = resource.data
  if (!data) return <Loading t={t} />

  const alerts = data.alerts ?? []
  const list = data.list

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

  return (
    <div className="list-stack">
      <div className="toolbar-row">
        <nav className="segmented-tabs" aria-label={t('filters')}>
          {data.views.map(view => (
            <Link key={view.Href} href={view.Href} aria-current={view.On ? 'page' : undefined}>
              {view.Label}
            </Link>
          ))}
        </nav>

        <form className="search-bar" role="search" onSubmit={search} key={list.Query}>
          <div className="search-input-wrap">
            <Icon name="search" size="xs" />
            <input type="search" name="q" defaultValue={list.Query} placeholder={t('search')} aria-label={t('search')} />
          </div>
          <button className="button" type="submit">{t('search')}</button>
        </form>
      </div>

      {list.Tags?.length ? (
        <div className="filter-tags">
          {list.Tags.map(tag => (
            <Link key={tag.Href} href={tag.Href.replace('/console/alerts', '/workspace/alerts')}>{tag.Label} ×</Link>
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
                    <td className="cell-when">{row.Since}{row.When ? ` · ${row.When}` : ''}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      ) : (
        <Empty icon="check-circle">{t('calm')}</Empty>
      )}

      <PagerBar list={list} t={t} />
    </div>
  )
}

function IncidentHistoryTab({ initialOutcome, t }: { initialOutcome: string; t: Label }) {
  const [severity, setSeverity] = useState('')
  const [since, setSince] = useState('')
  const [selectedId, setSelectedId] = useState(initialOutcome)
  const qs = new URLSearchParams()
  if (severity) qs.set('severity', severity)
  if (since) qs.set('since', since)
  const resource = useResource<OutcomesData>('/incident-outcomes' + (qs.toString() ? '?' + qs.toString() : ''))
  const detail = useResource<Record<string, unknown>>(selectedId ? `/incident-outcomes/${encodeURIComponent(selectedId)}` : '/session')

  if (resource.error) return <Empty icon="triangle-alert">{t('loadError')}</Empty>
  if (!resource.data) return <Loading t={t} />

  const rows = resource.data.outcomes ?? []

  return (
    <div className="list-stack">
      <div className="toolbar-row">
        <div className="inline-filters">
          <select value={severity} onChange={e => setSeverity(e.target.value)} aria-label={t('severity')}>
            <option value="">{t('severity')}: {t('all')}</option>
            <option value="critical">{t('severityCritical')}</option>
            <option value="warning">{t('severityWarning')}</option>
            <option value="info">{t('severityInfo')}</option>
          </select>
          <select value={since} onChange={e => setSince(e.target.value)} aria-label={t('time')}>
            <option value="">{t('time')}: {t('all')}</option>
            <option value="7d">7d</option>
            <option value="30d">30d</option>
          </select>
        </div>
      </div>

      {rows.length ? (
        <div className="panel table-panel">
          <div className="table-scroll">
            <table className="resource-table">
              <thead>
                <tr>
                  <th scope="col">{t('title')}</th>
                  <th scope="col">{t('severity')}</th>
                  <th scope="col">{t('service')}</th>
                  <th scope="col">{t('resolved')}</th>
                  <th scope="col">{t('duration')}</th>
                  <th scope="col">{t('latestCheck')}</th>
                </tr>
              </thead>
              <tbody>
                {rows.map(row => (
                  <tr key={row.id}>
                    <td>
                      <button type="button" className="link-btn" onClick={() => setSelectedId(row.id)}>
                        {row.title}
                      </button>
                    </td>
                    <td><Signal tone={row.severityTone}>{row.severity}</Signal></td>
                    <td>{row.service ? <code className="mono-chip">{row.service}</code> : '—'}</td>
                    <td className="cell-when">{row.resolved}</td>
                    <td className="cell-when">{row.duration}</td>
                    <td>{row.verification || '—'}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      ) : (
        <Empty icon="clock">{t('noIncidentHistory')}</Empty>
      )}

      <Modal open={!!selectedId} title={t('tabIncidentHistory')} wide onClose={() => setSelectedId('')}>
        {selectedId && detail.data ? (
          <pre className="json-viewer">{JSON.stringify(detail.data, null, 2)}</pre>
        ) : (
          <Loading t={t} />
        )}
      </Modal>
    </div>
  )
}

function SilencesTab({ csrf, t }: { csrf: string; t: Label }) {
  const [rev, setRev] = useState(0)
  const [busyId, setBusyId] = useState('')
  const resource = useResource<SilencesData>('/silences', rev)

  if (resource.error) return <Empty icon="triangle-alert">{t('loadError')}</Empty>
  if (!resource.data) return <Loading t={t} />

  const rows = resource.data.silences ?? []

  async function expire(id: string) {
    setBusyId(id)
    try {
      await mutate<void>('DELETE', `/silences/${encodeURIComponent(id)}`, csrf)
      setRev(n => n + 1)
    } finally {
      setBusyId('')
    }
  }

  return (
    <div className="list-stack">
      {resource.data.error && <div className="notice" data-tone="warning">{resource.data.error}</div>}
      {rows.length ? (
        <div className="panel table-panel">
          <div className="table-scroll">
            <table className="resource-table">
              <thead>
                <tr>
                  <th scope="col">{t('title')}</th>
                  <th scope="col">{t('state')}</th>
                  <th scope="col">{t('reason')}</th>
                  <th scope="col">{t('actor')}</th>
                  <th scope="col">{t('expires')}</th>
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
                    <td>{row.comment}</td>
                    <td>{row.by}</td>
                    <td className="cell-when">{row.ends}{row.left ? ` (${row.left})` : ''}</td>
                    <td>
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
                        <span className="muted-dash">{row.window || '—'}</span>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      ) : (
        <Empty icon="timer">{t('noSilences')}</Empty>
      )}
    </div>
  )
}

export function Alerts({ query, csrf, t }: { query: string; csrf: string; t: Label }) {
  const params = new URLSearchParams(query)
  const tab = params.get('tab') || 'active'
  const outcome = params.get('outcome') || ''

  function switchTab(next: string) {
    navigate(next === 'active' ? '/workspace/alerts' : `/workspace/alerts?tab=${encodeURIComponent(next)}`)
  }

  return (
    <div className="page-stack">
      <PageHeading title={t('alerts')} />
      <Tabs
        active={tab}
        onChange={switchTab}
        ariaLabel={t('alerts')}
        tabs={[
          { id: 'active', label: t('tabActiveAlerts'), icon: 'triangle-alert' },
          { id: 'history', label: t('tabIncidentHistory'), icon: 'history' },
          { id: 'silences', label: t('tabSilences'), icon: 'timer' },
        ]}
      />
      {tab === 'history' ? (
        <IncidentHistoryTab initialOutcome={outcome} t={t} />
      ) : tab === 'silences' ? (
        <SilencesTab csrf={csrf} t={t} />
      ) : (
        <ActiveAlertsTab query={query} t={t} />
      )}
    </div>
  )
}
