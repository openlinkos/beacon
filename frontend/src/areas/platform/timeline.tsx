// What the page of an alert still shows of GET /api/v1/timeline: its events, and the incident bundle to download. It has
// no page of its own, and goes once that page reads the alert's own record.
import { useEffect, useMemo, useRef, useState } from 'react'
import { Icon } from '../../icons'
import { api, apiURL, csrf, ensureOK, errorText } from '../../lib/api'
import { callReason, callState, jobEventText } from '../../lib/healing'
import { msg, useI18n } from '../../lib/i18n'
import { href, Link } from '../../lib/router'
import { useCan } from '../../lib/session'
import { viaText } from '../../lib/words'
import { EmptyState, saveFile, SkeletonRows, toast, Who } from '../../ui'
import { CommandOutput } from '../access/command-output'
import { FileDiff } from '../access/file-diff'
import { transferWords } from '../access/records'
import { reasonText, severityWords, StatusPill } from '../monitoring/shared'
import { useMethodName } from './account'
import { auditWords, vaultWords } from './audit-words'
import { entryWords, usedText } from './entries'
import type { AuditEntry } from './entries'
import { useWords } from './entry-words'

export type TimelineEvent = {
  at: string; kind: string; by?: string; via?: string; text?: string; type?: string; machine?: string; target?: string; service?: string
  result?: string; exit?: number; run?: string; reason?: string; summary?: string; alert?: string; session?: string; command?: number
  from?: string; transfer?: number; audit?: number; offset?: number; diff?: boolean; url?: string
  cluster?: string; page?: string // on a Kubernetes cluster: its name, and the console's page of what the event touched there
  location?: string; location_name?: string; failure_reason?: string; http_status?: number // a screenshot's check, in parts
  seen?: string; expected?: string // what a monitor's check saw and expected
  target_name?: string; locations?: string[]; location_names?: string[] // a monitor's change: its name, and where it fails (a group's: its monitors)
  rule?: string; rule_name?: string; job?: string; machines?: string[] // a run of a saved job for an alert: its healing rule, its run and where
  member_of?: string // in a group monitor's alert, a member's change: the group it is in
}

// shotWords says a screenshot's check in words: where, why it failed and the page's status (Germany -
// Frankfurt · Keyword not found · HTTP 200); '' for an event that does not give them.
function shotWords(t: (s: string, v?: Record<string, string | number>) => string, e: TimelineEvent): string {
  if (e.kind !== 'screenshot' || !e.location) return ''
  return [e.location_name || e.location, reasonText(t, e.failure_reason), e.http_status ? 'HTTP ' + e.http_status : ''].filter(Boolean).join(' · ')
}

// changeWords says why and where a monitor's change of state happened, in words: Connection failed · from
// Germany - Frankfurt, Japan - Tokyo (a group's monitors, by name); '' for an event that does not give them.
function changeWords(t: (s: string, v?: Record<string, string | number>) => string, e: TimelineEvent): string {
  if (e.kind !== 'monitor' || (e.failure_reason === undefined && e.locations === undefined)) return ''
  const where = (e.locations ?? []).map((l, i) => e.location_names?.[i] || l).join(t(', '))
  return [reasonText(t, e.failure_reason, e), where ? t('from {locations}', { locations: where }) : ''].filter(Boolean).join(' · ')
}

// consolePage is a page of the console Beacon named (absolute when it knows its address) as a link here.
function consolePage(page: string): string {
  const at = page.indexOf('/workspace/')
  return at >= 0 ? page.slice(at) : ''
}

// ownPath is a route of Beacon's API (absolute when it knows its address) on this console's own address,
// where the session's cookie goes, with the time of what it names so that the cache holds no older one.
function ownPath(url: string, at: string): string {
  const at0 = url.indexOf('/api/v1/')
  return (at0 >= 0 ? url.slice(at0) : url) + '?at=' + (Date.parse(at) || 0)
}

type Page = { window: { from: string; to: string }; events: TimelineEvent[]; next?: string }

export type TimelineQuery = {
  from?: string; to?: string; machine?: string; cluster?: string; actor?: string; run?: string; alert?: string; kinds?: string
}

