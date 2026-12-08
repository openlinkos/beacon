// Settings by section: a list of sections on the left, the section's form on the right (/settings/:section).
// Each form reads GET /settings/{section} and saves a merge patch of what changed with PATCH
// /settings/{section} and if_version, so a change made meanwhile is refused rather than overwritten.
// The probe section (monitoring's) is Beacon's own probe location, which the locations list shows too.
// The alerting section (monitoring's) is the on-call path to people, with the people on call and the
// hooks that wake agents (settings-alerting.tsx); notification channels have a page of their own
// (/notifications). The email section is the system mailer, with how it stands and a test email to the
// owner's own address (POST /settings/email/test). The API's settings.invalid answer has one complaint a line; each line that names a
// field goes under it.
import { useEffect, useMemo, useState } from 'react'
import type { FormEvent, ReactNode } from 'react'
import { api, ApiError, errorText, useResource } from '../../lib/api'
import { goDuration, inDays } from '../../lib/duration'
import { useI18n } from '../../lib/i18n'
import { href, Link } from '../../lib/router'
import { useCan } from '../../lib/session'
import { Field, PageHeader, toast } from '../../ui'
import { regionWords } from '../monitoring/shared'
import { AgentHooks, OnCallPeople, cleanOnCaller, onCallProblems } from './settings-alerting'
import type { Hook, HookSecret, OnCaller } from './settings-alerting'

type MailStatus = { configured: boolean; queued: number; last_sent?: string; last_error?: string; last_error_at?: string }

type Section = {
  version: number
  section: string
  settings: Record<string, unknown>
  configured_secrets?: Record<string, boolean>
  configured_agent_secrets?: Record<string, HookSecret>
  mail?: MailStatus // the email section's: how the mailer stands
}

type FieldDef = {
  path: string // key.sub within the section's settings
  label: string
  help?: string
  kind: 'text' | 'number' | 'bool' | 'duration' | 'list' | 'select' | 'secret' | 'people'
  options?: [string, string][]
  secret?: string // the secret's key, for kind secret
  configured?: string // the configured_secrets flag that says it is set
}

// DurationInput is a duration in days where it is a day or more, as typed until the field is left (duration.ts).
function DurationInput({ id, value, onChange, disabled }: { id: string; value: string; onChange: (v: string) => void; disabled: boolean }) {
  const [text, setText] = useState<string | null>(null) // what is typed, until the field is left
  return (
    <input id={id} className="mono-input" value={text ?? inDays(value)} placeholder="12h, 7d" spellCheck={false} disabled={disabled}
      onChange={e => { setText(e.target.value); onChange(goDuration(e.target.value)) }} onBlur={() => setText(null)} />
  )
}

function get(obj: Record<string, unknown>, path: string): unknown {
  return path.split('.').reduce<unknown>((o, k) => (o && typeof o === 'object' ? (o as Record<string, unknown>)[k] : undefined), obj)
}

function patchFor(path: string, value: unknown): Record<string, unknown> {
  const keys = path.split('.')
  const out: Record<string, unknown> = {}
  let cur = out
  keys.forEach((k, i) => {
    if (i === keys.length - 1) cur[k] = value
    else { cur[k] = {}; cur = cur[k] as Record<string, unknown> }
  })
  return out
}

