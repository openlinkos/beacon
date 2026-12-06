// Alerts: a table page of alert groups in a state (firing, unacknowledged, silenced, resolved with the
// retained history), and the silences as a view of their own; one alert's page with what each probe
// location saw and why, related alerts, changes and sessions around it, notes, its timeline and the
// acknowledgement, silence and check-again actions. REST: /alerts, /alerts/{id}, /silences, /probe-now.
import { useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { api, ApiError, errorText, useResource } from '../../lib/api'
import { msg, useI18n } from '../../lib/i18n'
import { fullURL, href, navigate, setQuery } from '../../lib/router'
import { useCan, useMe } from '../../lib/session'
import { DataTable, EmptyState, Field, Menu, Modal, Mono, PageHeader, SkeletonRows, Tag, copyText, toast, useConfirm } from '../../ui'
import type { Column, MenuItem } from '../../ui'
import { ExportBundle, TimelineView } from '../platform/timeline'
import { LocationTable } from './monitors'
import type { LocationResult } from './monitors'
import { Chips, locationName, reasonText, Screenshots, severityTone, severityWords, useLocations } from './shared'
import type { Screenshot } from './shared'

type Ack = { by: string; via: string; note?: string; at: string; kind?: string; from?: string }
type Note = { by: string; via: string; text: string; at: string }
type AgentCall = { hook: string; kind: string; event: string; status: string; attempts: number; error?: string; at: string }

export type Alert = {
  id: string
  status: string
  severity: string
  title: string
  description?: string
  service?: string
  labels: Record<string, string>
  alerts: number
  starts_at: string
  resolved_at?: string
  ack?: Ack
  ack_version?: string
  episode?: string
  silence?: { id: string; by: string; until: string; kind?: string }
  runbook?: string
  dashboard?: string
  notes?: Note[]
  agents?: AgentCall[]
}

type Verification = { id: string; at: string; by: string; via: string; passed: number; failed: number; missing: number }

type Outcome = {
  id: string; group: string; title: string; severity: string; services: string[]; started_at: string; resolved_at: string
  audit_until?: string
  human_acknowledgement?: { by: string; via: string; at: string }
  verification?: Verification
  passing_check?: Verification
  related_sessions?: string[]
  agent_deliveries?: {
    hook: string; event: string; status: string; queued_at?: string; done_at?: string
    run?: { status: string; exit_code?: number; at: string; by: string; via: string }
  }[]
}

type AuditEntry = { time: string; actor: string; via: string; action: string; target?: string; detail?: string }

type AlertList = { alerts: Alert[]; counts: Record<string, number>; history?: { outcomes: Outcome[]; before?: string } }

type Silence = { id: string; matchers: { name: string; value: string }[]; startsAt: string; endsAt: string; createdBy: string; comment: string; status: { state: string } }

type ProbeResult = {
  location: string
  service?: string
  instance: string
  ok: boolean
  stale?: boolean
  failing_since?: string
  reason?: string
  duration_seconds?: number
  http_status?: number
  attempts?: number
  cert_expires?: string
  last_seen?: string
}

type TimelineEvent = { at: string; kind: string; by?: string; via?: string; from?: string; text?: string; machine?: string; service?: string; id?: string; url?: string; result?: string; exit?: number }

type Detail = {
  alert: Alert
  evidence: {
    probes: { services: string[]; locations: number; failing: string[]; results: ProbeResult[] }
    screenshots?: Screenshot[]
    designated_machines?: { name: string; service: string }[]
    related: { id: string; title: string; severity: string; service?: string; starts_at: string; why: string }[]
    changes: { id: string; time: string; source: string; kind: string; service?: string; machine?: string; summary: string; url?: string; phase: string }[]
    done: { sessions: { id: string; agent: string; machine: string; kind: string; command?: string; started: string; exit?: number }[] }
  }
  timeline: { events: TimelineEvent[] }
  silences: Silence[]
  outcomes: Outcome[]
}

// Beacon's own monitor alerts are titled "<monitor> is down" and the like in English (for chat and agents);
// the console says them in the reader's language. Other alerts keep the title their sender gave.
const ownTitles: [alertname: string, suffix: string, words: string][] = [
  ['ServiceDown', ' is down', msg('{name} is down')],
  ['ServiceDegraded', ' fails from some probe locations', msg('{name} fails from some probe locations')],
  ['MainlandPathDegraded', ' is unreachable from mainland China', msg('{name} is unreachable from mainland China')],
]

export function alertTitle(t: (text: string, vars?: Record<string, string | number>) => string, a: { title: string; labels?: Record<string, string> }): string {
  for (const [name, suffix, words] of ownTitles) {
    if (a.labels?.alertname === name && a.title.endsWith(suffix)) return t(words, { name: a.title.slice(0, -suffix.length) })
  }
  return a.title
}

// isOwnAlert reports whether Beacon raised the alert from a monitor, so its evidence says what its
// English description says.
function isOwnAlert(a: { labels?: Record<string, string> }): boolean {
  return ownTitles.some(([name]) => a.labels?.alertname === name)
}

// What each kind of timeline event is called.
const timelineKinds: Record<string, string> = {
  started: msg('Started'), resolved: msg('Resolved'), acknowledged: msg('Acknowledged'), note: msg('Note'),
  silenced: msg('Silenced'), silence_ended: msg('Silence ended'), probe_now: msg('Checked again'),
  session: msg('Session'), command: msg('Command'), change: msg('Deployed change'), heartbeat: msg('Heartbeat'),
  agent: msg('Agent woken'), agent_run: msg('Agent run'), notified: msg('People notified'),
}

// episodeOf is the episode an outcome's ID names: its last part (group-episode).
function episodeOf(o: Outcome): string {
  return o.id.slice(o.id.lastIndexOf('-') + 1)
}

// episodeEnd is where what belongs to an earlier episode ends in the audit log: when Beacon archived it
// or the alert fired again (audit_until), or else when the next episode began; undefined while none has.
function episodeEnd(a: Alert, o: Outcome, outcomes: Outcome[]): string | undefined {
  if (o.audit_until) return o.audit_until
  const later = [...outcomes.map(x => x.started_at), a.starts_at].filter(at => Date.parse(at) > Date.parse(o.started_at))
  return later.sort((x, y) => Date.parse(x) - Date.parse(y))[0]
}

// episodeTimeline puts together what Beacon kept of an earlier episode: its outcome (start, the agents
// woken and what they reported, recovery) and the audit log's entries for the alert over its time
// (acknowledgements, notes, silences, checks and notifications).
function episodeTimeline(o: Outcome, entries: AuditEntry[]): TimelineEvent[] {
  const events: TimelineEvent[] = [{ at: o.started_at, kind: 'started' }]
  const deliveries = o.agent_deliveries ?? []
  for (const e of entries) {
    const base = { at: e.time, by: e.actor, via: e.via }
    switch (e.action) {
      case 'ack': events.push({ ...base, kind: 'acknowledged', text: e.via === 'pushover' ? undefined : e.detail }); break // a phone's names only the alert
      case 'add_note': events.push({ ...base, kind: 'note', text: e.detail }); break
      case 'silence': events.push({ ...base, kind: 'silenced', text: e.detail }); break
      case 'probe_now': events.push({ ...base, kind: 'probe_now' }); break
      case 'notify_people': if (e.detail === 'ok') events.push({ at: e.time, kind: 'notified', via: e.via }); break
      case 'wake_agent': if (deliveries.length === 0) events.push({ at: e.time, kind: 'agent', text: e.detail }); break // older outcomes keep no deliveries
    }
  }
  for (const d of deliveries) {
    events.push({ at: d.done_at || d.queued_at || o.started_at, kind: 'agent', by: d.hook, result: d.status })
    if (d.run) events.push({ at: d.run.at, kind: 'agent_run', by: d.hook, via: d.run.via, result: d.run.status, exit: d.run.exit_code })
  }
  events.push({ at: o.resolved_at, kind: 'resolved' })
  return events.sort((x, y) => Date.parse(x.at) - Date.parse(y.at))
}

const views = ['firing', 'unacknowledged', 'silenced', 'resolved', 'silences'] as const
type View = (typeof views)[number]

export function AlertsPage({ query }: { query: URLSearchParams }) {
  const { t, format } = useI18n()
  const view = (views as readonly string[]).includes(query.get('view') ?? '') ? query.get('view') as View : 'firing'
  const severity = query.get('severity') ?? ''
  const state = view === 'silences' ? 'firing' : view
  const list = useResource<AlertList>('/alerts', { interval: 15_000, query: { state, severity } })
  const [older, setOlder] = useState<Outcome[]>([])
  const [cursor, setCursor] = useState<string | undefined>()
  const counts = list.data?.counts ?? {}
  const viewWords: Record<View, string> = {
    firing: t('Firing'), unacknowledged: t('Unacknowledged'), silenced: t('Silenced'), resolved: t('Resolved'), silences: t('Silences'),
  }
  const open = (id: string) => navigate(href('/alerts/' + encodeURIComponent(id)))

  const columns: Column<Alert>[] = [
    {
      key: 'severity', header: t('Severity'), width: '110px', value: a => ['critical', 'warning', 'info'].indexOf(a.severity),
      render: a => <span className="mon-pill" data-tone={severityTone(a.severity)}>{t(severityWords[a.severity] ?? a.severity)}</span>,
    },
    {
      key: 'title', header: t('Alert'), primary: true, value: a => alertTitle(t, a) + ' ' + (a.service ?? ''),
      render: a => (
        <span className="mon-alert-title">
          <strong>{alertTitle(t, a)}</strong>
          {a.service && <small className="muted-text">{a.service}</small>}
        </span>
      ),
    },
    {
      key: 'state', header: t('State'), sortable: false, searchable: false,
      render: a => <AlertState a={a} />,
    },
    {
      key: 'starts_at', header: t('Started'), width: '150px', value: a => a.starts_at,
      render: a => <time dateTime={a.starts_at} title={format.dateTime(a.starts_at)}>{format.relative(a.starts_at)}</time>,
    },
  ]

  const history = [...(list.data?.history?.outcomes ?? []), ...older]
  async function more() {
    const before = cursor ?? list.data?.history?.before
    if (!before) return
    const page = await api.get<AlertList>('/alerts', { query: { state: 'resolved', severity, before } })
    setOlder(o => [...o, ...(page.history?.outcomes ?? [])])
    setCursor(page.history?.before ?? '')
  }

  return (
    <div className="page-stack">
      <PageHeader title={t('Alerts')} subtitle={t('What the probes agree is wrong, who has it, and what was done.')} />
      <Chips
        label={t('View')}
        value={view}
        onChange={v => { setOlder([]); setCursor(undefined); setQuery({ view: v === 'firing' ? '' : v }) }}
        options={views.map(v => ({ value: v, label: viewWords[v], count: v === 'silences' || v === 'resolved' ? undefined : counts[v] }))}
      />
      {view === 'silences'
        ? <SilencesView />
        : (
          <>
            <DataTable
              label={t('Alerts')}
              rows={list.data?.alerts}
              loading={list.loading}
              error={list.error && errorText(list.error)}
              columns={columns}
              rowKey={a => a.id}
              urlState
              defaultSort={{ key: 'starts_at', dir: 'desc' }}
              searchPlaceholder={t('Search alerts')}
              filters={(
                <select className="mon-select" value={severity} aria-label={t('Severity')} onChange={e => setQuery({ severity: e.target.value })}>
                  <option value="">{t('Every severity')}</option>
                  {['critical', 'warning', 'info'].map(s => <option key={s} value={s}>{t(severityWords[s])}</option>)}
                </select>
              )}
              onRowClick={a => open(a.id)}
              empty={
                <EmptyState icon="check-circle" title={view === 'resolved' ? t('Nothing resolved recently') : t('Nothing is firing')}>
                  {t('Alerts appear here when the probes agree a monitor is down, or a rule fires.')}
                </EmptyState>
              }
            />
            {view === 'resolved' && history.length > 0 && (
              <section className="mon-card">
                <h2 className="mon-section-title">{t('Incident history')}</h2>
                <ul className="mon-history">
                  {history.map(o => (
                    <li key={o.id}>
                      <span className="mon-pill" data-tone={severityTone(o.severity)}>{t(severityWords[o.severity] ?? o.severity)}</span>
                      <a href={href('/alerts/' + encodeURIComponent(o.group))} onClick={e => { e.preventDefault(); open(o.group) }}>{o.title}</a>
                      <small className="muted-text">
                        {format.dateTime(o.started_at)} · {t('lasted {duration}', { duration: format.duration(new Date(o.resolved_at).getTime() - new Date(o.started_at).getTime()) })}
                      </small>
                    </li>
                  ))}
                </ul>
                {(cursor ?? list.data?.history?.before) ? <button type="button" className="button btn-sm" onClick={() => void more()}>{t('Load more')}</button> : null}
              </section>
            )}
          </>
        )}
    </div>
  )
}

// personsAck reports whether a person holds the alert: an acknowledgement in the console, on a card, on
// a phone or on the host (older ones name no kind). An agent's or a token's leaves people notified.
function personsAck(ack: Ack): boolean {
  return (ack.kind ?? 'person') === 'person'
}

// activeSilence is the alert's silence while it holds. A person's mutes the alert (older ones name no
// kind); an agent's or a token's is only recorded, and people are still notified.
function activeSilence(a: Alert): { id: string; by: string; until: string; person: boolean } | undefined {
  const s = a.silence
  if (!s || a.status !== 'firing' || Date.parse(s.until) <= Date.now()) return undefined
  return { ...s, person: (s.kind ?? 'person') === 'person' }
}

function AlertState({ a }: { a: Alert }) {
  const { t, format } = useI18n()
  if (a.status === 'resolved') return <span className="mon-pill" data-tone="success"><Icon name="check-circle" size="xs" /><span>{t('Resolved')}</span></span>
  const silence = activeSilence(a)
  return (
    <span className="mon-alert-state">
      <span className="mon-pill" data-tone="danger"><Icon name="circle-alert" size="xs" /><span>{t('Firing')}</span></span>
      {a.ack && <small className="muted-text">{personsAck(a.ack) ? t('Acknowledged by {who}', { who: a.ack.by }) : t('Agent acknowledgement from {who}', { who: a.ack.by })}</small>}
      {silence && (
        <small className="muted-text">
          {silence.person
            ? t('Silenced by {who} until {when}', { who: silence.by, when: format.time(silence.until) })
            : t('Agent silence from {who} until {when}', { who: silence.by, when: format.time(silence.until) })}
        </small>
      )}
    </span>
  )
}

function SilencesView() {
  const { t, format } = useI18n()
  const canWrite = useCan('alerts:write')
  const list = useResource<{ silences: Silence[] }>('/silences', { interval: 30_000 })
  const [confirm, confirmDialog] = useConfirm()
  const columns: Column<Silence>[] = [
    { key: 'matchers', header: t('Covers'), primary: true, value: s => s.matchers.map(m => m.name + '=' + m.value).join(' '), render: s => <span className="tag-list">{s.matchers.map(m => <Tag key={m.name} name={m.name} value={m.value} />)}</span> },
    { key: 'comment', header: t('Why') },
    { key: 'createdBy', header: t('By') },
    { key: 'endsAt', header: t('Until'), value: s => s.endsAt, render: s => <time dateTime={s.endsAt} title={format.dateTime(s.endsAt)}>{format.relative(s.endsAt)}</time> },
    {
      key: 'state', header: t('State'), value: s => (s.status.state === 'expired' ? 1 : 0),
      render: s => s.status.state === 'expired' ? <Tag name={t('Expired')} /> : s.status.state === 'pending' ? <Tag name={t('Pending')} color="var(--warning)" /> : <Tag name={t('Active')} color="var(--info)" />,
    },
  ]
  if (canWrite) {
    columns.push({
      key: 'actions', header: '', sortable: false, searchable: false, align: 'end', width: '120px',
      render: s => s.status.state === 'expired' ? null : (
        <button type="button" className="button btn-sm" onClick={() => confirm({
          title: t('End this silence now?'),
          consequence: t('The alerts it covers notify people again.'),
          confirmLabel: t('End silence'),
          run: async () => {
            await api.del('/silences/' + encodeURIComponent(s.id))
            toast(t('Silence ended'))
            await list.reload()
          },
        })}>{t('End')}</button>
      ),
    })
  }
  return (
    <>
      <DataTable
        label={t('Silences')}
        rows={list.data?.silences}
        loading={list.loading}
        error={list.error && errorText(list.error)}
        columns={columns}
        rowKey={s => s.id}
        defaultSort={{ key: 'state', dir: 'asc' }}
        empty={<EmptyState icon="timer" title={t('No silences')}>{t('Silence a firing alert from its page while someone works on it.')}</EmptyState>}
      />
      {confirmDialog}
    </>
  )
}

export function AlertPage({ id, episode }: { id: string; episode?: string }) {
  const { t, format } = useI18n()
  const me = useMe()
  const canWrite = useCan('alerts:write')
  const canShare = useCan('accounts:write') && me.features.share_links && me.kind !== 'agent'
  const d = useResource<Detail>('/alerts/' + encodeURIComponent(id), { interval: 15_000 })
  const [silencing, setSilencing] = useState(false)
  const [takingOver, setTakingOver] = useState(false)
  const { locations } = useLocations()
  const [busy, setBusy] = useState(false)
  const [note, setNote] = useState('')
  const [confirm, confirmDialog] = useConfirm()

  if (d.error) {
    return (
      <div className="page-stack">
        <PageHeader title={t('Alerts')} />
        <EmptyState icon="search" title={d.error.status === 404 ? t('There is no alert {id}.', { id }) : t('The alert could not be read.')}>{errorText(d.error)}</EmptyState>
      </div>
    )
  }
  if (!d.data) return <SkeletonRows rows={10} />
  const { alert: a, evidence } = d.data
  // A link to an episode (from a card, a notification or the history) shows the alert itself when it
  // names the current episode, and what was kept of an earlier one when Beacon still keeps it.
  const shown = episode && episode !== a.episode ? d.data.outcomes.find(o => episodeOf(o) === episode) : undefined
  if (shown) return <EarlierIncident alert={a} outcome={shown} outcomes={d.data.outcomes} />
  const gone = !!episode && episode !== a.episode
  const earlier = d.data.outcomes.filter(o => episodeOf(o) !== a.episode)
  const firing = a.status === 'firing'
  const path = '/alerts/' + encodeURIComponent(a.id)
  // A person takes over an alert someone else holds: an agent, a token, a phone or another person.
  const canTakeOver = canWrite && firing && me.kind === 'person' && a.ack !== undefined && !(personsAck(a.ack) && a.ack.by === me.name)
  const silence = activeSilence(a)
  const silenceWhy = silence && d.data.silences.find(s => s.id === silence.id)?.comment
  // The other silences that cover the alert, such as one made by labels for several alerts.
  const otherSilences = d.data.silences.filter(s => s.id !== silence?.id && s.status.state !== 'expired')

  function endSilence(silenceID: string, mutes: boolean) {
    confirm({
      title: t('End this silence now?'),
      consequence: mutes ? t('The alerts it covers notify people again.') : t('It mutes nothing: people are notified as they were.'),
      confirmLabel: t('End silence'),
      run: async () => {
        await api.del('/silences/' + encodeURIComponent(silenceID))
        toast(t('Silence ended'))
        await d.reload()
      },
    })
  }

  async function act(fn: () => Promise<unknown>, done: string) {
    setBusy(true)
    try {
      await fn()
      toast(done)
      await d.reload()
    } catch (err) {
      toast(err instanceof ApiError && err.code === 'incident.changed' ? t('The alert changed meanwhile; read it again.') : errorText(err), 'danger')
    } finally {
      setBusy(false)
    }
  }

  async function addNote(e: FormEvent) {
    e.preventDefault()
    if (!note.trim()) return
    await act(() => api.post(path + '/notes', { text: note.trim() }), t('Note added'))
    setNote('')
  }

  const menu: MenuItem[] = []
  if (canShare) {
    menu.push({
      label: t('Copy a share link'), icon: 'external-link', onSelect: () => void (async () => {
        try {
          const out = await api.post<{ url: string }>('/share-links/alert/' + encodeURIComponent(a.id))
          await copyText(fullURL(out.url), t('Share link copied'))
        } catch (err) { toast(errorText(err), 'danger') }
      })(),
    })
    menu.push({
      label: t('Revoke share links'), icon: 'x', danger: true, onSelect: () => confirm({
        title: t('Revoke every share link to this alert?'),
        consequence: t('Links already given out stop working at once.'),
        confirmLabel: t('Revoke links'),
        run: async () => { await api.post('/share-links/alert/' + encodeURIComponent(a.id) + '/revoke'); toast(t('Share links revoked')) },
      }),
    })
  }

  const results = evidence.probes.results
  // Beacon's own alerts say why and where in words, from what each location sees, rather than in the
  // English description written for chat and agents (from edge-1, edge-2: body)
  const failing = results.filter(r => !r.ok && !r.stale)
  const why = failing.length
    ? [reasonText(t, failing[0].reason), t('from {locations}', { locations: failing.map(r => locationName(locations, r.location)).join(', ') })].filter(Boolean).join(' · ')
    : ''
  return (
    <div className="page-stack mon-alert">
      <header className="mon-head">
        <button type="button" className="icon-button" onClick={() => navigate(href('/alerts'))} aria-label={t('Back to the alerts')}>
          <Icon name="arrow-left" size="sm" />
        </button>
        <div className="mon-head-title">
          <h1>{alertTitle(t, a)}</h1>
          <div className="mon-head-meta">
            <span className="mon-pill" data-tone={severityTone(a.severity)}>{t(severityWords[a.severity] ?? a.severity)}</span>
            <AlertState a={a} />
            {a.service && (
              <a href={href('/monitors/' + encodeURIComponent(a.service))} onClick={e => { e.preventDefault(); navigate(href('/monitors/' + encodeURIComponent(a.service!))) }}>{a.service}</a>
            )}
            <span className="muted-text">
              {t('Started {when}', { when: format.dateTime(a.starts_at) })}
              {a.resolved_at ? ' · ' + t('resolved {when}', { when: format.dateTime(a.resolved_at) }) : ''}
            </span>
          </div>
          {isOwnAlert(a)
            ? why && <p className="muted-text">{why}</p>
            : a.description && <p className="muted-text">{a.description}</p>}
        </div>
        <div className="mon-head-actions">
          {canWrite && firing && (
            <button type="button" className="button" disabled={busy} onClick={() => void act(() => api.post('/probe-now', { alert_id: a.id, ...(a.episode ? { expected_episode: a.episode } : {}), wait: 45 }), t('Every location checked again'))}>
              <Icon name="refresh-cw" size="xs" /><span>{t('Check again')}</span>
            </button>
          )}
          {canWrite && firing && (
            <button type="button" className="button" disabled={busy} onClick={() => setSilencing(true)}>
              <Icon name="timer" size="xs" /><span>{t('Silence')}</span>
            </button>
          )}
          {canWrite && firing && !a.ack && (
            <button type="button" className="button primary" disabled={busy} onClick={() => void act(() => api.post(path + '/ack', {}), t('Acknowledged'))}>
              <Icon name="check" size="xs" /><span>{t('Acknowledge')}</span>
            </button>
          )}
          {canTakeOver && (
            <button type="button" className="button primary" disabled={busy} onClick={() => setTakingOver(true)}>
              <Icon name="user" size="xs" /><span>{t('Take over the alert')}</span>
            </button>
          )}
          {menu.length > 0 && <Menu items={menu} />}
        </div>
      </header>

      {gone && (
        <div className="mon-banner" data-tone="warning" role="note">
          <Icon name="history" size="sm" />
          <div className="mon-banner-body"><p>{t('The incident this link names is no longer kept. This is the alert as it is now.')}</p></div>
        </div>
      )}

      {silence && (
        <div className="mon-banner" data-tone={silence.person ? 'neutral' : 'warning'} role="status">
          <Icon name="timer" size="sm" />
          <div className="mon-banner-body">
            <p>
              <strong>
                {silence.person
                  ? t('Silenced by {who} until {when}', { who: silence.by, when: format.dateTime(silence.until) })
                  : t('Agent silence from {who} until {when}', { who: silence.by, when: format.dateTime(silence.until) })}
              </strong>
            </p>
            {silenceWhy && <p className="pre-wrap">{silenceWhy}</p>}
            <p className="muted-text">
              {silence.person
                ? t('People are not notified until it ends.')
                : t('An agent\'s or a token\'s silence is only recorded: people are still notified. A person\'s silence replaces it.')}
            </p>
          </div>
          {canWrite && (
            <div className="mon-banner-actions">
              <button type="button" className="button btn-sm" disabled={busy} onClick={() => endSilence(silence.id, silence.person)}>{t('End silence')}</button>
            </div>
          )}
        </div>
      )}

      {(a.runbook || a.dashboard) && (
        <p className="mon-links">
          {a.runbook && <a href={a.runbook} target="_blank" rel="noopener noreferrer"><Icon name="book-open" size="xs" /> {t('Runbook')}</a>}
          {a.dashboard && <a href={a.dashboard} target="_blank" rel="noopener noreferrer"><Icon name="activity" size="xs" /> {t('Dashboard')}</a>}
        </p>
      )}

      <section className="mon-card">
        <h2 className="mon-section-title">{t('What each location sees')}</h2>
        {results.length === 0
          ? (a.service ? <MonitorResults id={a.service} /> : <p className="muted-text">{t('No probe results for this alert.')}</p>)
          : (
            <div className="mon-table-wrap">
              <table className="mon-table">
                <thead><tr><th>{t('Location')}</th><th>{t('Result')}</th><th>{t('Why')}</th><th>{t('Failing since')}</th><th>{t('Response')}</th></tr></thead>
                <tbody>
                  {results.map((r, i) => (
                    <tr key={i}>
                      <td><strong>{locationName(locations, r.location)}</strong>{r.service && <small className="muted-text"> {r.service}</small>}</td>
                      <td>
                        <span className="mon-pill" data-tone={r.ok ? 'success' : r.stale ? 'neutral' : 'danger'}>
                          {r.ok ? t('Passing') : r.stale ? t('No recent result') : t('Failing')}
                        </span>
                      </td>
                      <td data-label={r.ok || !r.reason ? t('Why') : undefined}>{r.ok ? '–' : <>{reasonText(t, r.reason) || '–'}{r.http_status ? <small className="muted-text"> HTTP {r.http_status}</small> : null}</>}</td>
                      <td data-label={t('Failing since')}>{r.failing_since ? format.dateTime(r.failing_since) : '–'}</td>
                      <td data-label={t('Response')}>{r.duration_seconds !== undefined ? format.number(Math.round(r.duration_seconds * 1000)) + ' ms' : '–'}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        {evidence.designated_machines?.length ? (
          <p className="mon-machines">
            {t('Machines for this service:')}{' '}
            {evidence.designated_machines.map(m => (
              <a key={m.name} href={href('/machines/' + encodeURIComponent(m.name))} onClick={e => { e.preventDefault(); navigate(href('/machines/' + encodeURIComponent(m.name))) }}><Mono>{m.name}</Mono></a>
            ))}
          </p>
        ) : null}
      </section>

      {evidence.screenshots?.length ? <EvidenceScreenshots shots={evidence.screenshots} /> : null}

      <div className="mon-two">
        <section className="mon-card">
          <h2 className="mon-section-title">{t('Notes')}</h2>
          {a.notes?.length ? <NoteList notes={a.notes} /> : <p className="muted-text">{t('No notes yet.')}</p>}
          {canWrite && (
            <form className="mon-note-form" onSubmit={addNote}>
              <Field label={t('Add a note')} htmlFor="alert-note" help={t('What you found or did. Begin with public: to show it on the status pages.')}>
                <textarea id="alert-note" rows={2} maxLength={2000} value={note} onChange={e => setNote(e.target.value)} />
              </Field>
              <button type="submit" className="button btn-sm" disabled={busy || !note.trim()}>{t('Add note')}</button>
            </form>
          )}
        </section>
        <section className="mon-card">
          <h2 className="mon-section-title">{t('Around it')}</h2>
          {evidence.related.length === 0 && evidence.changes.length === 0 && evidence.done.sessions.length === 0 && (
            <p className="muted-text">{t('No related alerts, changes or sessions.')}</p>
          )}
          {evidence.related.length > 0 && (
            <ul className="mon-plain">
              {evidence.related.map(r => (
                <li key={r.id}>
                  <a href={href('/alerts/' + encodeURIComponent(r.id))} onClick={e => { e.preventDefault(); navigate(href('/alerts/' + encodeURIComponent(r.id))) }}>{r.title}</a>
                  <small className="muted-text"> {r.why}</small>
                </li>
              ))}
            </ul>
          )}
          {evidence.changes.length > 0 && (
            <ul className="mon-plain">
              {evidence.changes.slice(0, 10).map(c => (
                <li key={c.id}>
                  <Icon name="git-commit" size="xs" /> {c.url ? <a href={c.url} target="_blank" rel="noopener noreferrer">{c.summary}</a> : c.summary}
                  <small className="muted-text"> {c.source} · {format.dateTime(c.time)}</small>
                </li>
              ))}
            </ul>
          )}
          {evidence.done.sessions.length > 0 && (
            <ul className="mon-plain">
              {evidence.done.sessions.map(s => (
                <li key={s.id}>
                  <Icon name="terminal" size="xs" />{' '}
                  <a href={href('/sessions/' + encodeURIComponent(s.id))} onClick={e => { e.preventDefault(); navigate(href('/sessions/' + encodeURIComponent(s.id))) }}>{s.agent} @ {s.machine}</a>
                  {s.command && <> <Mono>{s.command}</Mono></>}
                  <small className="muted-text"> {format.dateTime(s.started)}</small>
                </li>
              ))}
            </ul>
          )}
        </section>
      </div>

      <section className="mon-card">
        <div className="tl-section-head">
          <h2 className="mon-section-title">{t('Timeline')}</h2>
          <span className="tl-section-actions">
            <a className="link-button" href={href('/timeline?alert=' + encodeURIComponent(a.id))}>{t('Open in Timeline')}</a>
            <ExportBundle query={{ alert: a.id }} />
          </span>
        </div>
        <TimelineView query={{ alert: a.id }} onRun={run => navigate(href('/timeline?run=' + encodeURIComponent(run)))} />
      </section>

      {otherSilences.length > 0 && (
        <section className="mon-card">
          <h2 className="mon-section-title">{silence ? t('Other silences that cover it') : t('Silences')}</h2>
          <ul className="mon-plain">
            {otherSilences.map(s => (
              <li key={s.id}>
                {s.comment} <small className="muted-text">{s.createdBy} · {t('until {when}', { when: format.dateTime(s.endsAt) })}</small>
                {canWrite && <button type="button" className="button btn-sm" onClick={() => endSilence(s.id, true)}>{t('End')}</button>}
              </li>
            ))}
          </ul>
        </section>
      )}

      {earlier.length > 0 && <EarlierIncidents id={a.id} outcomes={earlier} />}

      {silencing && (
        <SilenceModal id={a.id} current={silence} replaces={!!silence && (me.kind === 'person' || !silence.person)}
          onClose={() => setSilencing(false)} onDone={() => { setSilencing(false); void d.reload() }} />
      )}
      {takingOver && a.ack && (
        <TakeOverModal alert={a} ack={a.ack} onClose={() => { setTakingOver(false); void d.reload() }}
          onDone={() => { setTakingOver(false); void d.reload() }} />
      )}
      {confirmDialog}
    </div>
  )
}

// EvidenceScreenshots shows what the probes' browsers saw of the alert's pages within its window.
function EvidenceScreenshots({ shots }: { shots: Screenshot[] }) {
  const { t } = useI18n()
  const { locations } = useLocations()
  return (
    <section className="mon-card">
      <h2 className="mon-section-title">{t('What the browser saw')}</h2>
      <Screenshots shots={shots} locations={locations} />
    </section>
  )
}

// MonitorResults shows the alert's monitor's latest result from each location, when the metrics store
// holds none for the alert.
function MonitorResults({ id }: { id: string }) {
  const { t } = useI18n()
  const { locations } = useLocations()
  const m = useResource<{ location_results: LocationResult[] }>('/monitors/' + encodeURIComponent(id), { interval: 15_000, query: { beats: 0 } })
  if (m.error || (m.data && m.data.location_results.length === 0)) return <p className="muted-text">{t('No probe results for this alert.')}</p>
  if (!m.data) return <SkeletonRows rows={3} />
  return <LocationTable rows={m.data.location_results} locations={locations} />
}

function NoteList({ notes }: { notes: { by: string; text: string; at: string }[] }) {
  const { format } = useI18n()
  return <ul className="mon-notes">{notes.map((n, i) => <li key={i}><p className="pre-wrap">{n.text}</p><small className="muted-text">{n.by} · {format.dateTime(n.at)}</small></li>)}</ul>
}

function TimelineList({ events }: { events: TimelineEvent[] }) {
  const { t, format } = useI18n()
  return (
    <ol className="mon-timeline">
      {events.map((e, i) => (
        <li key={i} data-kind={e.kind}>
          <time dateTime={e.at}>{format.dateTime(e.at)}</time>
          <span>
            <strong>{timelineKinds[e.kind] ? t(timelineKinds[e.kind]) : e.kind}</strong>
            {e.by && <span className="muted-text"> · {e.by}</span>}
            {e.via && <span className="muted-text"> ({e.via})</span>}
            {e.from && <span className="muted-text"> · {t('took over from {who}', { who: e.from })}</span>}
            {e.text && <span className="mon-timeline-text"> {e.text}</span>}
            {e.machine && <span className="muted-text"> · {e.machine}</span>}
          </span>
        </li>
      ))}
    </ol>
  )
}

// EarlierIncidents lists the alert's earlier episodes that Beacon keeps, each a link to what was kept
// of it; current marks the one on show.
function EarlierIncidents({ id, outcomes, current }: { id: string; outcomes: Outcome[]; current?: string }) {
  const { t, format } = useI18n()
  return (
    <section className="mon-card" id="earlier-incidents">
      <h2 className="mon-section-title">{t('Earlier incidents')}</h2>
      <ul className="mon-plain mon-outcomes">
        {outcomes.map(o => {
          const to = href('/alerts/' + encodeURIComponent(id) + '/episodes/' + encodeURIComponent(episodeOf(o)))
          return (
            <li key={o.id} data-current={o.id === current ? 'true' : undefined}>
              <a href={to} aria-current={o.id === current ? 'page' : undefined} onClick={e => { e.preventDefault(); navigate(to) }}>
                {format.dateTime(o.started_at)} – {format.dateTime(o.resolved_at)}
              </a>
              <small className="muted-text">
                {format.duration(new Date(o.resolved_at).getTime() - new Date(o.started_at).getTime())}
                {o.human_acknowledgement ? ' · ' + t('Acknowledged by {who}', { who: o.human_acknowledgement.by }) : ''}
                {(o.agent_deliveries ?? []).length > 0 ? ' · ' + t('Agents woken: {hooks}', { hooks: (o.agent_deliveries ?? []).map(x => x.hook).join(', ') }) : ''}
              </small>
            </li>
          )
        })}
      </ul>
    </section>
  )
}

// EarlierIncident is an earlier episode of the alert, as a link from its card, a notification or the
// history names it: what Beacon kept of it, its outcome and the notes and actions the audit log holds
// over its time. Acting on the alert is for its current episode, on the alert's own page.
function EarlierIncident({ alert: a, outcome: o, outcomes }: { alert: Alert; outcome: Outcome; outcomes: Outcome[] }) {
  const { t, format } = useI18n()
  const path = href('/alerts/' + encodeURIComponent(a.id))
  const audit = useResource<{ entries: AuditEntry[] }>('/audit', { query: { target: a.id, from: o.started_at, to: episodeEnd(a, o, outcomes), limit: 1000 } })
  const entries = audit.data?.entries ?? []
  const notes = entries.filter(e => e.action === 'add_note').map(e => ({ by: e.actor, text: e.detail ?? '', at: e.time })).reverse()
  const checks: [string, Verification | undefined][] = [[t('Latest check'), o.verification], [t('Last complete pass'), o.passing_check]]
  const others = outcomes.filter(x => episodeOf(x) !== a.episode || x.id === o.id)
  return (
    <div className="page-stack mon-alert">
      <header className="mon-head">
        <button type="button" className="icon-button" onClick={() => navigate(href('/alerts'))} aria-label={t('Back to the alerts')}>
          <Icon name="arrow-left" size="sm" />
        </button>
        <div className="mon-head-title">
          <h1>{alertTitle(t, { title: o.title, labels: a.labels })}</h1>
          <div className="mon-head-meta">
            <span className="mon-pill" data-tone={severityTone(o.severity)}>{t(severityWords[o.severity] ?? o.severity)}</span>
            <span className="mon-pill" data-tone="success"><Icon name="check-circle" size="xs" /><span>{t('Resolved')}</span></span>
            {o.services.length > 0 && <span className="muted-text">{o.services.join(', ')}</span>}
            <span className="muted-text">{t('Started {when}', { when: format.dateTime(o.started_at) })} · {t('resolved {when}', { when: format.dateTime(o.resolved_at) })}</span>
          </div>
        </div>
      </header>

      <div className="mon-banner" role="note">
        <Icon name="history" size="sm" />
        <div className="mon-banner-body">
          <p><strong>{t('An earlier incident of this alert')}</strong></p>
          <p>{t('It lasted {duration}. This is what Beacon kept of it; act on the alert from its current incident.', { duration: format.duration(Date.parse(o.resolved_at) - Date.parse(o.started_at)) })}</p>
        </div>
        <a className="button btn-sm" href={path} onClick={e => { e.preventDefault(); navigate(path) }}>
          {a.status === 'firing' ? t('Go to the current incident') : t('Go to the latest incident')}
        </a>
      </div>

      <section className="mon-card">
        <h2 className="mon-section-title">{t('What was checked')}</h2>
        {o.verification || o.passing_check
          ? (
            <ul className="mon-plain">
              {checks.map(([label, v]) => v && (
                <li key={label}>
                  <strong>{label}</strong>
                  <span>{t('{passed} passing, {failed} failing, {missing} without a result', { passed: v.passed, failed: v.failed, missing: v.missing })}</span>
                  <small className="muted-text">{v.by} · {format.dateTime(v.at)}</small>
                </li>
              ))}
            </ul>
          )
          : <p className="muted-text">{t('No check was recorded during this incident.')}</p>}
      </section>

      <div className="mon-two">
        <section className="mon-card">
          <h2 className="mon-section-title">{t('Notes')}</h2>
          {audit.error
            ? <p className="muted-text">{errorText(audit.error)}</p>
            : audit.loading ? <SkeletonRows rows={2} /> : notes.length ? <NoteList notes={notes} /> : <p className="muted-text">{t('No notes were left on it.')}</p>}
        </section>
        <section className="mon-card">
          <h2 className="mon-section-title">{t('Around it')}</h2>
          {(o.related_sessions ?? []).length === 0
            ? <p className="muted-text">{t('No related alerts, changes or sessions.')}</p>
            : (
              <ul className="mon-plain">
                {(o.related_sessions ?? []).map(s => (
                  <li key={s}>
                    <Icon name="terminal" size="xs" />
                    <a href={href('/sessions/' + encodeURIComponent(s))} onClick={e => { e.preventDefault(); navigate(href('/sessions/' + encodeURIComponent(s))) }}><Mono>{s}</Mono></a>
                  </li>
                ))}
              </ul>
            )}
        </section>
      </div>

      <section className="mon-card">
        <h2 className="mon-section-title">{t('Timeline')}</h2>
        {audit.loading ? <SkeletonRows rows={3} /> : <TimelineList events={episodeTimeline(o, entries)} />}
      </section>

      <EarlierIncidents id={a.id} outcomes={others} current={o.id} />
    </div>
  )
}

// TakeOverModal confirms taking an alert over from whoever holds it, naming them and showing their note,
// with the handover note to leave. It sends the acknowledgement as read (expected_ack), so that a change
// made meanwhile is refused rather than taken over unseen.
function TakeOverModal({ alert, ack, onClose, onDone }: { alert: Alert; ack: Ack; onClose: () => void; onDone: () => void }) {
  const { t, format } = useI18n()
  const [note, setNote] = useState('')
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState('')
  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setProblem('')
    try {
      await api.post('/alerts/' + encodeURIComponent(alert.id) + '/ack', { takeover: true, expected_ack: alert.ack_version, note: note.trim() })
      toast(t('You took over this alert'))
      onDone()
    } catch (err) {
      setProblem(err instanceof ApiError && err.code === 'alert.ack_changed' ? t('Someone acknowledged it meanwhile. Close this and read the alert again.') : errorText(err))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Modal open title={t('Take over from {who}?', { who: ack.by })} onClose={onClose} footer={(
      <>
        <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
        <button type="submit" form="takeover-form" className="button primary" disabled={busy}>{t('Take over the alert')}</button>
      </>
    )}>
      <form id="takeover-form" className="ws-form" onSubmit={save}>
        <p className="confirm-consequence">
          {personsAck(ack)
            ? t('{who} acknowledged this alert {when}. You become its owner, and the timeline and the alert chat record the handover.', { who: ack.by, when: format.relative(ack.at) })
            : t('{who} recorded an Agent acknowledgement {when}. You become the alert\'s owner: escalation to people pauses while your acknowledgement holds.', { who: ack.by, when: format.relative(ack.at) })}
        </p>
        {ack.note && (
          <blockquote className="mon-handover-note">
            <p className="pre-wrap">{ack.note}</p>
            <small className="muted-text">{ack.by} · {format.dateTime(ack.at)}</small>
          </blockquote>
        )}
        <Field label={t('Handover note')} htmlFor="takeover-note" help={t('What you will do next. People see it on the alert, the card and in the chat.')}>
          <textarea id="takeover-note" rows={3} maxLength={2000} value={note} autoFocus onChange={e => setNote(e.target.value)} />
        </Field>
        {problem && <p className="operation-error" role="alert">{problem}</p>}
      </form>
    </Modal>
  )
}

// SilenceModal silences the alert, or silences it again: the new silence replaces the one it has (a
// person's replaces any; an agent's or a token's is recorded beside a person's), from now for as long.
function SilenceModal({ id, current, replaces, onClose, onDone }: {
  id: string
  current?: ReturnType<typeof activeSilence>
  replaces: boolean
  onClose: () => void
  onDone: () => void
}) {
  const { t, format } = useI18n()
  const [duration, setDuration] = useState('1h')
  const [comment, setComment] = useState('')
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState('')
  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setProblem('')
    try {
      await api.post('/alerts/' + encodeURIComponent(id) + '/silence', { duration, comment })
      toast(t('Alert silenced'))
      onDone()
    } catch (err) {
      setProblem(errorText(err))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Modal open title={current ? t('Change the silence') : t('Silence this alert')} onClose={onClose} footer={(
      <>
        <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
        <button type="submit" form="silence-form" className="button primary" disabled={busy || !comment.trim()}>{t('Silence')}</button>
      </>
    )}>
      <form id="silence-form" className="ws-form" onSubmit={save}>
        {current && (
          <p className="confirm-consequence">
            {(current.person
              ? t('{who} silenced it until {when}.', { who: current.by, when: format.dateTime(current.until) })
              : t('An agent, {who}, silenced it until {when}; people are still notified.', { who: current.by, when: format.dateTime(current.until) }))
              + ' ' + (replaces
              ? t('This silence replaces it, from now for as long as you choose, sooner or later than it would have ended.')
              : t('A person\'s silence holds; yours is recorded beside it.'))}
          </p>
        )}
        <Field label={t('For')} htmlFor="silence-for">
          <select id="silence-for" value={duration} onChange={e => setDuration(e.target.value)}>
            {['30m', '1h', '2h', '4h', '8h', '24h'].map(x => <option key={x} value={x}>{x}</option>)}
          </select>
        </Field>
        <Field label={t('Why')} htmlFor="silence-why" help={t('It also acknowledges the alert. People are not notified until it ends.')}>
          <input id="silence-why" required value={comment} onChange={e => setComment(e.target.value)} />
        </Field>
        {problem && <p className="operation-error" role="alert">{problem}</p>}
      </form>
    </Modal>
  )
}
