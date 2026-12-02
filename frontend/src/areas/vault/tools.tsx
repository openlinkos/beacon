// The vault's tools: the generator, import (preview, then commit), export, and the health reports with
// the vault's settings (the exposed-password check, the hosts API credentials may go to).
import { useEffect, useState } from 'react'
import type { FormEvent, ReactNode } from 'react'
import { Icon } from '../../icons'
import { api, ApiError, errorText, useResource } from '../../lib/api'
import { msg, useI18n } from '../../lib/i18n'
import { href, Link, useLocation, workspacePath } from '../../lib/router'
import { useMe } from '../../lib/session'
import { EmptyState, Field, PageHeader, StatCard, copyText, toast } from '../../ui'
import { PasswordOptionsForm } from './editor'
import { GeneratorHistory, UsernameOptionsForm, useUsername, useUsernameOptions } from './generator'
import { defaultPasswordOptions, downloadText, generatePassword, may, rememberGenerated, strengthOf, typeOf, usePassword } from './shared'
import type { Collection, GeneratedKind, ItemType, PasswordOptions } from './shared'

// ---- generator

// ToolsNav moves between the vault's tools, which share one place in the sidebar as Bitwarden's do.
function ToolsNav() {
  const { t } = useI18n()
  const me = useMe()
  useLocation() // render again when the address changes
  const path = workspacePath(location.pathname)
  const tools = [
    { path: '/vault/tools/generator', label: t('Generator') },
    { path: '/vault/tools/import', label: t('Import') },
    { path: '/vault/tools/export', label: t('Export') },
    ...(me.role === 'owner' && me.features.settings ? [{ path: '/vault/tools/settings', label: t('Settings') }] : []),
  ]
  return (
    <nav className="segmented-tabs" aria-label={t('Tools')}>
      {tools.map(x => <Link key={x.path} href={href(x.path)} aria-current={path === x.path ? 'page' : undefined}>{x.label}</Link>)}
    </nav>
  )
}

export function GeneratorPage() {
  const { t } = useI18n()
  const [kind, setKind] = useState<GeneratedKind>('password')
  const [usernameOptions, setUsernameOptions] = useUsernameOptions()
  const username = useUsername(usernameOptions)
  const [o, setO] = useState<PasswordOptions>(defaultPasswordOptions)
  const [words, setWords] = useState(6)
  const [separator, setSeparator] = useState('-')
  const [capitalise, setCapitalise] = useState(false)
  const [number, setNumber] = useState(false)
  const [out, setOut] = useState<{ value: string; bits: number } | null>(() => generatePassword(defaultPasswordOptions))
  const [problem, setProblem] = useState('')

  async function generate(next = { kind, o, words, separator, capitalise, number }) {
    setProblem('')
    if (next.kind === 'username') return
    if (next.kind === 'password') {
      setOut(generatePassword(next.o))
      return
    }
    try {
      const g = await api.post<{ value: string; entropy_bits: number }>('/vault/generate', {
        type: 'passphrase', words: next.words, separator: next.separator, capitalise: next.capitalise, include_number: next.number,
      })
      setOut({ value: g.value, bits: Math.round(g.entropy_bits) })
    } catch (err) {
      setProblem(errorText(err))
    }
  }

  useEffect(() => { void generate() }, [kind, o, words, separator, capitalise, number]) // eslint-disable-line react-hooks/exhaustive-deps

  const shown = kind === 'username' ? username.out : out
  const shownProblem = kind === 'username' ? username.problem : problem
  const strength = shown && kind !== 'username' ? strengthOf(shown.bits) : null
  const kinds: { kind: GeneratedKind; label: string }[] = [{ kind: 'password', label: t('Password') }, { kind: 'passphrase', label: t('Passphrase') }, { kind: 'username', label: t('Username') }]
  return (
    <div className="page-stack vault-narrow">
      <PageHeader title={t('Generator')} subtitle={t('Passwords are made in your browser; passphrases and usernames on the server, which holds the word list. Nothing is kept there.')} />
      <ToolsNav />
      <section className="panel panel-pad vault-generator">
        <div className="vault-type-switch" role="radiogroup" aria-label={t('Kind')}>
          {kinds.map(k => (
            <button key={k.kind} type="button" role="radio" aria-checked={kind === k.kind} className="vault-type-choice" onClick={() => setKind(k.kind)}>
              {k.label}
            </button>
          ))}
        </div>
        <div className="vault-generated vault-generated-big">
          <span className="mono">{shown?.value ?? (kind === 'username' ? t('Fill in the options below.') : t('These options cannot be met.'))}</span>
          <button type="button" className="icon-button" aria-label={t('Generate again')} title={t('Generate again')} onClick={() => (kind === 'username' ? username.again() : void generate())}>
            <Icon name="refresh-cw" size="sm" />
          </button>
          <button type="button" className="icon-button" aria-label={t('Copy')} title={t('Copy')} disabled={!shown}
            onClick={() => { if (shown) { rememberGenerated(shown.value, kind); void copyText(shown.value, t('Copied; the clipboard clears in 30 seconds'), true) } }}>
            <Icon name="copy" size="sm" />
          </button>
        </div>
        {strength && <p className={'vault-strength tone-' + strength.tone}>{t(strength.label)} · {t('{bits} bits', { bits: shown!.bits })}</p>}
        {shownProblem && <p className="operation-error">{shownProblem}</p>}
        {kind === 'username' && <UsernameOptionsForm o={usernameOptions} onChange={setUsernameOptions} />}
        {kind === 'password' && <PasswordOptionsForm o={o} onChange={setO} />}
        {kind === 'passphrase' && (
            <div className="vault-generator-options">
              <label className="vault-length">
                <span>{t('Words')} <strong>{words}</strong></span>
                <input type="range" min={3} max={20} value={words} onChange={e => setWords(Number(e.target.value))} />
              </label>
              <div className="form-row">
                <Field label={t('Separator')} htmlFor="gen-sep">
                  <input id="gen-sep" value={separator} maxLength={3} onChange={e => setSeparator(e.target.value)} />
                </Field>
              </div>
              <label className="checkbox-row"><input type="checkbox" checked={capitalise} onChange={e => setCapitalise(e.target.checked)} /><span>{t('Capitalise each word')}</span></label>
              <label className="checkbox-row"><input type="checkbox" checked={number} onChange={e => setNumber(e.target.checked)} /><span>{t('Add a number')}</span></label>
            </div>
          )}
      </section>
      <GeneratorHistory />
    </div>
  )
}