// What each kind of event is called: an entry of the audit log by its action (auditWords), else this.
const eventNames: Record<string, string> = {
  started: msg('Started'), resolved: msg('Resolved'), acknowledged: msg('Acknowledged'), note: msg('Note'),
  silenced: msg('Silenced'), silence_ended: msg('Silence ended'), severity_raised: msg('Severity raised'), alert_added: msg('Alert added'), probe_now: msg('Checked again'),
  session: msg('Session'), command: msg('Command'), change: msg('Deployed change'), heartbeat: msg('Heartbeat'),
  agent: msg('Healing rule'), job: msg('Job'), agent_run: msg('Agent run'), notified: msg('People notified'),
  monitor: msg('Monitor'), screenshot: msg('Screenshot'), sql: msg('SQL'), file: msg('File'), kube: msg('Kubernetes'), secret: msg('Vault'),
  sign_in: msg('Sign-in'), config: msg('Audit entry'), alert: msg('Alert'), buzzed: msg('Buzzed'), pushover: msg('Pushover'), notification: msg('Notification'),
}

// body is a query as the export takes it.
function exportBody(q: TimelineQuery) {
  const list = (s?: string) => (s ? s.split(',').map(x => x.trim()).filter(Boolean) : undefined)
  return { from: q.from || undefined, to: q.to || undefined, machines: list(q.machine), cluster: q.cluster || undefined, actor: q.actor || undefined,
    run: q.run || undefined, alert: q.alert || undefined, kinds: list(q.kinds) }
}

// ExportBundle downloads the incident bundle of what q chooses.
export function ExportBundle({ query }: { query: TimelineQuery }) {
  const { t } = useI18n()
  const [busy, setBusy] = useState(false)
  async function run() {
    setBusy(true)
    try {
      const r = await fetch(apiURL('/timeline/export'), {
        method: 'POST', credentials: 'same-origin', body: JSON.stringify(exportBody(query)),
        headers: { 'Content-Type': 'application/json', Accept: 'application/zip', 'X-CSRF-Token': csrf() },
      })
      await ensureOK(r)
      saveFile(await r.blob(), 'beacon-timeline.zip', r.headers.get('Content-Disposition'))
      toast(t('Records exported'))
    } catch (err) {
      toast(errorText(err), 'danger')
    } finally {
      setBusy(false)
    }
  }
  return (
    <button type="button" className="button" onClick={() => void run()} disabled={busy}
      title={t('Export as a zip')}>
      <Icon name="download" size="xs" /><span>{t('Export')}</span>
    </button>
  )
}

// signInEntries are the entries of the audit log that the sign-in log has too: a timeline with both shows one.
const signInEntries = ['console_sign_in', 'extension_connect', 'connection_token_use']

