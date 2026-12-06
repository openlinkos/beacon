// The timeline: what happened, in time order, for any window, from every record Beacon keeps (GET
// /api/v1/timeline), narrowed by machine, cluster, actor, agent run, alert and kind; each event with who
// acted, the agent run and its reason, and what to read next: a session's replay, a command's output, a
// file's diff. Export downloads the incident bundle of what the filters choose. The alert's page shows the
// same view, fixed to its alert.
import { useEffect, useMemo, useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { ApiError, api, apiURL, csrf, errorText } from '../../lib/api'
import { msg, useI18n } from '../../lib/i18n'
import { href, setQuery, useQueryParam } from '../../lib/router'
import { EmptyState, PageHeader, SkeletonRows, toast } from '../../ui'
import { reasonText, StatusPill } from '../monitoring/shared'
import { vaultActionWords } from '../vault/items'

export type TimelineEvent = {
  at: string; kind: string; by?: string; via?: string; text?: string; type?: string; machine?: string; target?: string; service?: string
  result?: string; exit?: number; run?: string; reason?: string; summary?: string; alert?: string; session?: string; command?: number
  transfer?: number; audit?: number; offset?: number; diff?: boolean; url?: string
  cluster?: string; page?: string // on a Kubernetes cluster: its name, and the console's page of what the event touched there
  location?: string; location_name?: string; failure_reason?: string; http_status?: number // a screenshot's check, in parts
  target_name?: string; locations?: string[]; location_names?: string[] // a monitor's change: its name, and where it fails (a group's: its monitors)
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
  const where = (e.locations ?? []).map((l, i) => e.location_names?.[i] || l).join(', ')
  return [reasonText(t, e.failure_reason), where ? t('from {locations}', { locations: where }) : ''].filter(Boolean).join(' · ')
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

// The kinds a timeline is narrowed to.
const kindNames: [string, string][] = [
  ['alert', msg('Alerts')], ['note', msg('Notes')], ['change', msg('Changes')], ['monitor', msg('Monitors')], ['session', msg('Sessions')],
  ['command', msg('Commands')], ['sql', msg('SQL statements')], ['file', msg('File transfers')], ['kube', msg('Kubernetes requests')],
  ['secret', msg('Vault')], ['sign_in', msg('Sign-ins')], ['config', msg('Configuration')],
]

// What each kind of event is called.
const eventNames: Record<string, string> = {
  started: msg('Started'), resolved: msg('Resolved'), acknowledged: msg('Acknowledged'), note: msg('Note'),
  silenced: msg('Silenced'), silence_ended: msg('Silence ended'), probe_now: msg('Checked again'),
  session: msg('Session'), command: msg('Command'), change: msg('Deployed change'), heartbeat: msg('Heartbeat'),
  agent: msg('Agent woken'), agent_run: msg('Agent run'), notified: msg('People notified'),
  monitor: msg('Monitor'), screenshot: msg('Screenshot'), sql: msg('SQL'), file: msg('File'), kube: msg('Kubernetes'), secret: msg('Vault'),
  sign_in: msg('Sign-in'), config: msg('Change of settings'), buzzed: msg('Buzzed'), pushover: msg('Pushover'), notification: msg('Notification'),
}

// toInput is an RFC 3339 time as a datetime-local input shows it, in the browser's time; fromInput the way back.
function toInput(iso: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return ''
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`
}

function fromInput(v: string): string {
  if (!v) return ''
  const d = new Date(v)
  return Number.isNaN(d.getTime()) ? '' : d.toISOString().replace(/\.\d{3}Z$/, 'Z')
}

// body is a query as the export takes it.
function exportBody(q: TimelineQuery) {
  const list = (s?: string) => (s ? s.split(',').map(x => x.trim()).filter(Boolean) : undefined)
  return { from: q.from || undefined, to: q.to || undefined, machines: list(q.machine), cluster: q.cluster || undefined, actor: q.actor || undefined,
    run: q.run || undefined, alert: q.alert || undefined, kinds: list(q.kinds) }
}

function fileName(disposition: string | null): string {
  const m = /filename="?([^";]+)"?/.exec(disposition ?? '')
  return m ? m[1] : 'beacon-timeline.zip'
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
      if (!r.ok) {
        const body: { code?: string; error?: string } = await r.json().catch(() => ({}))
        throw new ApiError(r.status, body.code ?? '', body.error ?? r.statusText)
      }
      const blob = await r.blob()
      const url = URL.createObjectURL(blob)
      const a = document.createElement('a')
      a.href = url
      a.download = fileName(r.headers.get('Content-Disposition'))
      document.body.append(a)
      a.click()
      a.remove()
      window.setTimeout(() => URL.revokeObjectURL(url), 60_000)
      toast(t('Exported the record of what happened: its manifest lists every file with its SHA-256.'))
    } catch (err) {
      toast(errorText(err), 'danger')
    } finally {
      setBusy(false)
    }
  }
  return (
    <button type="button" className="button" onClick={() => void run()} disabled={busy}
      title={t('A zip with the timeline, recordings, transcripts, command outputs, diffs and the audit entries with their chain')}>
      <Icon name="download" size="xs" /><span>{t('Export')}</span>
    </button>
  )
}

// CommandOutput reads a command's output, a page at a time.
export function CommandOutput({ seq }: { seq: number }) {
  const { t } = useI18n()
  const [text, setText] = useState('')
  const [note, setNote] = useState('')
  const [next, setNext] = useState<number | undefined>(0)
  const [stderr, setStderr] = useState(0)
  const [stream, setStream] = useState('')
  const [error, setError] = useState('')
  async function load(offset: number, which: string, reset: boolean) {
    try {
      const out = await api.get<{ output: string; next_offset?: number; note?: string; stderr_chars?: number }>(
        '/commands/' + seq + '/output', { query: { offset, limit: 20000, stream: which } })
      setText(prev => (reset ? '' : prev) + out.output)
      setNext(out.next_offset)
      setNote(out.note ?? '')
      if (which === '') setStderr(out.stderr_chars ?? 0)
    } catch (err) {
      setError(errorText(err))
    }
  }
  useEffect(() => { void load(0, '', true) }, [seq]) // eslint-disable-line react-hooks/exhaustive-deps
  if (error) return <p className="error-text">{error}</p>
  return (
    <div className="tl-detail">
      {note && <p className="muted-text">{note}</p>}
      {text ? <pre className="tl-output">{text}</pre> : !note && <p className="muted-text">{t('It printed nothing.')}</p>}
      <div className="tl-detail-actions">
        {next !== undefined && next > 0 && <button type="button" className="button btn-sm" onClick={() => void load(next, stream, false)}>{t('Show more')}</button>}
        {stderr > 0 && stream === '' && (
          <button type="button" className="button btn-sm" onClick={() => { setStream('stderr'); void load(0, 'stderr', true) }}>{t('Show stderr')}</button>
        )}
      </div>
    </div>
  )
}

// FileDiff reads what a file transfer kept of the file it wrote.
export function FileDiff({ seq }: { seq: number }) {
  const { t } = useI18n()
  const [d, setD] = useState<{ diff?: string; note?: string; sha256_before?: string; sha256_after?: string } | null>(null)
  const [error, setError] = useState('')
  useEffect(() => {
    api.get<{ diff?: string; note?: string; sha256_before?: string; sha256_after?: string }>('/file-transfers/' + seq + '/diff')
      .then(setD).catch(err => setError(errorText(err)))
  }, [seq])
  if (error) return <p className="error-text">{error}</p>
  if (!d) return <SkeletonRows rows={2} />
  return (
    <div className="tl-detail">
      {d.note && <p className="muted-text">{d.note}</p>}
      {(d.sha256_before || d.sha256_after) && (
        <p className="muted-text mono-text tl-hashes">
          {t('SHA-256 before')} {d.sha256_before ? d.sha256_before.slice(0, 16) + '…' : '–'} · {t('after')} {d.sha256_after ? d.sha256_after.slice(0, 16) + '…' : '–'}
        </p>
      )}
      {d.diff && (
        <pre className="tl-output tl-diff">
          {d.diff.split('\n').map((line, i) => (
            <span key={i} className={line.startsWith('+') && !line.startsWith('+++') ? 'add' : line.startsWith('-') && !line.startsWith('---') ? 'del' : line.startsWith('@@') ? 'hunk' : ''}>
              {line + '\n'}
            </span>
          ))}
        </pre>
      )}
    </div>
  )
}

function EventRow({ e, onRun }: { e: TimelineEvent; onRun?: (run: string) => void }) {
  const { t, format } = useI18n()
  const [open, setOpen] = useState(false)
  const expandable = (e.command && (e.kind === 'command' || e.kind === 'sql' || (e.kind === 'session' && e.type === 'exec'))) || (e.kind === 'file' && e.diff && e.transfer) ||
    (e.kind === 'screenshot' && e.url)
  const replay = e.session ? href('/sessions/' + encodeURIComponent(e.session)) + (e.offset !== undefined ? '#t=' + e.offset : '') : ''
  // A vault event's target is its item's id: the item's name is its text, and the id opens it. What was
  // done to it, and to settings, is the event's type: in words where the vault has them.
  const vaultItem = e.kind === 'secret' && e.target && /^vault\.(item|attachment|passkey)\./.test(e.type ?? '') ? e.target : ''
  const action = (e.kind === 'secret' || e.kind === 'config') && e.type ? (vaultActionWords[e.type] ? t(vaultActionWords[e.type]) : e.type) : ''
  const words = shotWords(t, e) || changeWords(t, e)
  return (
    <li className="tl-event" data-kind={e.kind}>
      <time dateTime={e.at} title={format.dateTime(e.at)}>{format.time(e.at)}</time>
      <div className="tl-body">
        <div className="tl-line">
          <span className="tl-kind">{eventNames[e.kind] ? t(eventNames[e.kind]) : e.kind}</span>
          {action && (vaultActionWords[e.type ?? ''] ? <span>{action}</span> : <code className="mono-text">{action}</code>)}
          {e.by && <span className="tl-who"><Icon name={e.by.includes(' / ') ? 'bot' : 'user'} size="xs" />{e.by}</span>}
          {e.via && <small className="muted-text">{e.via}</small>}
          {(e.machine || e.target) && !vaultItem && <small className="muted-text">· {e.machine || e.target_name || e.target}</small>}
          {e.exit !== undefined && <span className={'exit ' + (e.exit === 0 ? 'ok' : 'bad')}>{e.exit}</span>}
          {e.result && e.kind !== 'command' && (e.kind === 'monitor' ? <StatusPill status={e.result} /> : <small className="muted-text">{e.result}</small>)}
        </div>
        {(words || e.text) && (e.kind === 'command' || e.kind === 'sql' || e.kind === 'session'
          ? <code className="mono-text tl-text">{e.text}</code>
          : vaultItem && /^vault\.item\./.test(e.type ?? '')
            ? <a className="tl-text" href={href('/vault/items/' + encodeURIComponent(vaultItem))}>{e.text}</a>
            : <span className="tl-text">{e.kind === 'file' && e.type ? e.type + ' ' : ''}{words || e.text}</span>)}
        {(e.run || e.reason) && (
          <div className="tl-run">
            {e.run && (onRun
              ? <button type="button" className="filter-chip" onClick={() => onRun(e.run!)} title={t('Everything this agent run did')}>{t('run {run}', { run: e.run })}</button>
              : <span className="filter-chip">{t('run {run}', { run: e.run })}</span>)}
            {e.reason && <span className="tl-reason">{t('why: {reason}', { reason: e.reason })}</span>}
          </div>
        )}
        <div className="tl-actions">
          {replay && <a className="link-button" href={replay}><Icon name="play" size="xs" />{t('Replay')}</a>}
          {e.alert && <a className="link-button" href={href('/alerts/' + encodeURIComponent(e.alert))}>{t('Open the alert')}</a>}
          {e.page && consolePage(e.page) && <a className="link-button" href={consolePage(e.page)}><Icon name="container" size="xs" />{t('Open in the cluster')}</a>}
          {expandable && (
            <button type="button" className="link-button" aria-expanded={open} onClick={() => setOpen(!open)}>
              <Icon name={open ? 'chevron-up' : 'chevron-down'} size="xs" />{e.kind === 'file' ? t('Diff') : e.kind === 'screenshot' ? t('What the browser saw') : t('Output')}
            </button>
          )}
          {e.kind === 'screenshot' && e.url && (
            <a className="link-button" href={ownPath(e.url, e.at)} target="_blank" rel="noopener noreferrer"><Icon name="external-link" size="xs" />{t('Open the screenshot')}</a>
          )}
        </div>
        {open && e.kind === 'file' && e.transfer && <FileDiff seq={e.transfer} />}
        {open && e.kind === 'screenshot' && e.url && (
          <img className="tl-shot" src={ownPath(e.url, e.at)} loading="lazy" alt={t('What the browser saw')} />
        )}
        {open && e.kind !== 'file' && e.command && <CommandOutput seq={e.command} />}
      </div>
    </li>
  )
}

// TimelineView is the timeline query chooses, in pages, grouped by the hour.
export function TimelineView({ query, onRun }: { query: TimelineQuery; onRun?: (run: string) => void }) {
  const { t, format } = useI18n()
  const [events, setEvents] = useState<TimelineEvent[] | undefined>()
  const [next, setNext] = useState<string | undefined>()
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const key = JSON.stringify(query)
  async function load(cursor: string | undefined) {
    setBusy(true)
    try {
      const page = await api.get<Page>('/timeline', { query: { ...query, cursor, limit: 200 } })
      setEvents(prev => (cursor ? [...(prev ?? []), ...page.events] : page.events))
      setNext(page.next)
      setError('')
    } catch (err) {
      setError(errorText(err))
    } finally {
      setBusy(false)
    }
  }
  useEffect(() => { setEvents(undefined); void load(undefined) }, [key]) // eslint-disable-line react-hooks/exhaustive-deps
  const groups = useMemo(() => {
    const out: { hour: string; events: TimelineEvent[] }[] = []
    for (const e of events ?? []) {
      const d = new Date(e.at)
      d.setMinutes(0, 0, 0)
      const hour = d.toISOString()
      if (out.length === 0 || out[out.length - 1].hour !== hour) out.push({ hour, events: [] })
      out[out.length - 1].events.push(e)
    }
    return out
  }, [events])
  if (error) return <p className="error-text">{error}</p>
  if (!events) return <SkeletonRows rows={5} />
  if (events.length === 0) return <EmptyState icon="history" title={t('Nothing on record here')}>{t('Nothing you may see happened in this window. Widen it, or loosen the filters.')}</EmptyState>
  return (
    <div className="tl">
      {groups.map(g => (
        <section key={g.hour} className="tl-hour">
          <h3 className="tl-hour-title">{format.dateTime(g.hour)}</h3>
          <ol className="tl-events">{g.events.map((e, i) => <EventRow key={g.hour + i} e={e} onRun={onRun} />)}</ol>
        </section>
      ))}
      {next && <button type="button" className="button" disabled={busy} onClick={() => void load(next)}>{t('Show later events')}</button>}
    </div>
  )
}

export function TimelinePage() {
  const { t } = useI18n()
  const query: TimelineQuery = {
    from: useQueryParam('from'), to: useQueryParam('to'), machine: useQueryParam('machine'), cluster: useQueryParam('cluster'),
    actor: useQueryParam('actor'), run: useQueryParam('run'), alert: useQueryParam('alert'), kinds: useQueryParam('kinds'),
  }
  const kinds = new Set((query.kinds ?? '').split(',').filter(Boolean))
  function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    const f = new FormData(e.currentTarget)
    const get = (k: string) => String(f.get(k) ?? '').trim()
    setQuery({ from: fromInput(get('from')), to: fromInput(get('to')), machine: get('machine'), cluster: get('cluster'), actor: get('actor'),
      run: get('run'), alert: get('alert') })
  }
  function toggle(kind: string) {
    const next = new Set(kinds)
    if (next.has(kind)) next.delete(kind)
    else next.add(kind)
    setQuery({ kinds: [...next].join(',') })
  }
  return (
    <div className="page-stack">
      <PageHeader title={t('Timeline')}
        subtitle={t('What happened, in time order, from every record Beacon keeps: alerts, changes, sessions, commands, files, cluster requests, the vault and settings. Narrow it to a machine, an actor or an agent run, read a command\'s output or a file\'s diff, and export it all.')}
        actions={<ExportBundle query={query} />} />
      <form className="tl-filters" onSubmit={submit} key={JSON.stringify(query)}>
        <label>{t('From')}<input name="from" type="datetime-local" defaultValue={query.from ? toInput(query.from) : ''} /></label>
        <label>{t('Until')}<input name="to" type="datetime-local" defaultValue={query.to ? toInput(query.to) : ''} /></label>
        <input name="machine" type="search" defaultValue={query.machine} placeholder={t('Machines')} aria-label={t('Machines')} />
        <input name="cluster" type="search" defaultValue={query.cluster} placeholder={t('Cluster')} aria-label={t('Cluster')} />
        <input name="actor" type="search" defaultValue={query.actor} placeholder={t('Who')} aria-label={t('Who')} />
        <input name="run" type="search" defaultValue={query.run} placeholder={t('Agent run')} aria-label={t('Agent run')} />
        <input name="alert" type="search" defaultValue={query.alert} placeholder={t('Alert')} aria-label={t('Alert')} />
        <button type="submit" className="button btn-sm"><Icon name="search" size="xs" /><span>{t('Show')}</span></button>
      </form>
      <div className="tl-kinds" role="group" aria-label={t('Kinds')}>
        {kindNames.map(([k, name]) => (
          <button key={k} type="button" className={'filter-chip' + (kinds.has(k) ? ' active' : '')} aria-pressed={kinds.has(k)} onClick={() => toggle(k)}>{t(name)}</button>
        ))}
      </div>
      <p className="muted-text">{query.from || query.to || query.run || query.alert ? '' : t('The last hour, unless you choose a window (at most 7 days).')}</p>
      <TimelineView query={query} onRun={run => setQuery({ run })} />
    </div>
  )
}
