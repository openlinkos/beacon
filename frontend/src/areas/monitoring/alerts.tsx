// Alerts: the alert groups in a state (firing, unacknowledged, silenced, inhibited) or the incidents that are over, as
// the numbers over the list choose (?view=), narrowed by severity, monitor, alert name and machine, acknowledged or
// silenced one by one or several at once; and each alert's own
// page (/alerts/ID, or an earlier incident of it, /alerts/ID/episodes/EPISODE). The page is for whoever the alert
// woke, on a phone as well: why it fires and since when, on which machine, who has it, what helped last time, what
// can be done now with the related alerts, then its response record, and what else is known of it last (the changes
// before it, what the browsers saw, the healing rules' runs, their agents' sessions, who was notified). Each thing is
// on the page once: what people wrote is in the record, and what has a list here is not in the record too
// (ownLists). What each location sees is on its monitor's page. An alert names the alert rule that raised it, with
// its expression and value, the notification rule that decides for it, and the alert that inhibits it. The silences
// have a page of their own (silences.tsx), whose dialog an alert opens filled with its labels. REST: /alerts,
// /alerts/{id}, /alerts/{id}/export, /alerts/bulk, /silences, /alert-rules/{id}, /probe-now, /audit.
import { useEffect, useRef, useState } from 'react'
import type { FormEvent, ReactNode } from 'react'
import { Icon } from '../../icons'
import { api, ApiError, apiURL, csrf, ensureOK, errorText, refresh, useResource } from '../../lib/api'
import { msg, useI18n } from '../../lib/i18n'
import { fullURL, href, Link, navigate, setQuery } from '../../lib/router'
import { useCalled, useCan, useMe } from '../../lib/session'
import { viaText } from '../../lib/words'
import { Card, Choose, Counts, DataTable, Dialog, EmptyState, Field, Mark, Modal, Moment, ObjectPage, PageHeader, SkeletonRows, Who, WhoLink, copyText, saveFile, shut, toast, useConfirm, useOpen } from '../../ui'
import type { Column, MenuItem } from '../../ui'
import { Target, useEngines } from '../access/marks'
import { kindText } from '../access/sessions'
import { changeSummary } from '../platform/changes'
import type { Change } from '../platform/changes'
import { HealingRuns, RunJob } from './alert-job'
import type { HealingCall } from './alert-job'
import type { Checked } from './checked'
import { NotifyRecords } from './alert-notices'
import { ExpiryModal } from './expiry'
import { EventsOf } from './security-events'
import { afterDoubleClick, locationName, reasonText, RowName, Screenshots, SeverityPill, severityWords, useChecked, useCheckedToast, useLocations } from './shared'
import type { Facts, MonitorItem, MonitorList, Screenshot } from './shared'
import { byHand, SilenceDialog, untilText } from './silences'
import type { Silence } from './silences'

type Ack = { by: string; via: string; note?: string; at: string; kind?: string; from?: string }
type Note = { by: string; via: string; text: string; at: string }

export type Alert = {
  id: string
  status: string
  severity: string
  title: string
  description?: string
  raised_by?: string // who raised or sent it, when Beacon did not judge it
  about?: { kind: string; name: string; owner?: string }[] // the people and agents it is about, and whose sign-ins fail, for whoever may read the sign-in log
  service?: string
  name?: string // the alert name its alerts share
  labels: Record<string, string>
  inhibited?: boolean // other firing alerts inhibit all of it: nobody is told
  inhibited_by?: Inhibited[]
  notification_rule?: { id: string; name?: string } // the rule that decides who is told of it now
  repeats?: number // how often people were told again
  alerts: number
  starts_at: string
  resolved_at?: string
  ack?: Ack
  ack_version?: string
  episode?: string
  silence?: { id: string; by: string; until: string; until_resolved?: boolean; kind?: string }
  machines?: string[] // in a list
  notes?: Note[]
  agents?: HealingCall[]
}

// An alert of a group that another firing alert inhibits, with that alert.
type Inhibited = { fingerprint: string; labels: Record<string, string>; by: { fingerprint: string; labels: Record<string, string>; alert?: string; title?: string } }

type AlertCount = { value: string; count: number }

// The alert rule an alert came from, as far as its page says it: its name, which the alert's evidence leaves out.
type RuleView = { rule: { id: string; name: string } }

type Verification = { id: string; at: string; by: string; via: string; passed: number; failed: number; missing: number }

type Outcome = {
  id: string; group: string; title: string; raised_by?: string; severity: string; services: string[]; machines?: string[]; started_at: string; resolved_at: string
  audit_until?: string
  human_acknowledgement?: { by: string; via: string; at: string }
  verification?: Verification
  passing_check?: Verification
  related_sessions?: string[]
  agent_deliveries?: {
    id?: string; hook: string; hook_name?: string; event: string; status: string; queued_at?: string; done_at?: string
    saved_job?: string; job_name?: string; machines?: string[]; by?: string; job?: string; reason?: string
    run?: { status: string; exit_code?: number; at: string; by: string; via: string }
  }[]
}

type AuditEntry = { time: string; actor: string; via: string; action: string; target?: string; detail?: string }

type AlertList = { alerts: Alert[]; counts: Record<string, number>; by_service?: AlertCount[]; by_name?: AlertCount[]; history?: { outcomes: Outcome[]; before?: string } }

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

// One entry of an alert's response record: what happened to the alert itself.
type RecordEvent = {
  at: string; kind: string; by?: string; via?: string; text?: string; reason?: string
  type?: string // what kind of actor acknowledged it
  from?: string; result?: string // the severity before and after; whose acknowledgement another took over
  until?: string // when a silence ends
  until_resolved?: boolean // or it ends when the alert does
  probes?: { location: string; status: string; reason?: string; http_status?: number }[] // what a check on demand found
}

// A session of an agent the alert called: its run is the alert's.
type AgentSession = { id: string; agent: string; machine: string; kind: string; command?: string; started: string; exit?: number }

// A note left in an earlier incident of the alert, whose page is there while Beacon keeps it (episode).
type EarlierNote = { by: string; via: string; at: string; text: string; episode?: string }

type Related = {
  id: string; title: string; severity: string; raised_by?: string; service?: string; starts_at: string; why: string
  acknowledged: boolean; acknowledged_by?: string; acknowledged_kind?: string
}

// What came of each of several alerts acknowledged or silenced at once.
type BulkResult = { id: string; title?: string; ok: boolean; code?: string; by?: string; error?: string }

type Detail = {
  alert: Alert
  evidence: {
    alert?: { rule?: { id: string; expr: string }; value?: string } // the alert rule that raised it, and its value then
    probes: { results: ProbeResult[] }
    screenshots?: Screenshot[]
    related: Related[]
    changes_before: Change[]
    done: { sessions: AgentSession[] }
  }
  record: RecordEvent[] // the oldest first
  record_truncated?: boolean // with more before these
  silences: Silence[]
  outcomes: Outcome[]
  machines: string[]
  monitor_description?: string
  last_note?: EarlierNote
}

// The alerts that Beacon raises from monitors as failing; their titles come in the reader's language.
const monitorAlerts = ['ServiceDown', 'ServiceDegraded', 'MainlandPathDegraded']

// The alerts Beacon raises about accounts and secrets, which stand for a time: whoever administers may end them sooner.
const recordAlerts = ['OwnerRoleGiven', 'SignInFailures', 'SecretReadsUnusual', 'SecretReflected']

// isOwnAlert reports whether Beacon raised the alert from a monitor, so its evidence says what its
// English description says.
export function isOwnAlert(a: { labels?: Record<string, string> }): boolean {
  return monitorAlerts.includes(a.labels?.alertname ?? '')
}

// What each kind of entry of the response record is called.
const recordKinds: Record<string, string> = {
  started: msg('Started'), resolved: msg('Resolved'), acknowledged: msg('Acknowledged'), note: msg('Note'),
  silenced: msg('Silenced'), silence_ended: msg('Silence ended'), severity_raised: msg('Severity raised'), alert_added: msg('Alert added'), probe_now: msg('Checked again'),
  agent: msg('Healing rule'),
}