function EventRow({ e, run, onRun }: { e: TimelineEvent; run?: string; onRun?: (run: string) => void }) {
  const { t, format } = useI18n()
  const methodName = useMethodName()
  const records = useCan('sessions:read|machines:ssh')
  const [open, setOpen] = useState(false)
  const kind = e.kind === 'session' && e.type === 'exec' ? 'command' : e.kind // a session of one command is that command
  const expandable = (e.command && (e.kind === 'command' || e.kind === 'sql' || (e.kind === 'session' && e.type === 'exec'))) || (e.kind === 'file' && e.diff && e.transfer) ||
    (e.kind === 'screenshot' && e.url)
  const replay = e.session ? href('/sessions/' + encodeURIComponent(e.session)) + '?tab=replay' + (e.offset !== undefined ? '#t=' + e.offset : '') : ''
  // An event of the operation log says what the log says, in the same words. A vault event's target is its item's id,
  // which opens it; what was done to it is the event's type: in words where the vault has them.
  const words = useWords()
  const entry: AuditEntry | undefined = e.audit !== undefined && e.type && (e.kind === 'secret' || e.kind === 'config')
    ? { seq: e.audit, time: e.at, actor: e.by ?? '', via: e.via ?? '', action: e.type, target: e.target?.replace(/^database /, 'database:'), target_name: e.target_name, detail: e.text } : undefined
  const logged = entry && entryWords(entry, words)
  const vaultItem = e.kind === 'secret' && e.target && /^vault\.(item|attachment|passkey)\./.test(e.type ?? '') ? e.target : ''
  // An audit entry is called what it records (auditWords), with its action in the title; one whose action
  // has no words yet, and the vault's, say their action beside what the entry is.
  const audited = e.audit !== undefined && e.type && auditWords[e.type] && e.kind !== 'secret' && e.kind !== 'kube'
  const action = (e.kind === 'secret' || (e.kind === 'config' && !audited)) && e.type ? (vaultWords[e.type] ? t(vaultWords[e.type]) : e.type) : ''
  const ran = e.kind === 'job' ? jobEventText(t, e) : undefined
  // what a healing rule's callback came to
  const called = e.kind === 'agent' && e.type !== 'job' && e.result ? { kind: 'webhook' as const, status: e.result, reason: e.failure_reason, error: e.text } : undefined
  const told = (called && [callState(t, called).text, callReason(t, called)].filter(Boolean).join(' · ')) || (ran && [ran.title, ran.detail].filter(Boolean).join(' · ')) || shotWords(t, e) || changeWords(t, e) ||
    (e.kind === 'severity_raised' && e.from && e.result ? t('{from} to {to}', { from: t(severityWords[e.from] ?? e.from), to: t(severityWords[e.result] ?? e.result) }) : '')
  const text = logged ? logged.detail : e.text
  const itemName = vaultItem && (logged?.name || t('a personal item'))
  const used = entry && vaultItem ? usedText(entry, words, itemName) : undefined
  const facts = ran ? '' : [
    e.via && (e.kind === 'sign_in' ? methodName(e.via) : viaText(t, e.via)),
    !vaultItem && (e.machine || (logged ? logged.name : e.target_name || e.target)),
    vaultItem && !used && logged?.detail,
    e.member_of && t('member of {group}', { group: e.member_of }),
    !called && !['command', 'monitor', 'sign_in', 'severity_raised'].includes(e.kind) && e.result,
  ].filter(Boolean).join(' · ')
  return (
    <li className="tl-event" data-kind={e.kind}>
      <time dateTime={e.at} title={format.dateTime(e.at)}>{format.time(e.at)}</time>
      <span className="tl-kind" title={audited ? e.type : undefined}>{audited ? t(auditWords[e.type!]) : eventNames[kind] ? t(eventNames[kind]) : kind}</span>
      <span className="tl-who">{e.by && <Who name={e.by} />}</span>
      <div className="tl-what">
        <div className="tl-line">
          {action && !used && (vaultWords[e.type ?? ''] ? <span>{action}</span> : <code>{action}</code>)}
          {vaultItem ? <Link className="tl-text" href={href('/vault/items/' + encodeURIComponent(vaultItem))}>{used || itemName}</Link>
            : (told || text) && (e.kind === 'command' || e.kind === 'sql' || e.kind === 'session'
              ? <code className="tl-text">{text}</code>
              : <span className="tl-text">{e.kind === 'file' && e.type ? (transferWords(t).operationText[e.type] ?? e.type) + ' ' : ''}{told || text}</span>)}
          {facts && <span className="tl-facts">{facts}</span>}
          {e.exit !== undefined && <span className={'exit ' + (e.exit === 0 ? 'ok' : 'bad')}>{e.exit}</span>}
          {e.result && (e.kind === 'monitor' ? <StatusPill status={e.result} />
            : e.kind === 'sign_in' && <span className={'pill-status ' + (e.result === 'success' ? 'success' : 'danger')}>{e.result === 'success' ? t('Succeeded') : t('Failed')}</span>)}
        </div>
        {(e.run || e.reason) && (
          <div className="tl-run">
            {e.run && (onRun
              ? <button type="button" className={'filter-chip' + (e.run === run ? ' active' : '')} aria-pressed={e.run === run} onClick={() => onRun(e.run!)} title={t('Everything this agent run did')}>{t('run {run}', { run: e.run })}</button>
              : <span className="filter-chip">{t('run {run}', { run: e.run })}</span>)}
            {e.reason && <span className="tl-reason">{t('why: {reason}', { reason: e.reason })}</span>}
          </div>
        )}
      </div>
      <div className="tl-actions">
        {replay && <Link className="link-button" href={replay}>{t('Replay')}</Link>}
        {e.kind === 'job' && e.job && records && <Link className="link-button" href={href('/jobs/' + encodeURIComponent(e.job))}>{t('Details')}</Link>}
        {e.alert && <Link className="link-button" href={href('/alerts/' + encodeURIComponent(e.alert))}>{t('Open the alert')}</Link>}
        {e.page && consolePage(e.page) && <Link className="link-button" href={consolePage(e.page)}>{t('Open in the cluster')}</Link>}
        {e.kind === 'screenshot' && e.url && (
          <a className="link-button" href={ownPath(e.url, e.at)} target="_blank" rel="noopener noreferrer">{t('Open the screenshot')}</a>
        )}
        {expandable && (
          <button type="button" className="link-button" aria-expanded={open} onClick={() => setOpen(!open)}>
            {e.kind === 'file' ? t('Diff') : e.kind === 'screenshot' ? t('What the browser saw') : t('Output')}<Icon name={open ? 'chevron-up' : 'chevron-down'} size="xs" />
          </button>
        )}
      </div>
      {open && (
        <div className="tl-open">
          {e.kind === 'file' && e.transfer ? <FileDiff seq={e.transfer} />
            : e.kind === 'screenshot' && e.url ? <img className="tl-shot" src={ownPath(e.url, e.at)} loading="lazy" alt={t('What the browser saw')} />
              : e.command && <CommandOutput seq={e.command} />}
        </div>
      )}
    </li>
  )
}

