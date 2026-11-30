// Settings by section: a list of sections on the left, the section's form on the right (/settings/:section).
// Each form reads GET /settings/{section} and saves a merge patch of what changed with PATCH
// /settings/{section} and if_version, so a change made meanwhile is refused rather than overwritten.
// Notifications and alerting are monitoring's; until that page exists, its old form is the last section.
import { useEffect, useMemo, useState } from 'react'
import type { FormEvent, ReactNode } from 'react'
import { api, ApiError, errorText, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { href, Link } from '../../lib/router'
import { useCan } from '../../lib/session'
import { Field, PageHeader, toast } from '../../ui'

type Section = { version: number; section: string; settings: Record<string, unknown>; configured_secrets?: Record<string, boolean> }

type FieldDef = {
  path: string // key.sub within the section's settings
  label: string
  help?: string
  kind: 'text' | 'bool' | 'duration' | 'list' | 'select' | 'secret'
  options?: [string, string][]
  secret?: string // the secret's key, for kind secret
  configured?: string // the configured_secrets flag that says it is set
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
    ]
    return sections
  }, [t, languages])
}

export function SettingsPage({ section, legacy }: { section: string; legacy: ReactNode }) {
  const { t } = useI18n()
  const sections = useSections()
  const current = sections.find(s => s.id === section)
  return (
    <div className="page-stack">
      <PageHeader title={t('Settings')} />
      <div className="settings-layout">
        <nav className="settings-nav" aria-label={t('Settings')}>
          {sections.map(s => <Link key={s.id} href={href('/settings/' + s.id)} aria-current={s.id === section ? 'true' : undefined}>{s.title}</Link>)}
          <Link href={href('/settings/alerting')} aria-current={section === 'alerting' ? 'true' : undefined}>{t('Alerting and notifications')}</Link>
        </nav>
        <div className="settings-body">
          {current ? <SectionForm key={current.id} id={current.id} title={current.title} subtitle={current.subtitle} fields={current.fields} /> : legacy}
        </div>
      </div>
    </div>
  )
}

function SectionForm({ id, title, subtitle, fields }: { id: string; title: string; subtitle: string; fields: FieldDef[] }) {
  const { t } = useI18n()
  const canSave = useCan('accounts:write')
  const data = useResource<Section>('/settings/' + id)
  const [values, setValues] = useState<Record<string, unknown>>({})
  const [secrets, setSecrets] = useState<Record<string, string>>({})
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  useEffect(() => { setValues({}); setSecrets({}) }, [data.data?.version])
  const settings = data.data?.settings ?? {}
  const value = (f: FieldDef) => (f.path in values ? values[f.path] : get(settings, f.path))
  const changed = Object.keys(values).length > 0 || Object.values(secrets).some(v => v !== '')

  async function save(e: FormEvent) {
    e.preventDefault()
    if (!data.data) return
    setBusy(true)
    setError('')
    let patch: Record<string, unknown> = {}
    for (const [path, v] of Object.entries(values)) patch = merge(patch, patchFor(path, v))
    const secretPatch = Object.fromEntries(Object.entries(secrets).filter(([, v]) => v !== ''))
    try {
      await api.patch('/settings/' + id, { if_version: data.data.version, settings: patch, secrets: Object.keys(secretPatch).length ? secretPatch : undefined })
      toast(t('Settings saved'))
      await data.reload()
    } catch (err) {
      setError(err instanceof ApiError && err.code === 'settings.conflict' ? t('Someone changed the settings meanwhile; reload to see their change, then make yours again.') : errorText(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <section className="settings-section">
      <h2>{title}</h2>
      <p className="field-help">{subtitle}</p>
      {data.error && <p className="operation-error">{errorText(data.error)}</p>}
      {data.data && (
        <form className="admin-form" onSubmit={e => void save(e)}>
          {error && <p className="operation-error" role="alert">{error}</p>}
          {fields.map(f => {
            const fid = 'set-' + (f.path || f.secret)
            const set = (v: unknown) => setValues({ ...values, [f.path]: v })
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
                <Field key={fid} label={f.label} help={isSet ? t('Set; type a new value to replace it.') : t('Not set.')} htmlFor={fid}>
                  <input id={fid} type="password" autoComplete="off" value={secrets[f.secret ?? ''] ?? ''} onChange={e => setSecrets({ ...secrets, [f.secret ?? '']: e.target.value })} disabled={!canSave} />
                </Field>
              )
            }
            if (f.kind === 'select') {
              return (
                <Field key={fid} label={f.label} help={f.help} htmlFor={fid}>
                  <select id={fid} value={String(value(f) || f.options?.[0]?.[0] || '')} onChange={e => set(e.target.value)} disabled={!canSave}>
                    {f.options?.map(([v, label]) => <option key={v} value={v}>{label}</option>)}
                  </select>
                </Field>
              )
            }
            if (f.kind === 'list') {
              const list = (value(f) as string[] | null) ?? []
              return (
                <Field key={fid} label={f.label} help={f.help} htmlFor={fid}>
                  <textarea id={fid} className="mono-textarea" rows={3} value={list.join('\n')} disabled={!canSave}
                    onChange={e => set(e.target.value.split('\n').map(s => s.trim()).filter(Boolean))} />
                </Field>
              )
            }
            return (
              <Field key={fid} label={f.label} help={f.help} htmlFor={fid}>
                <input id={fid} value={String(value(f) ?? '')} onChange={e => set(e.target.value)} disabled={!canSave}
                  className={f.kind === 'duration' ? 'mono-input' : undefined} placeholder={f.kind === 'duration' ? '12h' : undefined} />
              </Field>
            )
          })}
          {canSave && (
            <div className="form-actions">
              <button type="button" className="button" disabled={!changed} onClick={() => { setValues({}); setSecrets({}) }}>{t('Discard')}</button>
              <button type="submit" className="button primary" disabled={!changed || busy}>{t('Save')}</button>
            </div>
          )}
        </form>
      )}
    </section>
  )
}