// fieldErrors puts each line of a settings.invalid answer under the field whose key it begins with
// (feishu.on_call: …, pushover.retry must …), the longest key first; the rest stay above the form.
function fieldErrors(message: string, keys: string[]): { byKey: Record<string, string>; rest: string[] } {
  const byKey: Record<string, string> = {}
  const rest: string[] = []
  for (const line of message.split('\n').map(l => l.trim()).filter(Boolean)) {
    const key = keys.filter(k => k && line.startsWith(k) && /^[\s:.[]/.test(line.slice(k.length))).sort((a, b) => b.length - a.length)[0]
    if (key) byKey[key] = byKey[key] ? byKey[key] + '\n' + line : line
    else rest.push(line)
  }
  return { byKey, rest }
}

function merge(a: Record<string, unknown>, b: Record<string, unknown>): Record<string, unknown> {
  const out = { ...a }
  for (const [k, v] of Object.entries(b)) {
    out[k] = v && typeof v === 'object' && !Array.isArray(v) && out[k] && typeof out[k] === 'object' ? merge(out[k] as Record<string, unknown>, v as Record<string, unknown>) : v
  }
  return out
}

function useSections() {
  const { t, languages } = useI18n()
  return useMemo(() => {
    const sections: { id: string; title: string; subtitle: string; fields: FieldDef[] }[] = [
      {
        id: 'general', title: t('General'), subtitle: t('Where Beacon is, how it speaks and what the public pages say.'),
        fields: [
          { path: 'public_url', label: t('Public address'), help: t('Beacon behind its proxy, such as https://status.example.com: the links it hands out and the address MCP clients sign in at.'), kind: 'text' },
          { path: 'trusted_proxies', label: t('Trusted proxies'), help: t('The reverse proxy in front, as addresses or CIDR ranges, one per line, so that Beacon sees clients\' real addresses.'), kind: 'list' },
          { path: 'language', label: t('Language'), kind: 'select', options: languages.map(l => [l.code, l.name] as [string, string]) },
          { path: 'timezone', label: t('Time zone'), help: t('Such as Asia/Shanghai or Europe/London.'), kind: 'text' },
          { path: 'branding.title', label: t('Name on the public pages'), kind: 'text' },
          { path: 'branding.powered_by', label: t('Say "Powered by Beacon" on the public pages'), kind: 'bool' },
          { path: 'pages.link_ttl', label: t('Shared links last'), help: t('Signed links to an alert or a session, from 1h to 8784h.'), kind: 'duration' },
        ],
      },
      {
        id: 'security', title: t('Security'), subtitle: t('How people sign in.'),
        fields: [
          { path: 'security.require_two_factor', label: t('Require two-factor sign-in of everyone'), help: t('People without it set it up at their next sign-in, before the console opens, and nobody can turn theirs off.'), kind: 'bool' },
          { path: 'security.session_lifetime', label: t('A sign-in lasts'), help: t('From 1h to 720h.'), kind: 'duration' },
          { path: 'security.recent_sign_in', label: t('Recent sign-in for sensitive actions'), help: t('How long a sign-in, or entering the password again, counts as recent for revealing a secret or exporting: from 1m to 12h.'), kind: 'duration' },
        ],
      },
      {
        id: 'ssh', title: t('SSH channel'), subtitle: t('How people and agents reach machines, and how long sessions are kept.'),
        fields: [
          { path: 'ssh.public_address', label: t('Public address'), help: t('host:port where people and agents reach the SSH channel, for the ssh configuration Beacon gives them.'), kind: 'text' },
          { path: 'ssh.source_addresses', label: t('Addresses machines see'), help: t('The addresses Beacon connects to machines from, one per line, for their firewalls.'), kind: 'list' },
          { path: 'ssh.keep', label: t('Keep sessions for'), kind: 'duration' },
          { path: 'ssh.connectivity_check', label: t('Check every machine’s SSH'), help: t('As Check SSH does, with no session: each check is a sign-in in the machine’s sshd log.'), kind: 'select', options: [['5m', t('Every 5 minutes')], ['15m', t('Every 15 minutes')], ['1h', t('Every hour')], ['off', t('Never: only when someone checks')]] },
          { path: 'ssh.connectivity_accounts', label: t('Check as which accounts'), help: t('Each account checked is a sign-in of its own in the sshd log, at every check.'), kind: 'select', options: [['default', t('Each machine’s default account')], ['all', t('Each of its accounts')]] },
          { path: 'ssh.recordings', label: t('Recordings go to'), kind: 'select', options: [['dir', t('This machine')], ['s3', t('S3-compatible storage')]] },
          { path: 'ssh.recordings_s3.endpoint', label: t('S3 endpoint'), kind: 'text' },
          { path: 'ssh.recordings_s3.bucket', label: t('S3 bucket'), kind: 'text' },
          { path: 'ssh.recordings_s3.region', label: t('S3 region'), kind: 'text' },
          { path: '', label: t('S3 access key ID'), kind: 'secret', secret: 's3_access_key_id', configured: 's3_access_key' },
          { path: '', label: t('S3 secret access key'), kind: 'secret', secret: 's3_secret_access_key', configured: 's3_access_key' },
        ],
      },
      {
        id: 'storage', title: t('Storage'), subtitle: t('How long records are kept, and where metrics live.'),
        fields: [
          { path: 'storage.audit.retention', label: t('Keep the audit and sign-in logs for'), kind: 'duration' },
          { path: 'storage.incident_retention', label: t('Keep incident history for'), kind: 'duration' },
          { path: 'victoriametrics.url', label: t('VictoriaMetrics address'), kind: 'text' },
          { path: 'victoriametrics.username', label: t('VictoriaMetrics username'), kind: 'text' },
          { path: '', label: t('VictoriaMetrics password'), kind: 'secret', secret: 'victoriametrics_password', configured: 'victoriametrics_password' },
        ],
      },
      {
        id: 'email', title: t('Email'), subtitle: t('The mail server Beacon sends its own email through: invitations and password reset links you choose to send, the links that confirm addresses, and security notices. Without one Beacon sends no email.'),
        fields: [
          { path: 'email.host', label: t('Mail server'), help: t('Its host name, such as smtp.example.com, without a port. Beacon needs its public address set to send links.'), kind: 'text' },
          { path: 'email.port', label: t('Port'), help: t('587 for STARTTLS, 465 for TLS.'), kind: 'number' },
          { path: 'email.security', label: t('Connection'), kind: 'select', options: [['starttls', 'STARTTLS'], ['tls', 'TLS'], ['none', t('Not encrypted: a relay on this host or network')]] },
          { path: 'email.username', label: t('Username'), kind: 'text' },
          { path: '', label: t('Password'), kind: 'secret', secret: 'email_password', configured: 'email_password' },
          { path: 'email.from', label: t('From address'), help: t('Such as beacon@example.com.'), kind: 'text' },
          { path: 'email.from_name', label: t('From name'), help: t('Empty: the name on the public pages.'), kind: 'text' },
        ],
      },
      // monitoring: Beacon's own probe location
      {
        id: 'probe', title: t('Checks from Beacon'), subtitle: t('Beacon checks the monitors from its own server, as a probe location of its own beside the probes you run elsewhere: nothing to install.'),
        fields: [
          { path: 'builtin_probe.enabled', label: t('Check from Beacon itself, as the location beacon'), help: t('Turn it off where a probe already runs on this server as a location of its own, so that one place does not count twice. Monitors reach from here what this server reaches.'), kind: 'bool' },
          { path: 'builtin_probe.name', label: t('Public name'), help: t('Shown on the status pages: a place and a network, never a vendor.'), kind: 'text' },
          { path: 'builtin_probe.region', label: t('Region'), help: t('Mainland is mainland China, overseas anywhere else: Beacon tells a path across the border from an outage.'), kind: 'select', options: Object.entries(regionWords).map(([v, w]) => [v, t(w)] as [string, string]) },
        ],
      },
      // monitoring: the way to the people on call
      {
        id: 'alerting', title: t('Alerting'), subtitle: t('How the people on call are reached: the chat, phones and how long an acknowledgement holds. Other destinations are notification channels.'),
        fields: [
          { path: 'feishu.domain', label: t('Feishu or Lark'), kind: 'select', options: [['feishu', 'Feishu'], ['lark', 'Lark']] },
          { path: 'feishu.chat_id', label: t('Alert chat ID'), help: t('The group the app posts alert cards to.'), kind: 'text' },
          { path: '', label: t('App ID'), kind: 'secret', secret: 'feishu_app_id', configured: 'feishu_app' },
          { path: '', label: t('App secret'), kind: 'secret', secret: 'feishu_app_secret', configured: 'feishu_app' },
          { path: '', label: t('Group bot webhook URL'), help: t('Without the app, alerts go to a group bot.'), kind: 'secret', secret: 'feishu_webhook_url', configured: 'feishu_group_bot' },
          { path: '', label: t('Group bot signing secret'), kind: 'secret', secret: 'feishu_webhook_secret', configured: 'feishu_group_bot_secret' },
          { path: 'feishu.on_call', label: t('People on call'), help: t('The only people who may act on alerts from the chat: the app\'s cards, which buzz them, and the buttons of Telegram and Slack channels that accept actions. Open IDs (ou_…) are in the Feishu admin console; a Telegram user ID is a number, a Slack member ID begins with U or W. At least one open ID with the app.'), kind: 'people' },
          { path: 'escalation.critical.channel', label: t('Critical alerts go to'), kind: 'select', options: [['app', t('The Feishu app')], ['webhook', t('The group bot')], ['none', t('Nobody (channels only)')]] },
          { path: 'escalation.critical.buzz', label: t('Buzz the people on call after'), help: t('Unacknowledged, a critical alert buzzes them in Feishu.'), kind: 'duration' },
          { path: 'escalation.critical.pushover', label: t('Call phones with Pushover after'), kind: 'duration' },
          { path: 'escalation.critical.bark', label: t('Notify phones with Bark after'), kind: 'duration' },
          { path: 'ack_ttl', label: t('An acknowledgement holds for'), kind: 'duration' },
          { path: '', label: t('Pushover user key'), kind: 'secret', secret: 'pushover_user_key', configured: 'pushover' },
          { path: '', label: t('Pushover application token'), kind: 'secret', secret: 'pushover_token', configured: 'pushover' },
          { path: 'pushover.retry', label: t('Pushover repeats every'), kind: 'duration' },
          { path: 'pushover.expire', label: t('Pushover stops after'), kind: 'duration' },
          { path: '', label: t('Bark device URL'), kind: 'secret', secret: 'bark_url', configured: 'bark' },
          { path: '', label: t('healthchecks.io ping URL'), help: t('Beacon pings it while alerting works, so that you hear when Beacon itself stops.'), kind: 'secret', secret: 'healthchecks_bridge_url', configured: 'healthchecks' },
        ],
      },
    ]
    return sections
  }, [t, languages])
}

export function SettingsPage({ section }: { section: string }) {
  const { t } = useI18n()
  const sections = useSections()
  const current = sections.find(s => s.id === section)
  return (
    <div className="page-stack">
      <PageHeader title={t('Settings')} />
      <div className="settings-layout">
        <nav className="settings-nav" aria-label={t('Settings')}>
          {sections.map(s => <Link key={s.id} href={href('/settings/' + s.id)} aria-current={s.id === section ? 'true' : undefined}>{s.title}</Link>)}
          <Link href={href('/notifications')}>{t('Notification channels')}</Link>
        </nav>
        <div className="settings-body">
          {current
            ? (
              <SectionForm key={current.id} id={current.id} title={current.title} subtitle={current.subtitle} fields={current.fields}
                extra={({ alerting: alertingHooks, email: mailStatus } as Record<string, typeof alertingHooks>)[current.id]} />
            )
            : <p className="field-help">{t('There is no such section of the settings.')}</p>}
        </div>
      </div>
    </div>
  )
}

// alertingHooks is the alerting section's list of agent hooks, below its form and on the same version.
function alertingHooks(data: Section, reload: () => Promise<unknown>, canSave: boolean): ReactNode {
  return (
    <AgentHooks version={data.version} hooks={(data.settings.agents as Hook[] | null) ?? []}
      secrets={data.configured_agent_secrets ?? {}} canSave={canSave} reload={reload} />
  )
}

// mailStatus is the email section's state below its form: the last failure, what waits, and the test.
function mailStatus(data: Section, reload: () => Promise<unknown>, canSave: boolean): ReactNode {
  return <MailState status={data.mail} reload={reload} canSave={canSave} />
}

function MailState({ status, reload, canSave }: { status?: MailStatus; reload: () => Promise<unknown>; canSave: boolean }) {
  const { t, format } = useI18n()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const failed = status?.last_error && status.last_error_at && (!status.last_sent || Date.parse(status.last_error_at) > Date.parse(status.last_sent))

  async function test() {
    setBusy(true)
    setError('')
    try {
      const out = await api.post<{ to: string }>('/settings/email/test')
      toast(t('Test email sent to {address}', { address: out.to }))
    } catch (err) {
      if (err instanceof ApiError && err.code === 'mail.no_address') setError(t('You have no email address: add yours on My account first.'))
      else if (err instanceof ApiError && err.code === 'mail.off') setError(t('Save a mail server and a from address first.'))
      else setError(errorText(err))
    } finally {
      setBusy(false)
      await reload()
    }
  }

  return (
    <section className="settings-section">
      <h2>{t('Delivery')}</h2>
      {failed && <p className="operation-error" role="status">{t('Last delivery failed: {reason}', { reason: status?.last_error ?? '' })} · {format.dateTime(status?.last_error_at ?? '')}</p>}
      <p className="field-help">
        {status?.last_sent ? t('Last sent {time}.', { time: format.relative(status.last_sent) }) : t('Nothing sent yet.')}
        {status?.queued ? ' ' + t('{count} messages waiting for the mail server.', { count: status.queued }) : ''}
      </p>
      {error && <p className="operation-error" role="alert">{error}</p>}
      {canSave && (
        <div className="form-actions">
          <button type="button" className="button" disabled={busy || !status?.configured} onClick={() => void test()}>{t('Send a test email')}</button>
        </div>
      )}
      {canSave && <p className="field-help">{t('The test goes at once to your own address, from the saved settings.')}</p>}
    </section>
  )
}

function SectionForm({ id, title, subtitle, fields, extra }: {
  id: string
  title: string
  subtitle: string
  fields: FieldDef[]
  extra?: (data: Section, reload: () => Promise<unknown>, canSave: boolean) => ReactNode // more of the section, below its form
}) {
  const { t } = useI18n()
  const canSave = useCan('accounts:write')
  const data = useResource<Section>('/settings/' + id)
  const [values, setValues] = useState<Record<string, unknown>>({})
  const [secrets, setSecrets] = useState<Record<string, string>>({})
  const [errors, setErrors] = useState<{ byKey: Record<string, string>; rest: string[] }>({ byKey: {}, rest: [] })
  const [busy, setBusy] = useState(false)
  useEffect(() => { setValues({}); setSecrets({}) }, [data.data?.version])
  const settings = data.data?.settings ?? {}
  const value = (f: FieldDef) => (f.path in values ? values[f.path] : get(settings, f.path))
  const changed = Object.keys(values).length > 0 || Object.values(secrets).some(v => v !== '')
  // The Feishu app needs people on call: it is set, or both its ID and secret are being set.
  const appSet = (data.data?.configured_secrets?.feishu_app ?? false) || (!!secrets.feishu_app_id && !!secrets.feishu_app_secret)

  async function save(e: FormEvent) {
    e.preventDefault()
    if (!data.data) return
    const own: Record<string, string> = {}
    for (const f of fields) {
      if (f.kind !== 'people' || !(f.path in values || appSet)) continue
      const problems = onCallProblems(t, (value(f) as OnCaller[] | null) ?? [], appSet)
      if (problems.length) own[f.path] = problems.join('\n')
    }
    setErrors({ byKey: own, rest: [] })
    if (Object.keys(own).length) return
    setBusy(true)
    let patch: Record<string, unknown> = {}
    for (const [path, v] of Object.entries(values)) {
      const field = fields.find(f => f.path === path)
      const clean = field?.kind === 'people' ? (v as OnCaller[]).map(cleanOnCaller) : v
      patch = merge(patch, patchFor(path, clean))
    }
    const secretPatch = Object.fromEntries(Object.entries(secrets).filter(([, v]) => v !== ''))
    try {
      await api.patch('/settings/' + id, { if_version: data.data.version, settings: patch, secrets: Object.keys(secretPatch).length ? secretPatch : undefined })
      toast(t('Settings saved'))
      await data.reload()
    } catch (err) {
      if (err instanceof ApiError && err.code === 'settings.conflict') {
        setErrors({ byKey: {}, rest: [t('Someone changed the settings meanwhile; reload to see their change, then make yours again.')] })
      } else if (err instanceof ApiError && err.code === 'settings.invalid') {
        setErrors(fieldErrors(err.message, fields.flatMap(f => [f.path, f.secret ?? ''])))
      } else {
        setErrors({ byKey: {}, rest: [errorText(err)] })
      }
    } finally {
      setBusy(false)
    }
  }

  return (
    <>
      <section className="settings-section">
        <h2>{title}</h2>
        <p className="field-help">{subtitle}</p>
        {data.error && <p className="operation-error">{errorText(data.error)}</p>}
        {data.data && (
          <form className="admin-form" onSubmit={e => void save(e)}>
            {errors.rest.map((r, i) => <p key={i} className="operation-error" role="alert">{r}</p>)}
            {fields.map(f => {
              const fid = 'set-' + (f.path || f.secret)
              const set = (v: unknown) => setValues({ ...values, [f.path]: v })
              const error = errors.byKey[f.path || f.secret || '']
              if (f.kind === 'bool') {
                return (
                  <label key={fid} className="choice">
                    <input type="checkbox" checked={Boolean(value(f))} onChange={e => set(e.target.checked)} disabled={!canSave} />
                    <span className="choice-text"><span>{f.label}</span>{f.help && <small className="field-help">{f.help}</small>}</span>
                  </label>
                )
              }
              if (f.kind === 'secret') {
                const isSet = data.data?.configured_secrets?.[f.configured ?? ''] ?? false
                return (
                  <Field key={fid} label={f.label} help={isSet ? t('Set; type a new value to replace it.') : t('Not set.')} htmlFor={fid} error={error}>
                    <input id={fid} type="password" autoComplete="off" value={secrets[f.secret ?? ''] ?? ''} onChange={e => setSecrets({ ...secrets, [f.secret ?? '']: e.target.value })} disabled={!canSave} />
                  </Field>
                )
              }
              if (f.kind === 'people') {
                return (
                  <Field key={fid} label={f.label} help={f.help} error={error}>
                    <OnCallPeople id={fid} value={(value(f) as OnCaller[] | null) ?? []} onChange={set} disabled={!canSave} />
                  </Field>
                )
              }
              if (f.kind === 'select') {
                return (
                  <Field key={fid} label={f.label} help={f.help} htmlFor={fid} error={error}>
                    <select id={fid} value={String(value(f) || f.options?.[0]?.[0] || '')} onChange={e => set(e.target.value)} disabled={!canSave}>
                      {f.options?.map(([v, label]) => <option key={v} value={v}>{label}</option>)}
                    </select>
                  </Field>
                )
              }
              if (f.kind === 'number') {
                return (
                  <Field key={fid} label={f.label} help={f.help} htmlFor={fid} error={error}>
                    <input id={fid} type="number" inputMode="numeric" min={0} className="mono-input" value={String(value(f) ?? '')} disabled={!canSave}
                      onChange={e => set(e.target.value === '' ? 0 : Number(e.target.value))} />
                  </Field>
                )
              }
              if (f.kind === 'list') {
                const list = (value(f) as string[] | null) ?? []
                return (
                  <Field key={fid} label={f.label} help={f.help} htmlFor={fid} error={error}>
                    <textarea id={fid} className="mono-textarea" rows={3} value={list.join('\n')} disabled={!canSave}
                      onChange={e => set(e.target.value.split('\n').map(s => s.trim()).filter(Boolean))} />
                  </Field>
                )
              }
              return (
                <Field key={fid} label={f.label} help={f.help} htmlFor={fid} error={error}>
                  {f.kind === 'duration'
                    ? <DurationInput id={fid} value={String(value(f) ?? '')} onChange={set} disabled={!canSave} />
                    : <input id={fid} value={String(value(f) ?? '')} onChange={e => set(e.target.value)} disabled={!canSave} />}
                </Field>
              )
            })}
            {canSave && (
              <div className="form-actions">
                <button type="button" className="button" disabled={!changed} onClick={() => { setValues({}); setSecrets({}); setErrors({ byKey: {}, rest: [] }) }}>{t('Discard')}</button>
                <button type="submit" className="button primary" disabled={!changed || busy}>{t('Save')}</button>
              </div>
            )}
          </form>
        )}
      </section>
      {data.data && extra?.(data.data, data.reload, canSave)}
    </>
  )
}