// ---- import

const formats: { id: string; label: string; accept: string }[] = [
  { id: 'bitwarden_json', label: msg('Bitwarden (JSON)'), accept: '.json' },
  { id: 'bitwarden_csv', label: msg('Bitwarden (CSV)'), accept: '.csv' },
  { id: '1password_csv', label: msg('1Password (CSV)'), accept: '.csv' },
  { id: 'chrome_csv', label: msg('Chrome, Edge and other Chromium browsers (CSV)'), accept: '.csv' },
  { id: 'firefox_csv', label: msg('Firefox (CSV)'), accept: '.csv' },
  { id: 'keepass_xml', label: msg('KeePass 2 (XML)'), accept: '.xml' },
]

type Preview = { total: number; by_type: Record<string, number>; folders: string[]; names: string[]; problems: { record: number; name?: string; message: string }[]; imported?: number }

function useWritableCollections(need: 'edit' | 'manage') {
  const collections = useResource<{ collections: Collection[] }>('/vault/collections')
  return (collections.data?.collections ?? []).filter(c => may(c.permission, need))
}

export function ImportPage() {
  const { t } = useI18n()
  const collections = useWritableCollections('edit')
  const [format, setFormat] = useState('bitwarden_json')
  const [target, setTarget] = useState('')
  const [content, setContent] = useState('')
  const [file, setFile] = useState('')
  const [password, setPassword] = useState('')
  const [preview, setPreview] = useState<Preview | null>(null)
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState('')
  const body = () => ({ format, content, collection_id: target || undefined, password: password || undefined })

  async function read(f: File | undefined) {
    if (!f) return
    setFile(f.name)
    setContent(await f.text())
    setPreview(null)
  }

  async function run(e: FormEvent, commit: boolean) {
    e.preventDefault()
    setBusy(true)
    setProblem('')
    try {
      const out = await api.post<Preview>(commit ? '/vault/import' : '/vault/import/preview', body())
      if (commit) {
        toast(t('{count} items imported', { count: out.imported ?? 0 }))
        setPreview(null)
        setContent('')
        setFile('')
      } else {
        setPreview(out)
      }
    } catch (err) {
      setProblem(err instanceof ApiError && err.code === 'vault.password_wrong' ? t('The export\'s password is not right.') : errorText(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="page-stack vault-narrow">
      <PageHeader title={t('Import')} subtitle={t('Bring items from another password manager. You see what the file holds before anything is added.')} />
      <ToolsNav />
      <form className="panel panel-pad ws-form" onSubmit={e => void run(e, false)}>
        <div className="form-row">
          <Field label={t('From')} htmlFor="imp-format">
            <select id="imp-format" value={format} onChange={e => { setFormat(e.target.value); setPreview(null) }}>
              {formats.map(f => <option key={f.id} value={f.id}>{t(f.label)}</option>)}
            </select>
          </Field>
          <Field label={t('Into')} htmlFor="imp-target">
            <select id="imp-target" value={target} onChange={e => { setTarget(e.target.value); setPreview(null) }}>
              <option value="">{t('My vault')}</option>
              {collections.map(c => <option key={c.id} value={c.id}>{c.name}</option>)}
            </select>
          </Field>
        </div>
        <Field label={t('File')} htmlFor="imp-file" help={file || t('Or paste the file\'s text below.')}>
          <input id="imp-file" type="file" accept={formats.find(f => f.id === format)?.accept} onChange={e => void read(e.target.files?.[0])} />
        </Field>
        <Field label={t('Text')} htmlFor="imp-text">
          <textarea id="imp-text" rows={5} className="mono" value={content} spellCheck={false} onChange={e => { setContent(e.target.value); setPreview(null) }} />
        </Field>
        {format === 'bitwarden_json' && (
          <Field label={t('Export password')} htmlFor="imp-password" help={t('Only for a password-protected Bitwarden export.')}>
            <input id="imp-password" type="password" autoComplete="off" value={password} onChange={e => setPassword(e.target.value)} />
          </Field>
        )}
        {problem && <p className="operation-error" role="alert">{problem}</p>}
        <div className="form-actions">
          <button type="submit" className="button" disabled={busy || content.trim() === ''}>{t('Preview')}</button>
          {preview && (
            <button type="button" className="button primary" disabled={busy || preview.total === 0} onClick={e => void run(e as unknown as FormEvent, true)}>
              {t('Import {count} items', { count: preview.total })}
            </button>
          )}
        </div>
      </form>
      {preview && (
        <section className="panel panel-pad">
          <h2>{t('What the file holds')}</h2>
          <div className="stat-row">
            {Object.entries(preview.by_type).map(([type, n]) => <StatCard key={type} label={t(typeOf(type as ItemType).label)} value={String(n)} />)}
            <StatCard label={t('Cannot be imported')} value={String(preview.problems.length)} tone={preview.problems.length ? 'warning' : 'neutral'} />
          </div>
          {preview.folders.length > 0 && <p>{t('Folders: {names}', { names: preview.folders.join(', ') })}</p>}
          {preview.names.length > 0 && <p className="muted-text">{preview.names.join(' · ')}{preview.total > preview.names.length ? ' …' : ''}</p>}
          {preview.problems.length > 0 && (
            <ul className="vault-problems">
              {preview.problems.map((p, i) => <li key={i}><strong>{t('Record {n}', { n: p.record })}</strong> {p.name} — {p.message}</li>)}
            </ul>
          )}
        </section>
      )}
    </div>
  )
}

// ---- export

export function ExportPage() {
  const { t } = useI18n()
  const collections = useWritableCollections('manage')
  const [scope, setScope] = useState('')
  const [format, setFormat] = useState<'encrypted_json' | 'json' | 'csv'>('encrypted_json')
  const [password, setPassword] = useState('')
  const [exportPassword, setExportPassword] = useState('')
  const [again, setAgain] = useState('')
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState('')

  async function run(e: FormEvent) {
    e.preventDefault()
    if (format === 'encrypted_json' && exportPassword !== again) {
      setProblem(t('The two export passwords differ.'))
      return
    }
    setBusy(true)
    setProblem('')
    try {
      const out = await api.post<{ filename: string; content: string; items: number; attachments_left_out?: number; items_left_out?: number }>('/vault/export', {
        format, collection_id: scope || undefined, password, export_password: format === 'encrypted_json' ? exportPassword : undefined,
      })
      downloadText(out.filename, out.content, format === 'csv' ? 'text/csv' : 'application/json')
      toast(t('{count} items exported', { count: out.items }))
      if (out.items_left_out) toast(t('{count} cards, identities and SSH keys are not in the CSV file: export JSON for them', { count: out.items_left_out }), 'info')
      if (out.attachments_left_out) toast(t('{count} attachments are not in the file: download them from their items', { count: out.attachments_left_out }), 'info')
      setPassword('')
    } catch (err) {
      setProblem(err instanceof ApiError && err.code === 'vault.password_wrong' ? t('The password is not right.') : errorText(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="page-stack vault-narrow">
      <PageHeader title={t('Export')} subtitle={t('Download your vault, or a collection you manage, in Bitwarden\'s JSON or CSV. Exports are recorded.')} />
      <ToolsNav />
      <form className="panel panel-pad ws-form" onSubmit={run}>
        <div className="form-row">
          <Field label={t('What')} htmlFor="exp-scope">
            <select id="exp-scope" value={scope} onChange={e => setScope(e.target.value)}>
              <option value="">{t('My vault')}</option>
              {collections.map(c => <option key={c.id} value={c.id}>{c.name}</option>)}
            </select>
          </Field>
          <Field label={t('Format')} htmlFor="exp-format">
            <select id="exp-format" value={format} onChange={e => setFormat(e.target.value as 'encrypted_json' | 'json' | 'csv')}>
              <option value="encrypted_json">{t('Password-protected JSON (Bitwarden)')}</option>
              <option value="json">{t('Plain JSON (Bitwarden)')}</option>
              <option value="csv">{t('CSV (Bitwarden)')}</option>
            </select>
          </Field>
        </div>
        <p className="muted-text">{t('Attachments are not exported, as in Bitwarden: download them from each item.')}</p>
        {format === 'csv' && <p className="muted-text">{t('A CSV file holds logins and secure notes only, as Bitwarden\'s does; API credentials go in as logins. Export JSON to keep cards, identities and SSH keys.')}</p>}
        {format !== 'encrypted_json' && <p className="callout callout-warning">{t('A plain export holds every secret readable. Keep it somewhere safe and delete it when done.')}</p>}
        {format === 'encrypted_json' && (
          <div className="form-row">
            <Field label={t('Export password')} htmlFor="exp-pw" help={t('At least 8 characters; needed to import the file.')}>
              <input id="exp-pw" type="password" autoComplete="new-password" value={exportPassword} onChange={e => setExportPassword(e.target.value)} />
            </Field>
            <Field label={t('Export password again')} htmlFor="exp-pw2">
              <input id="exp-pw2" type="password" autoComplete="new-password" value={again} onChange={e => setAgain(e.target.value)} />
            </Field>
          </div>
        )}
        <Field label={t('Your password')} htmlFor="exp-account" help={t('An export always asks for it.')}>
          <input id="exp-account" type="password" autoComplete="current-password" value={password} onChange={e => setPassword(e.target.value)} />
        </Field>
        {problem && <p className="operation-error" role="alert">{problem}</p>}
        <div className="form-actions">
          <button type="submit" className="button primary" disabled={busy || !password || (format === 'encrypted_json' && exportPassword.length < 8)}>
            <Icon name="download" size="xs" /><span>{t('Export')}</span>
          </button>
        </div>
      </form>
    </div>
  )
}

// ---- reports

type ReportItem = { id: string; name: string; type: string; score?: number; uris?: string[]; changed_at?: string; days?: number; count?: number }
type Report = {
  checked: number; weak: ReportItem[]; reused: { count: number; items: ReportItem[] }[]; unsecured: ReportItem[]; old: ReportItem[]
  old_days: number; exposed_enabled: boolean; exposed?: ReportItem[]
}

export function ReportsPage() {
  const { t, format } = useI18n()
  const me = useMe()
  const [oldDays, setOldDays] = useState(365)
  const [exposed, setExposed] = useState(false)
  const report = useResource<Report>('/vault/reports', { query: { old_days: oldDays, exposed: exposed || undefined } })
  const r = report.data
  const link = (i: ReportItem, extra?: ReactNode) => (
    <li key={i.id + String(extra)}>
      <a href={href('/vault/items/' + encodeURIComponent(i.id))}>{i.name}</a>
      {extra && <small className="muted-text">{extra}</small>}
    </li>
  )
  const section = (title: string, help: string, count: number, children: ReactNode) => (
    <section className="panel panel-pad vault-report">
      <h2>{title} <span className="muted-text">{count}</span></h2>
      <p className="muted-text">{help}</p>
      {count === 0 ? <p className="vault-ok"><Icon name="check-circle" size="xs" /> {t('Nothing to do.')}</p> : <ul>{children}</ul>}
    </section>
  )
  return (
    <div className="page-stack">
      <PageHeader title={t('Reports')} subtitle={t('The health of the passwords you may see. Beacon compares and scores them without showing them.')} />
      {report.error && <p className="operation-error">{errorText(report.error)}</p>}
      {r && (
        <>
          <div className="stat-row">
            <StatCard label={t('Checked')} value={String(r.checked)} />
            <StatCard label={t('Weak')} value={String(r.weak.length)} tone={r.weak.length ? 'danger' : 'success'} />
            <StatCard label={t('Reused')} value={String(r.reused.reduce((n, g) => n + g.count, 0))} tone={r.reused.length ? 'warning' : 'success'} />
            <StatCard label={t('Unsecured websites')} value={String(r.unsecured.length)} tone={r.unsecured.length ? 'warning' : 'success'} />
            <StatCard label={t('Old')} value={String(r.old.length)} tone={r.old.length ? 'warning' : 'success'} />
            {r.exposed && <StatCard label={t('Exposed')} value={String(r.exposed.length)} tone={r.exposed.length ? 'danger' : 'success'} />}
          </div>
          {section(t('Weak passwords'), t('Easy to guess with a dictionary and the common patterns.'), r.weak.length,
            r.weak.map(i => link(i, t('{score} of 4', { score: i.score ?? 0 }))))}
          {section(t('Reused passwords'), t('One password in several places: one leak opens them all.'), r.reused.length,
            r.reused.map((g, n) => <li key={n}>{t('{count} items share a password:', { count: g.count })} <ul>{g.items.map(i => link(i))}</ul></li>))}
          {section(t('Unsecured websites'), t('Logins for addresses that are http://, where the password crosses the network readable.'), r.unsecured.length,
            r.unsecured.map(i => link(i, (i.uris ?? []).join(', '))))}
          <section className="panel panel-pad vault-report">
            <h2>{t('Old passwords')} <span className="muted-text">{r.old.length}</span></h2>
            <label className="muted-text">
              {t('Not changed for')}{' '}
              <select value={oldDays} onChange={e => setOldDays(Number(e.target.value))} aria-label={t('Not changed for')}>
                {[90, 180, 365, 730].map(d => <option key={d} value={d}>{t('{count} days', { count: d })}</option>)}
              </select>
            </label>
            {r.old.length === 0 ? <p className="vault-ok"><Icon name="check-circle" size="xs" /> {t('Nothing to do.')}</p>
              : <ul>{r.old.map(i => link(i, t('changed {when}', { when: format.date(i.changed_at) })))}</ul>}
          </section>
          <section className="panel panel-pad vault-report">
            <h2>{t('Exposed passwords')} {r.exposed && <span className="muted-text">{r.exposed.length}</span>}</h2>
            <p className="muted-text">{t('Passwords found in known breaches, asked of the Have I Been Pwned range API with only the first five characters of each password\'s SHA-1.')}</p>
            {!r.exposed_enabled && <p>{t('The check is switched off, so Beacon asks nothing outside. An owner can switch it on below.')}</p>}
            {r.exposed_enabled && !r.exposed && <button type="button" className="button" onClick={() => setExposed(true)}>{t('Check now')}</button>}
            {r.exposed && (r.exposed.length === 0 ? <p className="vault-ok"><Icon name="check-circle" size="xs" /> {t('None found.')}</p>
              : <ul>{r.exposed.map(i => link(i, t('seen {count} times', { count: i.count ?? 0 })))}</ul>)}
          </section>
        </>
      )}
      {!r && !report.error && <EmptyState icon="shield-check" title={t('Reading the vault…')} />}
      {me.role === 'owner' && me.features.settings && (
        <p className="muted-text"><Link href={href('/vault/tools/settings')}>{t('Vault settings')}</Link>: {t('the breach check and the hosts API credentials may be sent to.')}</p>
      )}
    </div>
  )
}

type Credentials = { allowed_hosts: string[]; exposed_password_check?: boolean; attachment_max_mib?: number; attachment_vault_max_mib?: number; send_file_max_mib?: number }
type Settings = { version: number; settings: { credentials: Credentials } }

// VaultSettings is the vault's part of the system settings, for an owner: whether the reports may ask
// Have I Been Pwned, and which hosts API credentials may be sent to.
// SettingsPage is the vault's own settings, for owners: the breach check and where API credentials go.
export function SettingsPage() {
  const { t } = useI18n()
  return (
    <div className="page-stack">
      <PageHeader title={t('Vault settings')} subtitle={t('For owners: whether Beacon checks passwords against known breaches, the hosts API credentials may be sent to, and how much attachments and file Sends may hold.')} />
      <ToolsNav />
      <VaultSettings onChange={() => undefined} />
    </div>
  )
}

function VaultSettings({ onChange }: { onChange: () => void }) {
  const { t } = useI18n()
  const me = useMe()
  const settings = useResource<Settings>(me.role === 'owner' && me.features.settings ? '/settings/vault' : null)
  const [hosts, setHosts] = useState<string | null>(null)
  const [limits, setLimits] = useState<{ file: string; vault: string; send: string } | null>(null)
  const [busy, setBusy] = useState(false)
  const [unlock, passwordDialog] = usePassword()
  if (!settings.data) return null
  const s = settings.data
  const current = s.settings.credentials
  const shownLimits = limits ?? {
    file: current.attachment_max_mib ? String(current.attachment_max_mib) : '',
    vault: current.attachment_vault_max_mib ? String(current.attachment_vault_max_mib) : '',
    send: current.send_file_max_mib ? String(current.send_file_max_mib) : '',
  }

  async function save(next: Partial<Credentials>, e?: FormEvent) {
    e?.preventDefault()
    setBusy(true)
    try {
      await unlock(() => api.patch('/settings/vault', { if_version: s.version, settings: { credentials: next } }))
      toast(t('Vault settings saved'))
      setHosts(null)
      setLimits(null)
      await settings.reload()
      onChange()
    } catch (err) {
      toast(errorText(err), 'danger')
    } finally {
      setBusy(false)
    }
  }

  return (
    <section className="panel panel-pad vault-report">
      <h2>{t('Vault settings')}</h2>
      <label className="checkbox-row">
        <input type="checkbox" checked={!!current.exposed_password_check} disabled={busy}
          onChange={e => void save({ exposed_password_check: e.target.checked })} />
        <span>{t('Check passwords against known breaches (Have I Been Pwned)')}</span>
      </label>
      <form className="ws-form" onSubmit={e => void save({ allowed_hosts: (hosts ?? '').split('\n').map(h => h.trim()).filter(Boolean) }, e)}>
        <Field label={t('Hosts API credentials may be sent to')} htmlFor="vault-hosts" help={t('One per line, with the port if the endpoint names one. Empty: any public host.')}>
          <textarea id="vault-hosts" rows={3} className="mono" value={hosts ?? current.allowed_hosts.join('\n')} placeholder="api.example.com" onChange={e => setHosts(e.target.value)} />
        </Field>
        <div className="form-actions">
          <button type="submit" className="button" disabled={busy || hosts === null}>{t('Save')}</button>
        </div>
      </form>
      <form className="ws-form" onSubmit={e => void save({ attachment_max_mib: Number(limits?.file || 0), attachment_vault_max_mib: Number(limits?.vault || 0), send_file_max_mib: Number(limits?.send || 0) }, e)}>
        <div className="form-row">
          <Field label={t('Largest attachment (MiB)')} htmlFor="vault-attachment-max" help={t('1 to 4096; empty: 100.')}>
            <input id="vault-attachment-max" type="number" min={1} max={4096} placeholder="100"
              value={shownLimits.file} onChange={e => setLimits({ ...shownLimits, file: e.target.value })} />
          </Field>
          <Field label={t('Largest file Send (MiB)')} htmlFor="vault-send-max" help={t('1 to 4096; empty: 100.')}>
            <input id="vault-send-max" type="number" min={1} max={4096} placeholder="100"
              value={shownLimits.send} onChange={e => setLimits({ ...shownLimits, send: e.target.value })} />
          </Field>
          <Field label={t('Attachments per vault (MiB)')} htmlFor="vault-attachment-room" help={t('Each person\'s own vault with their file Sends, and the shared collections together. Empty: no limit.')}>
            <input id="vault-attachment-room" type="number" min={0} max={1048576}
              value={shownLimits.vault} onChange={e => setLimits({ ...shownLimits, vault: e.target.value })} />
          </Field>
        </div>
        <div className="form-actions">
          <button type="submit" className="button" disabled={busy || limits === null}>{t('Save')}</button>
        </div>
      </form>
      {passwordDialog}
    </section>
  )
}
