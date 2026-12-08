// The timeline: what happened, in time order, for any window, from every record Beacon keeps (GET
// /api/v1/timeline), narrowed by machine, cluster, actor, agent run, alert and kind; each event with who
// acted, the agent run and its reason, and what to read next: a session's replay, a command's output, a
// file's diff. Export downloads the incident bundle of what the filters choose. The alert's page shows the
// same view, fixed to its alert.
import { useEffect, useMemo, useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { api, apiURL, csrf, ensureOK, errorText } from '../../lib/api'
import { msg, useI18n } from '../../lib/i18n'
import { href, setQuery, useQueryParam } from '../../lib/router'
import { EmptyState, PageHeader, saveFile, SkeletonRows, toast } from '../../ui'
import { reasonText, StatusPill } from '../monitoring/shared'
import { vaultActionWords } from '../vault/items'

export type TimelineEvent = {
  at: string; kind: string; by?: string; via?: string; text?: string; type?: string; machine?: string; target?: string; service?: string
  result?: string; exit?: number; run?: string; reason?: string; summary?: string; alert?: string; session?: string; command?: number
  transfer?: number; audit?: number; offset?: number; diff?: boolean; url?: string
  cluster?: string; page?: string // on a Kubernetes cluster: its name, and the console's page of what the event touched there
  location?: string; location_name?: string; failure_reason?: string; http_status?: number // a screenshot's check, in parts
  target_name?: string; locations?: string[]; location_names?: string[] // a monitor's change: its name, and where it fails (a group's: its monitors)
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
  ['secret', msg('Vault')], ['sign_in', msg('Sign-ins')], ['config', msg('Audit log')],
]

// What each kind of event is called: an entry of the audit log by its action (auditWords), else this.
const eventNames: Record<string, string> = {
  started: msg('Started'), resolved: msg('Resolved'), acknowledged: msg('Acknowledged'), note: msg('Note'),
  silenced: msg('Silenced'), silence_ended: msg('Silence ended'), probe_now: msg('Checked again'),
  session: msg('Session'), command: msg('Command'), change: msg('Deployed change'), heartbeat: msg('Heartbeat'),
  agent: msg('Agent woken'), agent_run: msg('Agent run'), notified: msg('People notified'),
  monitor: msg('Monitor'), screenshot: msg('Screenshot'), sql: msg('SQL'), file: msg('File'), kube: msg('Kubernetes'), secret: msg('Vault'),
  sign_in: msg('Sign-in'), config: msg('Audit entry'), alert: msg('Alert'), buzzed: msg('Buzzed'), pushover: msg('Pushover'), notification: msg('Notification'),
}

// auditWords say what an entry of the audit log records, by its action, for people; the action itself
// stays the event's type in the API, for agents and scripts, and the label's title here.
const auditWords: Record<string, string> = {
  // people and sign-in
  console_sign_in: msg('Signed in to the console'), console_sign_out: msg('Signed out of the console'),
  setup_link: msg('Setup link made'), setup: msg('First owner made'), user_join: msg('Joined with an invitation'),
  user_invite: msg('Invitation made'), user_invite_withdraw: msg('Invitation withdrawn'),
  user_reset_link: msg('Password reset link made'), user_reset_withdraw: msg('Password reset link withdrawn'),
  user_reset: msg('Password reset'), user_password: msg('Password changed'), user_profile: msg('Display name changed'),
  user_update: msg('Account changed'), user_role: msg('Role changed'), user_enable: msg('Account enabled'),
  user_disable: msg('Account disabled'), user_delete: msg('Account removed'), user_sessions_end: msg('Console sign-ins ended'),
  user_email: msg('Email address changed'), user_email_confirm: msg('Email address confirmed'), preferences: msg('Preferences changed'),
  two_factor_enable: msg('Two-factor sign-in turned on'), two_factor_replace: msg('Authenticator replaced'),
  two_factor_disable: msg('Two-factor sign-in turned off'), two_factor_recovery_codes: msg('Recovery codes made'),
  two_factor_email_enable: msg('Email codes turned on'), two_factor_email_disable: msg('Email codes turned off'),
  two_factor_reset: msg('Second factors reset'), webauthn_add: msg('Passkey added'), webauthn_remove: msg('Passkey removed'),
  remembered_device_add: msg('Device remembered'), remembered_device_remove: msg('Remembered device forgotten'),
  extension_connect: msg('Browser extension connected'), extension_disconnect: msg('Browser extension disconnected'),
  mail_test: msg('Test email sent'), group_create: msg('Group made'), group_delete: msg('Group removed'), group_update: msg('Group changed'),
  group_member_add: msg('Group member added'), group_member_remove: msg('Group member removed'),
  // tokens and enrolment
  create_token: msg('Token made'), revoke_token: msg('Token revoked'), token_renew: msg('Token renewed'), token_claim: msg('Token claimed'),
  token_machines: msg('Token\'s machines changed'), token_ssh_key_add: msg('SSH key added to a token'), token_ssh_key_remove: msg('SSH key removed from a token'),
  enroll: msg('Enrolled for the gateway'), enroll_rotate: msg('Enrolled again with a new token'),
  push_token: msg('Push token made'), push_token_rotate: msg('Push token replaced'),
  // settings and configuration
  'settings.update': msg('Settings changed'), config_import: msg('Configuration imported'), config_put: msg('Configuration changed'),
  config_delete: msg('Configuration item removed'), config_revert: msg('Configuration reverted'), config_migrate: msg('Configuration migrated'),
  monitor_clear_stats: msg('Monitor\'s statistics cleared'), drill: msg('Drill'), migrate: msg('Database migrated'),
  // machines and the SSH channel
  machine_add: msg('Machine added'), machine_remove: msg('Machine removed'), machine_update: msg('Machine changed'),
  machine_restore: msg('Machine restored'), machine_import: msg('Machines imported'), machine_setup: msg('Machine set up'),
  machine_host_key: msg('Host key pinned'), machine_host_key_refused: msg('Host key refused'), machine_connector: msg('Connector key set'),
  machine_ssh_check: msg('SSH checked'), machine_login_set: msg('Device login set'), machine_login_clear: msg('Device login cleared'),
  machine_group_add: msg('Machine group made'), machine_group_update: msg('Machine group changed'), machine_group_remove: msg('Machine group removed'),
  account_template_add: msg('Account template made'), account_template_update: msg('Account template changed'),
  account_template_remove: msg('Account template removed'), account_template_apply: msg('Account template applied'),
  access_rule_add: msg('Access rule made'), access_rule_update: msg('Access rule changed'), access_rule_remove: msg('Access rule removed'),
  access_rule_migrate: msg('Access rules migrated'), machine_access_migrate: msg('Machine access migrated'), machine_access_end: msg('Machine access ended'),
  command_rules_remove: msg('Command rules removed'), ssh_pause: msg('SSH access paused'), ssh_resume: msg('SSH access resumed'),
  ssh_refused: msg('SSH connection refused'), ssh_share: msg('Session shared'), ssh_share_join: msg('Joined a shared session'),
  ssh_share_leave: msg('Left a shared session'), ssh_share_remove: msg('Removed from a shared session'), ssh_share_end: msg('Session sharing ended'),
  ssh_terminate: msg('Session ended'), connection_token_create: msg('Connection token made'), connection_token_revoke: msg('Connection token revoked'),
  connection_token_use: msg('Connection token used'), ssh_key_add: msg('SSH key added'), ssh_key_remove: msg('SSH key removed'),
  job_start: msg('Job started'), job_stop: msg('Job stopped'), job_send_file: msg('File sent to machines'),
  job_schedule_add: msg('Job schedule made'), job_schedule_update: msg('Job schedule changed'), job_schedule_remove: msg('Job schedule removed'),
  job_schedule_refused: msg('Scheduled job refused'),
  // databases and clusters
  database_add: msg('Database added'), database_replace: msg('Database replaced'), database_update: msg('Database changed'),
  database_remove: msg('Database removed'), database_login_set: msg('Database login set'), database_login_clear: msg('Database login cleared'),
  database_check: msg('Database checked'), cluster_add: msg('Cluster added'), cluster_replace: msg('Cluster replaced'),
  cluster_update: msg('Cluster changed'), cluster_remove: msg('Cluster removed'), cluster_check: msg('Cluster checked'),
  kube_credential_issue: msg('kubeconfig issued'),
  // alerts, maintenance and notifications
  ack: msg('Acknowledged'), takeover: msg('Alert taken over'), note: msg('Acknowledged with a note'), silence: msg('Silenced'),
  expire_silence: msg('Silence ended'), add_note: msg('Note'), probe_now: msg('Checked again'), wake_agent: msg('Agent woken'),
  report_agent_run: msg('Agent run reported'), notify_people: msg('People notified'), pushover_cancel: msg('Pushover emergency cancelled'),
  maintenance: msg('Maintenance set'), end_maintenance: msg('Maintenance ended'), timeline_export: msg('Timeline exported'),
  create_page_link: msg('Share link made'), revoke_page_links: msg('Share links revoked'),
  channel_add: msg('Notification channel added'), channel_change: msg('Notification channel changed'),
  channel_remove: msg('Notification channel removed'), channel_test: msg('Notification channel tested'),
  channel_give_up: msg('Notification given up'), mail_give_up: msg('Email given up'),
  // agents and apps
  agent_create: msg('Agent made'), agent_update: msg('Agent changed'), agent_delete: msg('Agent removed'),
  agent_token: msg('Agent token issued'), agent_hook_test: msg('Agent hook tested'),
  oauth_allow: msg('App allowed to sign in'), oauth_deny: msg('App sign-in refused'), oauth_revoke: msg('App sign-in revoked'),
  oauth_token_revoke: msg('App token revoked'), oauth_replay: msg('App sign-in revoked for a reused code'),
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
  // An audit entry is called what it records (auditWords), with its action in the title; one whose action
  // has no words yet, and the vault's, say their action beside what the entry is.
  const audited = e.audit !== undefined && e.type && auditWords[e.type] && e.kind !== 'secret' && e.kind !== 'kube'
  const action = (e.kind === 'secret' || (e.kind === 'config' && !audited)) && e.type ? (vaultActionWords[e.type] ? t(vaultActionWords[e.type]) : e.type) : ''
  const words = shotWords(t, e) || changeWords(t, e)
  return (
    <li className="tl-event" data-kind={e.kind}>
      <time dateTime={e.at} title={format.dateTime(e.at)}>{format.time(e.at)}</time>
      <div className="tl-body">
        <div className="tl-line">
          <span className="tl-kind" title={audited ? e.type : undefined}>{audited ? t(auditWords[e.type!]) : eventNames[e.kind] ? t(eventNames[e.kind]) : e.kind}</span>
          {action && (vaultActionWords[e.type ?? ''] ? <span>{action}</span> : <code className="mono-text">{action}</code>)}
          {e.by && <span className="tl-who"><Icon name={e.by.includes(' / ') ? 'bot' : 'user'} size="xs" />{e.by}</span>}
          {e.via && <small className="muted-text">{e.via}</small>}
          {(e.machine || e.target) && !vaultItem && <small className="muted-text">· {e.machine || e.target_name || e.target}</small>}
          {e.member_of && <small className="muted-text">{t('member of {group}', { group: e.member_of })}</small>}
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