// ownLists are the kinds of entry that have a list of their own on the page, with more of each: Self-healing and the
// notification record.
const ownLists = ['agent', 'agent_run', 'job', 'notified', 'buzzed', 'pushover', 'notification']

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

// earlierRecord is the response record of an earlier episode, from what Beacon kept of it: when it started and
// resolved, and the audit log's entries for the alert over its time (acknowledgements, notes, silences and checks).
function earlierRecord(o: Outcome, entries: AuditEntry[]): RecordEvent[] {
  const events: RecordEvent[] = [{ at: o.started_at, kind: 'started' }]
  for (const e of entries) {
    const base = { at: e.time, by: e.actor, via: e.via }
    switch (e.action) {
      case 'ack': events.push({ ...base, kind: 'acknowledged', text: e.via === 'pushover' ? undefined : e.detail }); break // a phone's names only the alert
      case 'add_note': events.push({ ...base, kind: 'note', text: e.detail }); break
      case 'silence': events.push({ ...base, kind: 'silenced', text: e.detail?.replace(/^(?:[\dhms.]+|until resolved): /, ''), until_resolved: e.detail?.startsWith('until resolved: ') }); break // without how long it was made for
      case 'probe_now': events.push({ ...base, kind: 'probe_now' }); break
      case 'wake_agent': if (!o.agent_deliveries?.length) events.push({ at: e.time, kind: 'agent', text: e.detail }); break // older outcomes keep no calls (earlierCalls)
    }
  }
  events.push({ at: o.resolved_at, kind: 'resolved' })
  return events.sort((x, y) => Date.parse(x.at) - Date.parse(y.at))
}

// earlierCalls are what self-healing did about an earlier episode, as its outcome kept it.
function earlierCalls(o: Outcome): HealingCall[] {
  return (o.agent_deliveries ?? []).map((d, i) => ({ ...d, kind: d.saved_job ? 'job' : 'webhook', delivery: d.id || String(i), at: d.queued_at || d.done_at || o.started_at }))
}

const views = ['firing', 'unacknowledged', 'silenced', 'inhibited', 'resolved'] as const
type View = (typeof views)[number]

const alertPath = (id: string, episode?: string) => '/alerts/' + encodeURIComponent(id) + (episode ? '/episodes/' + encodeURIComponent(episode) : '')

// whoKind is an actor's kind as Who takes it: a token's action names no person.
const whoKind = (kind?: string) => (kind === 'unattributed' ? 'token' : kind)

// inhibitors are the alerts that inhibit an alert, each once.
function inhibitors(a: Alert): Inhibited['by'][] {
  const seen = new Set<string>()
  return (a.inhibited_by ?? []).map(x => x.by).filter(by => !seen.has(by.fingerprint) && !!seen.add(by.fingerprint))
}

// InhibitedBy names the alerts that inhibit an alert, each to its page.
function InhibitedBy({ alert: a }: { alert: Alert }) {
  return <span className="mon-names">{inhibitors(a).map(by => (by.alert ? <Link key={by.fingerprint} href={href(alertPath(by.alert))}>{by.title || by.labels.alertname}</Link> : <span key={by.fingerprint}>{by.labels.alertname}</span>))}</span>
}

export function AlertsPage({ query, selected, episode }: {
  query: URLSearchParams
  selected?: string
  episode?: string // the incident of the selected alert, when not its latest
}) {
  const { t, format } = useI18n()
  const called = useCalled()
  const view = (views as readonly string[]).includes(query.get('view') ?? '') ? query.get('view') as View : 'firing'
  const severity = query.get('severity') ?? ''
  const machine = query.get('machine') ?? ''
  const service = query.get('service') ?? ''
  const name = query.get('name') ?? ''
  const canWrite = useCan('alerts:write')
  const [silencing, setSilencing] = useState<{ alerts: Alert[]; done: () => void }>()
  const list = useResource<AlertList>('/alerts', { interval: 15_000, query: { state: view === 'resolved' ? 'firing' : view, severity, service, name, limit: 500 } })
  const past = useResource<AlertList>('/alerts', { interval: 15_000, query: { state: 'resolved', limit: 200 } })
  const counts = list.data?.counts
  // an alert that left the firing ones is among those that are over at once
  const { reload: rereadPast } = past
  const fires = counts && [counts.firing, ...(list.data?.alerts ?? []).map(a => a.id)].join()
  const seen = useRef(fires)
  useEffect(() => {
    if (seen.current !== undefined && fires !== undefined && seen.current !== fires) void rereadPast()
    seen.current = fires ?? seen.current
  }, [fires, rereadPast])
  const history = past.data?.history
  const open = (id: string, episode?: string) => navigate(href(alertPath(id, episode)) + location.search)
  const close = () => navigate(href('/alerts') + location.search)

  // the machines to choose from are those of the list, whichever it is narrowed to
  const rows = list.data?.alerts
  const machines = [...new Set([...(view === 'resolved' ? history?.outcomes ?? [] : rows ?? []).flatMap(a => a.machines ?? []), ...(machine ? [machine] : [])])].sort()

  // several does one thing to the alerts chosen, says how many are done, and shows those left out with why.
  async function several(picked: Alert[], body: Record<string, string>, done: (n: number) => string, clear: () => void) {
    const ids = picked.map(a => a.id)
    try {
      const results: BulkResult[] = []
      for (let i = 0; i < ids.length; i += 100) results.push(...(await api.post<{ results: BulkResult[] }>('/alerts/bulk', { ...body, ids: ids.slice(i, i + 100) })).results)
      const n = results.filter(r => r.ok).length
      if (n > 0) toast(done(n))
      const rest = results.filter(r => !r.ok)
      if (rest.length > 0) toast(leftOut(t, called, rest, new Map(picked.map(a => [a.id, a.title]))), 'info')
      clear()
    } finally {
      await Promise.all([refresh('/alerts'), refresh('/silences')])
    }
  }

  const muted = view === 'silenced' || (view === 'firing' && list.data?.alerts.some(activeSilence))
  const every: Column<Alert>[] = [
    {
      key: 'title', header: t('Alert'), primary: true, value: a => a.title + ' ' + (called(a.raised_by) || (a.service ?? '')),
      render: a => <RowName mark={<AlertMark severity={a.severity} />} name={a.title} sub={a.raised_by ? t('Raised by {name}', { name: called(a.raised_by) }) : isOwnAlert(a) ? undefined : a.service} />,
    },
    {
      key: 'severity', header: t('Severity'), width: '110px', value: a => severityOrder(a.severity), searchable: false,
      render: a => <SeverityPill severity={a.severity} />,
    },
    { key: 'machine', header: t('Machine'), width: '150px', value: a => a.machines?.join(' '), render: a => a.machines?.join(t(', ')) },
    {
      key: 'ack', header: t('Acknowledged by'), width: '200px', value: a => a.ack?.by, keep: true,
      render: a => (a.ack ? <Who name={a.ack.by} kind={whoKind(a.ack.kind)} /> : a.inhibited ? <span className="pill-status neutral">{t('Inhibited')}</span> : <span className="pill-status warning">{t('Unacknowledged')}</span>),
    },
    {
      key: 'silence', header: t('Silenced until'), width: '220px', searchable: false, value: a => activeSilence(a)?.until,
      render: a => {
        const s = activeSilence(a)
        return s && <span className="mon-who alert-until"><Icon name="timer" size="xs" /><Who name={s.by} kind={whoKind(s.kind)} /><small>{s.until_resolved ? t('resolved') : byHand(s.until) ? t('ended by hand') : format.dateTime(s.until)}</small></span>
      },
    },
    { key: 'inhibited', header: t('Inhibited by'), width: '240px', sortable: false, value: a => inhibitors(a).map(by => by.title ?? by.labels.alertname).join(' '), render: a => <InhibitedBy alert={a} /> },
    {
      key: 'starts_at', header: t('Started'), width: '130px', value: a => a.starts_at, searchable: false,
      render: a => <time dateTime={a.starts_at} title={format.dateTime(a.starts_at)}>{format.relative(a.starts_at)}</time>,
    },
  ]
  const columns = every.filter(c => (c.key !== 'ack' || (view !== 'unacknowledged' && view !== 'inhibited')) && (c.key !== 'silence' || muted) && (c.key !== 'machine' || machines.length > 0) && (c.key !== 'inhibited' || view === 'inhibited'))
  // what there is to narrow the list by, each with how many alerts have it; what the address names stays among them
  const counted = (of: AlertCount[] | undefined, chosen: string): [string, string][] => [...(of ?? []), ...(chosen && !of?.some(x => x.value === chosen) ? [{ value: chosen, count: 0 }] : [])]
    .filter(x => x.value).map(x => [x.value, x.count ? x.value + ' (' + x.count + ')' : x.value])

  const filters = <>
    <select value={severity} aria-label={t('Severity')} onChange={e => setQuery({ severity: e.target.value })}>
      <option value="">{t('Every severity')}</option>
      {['critical', 'warning', 'info'].map(s => <option key={s} value={s}>{t(severityWords[s])}</option>)}
    </select>
    {machines.length > 0 && (
      <select value={machine} aria-label={t('Machine')} onChange={e => setQuery({ machine: e.target.value })}>
        <option value="">{t('All machines')}</option>
        {machines.map(m => <option key={m} value={m}>{m}</option>)}
      </select>
    )}
    {view !== 'resolved' && <>
      <Choose label={t('Monitor')} value={service} choices={[{ options: counted(list.data?.by_service, service) }]} onChange={v => setQuery({ service: v, page: null })} />
      <Choose label={t('Alert name')} value={name} choices={[{ options: counted(list.data?.by_name, name) }]} onChange={v => setQuery({ name: v, page: null })} />
    </>}
  </>

  return (
    <div className="page-stack">
      <PageHeader title={t('Alerts')} />
      <Counts label={t('State')} value={view} none="firing" onChange={v => setQuery({ view: v === 'firing' ? null : v, sort: null, page: null })} items={[
        { key: 'firing', label: t('Firing'), icon: 'triangle-alert', tone: 'danger', count: counts?.firing },
        { key: 'unacknowledged', label: t('Unacknowledged'), icon: 'user', tone: 'warning', count: counts?.unacknowledged },
        { key: 'silenced', label: t('Silenced'), icon: 'timer', tone: 'neutral', count: counts?.silenced },
        { key: 'inhibited', label: t('Inhibited'), icon: 'layers', tone: 'neutral', count: counts?.inhibited },
        { key: 'resolved', label: t('Resolved'), icon: 'check-circle', tone: 'success', count: history && !history.before ? history.outcomes.length : undefined },
      ]} />
      {view === 'resolved'
        ? <Incidents first={history} error={past.error && errorText(past.error)} severity={severity} machine={machine} filters={filters} onOpen={o => open(o.group, episodeOf(o))} />
        : (
          <DataTable
            key={view}
            label={t('Alerts')}
            rows={rows?.filter(a => !machine || a.machines?.includes(machine))}
            loading={list.loading}
            error={list.error && errorText(list.error)}
            columns={columns}
            rowKey={a => a.id}
            urlState
            defaultSort={{ key: 'starts_at', dir: 'desc' }}
            searchPlaceholder={t('Search alerts')}
            filters={filters}
            onRowClick={a => open(a.id)}
            activeKey={selected}
            selectable={canWrite && 'phone'}
            bulkActions={(picked, clear) => <>
              <button type="button" className="button btn-sm" onClick={() => setSilencing({ alerts: picked, done: clear })}>{t('Silence')}</button>
              {view !== 'silenced' && (
                <button type="button" className="button btn-sm primary"
                  onClick={() => void several(picked, { action: 'ack' }, n => t('{count} acknowledged', { count: n }), clear).catch(err => toast(errorText(err), 'danger'))}>
                  {t('Acknowledge')}
                </button>
              )}
            </>}
            empty={<EmptyState icon={view === 'silenced' ? 'timer' : view === 'inhibited' ? 'layers' : 'check-circle'}
              title={view === 'silenced' ? t('No silenced alerts') : view === 'inhibited' ? t('No inhibited alerts') : view === 'unacknowledged' ? t('Nothing to acknowledge') : t('Nothing is firing')} />}
          />
        )}
      {silencing && (
        <SilenceForm count={silencing.alerts.length} onClose={() => setSilencing(undefined)}
          onSave={async body => { await several(silencing.alerts, { action: 'silence', ...body }, n => t('{count} silenced', { count: n }), silencing.done); setSilencing(undefined) }} />
      )}
      {selected && <AlertPage key={selected + '/' + (episode ?? '')} id={selected} episode={episode} onClose={close} />}
    </div>
  )
}

