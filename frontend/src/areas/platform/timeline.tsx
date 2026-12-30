// The timeline: what happened, in time order, for any window, from every record Beacon keeps (GET
// /api/v1/timeline), narrowed by machine, cluster, actor, agent run, alert and kind; each event with who
// acted, the agent run and its reason, and what to read next: a session's replay, a command's output, a
// file's diff. Export downloads the incident bundle of what the filters choose. It has no place in the menu: an
// alert, a person, an agent, a machine and the search lead here, and the way back is above its title. The alert's
// page shows the same view, fixed to its alert.
import { useEffect, useMemo, useRef, useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { api, apiURL, csrf, ensureOK, errorText } from '../../lib/api'
import { callReason, callState, jobEventText } from '../../lib/healing'
import { msg, useI18n } from '../../lib/i18n'
import { href, Link, navigate, setQuery, useQueryParam } from '../../lib/router'
import { useCan } from '../../lib/session'
import { viaText } from '../../lib/words'
import { localInput } from '../../lib/zone'
import { copyText, EmptyState, Filters, PageHeader, saveFile, SkeletonRows, toast, Who } from '../../ui'
import { transferWords } from '../access/records'
import { reasonText, severityWords, StatusPill } from '../monitoring/shared'
import { vaultActionWords } from '../vault/items'
import { useMethodName } from './account'
import { entryWords, usedText } from './entries'
import type { AuditEntry } from './entries'
import { useWords } from './entry-words'
import { BackTo } from './parts'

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

// The kinds a timeline is narrowed to.
const kindNames: [string, string][] = [
  ['alert', msg('Alerts')], ['note', msg('Notes')], ['change', msg('Changes')], ['monitor', msg('Monitors')], ['session', msg('Sessions')],
  ['command', msg('Commands')], ['sql', msg('SQL statements')], ['file', msg('File transfers')], ['kube', msg('Kubernetes requests')],
  ['secret', msg('Vault')], ['sign_in', msg('Sign-ins')], ['config', msg('Audit log')],
]

// What each kind of event is called: an entry of the audit log by its action (auditWords), else this.
const eventNames: Record<string, string> = {
  started: msg('Started'), resolved: msg('Resolved'), acknowledged: msg('Acknowledged'), note: msg('Note'),
  silenced: msg('Silenced'), silence_ended: msg('Silence ended'), severity_raised: msg('Severity raised'), alert_added: msg('Alert added'), probe_now: msg('Checked again'),
  session: msg('Session'), command: msg('Command'), change: msg('Deployed change'), heartbeat: msg('Heartbeat'),
  agent: msg('Healing rule'), job: msg('Job'), agent_run: msg('Agent run'), notified: msg('People notified'),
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
  user_disable: msg('Account disabled'), user_delete: msg('Account removed'), name_forget: msg('Leftovers deleted'), user_sessions_end: msg('Console sign-ins ended'),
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
  kube_request: msg('Kubernetes request'),
  job_start: msg('Run started'), job_stop: msg('Run stopped'), job_send_file: msg('File sent to machines'),
  job_schedule_add: msg('Job saved'), job_schedule_update: msg('Job changed'), job_schedule_remove: msg('Job removed'),
  job_schedule_refused: msg('Job refused'),
  // databases and clusters
  database_add: msg('Database added'), database_replace: msg('Database replaced'), database_update: msg('Database changed'),
  database_remove: msg('Database removed'), database_login_set: msg('Database login set'), database_login_clear: msg('Database login cleared'),
  database_check: msg('Database checked'), cluster_add: msg('Cluster added'), cluster_replace: msg('Cluster replaced'),
  cluster_update: msg('Cluster changed'), cluster_remove: msg('Cluster removed'), cluster_check: msg('Cluster checked'),
  kube_credential_issue: msg('kubeconfig issued'),
  // alerts, maintenance and notifications
  ack: msg('Acknowledged'), takeover: msg('Alert taken over'), note: msg('Acknowledged with a note'), silence: msg('Silenced'),
  expire_silence: msg('Silence ended'), add_note: msg('Note'), raise_alert: msg('Alert raised'), end_alert: msg('Raised alert ended'), probe_now: msg('Checked again'), wake_agent: msg('Healing rule called'), healing_not_run: msg('Healing rule not run'),
  report_agent_run: msg('Agent run reported'), notify_people: msg('People notified'), pushover_cancel: msg('Pushover emergency cancelled'),
  maintenance: msg('Maintenance set'), maintenance_update: msg('Maintenance changed'), end_maintenance: msg('Maintenance ended'), timeline_export: msg('Timeline exported'),
  alert_export: msg('Alert exported'),
  create_page_link: msg('Share link made'), revoke_page_links: msg('Share links revoked'),
  channel_add: msg('Notification channel added'), channel_change: msg('Notification channel changed'),
  channel_remove: msg('Notification channel removed'), channel_test: msg('Notification channel tested'),
  feishu_app_start: msg('Feishu app creation started'), feishu_app_stop: msg('Feishu app creation ended'),
  channel_give_up: msg('Notification given up'), mail_give_up: msg('Email given up'),
  // agents and apps
  agent_create: msg('Agent made'), agent_update: msg('Agent changed'), agent_delete: msg('Agent removed'),
  agent_disable: msg('Agent disabled'), agent_enable: msg('Agent enabled'),
  agent_callback_set: msg('Activity callback set'), agent_callback_remove: msg('Activity callback removed'),
  agent_callback_test: msg('Activity callback tested'), agent_callback_failed: msg('Activity callback failing'),
  agent_token: msg('Agent token issued'), input_request: msg('Input requested'), input_fill: msg('Input filled in'), input_decline: msg('Input declined'), agent_hook_test: msg('Healing rule tested'),
  oauth_allow: msg('App allowed to sign in'), oauth_deny: msg('App sign-in refused'), oauth_revoke: msg('App sign-in revoked'),
  oauth_token_revoke: msg('App token revoked'), oauth_replay: msg('App sign-in revoked for a reused code'),
}

// vaultWords say what was done in the vault: to an item (vaultActionWords), and to the rest of it.
const vaultWords: Record<string, string> = {
  ...vaultActionWords,
  'vault.item.purge': msg('Deleted for good'), 'vault.collection.create': msg('Collection made'),
  'vault.collection.update': msg('Collection changed'), 'vault.collection.delete': msg('Collection removed'),
  'vault.folder.create': msg('Folder made'), 'vault.folder.rename': msg('Folder renamed'), 'vault.folder.delete': msg('Folder removed'),
  'vault.grant.create': msg('Agent access given'), 'vault.grant.revoke': msg('Agent access ended'), 'vault.send.create': msg('Send made'),
  'vault.send.update': msg('Send changed'), 'vault.send.delete': msg('Send removed'), 'vault.send.access': msg('Send opened'),
  'vault.send.upload': msg('Send file uploaded'), 'vault.emergency.invite': msg('Emergency contact added'),
  'vault.emergency.remove': msg('Emergency contact removed'), 'vault.emergency.accept': msg('Emergency access accepted'),
  'vault.emergency.request': msg('Emergency access requested'), 'vault.emergency.approve': msg('Emergency access approved'),
  'vault.emergency.auto_approve': msg('Emergency access approved after the wait'), 'vault.emergency.reject': msg('Emergency access refused'),
  'vault.emergency.revoke': msg('Emergency access withdrawn'), 'vault.emergency.update': msg('Emergency access changed'),
  'vault.emergency.view': msg('Read through emergency access'), 'vault.emergency.takeover': msg('Vault taken over'),
  'vault.export': msg('Items exported'), 'vault.import': msg('Items imported'), 'vault.generate.alias': msg('Email alias made'),
  'vault.names_found': msg('Items older than the account'), 'vault.preferences': msg('Vault preferences changed'), 'vault.migrate': msg('Vault migrated'), 'vault.purge': msg('Old trash deleted'),
  'vault.report.breaches': msg('Breaches checked'), 'vault.report.exposed': msg('Exposed passwords checked'),
}

// ownKinds are the actions that are events of their own in the timeline, by what they are called there.
const ownKinds: [RegExp, string][] = [
  [/^(ssh|telnet|kube)_exec$/, 'command'], [/^ssh_(file|sftp)$/, 'file'], [/^kube_/, 'kube'], [/^(ssh_(shell|subsystem|forward)|telnet_shell|database_session)$/, 'session'],
]

// auditText says what an entry of the audit log records, by its action, as the timeline says it; '' for an
// action that has no words.
export function auditText(t: (s: string) => string, action: string): string {
  if (auditWords[action]) return t(auditWords[action])
  if (vaultWords[action]) return t('Vault') + ' · ' + t(vaultWords[action])
  const kind = ownKinds.find(([re]) => re.test(action))?.[1]
  return kind ? t(eventNames[kind]) : ''
}

// auditActions are the actions with words of their own, for the log's filter.
export const auditActions = [...Object.keys(auditWords), ...Object.keys(vaultWords)]

// fromInput is a datetime-local field's time as RFC 3339.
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

// timelineOf is the timeline narrowed to what q names, over the last day unless it says when.
export function timelineOf(q: Record<string, string>): string {
  return href('/timeline?' + new URLSearchParams({ from: new Date(Date.now() - 86400_000).toISOString().replace(/\.\d{3}Z$/, 'Z'), ...q }).toString())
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
      toast(t('Timeline exported'))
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

// CommandOutput is a command's output on the terminal's ground, read a page at a time, under the command itself where
// it is given (command). Without a record to read it from, it says so (none).
export function CommandOutput({ seq, command, none }: { seq?: number; command?: string; none?: string }) {
  const { t } = useI18n()
  const [text, setText] = useState<string>() // undefined until the first page has come
  const [note, setNote] = useState('')
  const [next, setNext] = useState<number | undefined>()
  const [stderr, setStderr] = useState(0)
  const [stream, setStream] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  async function load(offset: number, which: string) {
    setBusy(true)
    try {
      const out = await api.get<{ output: string; next_offset?: number; note?: string; stderr_chars?: number }>(
        '/commands/' + seq + '/output', { query: { offset, limit: 20000, stream: which } })
      setText(prev => (offset ? prev ?? '' : '') + out.output)
      setNext(out.next_offset)
      setNote(out.note ?? '')
      setError('')
      if (which === '') setStderr(out.stderr_chars ?? 0)
    } catch (err) {
      setError(errorText(err))
    } finally {
      setBusy(false)
    }
  }
  useEffect(() => { if (seq !== undefined) void load(0, '') }, [seq]) // eslint-disable-line react-hooks/exhaustive-deps
  const said = seq === undefined ? none : text === undefined ? !error && t('Loading…') : !text && (note ? t('No output kept') : t('It printed nothing.'))
  return (
    <div className="tl-detail">
      <div className="printout" tabIndex={0} role="group" aria-label={t('Output')}>
        {command !== undefined && <pre className="printout-command">{command}</pre>}
        {command !== undefined && <button type="button" className="icon-btn" aria-label={t('Copy')} title={t('Copy')} onClick={() => void copyText(command, t('Copied'))}><Icon name="copy" size="xs" /></button>}
        {text && <pre>{text}</pre>}
        {said && <p title={note || undefined}>{said}</p>}
      </div>
      {error && <p className="operation-error" role="alert">{error}</p>}
      {(!!next || stderr > 0) && (
        <div className="tl-detail-actions">
          {!!next && <button type="button" className="button btn-sm" disabled={busy} onClick={() => void load(next, stream)}>{t('Show more')}</button>}
          {stderr > 0 && (
            <button type="button" className="button btn-sm" aria-pressed={stream === 'stderr'} disabled={busy}
              onClick={() => { const which = stream === '' ? 'stderr' : ''; setStream(which); void load(0, which) }}>{t('Show stderr')}</button>
          )}
        </div>
      )}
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
  if (error) return <p className="operation-error" role="alert">{error}</p>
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

// useBack is where the timeline of query was opened from: the alert, agent, person or machine it is about, else the
// operation log.
function useBack(query: TimelineQuery): { label: string; path: string } {
  const { t } = useI18n()
  const people = useCan('accounts:write')
  const at = encodeURIComponent
  if (query.alert) return { label: t('Alert'), path: '/alerts/' + at(query.alert) }
  const agent = query.actor?.split(' / ')[1]
  if (agent) return { label: agent, path: '/agents/' + at(agent) }
  if (query.actor && people) return { label: query.actor, path: '/people/' + at(query.actor) }
  if (query.machine && !query.machine.includes(',')) return { label: query.machine, path: '/machines/' + at(query.machine) }
  if (query.cluster) return { label: query.cluster, path: '/clusters/' + at(query.cluster) }
  return { label: t('Audit log'), path: '/audit' }
}

export function TimelinePage() {
  const { t } = useI18n()
  const query: TimelineQuery = {
    from: useQueryParam('from'), to: useQueryParam('to'), machine: useQueryParam('machine'), cluster: useQueryParam('cluster'),
    actor: useQueryParam('actor'), run: useQueryParam('run'), alert: useQueryParam('alert'), kinds: useQueryParam('kinds'),
  }
  const kinds = new Set((query.kinds ?? '').split(',').filter(Boolean))
  const back = useBack(query)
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
      <BackTo label={back.label} onClick={() => navigate(href(back.path))} />
      <PageHeader title={t('Timeline')}
        actions={<><Filters count={[query.from, query.to, query.machine, query.cluster, query.actor, query.run, query.alert].filter(Boolean).length}><form className="tl-filters" onSubmit={submit} key={JSON.stringify(query)}>
        <label>{t('From')}<input name="from" type="datetime-local" defaultValue={localInput(query.from)} /></label>
        <label>{t('Until')}<input name="to" type="datetime-local" defaultValue={localInput(query.to)} /></label>
        <input name="machine" type="search" defaultValue={query.machine} placeholder={t('Machines')} aria-label={t('Machines')} />
        <input name="cluster" type="search" defaultValue={query.cluster} placeholder={t('Cluster')} aria-label={t('Cluster')} />
        <input name="actor" type="search" defaultValue={query.actor} placeholder={t('Who')} aria-label={t('Who')} />
        <input name="run" type="search" defaultValue={query.run} placeholder={t('Agent run')} aria-label={t('Agent run')} />
        <input name="alert" type="search" defaultValue={query.alert} placeholder={t('Alert')} aria-label={t('Alert')} />
        <button type="submit" className="button btn-sm"><Icon name="search" size="xs" /><span>{t('Show')}</span></button>
        <p className="muted-text">{t('Last hour by default, at most 7 days.')}</p>
      </form></Filters><ExportBundle query={query} /></>} />
      <div className="tl-kinds" role="group" aria-label={t('Kinds')}>
        {kindNames.map(([k, name]) => (
          <button key={k} type="button" className={'filter-chip' + (kinds.has(k) ? ' active' : '')} aria-pressed={kinds.has(k)} onClick={() => toggle(k)}>{t(name)}</button>
        ))}
      </div>
      <TimelineView query={query} onRun={run => setQuery({ run: run === query.run ? null : run })} />
    </div>
  )
}
