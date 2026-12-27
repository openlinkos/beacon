// System settings: what is the platform's own, each section a page (/settings/general and so on). What serves one
// function has its page in that function's menu. The email page ends with how delivery stands and a test email to the
// owner's own address (POST /settings/email/test).
import { useMemo, useState } from 'react'
import { api, ApiError, errorText, useResource } from '../../lib/api'
import { sameDestination, sameMailServer } from '../../lib/destination'
import { useI18n } from '../../lib/i18n'
import type { I18n } from '../../lib/i18n'
import { href, Link } from '../../lib/router'
import { useCan } from '../../lib/session'
import { Field, PageHeader, toast } from '../../ui'
import { passwordItems, tokenItems } from '../vault/linked-secrets'
import { SettingsGroup } from './parts'
import { SettingsForm } from './settings-form'
import type { GroupDef, Section } from './settings-form'
import type { Setting } from './settings-search'

type MailStatus = { configured: boolean; queued: number; last_sent?: string; last_error?: string; last_error_at?: string }

// SystemSection is one of the sections that system settings hold.
export type SystemSection = 'general' | 'security' | 'email' | 'storage'

const mailServer = (read: (path: string) => string) => ({ host: read('email.host'), port: read('email.port'), security: read('email.security') })

type Sections = Record<SystemSection, { title: string; groups: GroupDef[] }>

function sections(t: I18n['t'], languages: I18n['languages']): Sections {
  return (
    {
      general: {
        title: t('General'),
        groups: [
          {
            title: t('Address'),
            fields: [
              { path: 'public_url', label: t('Public address'), help: t('Such as https://status.example.com'), kind: 'text' },
              { path: 'gateway.public_url', label: t('Address for machines'), help: t('Empty: the public address.'), kind: 'text' },
              { path: 'trusted_proxies', label: t('Trusted proxies'), help: t('Addresses, CIDR ranges or docker, one per line'), kind: 'list' },
            ],
          },
          {
            title: t('Localisation'),
            fields: [
              { path: 'language', label: t('Language'), kind: 'select', options: languages.map(l => [l.code, l.name] as [string, string]) },
              { path: 'timezone', label: t('Time zone'), help: t('Such as Asia/Shanghai or Europe/London.'), kind: 'text' },
            ],
          },
          {
            title: t('Public pages'),
            fields: [
              { path: 'branding.title', label: t('Name'), kind: 'text' },
              { path: 'pages.link_ttl', label: t('Shared links last'), help: t('From 1 hour to 366 days.'), kind: 'duration' },
              { path: 'branding.powered_by', label: t('Say "Powered by Beacon"'), kind: 'bool' },
            ],
          },
          // pinged while Beacon itself is well
          { title: 'healthchecks.io', configured: 'healthchecks', fields: [{ path: '', label: t('Ping URL'), kind: 'secret', secret: 'healthchecks_bridge_url', configured: 'healthchecks', items: tokenItems }] },
        ],
      },
      security: {
        title: t('Security'),
        groups: [{
          title: t('Sign-in'),
          fields: [
            { path: 'security.session_lifetime', label: t('A sign-in lasts'), help: t('From 1 hour to 30 days.'), kind: 'duration' },
            { path: 'security.recent_sign_in', label: t('Recent sign-in for sensitive actions'), help: t('From 1 minute to 12 hours.'), kind: 'duration' },
            { path: 'security.require_two_factor', label: t('Require two-factor sign-in of everyone'), help: t('People without it set it up at their next sign-in.'), kind: 'bool' },
          ],
        }],
      },
      storage: {
        title: t('Storage'),
        groups: [
          {
            title: t('Retention'),
            fields: [
              { path: 'storage.audit.retention', label: t('Keep logs for'), help: t('At least 1 day.'), kind: 'duration' },
              { path: 'storage.incident_retention', label: t('Keep incident history for'), kind: 'duration' },
            ],
            more: <Field label={t('Recordings')}><Link className="setting-link" href={href('/ssh-access') + '#set-ssh.keep'}>{t('Set in SSH access')}</Link></Field>,
          },
          {
            title: 'VictoriaMetrics',
            fields: [
              { path: 'victoriametrics.url', label: t('Address'), kind: 'text' },
              { path: 'victoriametrics.username', label: t('Username'), kind: 'text' },
              { path: '', label: t('Password'), kind: 'secret', secret: 'victoriametrics_password', configured: 'victoriametrics_password', user: 'victoriametrics.username', items: passwordItems,
                moved: (was, now) => !sameDestination(was('victoriametrics.url'), now('victoriametrics.url')) },
            ],
          },
          { title: 'vmalert', fields: [{ path: 'rule_engine.expected', label: t('Warn when its Watchdog stops'), help: t('Turns itself on when a Watchdog arrives.'), kind: 'bool' }] },
        ],
      },
      email: {
        title: t('Email'),
        groups: [{
          title: t('Mail server'),
          fields: [
            { path: 'email.host', label: t('Server address'), help: t('Such as smtp.example.com, without a port.'), kind: 'text' },
            { path: 'email.port', label: t('Port'), help: t('587 for STARTTLS, 465 for TLS.'), kind: 'number' },
            { path: 'email.security', label: t('Connection'), kind: 'select', options: [['starttls', 'STARTTLS'], ['tls', 'TLS'], ['none', t('Not encrypted (local relay)')]] },
            { path: 'email.username', label: t('Username'), kind: 'text' },
            { path: '', label: t('Password'), kind: 'secret', secret: 'email_password', configured: 'email_password', user: 'email.username', items: passwordItems,
              moved: (was, now) => !sameMailServer(mailServer(was), mailServer(now)) },
            { path: 'email.from', label: t('From address'), help: t('Such as beacon@example.com.'), kind: 'text' },
            { path: 'email.from_name', label: t('From name'), help: t('Empty: the name on the public pages.'), kind: 'text' },
          ],
        }],
      },
    }
  )
}