// leftOut names the alerts of several that were left as they are, each with why.
function leftOut(t: ReturnType<typeof useI18n>['t'], called: (who?: string) => string, results: BulkResult[], titles: Map<string, string>): string {
  const why = (r: BulkResult) => (r.code === 'alert.acknowledged' ? t('{who} has it', { who: called(r.by) })
    : r.code === 'alert.silenced' ? t('{who} silenced it for longer', { who: called(r.by) })
      : errorText(new ApiError(0, r.code ?? '', r.error ?? '')))
  const said = results.slice(0, 5).map(r => (titles.get(r.id) ?? r.title ?? r.id) + ' (' + why(r) + ')')
  if (results.length > said.length) said.push(t('{count} more', { count: results.length - said.length }))
  return t('{count} left as they were: {why}', { count: results.length, why: said.join(t(', ')) })
}

const severityOrder = (s: string) => ['critical', 'warning', 'info'].indexOf(s)

// AlertMark is an alert's mark in the colour of its severity, or one that is over.
function AlertMark({ severity, over, size = 'sm' }: { severity: string; over?: boolean; size?: 'sm' | 'lg' }) {
  return over
    ? <Mark icon="check" size={size} quiet={size === 'sm'} />
    : <Mark icon="triangle-alert" size={size} quiet={size === 'sm'} />
}

const lasted = (o: Outcome) => Date.parse(o.resolved_at) - Date.parse(o.started_at)

// incidentColumns are what a list of incidents that are over says of each.
function incidentColumns(t: ReturnType<typeof useI18n>['t'], format: ReturnType<typeof useI18n>['format']): Column<Outcome>[] {
  return [
    { key: 'severity', header: t('Severity'), width: '110px', searchable: false, value: o => severityOrder(o.severity), render: o => <SeverityPill severity={o.severity} /> },
    {
      key: 'ack', header: t('Acknowledged by'), width: '200px', value: o => o.human_acknowledgement?.by,
      render: o => (o.human_acknowledgement ? <Who name={o.human_acknowledgement.by} /> : null),
    },
    { key: 'lasted', header: t('Duration'), width: '130px', searchable: false, value: lasted, render: o => format.duration(lasted(o)) },
    { key: 'starts_at', header: t('Started'), width: '170px', keep: true, searchable: false, value: o => o.started_at, render: o => <time dateTime={o.started_at}>{format.dateTime(o.started_at)}</time> },
  ]
}