// TimelineView is the timeline query chooses, in pages, grouped by the hour. Where every is given, its first page is
// read again after so many milliseconds, until a later page is asked for.
export function TimelineView({ query, onRun, every }: { query: TimelineQuery; onRun?: (run: string) => void; every?: number }) {
  const { t, format } = useI18n()
  const [events, setEvents] = useState<TimelineEvent[] | undefined>()
  const [next, setNext] = useState<string | undefined>()
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const key = JSON.stringify(query)
  const asked = useRef<AbortController | null>(null) // what is read now: only the answer to the last question counts
  const paged = useRef(false)
  async function load(cursor: string | undefined) {
    asked.current?.abort()
    const c = new AbortController()
    asked.current = c
    paged.current = !!cursor
    setBusy(true)
    try {
      const page = await api.get<Page>('/timeline', { query: { ...query, cursor, limit: 200 }, signal: c.signal })
      if (c.signal.aborted) return
      setEvents(prev => (cursor ? [...(prev ?? []), ...page.events] : page.events))
      setNext(page.next)
      setError('')
    } catch (err) {
      if (!c.signal.aborted) setError(errorText(err))
    } finally {
      if (!c.signal.aborted) setBusy(false)
    }
  }
  useEffect(() => {
    setEvents(undefined)
    setError('')
    void load(undefined)
    return () => asked.current?.abort()
  }, [key]) // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => {
    if (!every) return
    const timer = setInterval(() => { if (!document.hidden && !paged.current) void load(undefined) }, every)
    return () => clearInterval(timer)
  }, [key, every]) // eslint-disable-line react-hooks/exhaustive-deps
  const groups = useMemo(() => {
    const out: { hour: string; events: TimelineEvent[] }[] = []
    const kinds = (query.kinds ?? '').split(',').filter(Boolean)
    const both = !kinds.length || kinds.includes('sign_in')
    for (const e of events ?? []) {
      if (both && e.kind === 'config' && signInEntries.includes(e.type ?? '')) continue
      const d = new Date(e.at)
      d.setMinutes(0, 0, 0)
      const hour = d.toISOString()
      if (out.length === 0 || out[out.length - 1].hour !== hour) out.push({ hour, events: [] })
      out[out.length - 1].events.push(e)
    }
    return out
  }, [events, query.kinds])
  if (error && !events) return <p className="operation-error" role="alert">{error}</p>
  if (!events) return <SkeletonRows rows={5} />
  if (events.length === 0) return <EmptyState icon="history" title={t('Nothing on record here')} />
  return (
    <div className="tl">
      {groups.map(g => (
        <section key={g.hour} className="tl-hour">
          <h3 className="tl-hour-title">{format.dateTime(g.hour)}</h3>
          <ol className="tl-events">{g.events.map((e, i) => <EventRow key={g.hour + i} e={e} run={query.run} onRun={onRun} />)}</ol>
        </section>
      ))}
      {error && <p className="operation-error" role="alert">{error}</p>}
      {next && <button type="button" className="button" disabled={busy} onClick={() => void load(next)}>{t('Show later events')}</button>}
    </div>
  )
}