// systemSettings are the settings of these pages, for the search.
export function systemSettings(): Setting[] {
  return Object.entries(sections(text => text, [])).flatMap(([key, s]) => s.groups.flatMap(g => g.fields.map(f => (
    { path: '/settings/' + key, page: s.title, group: g.title, label: f.label, field: f.path || f.secret }
  ))))
}

export function SettingsPage({ section }: { section: SystemSection }) {
  const { t, languages } = useI18n()
  const current = useMemo(() => sections(t, languages), [t, languages])[section]
  const data = useResource<Section & { mail?: MailStatus }>('/settings/' + section)
  return (
    <div className="page-stack">
      <PageHeader title={current.title} />
      <SettingsForm id={section} from={data} groups={current.groups}>
        {section === 'email' && <MailGroup status={data.data?.mail} reload={data.reload} />}
      </SettingsForm>
    </div>
  )
}

function MailGroup({ status, reload }: { status?: MailStatus; reload: () => Promise<unknown> }) {
  const { t, format } = useI18n()
  const canSave = useCan('accounts:write')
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
    <SettingsGroup title={t('Delivery')} status={failed ? <span className="pill-status danger">{t('Failed')}</span> : status?.last_sent ? <span className="pill-status success">{t('Delivered')}</span> : undefined}
      actions={canSave && <button type="button" className="button btn-sm" disabled={busy || !status?.configured} onClick={() => void test()}>{t('Send test email')}</button>}>
      {failed && <p className="operation-error" role="status">{t('Last delivery failed: {reason}', { reason: status?.last_error ?? '' })} · {format.dateTime(status?.last_error_at ?? '')}</p>}
      <p className="setting-line">
        {status?.last_sent ? t('Last sent {time}.', { time: format.relative(status.last_sent) }) : t('Nothing sent yet.')}
        {status?.queued ? ' ' + t('{count} messages waiting for the mail server.', { count: status.queued }) : ''}
      </p>
      {error && <p className="operation-error" role="alert">{error}</p>}
    </SettingsGroup>
  )
}