// Incidents lists the incidents that are over, the latest first: the first page, and those asked for after it.
function Incidents({ first, error, severity, machine, filters, onOpen }: {
  first?: AlertList['history']
  error?: string
  severity: string
  machine: string
  filters: ReactNode
  onOpen: (o: Outcome) => void
}) {
  const { t, format } = useI18n()
  const called = useCalled()
  const [older, setOlder] = useState<Outcome[]>([])
  const [cursor, setCursor] = useState<string | undefined>()
  const [busy, setBusy] = useState(false)
  const before = cursor ?? first?.before
  async function more() {
    setBusy(true)
    try {
      const page = await api.get<AlertList>('/alerts', { query: { state: 'resolved', before, limit: 200 } })
      setOlder(o => [...o, ...(page.history?.outcomes ?? [])])
      setCursor(page.history?.before ?? '')
    } catch (err) {
      toast(errorText(err), 'danger')
    } finally {
      setBusy(false)
    }
  }
  const columns: Column<Outcome>[] = [
    {
      key: 'title', header: t('Alert'), primary: true, value: o => o.title,
      render: o => <RowName mark={<AlertMark severity={o.severity} over />} name={o.title} sub={o.raised_by && t('Raised by {name}', { name: called(o.raised_by) })} />,
    },
    ...incidentColumns(t, format),
  ]
  const all = first && [...first.outcomes, ...older]
  if (all?.some(o => o.machines?.length)) {
    columns.splice(2, 0, { key: 'machine', header: t('Machine'), width: '150px', value: o => o.machines?.join(' '), render: o => o.machines?.join(t(', ')) })
  }
  return (
    <DataTable label={t('Resolved')} rows={all?.filter(o => (!severity || o.severity === severity) && (!machine || o.machines?.includes(machine)))} loading={!first && !error} error={error} columns={columns}
      rowKey={o => o.group + '/' + episodeOf(o)} urlState defaultSort={{ key: 'starts_at', dir: 'desc' }} searchPlaceholder={t('Search alerts')} filters={filters} onRowClick={onOpen}
      footer={before ? <button type="button" className="button btn-sm" disabled={busy} onClick={() => void more()}>{t('Load more')}</button> : undefined}
      empty={<EmptyState icon="check-circle" title={t('Nothing resolved recently')} />} />
  )
}

// activeSilence is the alert's silence while it holds. It mutes the alert, but for a token's, which is only
// recorded: people are still notified.
function activeSilence(a: Alert): { id: string; by: string; until: string; until_resolved?: boolean; kind?: string; mutes: boolean } | undefined {
  const s = a.silence
  if (!s || a.status !== 'firing' || Date.parse(s.until) <= Date.now()) return undefined
  return { ...s, mutes: s.kind !== 'unattributed' }
}

// AlertPage is an alert's own page, or, where the address names an earlier incident of it that Beacon keeps, that
// incident's.
function AlertPage({ id, episode, onClose }: { id: string; episode?: string; onClose: () => void }) {
  const { t, format } = useI18n()
  const called = useCalled()
  const me = useMe()
  const canWrite = useCan('alerts:write')
  const canNote = useCan('alerts:write|alerts:raise')
  const canShare = useCan('accounts:write') && me.features.share_links && me.kind !== 'agent'
  const d = useResource<Detail>('/alerts/' + encodeURIComponent(id), { interval: 15_000 })
  const canRun = useCan('machines:ssh')
  const mayDate = useCan('config:write')
  const mayRule = useCan('config:write|accounts:write') && me.features.settings && me.kind !== 'agent' // as the notification rules' page asks
  const [silencing, toggleSilencing, closeSilencing] = useOpen()
  const [dating, toggleDating, closeDating] = useOpen()
  const [running, toggleRunning, closeRunning] = useOpen()
  const [alike, toggleAlike, closeAlike] = useOpen()
  const [takingOver, setTakingOver] = useState(false)
  const { locations } = useLocations()
  const say = useCheckedToast()
  const [busy, setBusy] = useState(false)
  const [confirm, confirmDialog] = useConfirm()
  // The alert's monitor, when a monitor raised it. No probe checks a group or a push monitor: it offers no
  // check again, and a group's reason is its monitors'.
  const da = d.data?.alert
  const watched = da?.about?.length ? undefined : da?.service // one about a person or an agent names Beacon as its service
  const mon = useResource<MonitorItem>(watched ? '/monitors/' + encodeURIComponent(watched) : null, { interval: 15_000, query: { beats: 0 } })
  const kind = mon.data?.type
  const group = kind === 'group' ? mon.data?.id : undefined
  const members = useResource<MonitorList>(group ? '/monitors' : null, { interval: 15_000, query: { group } })
  // The alert rule that raised it, which its evidence names.
  const ruleID = d.data?.evidence.alert?.rule?.id
  const rule = useResource<RuleView>(ruleID ? '/alert-rules/' + encodeURIComponent(ruleID) : null, { interval: 30_000 })

  // What was read stays, with what is typed on it, when it cannot be read again; an alert that is gone goes.
  if (d.error && (!d.data || d.error.status === 404)) {
    return (
      <ObjectPage title={id} onClose={onClose}>
        <EmptyState icon="search" title={d.error.status === 404 ? t('No alert {id}', { id }) : t('The alert could not be read.')}>{d.error.status === 404 ? undefined : errorText(d.error)}</EmptyState>
      </ObjectPage>
    )
  }
  if (!d.data) return <ObjectPage title={t('Alert')} onClose={onClose}><SkeletonRows rows={10} /></ObjectPage>
  const { alert: a, evidence, outcomes } = d.data
  const service = watched && (mon.data
    ? <Link href={href('/monitors/' + encodeURIComponent(watched))}>{mon.data.name}</Link>
    : watched)
  // A link to an episode (from a card, a notification or the history) shows the alert itself when it
  // names the current episode, and what was kept of an earlier one when Beacon still keeps it.
  const shown = episode && episode !== a.episode ? outcomes.find(o => episodeOf(o) === episode) : undefined
  if (shown) return <EarlierIncident alert={a} outcome={shown} until={episodeEnd(a, shown, outcomes)} service={service} onClose={onClose} />
  const gone = !!episode && episode !== a.episode
  const earlier = outcomes.filter(o => episodeOf(o) !== a.episode)
  const firing = a.status === 'firing'
  const path = '/alerts/' + encodeURIComponent(a.id)
  // A person takes over an alert someone else holds: an agent, a token, a phone or another person.
  const canTakeOver = canWrite && firing && me.kind === 'person' && a.ack !== undefined && !((a.ack.kind ?? 'person') === 'person' && a.ack.by === me.name) // older ones name no kind
  const silence = activeSilence(a)
  // The other silences that cover the alert, such as one made by labels for several alerts.
  const otherSilences = d.data.silences.filter(s => s.id !== silence?.id && s.status.state !== 'expired')

  // reread shows what an action changed everywhere it is on screen: this page, the list under it, the counts
  const reread = () => Promise.all([refresh('/alerts'), refresh('/silences')])

  function endSilence(silenceID: string, mutes: boolean) {
    confirm({
      title: t('End this silence now?'),
      consequence: mutes ? t('The alerts it covers notify people again.') : t('It mutes nothing: people are notified as they were.'),
      confirmLabel: t('End silence'),
      run: async () => {
        await api.del('/silences/' + encodeURIComponent(silenceID))
        toast(t('Silence ended'))
        await reread()
      },
    })
  }

  async function act(fn: () => Promise<unknown>, done?: string): Promise<boolean> {
    setBusy(true)
    try {
      await fn()
      if (done) toast(done)
      await reread()
      return true
    } catch (err) {
      toast(err instanceof ApiError && err.code === 'incident.changed' ? t('The alert changed meanwhile. Read it again.') : errorText(err), 'danger')
      return false
    } finally {
      afterDoubleClick(() => setBusy(false))
    }
  }

  const menu: MenuItem[] = []
  // What a person or an agent raised stands until they, or an owner, end it; the rest ends with its cause.
  const { alertname, severity: _, machine, sender = '', ...labels } = a.labels
  const raised = sender.startsWith('user:') || sender.includes(' / ')
  if (firing && alertname && (sender === 'user:' + me.username || me.role === 'owner' && (raised || !sender && recordAlerts.includes(alertname)))) {
    menu.push({
      label: t('End alert'), icon: 'check', onSelect: () => confirm({
        title: t('End this alert?'),
        consequence: raised ? t('It can be raised again.') : t('It fires again only when it happens anew.'),
        confirmLabel: t('End alert'),
        run: async () => { await api.post('/alerts', { name: alertname, machine, labels, resolved: true }); toast(t('Alert ended')); await reread() },
      }),
    })
  }
  if (canWrite && firing) menu.push({ label: t('Silence similar alerts'), icon: 'timer', onSelect: () => toggleAlike() })
  if (canShare) {
    menu.push({
      label: t('Copy share link'), icon: 'external-link', onSelect: () => void (async () => {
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

  // Beacon's own alerts say why and where in words, from what each location sees, rather than in the English
  // description written for chat and agents (from edge-1, edge-2: body). The evidence gives each check as it was
  // made (ok: it passed): an upside-down monitor counts a passing one as down.
  const upside = !!mon.data?.upside_down
  const failing = evidence.probes.results.filter(r => r.ok === upside && !r.stale)
  const facts = (r: ProbeResult): Facts => (mon.data?.state.reason === r.reason ? mon.data?.state : undefined) ?? (r.http_status ? { seen: String(r.http_status) } : {})
  const why = !firing ? [] : (failing.length
    ? [reasonText(t, upside ? 'upside_down' : failing[0].reason, facts(failing[0])), t('from {locations}', { locations: failing.map(r => locationName(locations, r.location)).join(t(', ')) })]
    : kind !== 'group' ? [reasonText(t, mon.data?.state.reason, mon.data?.state)] // a push monitor's, or an upside-down one's
      : [(members.data?.monitors ?? []).filter(m => m.state.status === 'down' || m.state.status === 'degraded')
        .map(m => (m.state.reason ? t('{monitor}: {reason}', { monitor: m.name, reason: reasonText(t, m.state.reason, m.state) }) : m.name)).join(' · ')]).filter(Boolean)
  const probed = !mon.loading && (mon.data ? kind !== 'group' && kind !== 'push' && !mon.data.paused : evidence.probes.results.length > 0)
  const failures = (evidence.screenshots ?? []).filter(s => s.kind === 'failure')
  const canDate = mayDate && a.labels.alertname === 'ResourceExpiring' && !!a.service // the service of its alerts is the resource
  const machines = d.data.machines ?? []
  const last = d.data.last_note
  const about = d.data.monitor_description
  const { changes_before: changes, done: { sessions } } = evidence
  const ruled = evidence.alert?.rule
  const value = evidence.alert?.value
  const inhibiting = firing ? inhibitors(a) : []

  // On a wide window what happened is on the left and what the alert is on the right; on a phone the parts are in
  // one column, in the order they are needed (monitoring.css, .alert-part).
  const details = () => (
    <div className="mon-split alert-split">
      <div>
        {last && (
          <div className="alert-part" data-part="last">
            <Card title={t('Last time')} actions={last.episode && <Link className="button" href={href(alertPath(a.id, last.episode))}>{t('View incident')}</Link>}>
              <p className="alert-last pre-wrap">{last.text}</p>
              <span className="mon-who"><Who name={last.by} /><small title={viaText(t, last.via)}>{format.dateTime(last.at)}</small></span>
            </Card>
          </div>
        )}
        <div className="alert-part" data-part="past">
          <Card title={t('Response record')} actions={<ExportAlert id={a.id} />}>
            {d.data!.record_truncated && <p className="muted-text">{t('Older entries are not shown.')}</p>}
            <ResponseRecord events={d.data!.record.filter(e => !ownLists.includes(e.kind))} upside={upside} />
          </Card>
          {changes.length > 0 && <ChangesBefore changes={changes} />}
          {failures.length > 0 && <Card title={t('What the browser saw')}><Screenshots shots={failures} locations={locations} /></Card>}
          {!mon.loading && !mon.data && evidence.probes.results.length > 0 && <ProbeResults results={evidence.probes.results} />}
          {!!a.agents?.length && <Card title={t('Self-healing')}><HealingRuns calls={a.agents} /></Card>}
          {sessions.length > 0 && <AgentSessions alert={a} sessions={sessions} />}
          <NotifyRecords id={a.id} episode={a.episode} firing={firing} />
        </div>
      </div>
      <div>
        <div className="alert-part" data-part="facts">
          <Card>
            <dl className="facts">
              <div><dt>{t('Started')}</dt><dd><time dateTime={a.starts_at}>{format.dateTime(a.starts_at)}</time></dd></div>
              <div><dt>{t('Duration')}</dt><dd>{format.duration((a.resolved_at ? Date.parse(a.resolved_at) : Date.now()) - Date.parse(a.starts_at))}</dd></div>
              {a.raised_by && <div><dt>{t('Raised by')}</dt><dd><WhoLink name={a.raised_by} kind={raised ? undefined : 'token'} /></dd></div>}
              {[['agent', t('Agent')], ['person', t('Member')], ['account', t('Account')], ['address', t('Address')]].map(([kind, label]) => {
                const about = a.about?.filter(x => x.kind === kind) ?? []
                return about.length > 0 && (
                  <div key={kind}>
                    <dt>{label}</dt>
                    <dd className="mon-names">{kind === 'address' ? about.map(x => x.name).join(', ')
                      : about.map(x => <WhoLink key={x.name} name={x.owner ? x.owner + ' / ' + x.name : x.name} kind={kind === 'agent' ? 'agent' : 'person'} />)}</dd>
                  </div>
                )
              })}
              {machines.length > 0 && <div><dt>{t('Machine')}</dt><dd className="mon-names"><MachineLinks names={machines} /></dd></div>}
              {service && <div><dt>{mon.data ? t('Monitor') : t('Service')}</dt><dd>{service}</dd></div>}
              {ruleID && <div><dt>{t('Alert rule')}</dt><dd><Link href={href('/alert-rules/' + encodeURIComponent(ruleID))}>{rule.data?.rule.name ?? ruleID}</Link></dd></div>}
              {ruled && <div><dt>{t('Expression')}</dt><dd className="fact-mono">{ruled.expr}</dd></div>}
              {value && <div><dt>{t('Value')}</dt><dd className="fact-mono">{value}</dd></div>}
              {a.notification_rule && (
                <div>
                  <dt>{t('Notification rule')}</dt>
                  <dd>{mayRule ? <Link href={href('/notification-rules')}>{a.notification_rule.name || t('Default rule')}</Link> : a.notification_rule.name || t('Default rule')}{!!a.repeats && <small className="muted-text mon-line">{t('Notified again {count} times', { count: a.repeats })}</small>}</dd>
                </div>
              )}
              <EventsOf alert={a.labels.alertname} machine={a.labels.machine} />
              {a.ack && (
                <div>
                  <dt>{t('Acknowledged')}</dt>
                  <dd>
                    <span className="mon-who"><Who name={a.ack.by} kind={whoKind(a.ack.kind)} /><small title={viaText(t, a.ack.via)}>{format.dateTime(a.ack.at)}</small></span>
                  </dd>
                </div>
              )}
              {about && <div><dt>{t('Description')}</dt><dd className="pre-wrap">{about}</dd></div>}
            </dl>
          </Card>
        </div>
        <div className="alert-part" data-part="now">
          {canNote && <NoteForm publishes={canWrite} onAdd={text => act(() => api.post(path + '/notes', { text }), t('Note added'))} />}
          {evidence.related.length > 0 && <RelatedAlerts alerts={evidence.related} />}
          {otherSilences.length > 0 && (
            <Card title={silence ? t('Other silences') : t('Silences')}>
              <ul className="mon-members">
                {otherSilences.map(s => (
                  <li key={s.id}>
                    <span><Link href={href('/silences/' + encodeURIComponent(s.id))}>{s.comment}</Link><small className="muted-text">{s.createdBy} · {untilText(t, format, s)}</small></span>
                    {canWrite && <button type="button" className="button btn-sm" onClick={() => endSilence(s.id, true)}>{t('End')}</button>}
                  </li>
                ))}
              </ul>
            </Card>
          )}
        </div>
      </div>
    </div>
  )

  return (
    <ObjectPage title={a.title} onClose={onClose} menu={menu.length ? menu : undefined} mark={<AlertMark severity={a.severity} over={!firing} size="lg" />}
      status={<>
        <span className={'pill-status ' + (firing ? 'danger' : 'success')}>{firing ? t('Firing') : t('Resolved')}</span>
        {firing && a.inhibited && <span className="pill-status neutral">{t('Inhibited')}</span>}
        {firing && !a.ack && !a.inhibited && <span className="pill-status warning">{t('Unacknowledged')}</span>}
        <SeverityPill severity={a.severity} />
      </>}
      meta={isOwnAlert(a) ? undefined : a.description}
      actions={firing && (canWrite || canRun || canDate) && <>
        {canWrite && probed && (
          <button type="button" className="button" disabled={busy} onClick={() => void act(async () => say(await api.post<Checked>('/probe-now', { alert_id: a.id, ...(a.episode ? { expected_episode: a.episode } : {}), wait: 45 }), upside))}>
            <Icon name="refresh-cw" size="xs" /><span>{t('Check again')}</span>
          </button>
        )}
        {canDate && (
          <button type="button" className="button" disabled={busy} aria-expanded={!!dating} onClick={() => toggleDating()}>
            <Icon name="calendar-clock" size="xs" /><span>{t('Change date')}</span>
          </button>
        )}
        {canRun && (
          <button type="button" className="button" disabled={busy} aria-expanded={!!running} onClick={() => toggleRunning()}>
            <Icon name="calendar-clock" size="xs" /><span>{t('Run job')}</span>
          </button>
        )}
        {canWrite && (
          <button type="button" className="button" disabled={busy} aria-expanded={!!silencing} onClick={() => toggleSilencing()}>
            <Icon name="timer" size="xs" /><span>{t('Silence')}</span>
          </button>
        )}
        {canWrite && !a.ack && (
          <button type="button" className="button primary" disabled={busy} onClick={() => void act(() => api.post(path + '/ack', {}), t('Acknowledged'))}>
            <Icon name="check" size="xs" /><span>{t('Acknowledge')}</span>
          </button>
        )}
        {/* its place is kept, or what acts next to it moves under the finger */}
        {canWrite && a.ack && !canTakeOver && <button type="button" className="button" data-first="" disabled><Icon name="check" size="xs" /><span>{t('Acknowledged')}</span></button>}
        {canTakeOver && (
          <button type="button" className="button primary" disabled={busy} onClick={() => setTakingOver(true)}>
            <Icon name="user" size="xs" /><span>{t('Take over alert')}</span>
          </button>
        )}
      </>}
      tabs={[
        { key: 'details', label: t('Details'), render: details },
        { key: 'earlier', label: t('Earlier incidents'), count: earlier.length, hidden: earlier.length === 0, render: () => <EarlierIncidents outcomes={earlier} /> },
      ]}>
      {d.error && <p className="operation-error" role="alert">{errorText(d.error)}</p>}
      {gone && <p className="mon-banner"><span>{t('The linked incident is no longer kept.')}</span></p>}
      {isOwnAlert(a) && why.length > 0 && <p className="mon-banner" data-tone="danger"><strong>{why[0]}</strong>{why[1] && <span>{why[1]}</span>}</p>}
      {inhibiting.length > 0 && (
        <div className="mon-banner" role="status">
          <p>{a.inhibited ? t('Inhibited by') : t('Partly inhibited by')}</p>
          <InhibitedBy alert={a} />
        </div>
      )}
      {silence && (
        <div className="mon-banner" data-tone={silence.mutes ? undefined : 'warning'} role="status">
          <div>
            <p>{silence.until_resolved ? t('Silenced by {who} until resolved', { who: called(silence.by) }) : byHand(silence.until) ? t('Silenced by {who} until ended by hand', { who: called(silence.by) }) : t('Silenced by {who} until {when}', { who: called(silence.by), when: format.dateTime(silence.until) })}</p>
            {!silence.mutes && <p>{t('People are still notified.')}</p>}
          </div>
          {canWrite && <button type="button" className="button btn-sm" disabled={busy} onClick={() => endSilence(silence.id, silence.mutes)}>{t('End silence')}</button>}
        </div>
      )}
      {dating && <ExpiryModal name={a.service!} onClose={closeDating} onSaved={reread} />}
      {running && <RunJob alert={{ id: a.id, title: a.title, episode: a.episode }} machines={machines} onClose={closeRunning} />}
      {silencing && (
        <SilenceForm current={silence} replaces={!!silence && (me.kind !== 'token' || !silence.mutes)} onClose={closeSilencing}
          onSave={async body => { await api.post(path + '/silence', body); toast(t('Alert silenced')); closeSilencing(); void reread() }} />
      )}
      {alike && (
        <SilenceDialog matchers={Object.entries(a.labels).filter(([k]) => k !== 'sender').map(([k, v]) => ({ name: k, op: '=' as const, value: v }))} onClose={closeAlike}
          onSaved={s => { closeAlike(); navigate(href('/silences/' + encodeURIComponent(s.id))) }} />
      )}
      {takingOver && a.ack && (
        <TakeOverModal alert={a} ack={a.ack} onClose={() => { setTakingOver(false); void d.reload() }}
          onDone={() => { setTakingOver(false); void reread() }} />
      )}
      {confirmDialog}
    </ObjectPage>
  )
}


// MachineLinks are the machines an alert is about, each to its page, where its terminal is.
function MachineLinks({ names }: { names: string[] }) {
  return names.map(m => <Link key={m} href={href('/machines/' + encodeURIComponent(m))}>{m}</Link>)
}

// RelatedAlerts are the other alerts that fire about the same machine, monitor or failure domain, each with why it
// is related, since when, and who has it.
function RelatedAlerts({ alerts }: { alerts: Related[] }) {
  const { t, format } = useI18n()
  const called = useCalled()
  const why = (r: Related) => (r.why.startsWith('machine=') ? t('Same machine') : r.why === 'service' ? t('Same monitor') : t('Same failure domain'))
  return (
    <Card title={t('Related alerts')}>
      <ul className="mon-members">
        {alerts.map(r => (
          <li key={r.id}>
            <AlertMark severity={r.severity} />
            <span>
              <Link href={href(alertPath(r.id))}>{r.title}</Link>
              <small className="muted-text">{r.raised_by && t('Raised by {name}', { name: called(r.raised_by) }) + ' · '}{why(r)} · {format.relative(r.starts_at)}</small>
            </span>
            {r.acknowledged_by ? <Who name={r.acknowledged_by} kind={whoKind(r.acknowledged_kind)} /> : <span className="pill-status warning">{t('Unacknowledged')}</span>}
          </li>
        ))}
      </ul>
    </Card>
  )
}

// ProbeResults is what each location sees of a service that no monitor's page shows.
function ProbeResults({ results }: { results: ProbeResult[] }) {
  const { t, format } = useI18n()
  const { locations } = useLocations()
  return (
    <Card title={t('What each location sees')}>
      <div className="mon-table-wrap">
        <table className="mon-table">
          <thead><tr><th>{t('Location')}</th><th>{t('Result')}</th><th>{t('Why')}</th><th>{t('Failing since')}</th><th data-end="">{t('Response')}</th></tr></thead>
          <tbody>
            {results.map((r, i) => (
              <tr key={i}>
                <td><strong>{locationName(locations, r.location)}</strong>{r.service && <small className="muted-text"> {r.service}</small>}</td>
                <td><span className={'pill-status ' + (r.ok ? 'success' : r.stale ? 'neutral' : 'danger')}>{r.ok ? t('Passing') : r.stale ? t('No recent result') : t('Failing')}</span></td>
                <td data-label={r.ok || !r.reason ? t('Why') : undefined}>{r.ok ? '–' : <>{reasonText(t, r.reason, r.http_status ? { seen: String(r.http_status) } : undefined) || '–'}{r.http_status && r.reason !== 'http_status' ? <small className="muted-text"> HTTP {r.http_status}</small> : null}</>}</td>
                <td className="nowrap" data-label={t('Failing since')}>{r.failing_since ? format.dateTime(r.failing_since) : '–'}</td>
                <td className="nowrap" data-end="" data-label={t('Response')}>{r.duration_seconds !== undefined ? format.number(Math.round(r.duration_seconds * 1000)) + ' ms' : '–'}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </Card>
  )
}

// NoteForm adds a note to the alert, which its record then shows. The text stays when it could not be added.
function NoteForm({ publishes, onAdd }: { publishes: boolean; onAdd: (text: string) => Promise<boolean> }) {
  const { t } = useI18n()
  const [note, setNote] = useState('')
  const [busy, setBusy] = useState(false)
  async function add(e: FormEvent) {
    e.preventDefault()
    if (!note.trim()) return
    setBusy(true)
    if (await onAdd(note.trim())) setNote('')
    setBusy(false)
  }
  return (
    <Card>
      <form className="mon-note" onSubmit={add}>
        <Field label={t('Notes')} htmlFor="alert-note" help={publishes ? t('Begin with public: to show it on the status pages.') : undefined}>
          <textarea id="alert-note" rows={2} maxLength={2000} value={note} placeholder={t('What was found, what helped')} onChange={e => setNote(e.target.value)} />
        </Field>
        <button type="submit" className="button" disabled={busy || !note.trim()}>{t('Add note')}</button>
      </form>
    </Card>
  )
}

// ExportAlert downloads the alert's incident bundle: its record and evidence, with what the agents it called did.
function ExportAlert({ id }: { id: string }) {
  const { t } = useI18n()
  const [busy, setBusy] = useState(false)
  async function run() {
    setBusy(true)
    try {
      const r = await fetch(apiURL('/alerts/' + encodeURIComponent(id) + '/export'), {
        method: 'POST', credentials: 'same-origin', body: '{}',
        headers: { 'Content-Type': 'application/json', Accept: 'application/zip', 'X-CSRF-Token': csrf() },
      })
      await ensureOK(r)
      saveFile(await r.blob(), 'beacon-alert.zip', r.headers.get('Content-Disposition'))
    } catch (err) {
      toast(errorText(err), 'danger')
    } finally {
      setBusy(false)
    }
  }
  return (
    <button type="button" className="button" onClick={() => void run()} disabled={busy} title={t('Export as a zip')}>
      <Icon name="download" size="xs" /><span>{t('Export')}</span>
    </button>
  )
}

// ResponseRecord is what happened to an alert itself, the oldest first: each entry with who did it, and what they
// wrote. upside is an upside-down monitor's, whose checks fail when they pass.
function ResponseRecord({ events, upside }: { events: RecordEvent[]; upside?: boolean }) {
  const { t, format } = useI18n()
  const called = useCalled()
  const found = useChecked()
  const about = (e: RecordEvent) => {
    switch (e.kind) {
      case 'severity_raised': return e.from && e.result && t('{from} to {to}', { from: t(severityWords[e.from] ?? e.from), to: t(severityWords[e.result] ?? e.result) })
      case 'acknowledged': return e.from && t('took over from {who}', { who: called(e.from) })
      case 'silenced': return e.until_resolved ? t('until resolved') : byHand(e.until) ? t('until ended by hand') : e.until && t('until {when}', { when: format.dateTime(e.until) })
      case 'probe_now': return !!e.probes?.length && found({
        results: e.probes.filter(p => p.status !== 'missing').map(p => ({ ...p, ok: p.status === 'ok' })), missing: e.probes.filter(p => p.status === 'missing').map(p => p.location),
      }, upside)[0]
    }
  }
  return (
    <ol className="alert-record">
      {events.map((e, i) => {
        const more = about(e)
        return (
          <li key={i}>
            <time dateTime={e.at}>{format.dateTime(e.at)}</time>
            <div>
              <p>
                <span>{recordKinds[e.kind] ? t(recordKinds[e.kind]) : e.kind}</span>
                {e.by && <Who name={e.by} kind={e.kind === 'acknowledged' ? whoKind(e.type) : undefined} />}
                {e.via && <small className="muted-text">{viaText(t, e.via)}</small>}
                {more && <span>{more}</span>}
              </p>
              {e.text && <p className="pre-wrap">{e.text}</p>}
              {e.reason && <p className="muted-text">{t('why: {reason}', { reason: e.reason })}</p>}
            </div>
          </li>
        )
      })}
    </ol>
  )
}

// ChangesBefore are the changes made just before the alert started, those about its monitor or its machine first; a
// click opens one in the list of changes, among those of that time.
function ChangesBefore({ changes }: { changes: Change[] }) {
  const { t } = useI18n()
  const near = (c: Change, ms: number) => new Date(Date.parse(c.time) + ms).toISOString()
  const columns: Column<Change>[] = [
    { key: 'summary', header: t('Summary'), primary: true, render: c => changeSummary(t, c) },
    { key: 'source', header: t('Source'), render: c => (c.source === 'beacon' ? 'Beacon' : c.source) },
    { key: 'target', header: t('Target'), render: c => c.service || c.machine },
    { key: 'time', header: t('Time'), keep: true, render: c => <Moment at={c.time} /> },
  ]
  return (
    <Card title={t('Changes before it started')}>
      <DataTable label={t('Changes before it started')} rows={changes} columns={columns.map(c => ({ ...c, sortable: false }))} rowKey={c => c.id} search={false} pageSize={10}
        onRowClick={c => navigate(href('/changes?' + new URLSearchParams({ change: c.id, from: near(c, -1800_000), to: near(c, 1800_000) }).toString()))} />
    </Card>
  )
}

const latestSessions = 10

// AgentSessions are the latest sessions of the agents the alert called, each open to whoever may read records; the
// list of sessions, narrowed to the alert, has the rest. That list leaves out the sessions of one command unless it is
// asked for them, so it is when there is nothing else.
function AgentSessions({ alert: a, sessions }: { alert: Alert; sessions: AgentSession[] }) {
  const { t } = useI18n()
  const records = useCan('sessions:read|machines:ssh')
  const engines = useEngines(sessions)
  const all = { alert: a.id, state: 'ended', from: a.starts_at, ...(sessions.every(s => s.kind === 'exec') && { kind: 'exec' }) }
  const columns: Column<AgentSession>[] = [
    { key: 'what', header: t('What'), primary: true, render: s => <span className="record-text">{s.command ? <code className="cell-clip" title={s.command}>{s.command}</code> : kindText(t, s.kind)}</span> },
    { key: 'agent', header: t('Done by'), render: s => <Who name={s.agent} /> },
    { key: 'machine', header: t('Machine'), render: s => <Target machine={s.machine} engines={engines} /> },
    { key: 'exit', header: t('Exit'), align: 'end', render: s => s.exit !== undefined && <span className={'exit ' + (s.exit === 0 ? 'ok' : 'bad')}>{s.exit}</span> },
    { key: 'started', header: t('Started'), keep: true, render: s => <Moment at={s.started} /> },
  ]
  const list = { label: t('Sessions'), rows: sessions.slice(-latestSessions).reverse(), columns: columns.map(c => ({ ...c, sortable: false })), rowKey: (s: AgentSession) => s.id, search: false, pageSize: 0 }
  return (
    <Card title={t('Sessions')} actions={<Link className="button" href={href('/sessions?' + new URLSearchParams(all).toString())}>{t('All sessions')}</Link>}>
      {records ? <DataTable {...list} onRowClick={s => navigate(href('/sessions/' + encodeURIComponent(s.id)))} /> : <DataTable {...list} />}
    </Card>
  )
}

// EarlierIncidents lists the alert's earlier episodes that Beacon keeps, each with a page of what was kept.
function EarlierIncidents({ outcomes }: { outcomes: Outcome[] }) {
  const { t, format } = useI18n()
  const [started, ...columns] = incidentColumns(t, format).reverse()
  return (
    <DataTable label={t('Earlier incidents')} search={false} rows={outcomes} columns={[{ ...started, primary: true, width: undefined }, ...columns]} rowKey={o => o.id}
      defaultSort={{ key: 'starts_at', dir: 'desc' }} onRowClick={o => navigate(href(alertPath(o.group, episodeOf(o))))} />
  )
}

// sessionStart is when a session began, which its id starts with: 20261222-163744-d6dfd3-1, in UTC.
function sessionStart(id: string) {
  const m = /^(\d{4})(\d\d)(\d\d)-(\d\d)(\d\d)(\d\d)-/.exec(id)
  return m ? `${m[1]}-${m[2]}-${m[3]}T${m[4]}:${m[5]}:${m[6]}Z` : ''
}

// EarlierIncident is an earlier episode of the alert, as a link from its card, a notification or the
// history names it: what Beacon kept of it, its outcome and the notes and actions the audit log holds
// over its time. Acting on the alert is for its current episode, on the alert's own page.
function EarlierIncident({ alert: a, outcome: o, until, service, onClose }: { alert: Alert; outcome: Outcome; until?: string; service: ReactNode; onClose: () => void }) {
  const { t, format } = useI18n()
  const called = useCalled()
  const audit = useResource<{ entries: AuditEntry[] }>('/audit', { query: { target: a.id, from: o.started_at, to: until, limit: 1000 } })
  const passed = o.passing_check?.id === o.verification?.id ? undefined : o.passing_check // the latest check says it already
  const checks: [string, Verification | undefined][] = [[t('Latest check'), o.verification], [t('Last complete pass'), passed]]
  const calls = earlierCalls(o)
  const sessions = o.related_sessions ?? []
  return (
    <ObjectPage title={o.title} onClose={onClose} mark={<AlertMark severity={o.severity} over size="lg" />}
      status={<><span className="pill-status success">{t('Resolved')}</span><SeverityPill severity={o.severity} /></>}
      actions={<Link className="button" href={href(alertPath(a.id))}>{a.status === 'firing' ? t('Open current incident') : t('Open latest incident')}</Link>}>
      <div className="mon-split" data-side="first">
        <div>
          <Card title={t('Response record')}>
            {audit.error && <p className="operation-error" role="alert">{errorText(audit.error)}</p>}
            {audit.loading ? <SkeletonRows rows={3} /> : <ResponseRecord events={earlierRecord(o, audit.data?.entries ?? [])} />}
          </Card>
          {calls.length > 0 && <Card title={t('Self-healing')}><HealingRuns calls={calls} /></Card>}
          <NotifyRecords id={a.id} episode={episodeOf(o)} />
        </div>
        <div>
          <Card>
            <dl className="facts">
              {o.raised_by && <div><dt>{t('Raised by')}</dt><dd><WhoLink name={o.raised_by} kind={o.raised_by.includes(' / ') || a.labels.sender === 'user:' + o.raised_by ? undefined : 'token'} /></dd></div>}
              {service && <div><dt>{t('Monitor')}</dt><dd>{service}</dd></div>}
              <div><dt>{t('Started')}</dt><dd><time dateTime={o.started_at}>{format.dateTime(o.started_at)}</time></dd></div>
              <div><dt>{t('Resolved')}</dt><dd><time dateTime={o.resolved_at}>{format.dateTime(o.resolved_at)}</time></dd></div>
              <div><dt>{t('Duration')}</dt><dd>{format.duration(lasted(o))}</dd></div>
              {!!o.machines?.length && <div><dt>{t('Machine')}</dt><dd className="mon-names"><MachineLinks names={o.machines} /></dd></div>}
              {o.human_acknowledgement && (
                <div>
                  <dt>{t('Acknowledged')}</dt>
                  <dd><span className="mon-who"><Who name={o.human_acknowledgement.by} /><small title={viaText(t, o.human_acknowledgement.via)}>{format.dateTime(o.human_acknowledgement.at)}</small></span></dd>
                </div>
              )}
              {checks.map(([label, v]) => v && (
                <div key={label}>
                  <dt>{label}</dt>
                  <dd>
                    {t('{passed} passing, {failed} failing, {missing} without a result', { passed: v.passed, failed: v.failed, missing: v.missing })}
                    <small className="muted-text mon-line">{called(v.by)} · {format.dateTime(v.at)}</small>
                  </dd>
                </div>
              ))}
              {sessions.length > 0 && (
                <div>
                  <dt>{t('Sessions')}</dt>
                  <dd className="mon-names">{sessions.map(s => <Link key={s} href={href('/sessions/' + encodeURIComponent(s))}>{format.moment(sessionStart(s)) || s}</Link>)}</dd>
                </div>
              )}
            </dl>
          </Card>
        </div>
      </div>
    </ObjectPage>
  )
}

// TakeOverModal confirms taking an alert over from whoever holds it, naming them and showing their note,
// with the handover note to leave. It sends the acknowledgement as read (expected_ack), so that a change
// made meanwhile is refused rather than taken over unseen.
function TakeOverModal({ alert, ack, onClose, onDone }: { alert: Alert; ack: Ack; onClose: () => void; onDone: () => void }) {
  const { t, format } = useI18n()
  const called = useCalled()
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
    <Modal open title={t('Take over from {who}?', { who: called(ack.by) })} onClose={onClose} footer={(
      <>
        <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
        <button type="submit" form="takeover-form" className="button primary" disabled={busy}>{t('Take over alert')}</button>
      </>
    )}>
      <form id="takeover-form" className="ws-form" onSubmit={save}>
        <p className="confirm-consequence">
          {t('{who} acknowledged this alert {when}. You become its owner.', { who: called(ack.by), when: format.relative(ack.at) })}
        </p>
        {ack.note && (
          <blockquote className="mon-said">
            <p className="pre-wrap">{ack.note}</p>
            <small className="muted-text">{format.dateTime(ack.at)}</small>
          </blockquote>
        )}
        <Field label={t('Note')} htmlFor="takeover-note" help={t('Shown on the alert, its card and in the chat.')}>
          <textarea id="takeover-note" rows={3} maxLength={2000} value={note} autoFocus onChange={e => setNote(e.target.value)} />
        </Field>
        {problem && <p className="operation-error" role="alert">{problem}</p>}
      </form>
    </Modal>
  )
}

// SilenceForm asks for how long and why to silence an alert, or several (count), or to silence one again: the new
// silence replaces the one it has (a token's is recorded beside one that mutes), from now for as long, or until the
// alert resolves.
function SilenceForm({ count = 1, current, replaces = false, onClose, onSave }: {
  count?: number
  current?: ReturnType<typeof activeSilence>
  replaces?: boolean
  onClose: () => void
  onSave: (body: { duration: string; comment: string }) => Promise<void>
}) {
  const { t, format } = useI18n()
  const called = useCalled()
  const [duration, setDuration] = useState('resolved')
  const [comment, setComment] = useState('')
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState('')
  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setProblem('')
    try {
      await onSave({ duration, comment })
    } catch (err) {
      setProblem(errorText(err))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Dialog title={current ? t('Change the silence') : count > 1 ? t('Silence {count} alerts', { count }) : t('Silence this alert')} onClose={onClose} footer={(
      <>
        <button type="button" className="button" onClick={() => shut(onClose)} disabled={busy}>{t('Cancel')}</button>
        <button type="submit" form="silence-form" className="button primary" disabled={busy || !comment.trim()}>{t('Silence')}</button>
      </>
    )}>
      <form id="silence-form" className="ws-form" onSubmit={save}>
        {current && (
          <p className="confirm-consequence">
            {(current.until_resolved ? t('{who} silenced it until resolved.', { who: called(current.by) }) : byHand(current.until) ? t('{who} silenced it until ended by hand.', { who: called(current.by) }) : t('{who} silenced it until {when}.', { who: called(current.by), when: format.dateTime(current.until) }))
              + ' ' + (replaces ? t('Yours replaces it, starting now.') : t('Theirs stays, and yours is recorded beside it.'))}
          </p>
        )}
        <Field label={t('For')} htmlFor="silence-for">
          <select id="silence-for" value={duration} onChange={e => setDuration(e.target.value)}>
            <option value="resolved">{t('Until resolved')}</option>
            {([['30m', 30], ['1h', 60], ['2h', 120], ['4h', 240], ['8h', 480], ['24h', 1440]] as const).map(([x, minutes]) => <option key={x} value={x}>{minutes === 1440 ? t('24 hours') : format.duration(minutes * 60_000)}</option>)}
          </select>
        </Field>
        <Field label={t('Why')} htmlFor="silence-why" help={count > 1 ? t('It also acknowledges them, and people are not notified until it ends.') : t('It also acknowledges the alert, and people are not notified until it ends.')}>
          <input id="silence-why" required value={comment} onChange={e => setComment(e.target.value)} />
        </Field>
        {problem && <p className="operation-error" role="alert">{problem}</p>}
      </form>
    </Dialog>
  )
}
