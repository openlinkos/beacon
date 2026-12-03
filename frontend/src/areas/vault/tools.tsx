// The vault's tools: the generator, import (preview, then commit), export, the person's domain rules,
// and the health reports with the vault's settings (the exposed-password check, the hosts API
// credentials may go to).
import { useEffect, useState } from 'react'
import type { FormEvent, ReactNode } from 'react'
import { Icon } from '../../icons'
import { api, ApiError, errorText, useResource } from '../../lib/api'
import { msg, useI18n } from '../../lib/i18n'
import { href, Link, useLocation, workspacePath } from '../../lib/router'
import { useMe } from '../../lib/session'
import { DataTable, EmptyState, Field, PageHeader, StatCard, Tag, copyText, toast } from '../../ui'
import type { Column } from '../../ui'
import { PasswordOptionsForm } from './editor'
import { ForwarderSettings, GeneratorHistory, UsernameOptionsForm, useUsername, useUsernameOptions } from './generator'
import { lockedBy } from './lock'
import { applyPolicy, useManagesVault, canEdit, canManage, defaultPasswordOptions, downloadText, generatePassword, itemTypes, policyWords, rememberGenerated, strengthOf, typeOf, usePassword, useVaultPolicies } from './shared'
import type { Collection, GeneratedKind, ItemType, PasswordOptions, Permission, VaultPolicies, VaultPreferences } from './shared'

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
    { path: '/vault/tools/domains', label: t('Domain rules') },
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
  const [website, setWebsite] = useState('')
  const username = useUsername(usernameOptions, website)
  const [o, setO] = useState<PasswordOptions>(defaultPasswordOptions)
  const [words, setWords] = useState(6)
  const [separator, setSeparator] = useState('-')
  const [capitalise, setCapitalise] = useState(false)
  const [number, setNumber] = useState(false)
  const [out, setOut] = useState<{ value: string; bits: number } | null>(() => generatePassword(defaultPasswordOptions))
  const [problem, setProblem] = useState('')
  const policy = useVaultPolicies().generator
  useEffect(() => { if (policy && kind === 'password') setOut(generatePassword(applyPolicy(o, policy))) }, [policy]) // eslint-disable-line react-hooks/exhaustive-deps

  async function generate(next = { kind, o, words, separator, capitalise, number }) {
    setProblem('')
    if (next.kind === 'username') return
    if (next.kind === 'password') {
      setOut(generatePassword(applyPolicy(next.o, policy)))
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

  const forwarding = kind === 'username' && usernameOptions.kind === 'forwarded'
  const preferences = useResource<VaultPreferences>(forwarding ? '/vault/preferences' : null)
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
          <span className="mono">{shown?.value ?? (forwarding ? t('Create an alias: each one is made at your service.') : kind === 'username' ? t('Fill in the options below.') : t('These options cannot be met.'))}</span>
          <button type="button" className="icon-button" aria-label={t('Generate again')} title={t('Generate again')} disabled={username.busy}
            onClick={() => (kind === 'username' ? username.again() : void generate())}>
            <Icon name="refresh-cw" size="sm" />
          </button>
          <button type="button" className="icon-button" aria-label={t('Copy')} title={t('Copy')} disabled={!shown}
            onClick={() => { if (shown) { rememberGenerated(shown.value, kind); void copyText(shown.value, t('Copied; the clipboard clears in 30 seconds'), true) } }}>
            <Icon name="copy" size="sm" />
          </button>
        </div>
        {strength && <p className={'vault-strength tone-' + strength.tone}>{t(strength.label)} · {t('{bits} bits', { bits: shown!.bits })}</p>}
        {shownProblem && <p className="operation-error">{shownProblem}</p>}
        {kind === 'username' && (
          <UsernameOptionsForm o={usernameOptions} onChange={setUsernameOptions} forwarders={forwarding ? preferences.data?.forwarders ?? [] : undefined}
            website={website} onWebsite={setWebsite} onCreate={username.again} creating={username.busy} />
        )}
        {kind === 'password' && <PasswordOptionsForm o={o} onChange={setO} />}
        {kind === 'password' && policy && <small className="muted-text">{policyWords(t, policy)}</small>}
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
      {forwarding && <ForwarderSettings preferences={preferences} />}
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
  { id: 'keepassxc_csv', label: msg('KeePassXC (CSV)'), accept: '.csv' },
  { id: 'lastpass_csv', label: msg('LastPass (CSV)'), accept: '.csv' },
  { id: 'apple_csv', label: msg('Apple Passwords and Safari (CSV)'), accept: '.csv' },
  { id: 'dashlane_csv', label: msg('Dashlane (credentials.csv)'), accept: '.csv' },
  { id: 'protonpass_csv', label: msg('Proton Pass (CSV)'), accept: '.csv' },
  { id: 'nordpass_csv', label: msg('NordPass (CSV)'), accept: '.csv' },
  { id: 'keeper_csv', label: msg('Keeper (CSV)'), accept: '.csv' },
  { id: 'enpass_json', label: msg('Enpass (JSON)'), accept: '.json' },
  { id: 'roboform_csv', label: msg('RoboForm (CSV)'), accept: '.csv' },
  { id: 'zohovault_csv', label: msg('Zoho Vault (CSV)'), accept: '.csv' },
]

type Preview = { total: number; by_type: Record<string, number>; folders: string[]; names: string[]; problems: { record: number; name?: string; message: string }[]; imported?: number }

// useCollectionsWhere are the person's collections whose permission passes allowed.
function useCollectionsWhere(allowed: (p: Permission) => boolean) {
  const collections = useResource<{ collections: Collection[] }>('/vault/collections')
  return (collections.data?.collections ?? []).filter(c => allowed(c.permission))
}

export function ImportPage() {
  const { t } = useI18n()
  const collections = useCollectionsWhere(canEdit)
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

// organisation is the Export page's scope for every collection at once: an owner's.
const organisation = '*organisation'

export function ExportPage() {
  const { t } = useI18n()
  const manages = useManagesVault()
  const collections = useCollectionsWhere(canManage)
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
        format, password, export_password: format === 'encrypted_json' ? exportPassword : undefined,
        ...(scope === organisation ? { organization: true } : { collection_id: scope || undefined }),
      })
      downloadText(out.filename, out.content, format === 'csv' ? 'text/csv' : 'application/json')
      toast(t('{count} items exported', { count: out.items }))
      if (out.items_left_out) toast(t('{count} cards, identities and SSH keys are not in the CSV file: export JSON for them', { count: out.items_left_out }), 'info')
      if (out.attachments_left_out) toast(t('{count} attachments are not in the file: download them from their items', { count: out.attachments_left_out }), 'info')
      setPassword('')
    } catch (err) {
      if (lockedBy(err)) return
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
              {manages && <option value={organisation}>{t('Every collection (the organisation)')}</option>}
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
        {scope === organisation && <p className="muted-text">{t('Every shared item, with the collections it is in, as Bitwarden\'s organisation export. Personal vaults are not in it. The alert chat is told.')}</p>}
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

// ---- domain rules: which domains count as one site, as Bitwarden's equivalent domains

type GlobalDomains = VaultPreferences['global_equivalent_domains'][number]

// DomainRulesPage is the person's custom groups of equivalent domains, and the global groups Beacon
// knows with a way to exclude each (PATCH /vault/preferences). The vault cleans the domains up (lower
// case, each its base domain), so the page shows what it answers.
export function DomainRulesPage() {
  const { t } = useI18n()
  const preferences = useResource<VaultPreferences>('/vault/preferences')
  const [groups, setGroups] = useState<string[] | null>(null) // the custom groups as typed; null: as saved
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState('')
  const p = preferences.data
  const shown = groups ?? (p?.equivalent_domains ?? []).map(g => g.join(', '))
  const excluded = new Set(p?.excluded_global_equivalent_domains ?? [])

  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setProblem('')
    try {
      const equivalent = shown.map(text => text.split(/[\s,]+/).filter(Boolean)).filter(g => g.length > 0)
      preferences.setData(await api.patch<VaultPreferences>('/vault/preferences', { equivalent_domains: equivalent }))
      setGroups(null)
      toast(t('Domain rules saved'))
    } catch (err) {
      setProblem(errorText(err))
    } finally {
      setBusy(false)
    }
  }

  async function exclude(g: GlobalDomains, out: boolean) {
    if (!p) return
    setBusy(true)
    try {
      const list = (p.excluded_global_equivalent_domains ?? []).filter(id => id !== g.id)
      preferences.setData(await api.patch<VaultPreferences>('/vault/preferences', { excluded_global_equivalent_domains: out ? [...list, g.id] : list }))
    } catch (err) {
      toast(errorText(err), 'danger')
    } finally {
      setBusy(false)
    }
  }

  const isExcluded = (g: GlobalDomains) => excluded.has(g.id) || !!g.excluded
  const columns: Column<GlobalDomains>[] = [
    {
      key: 'domains', header: t('Domains'), primary: true, sortable: false, value: g => g.domains.join(', '),
      render: g => <span className={isExcluded(g) ? 'vault-domains muted-text' : 'vault-domains'}>{g.domains.join(', ')}</span>,
    },
    {
      key: 'actions', header: '', sortable: false, searchable: false, align: 'end', width: '200px', render: g => (
        <span className="vault-domain-actions">
          {isExcluded(g) && <Tag name={t('Excluded')} />}
          <button type="button" className="button btn-sm" disabled={busy} onClick={() => void exclude(g, !isExcluded(g))}>
            {isExcluded(g) ? t('Include') : t('Exclude')}
          </button>
        </span>
      ),
    },
  ]

  return (
    <div className="page-stack vault-narrow">
      <PageHeader title={t('Domain rules')}
        subtitle={t('A login whose website uses the default match, the base domain, also matches the other domains of its group; the other match types never do. The browser extension follows the same rules.')} />
      <ToolsNav />
      {preferences.error && <p className="operation-error">{errorText(preferences.error)}</p>}
      <form className="panel panel-pad ws-form" onSubmit={e => void save(e)}>
        <h2>{t('Custom equivalent domains')}</h2>
        <p className="muted-text">{t('Each group lists domains that are one site, separated by commas: 2 to 50 domains in a group, and at most 100 groups.')}</p>
        {p && shown.length === 0 && <p className="muted-text">{t('No groups of your own yet.')}</p>}
        {shown.length > 0 && (
          <div className="vault-domain-groups">
            {shown.map((text, i) => (
              <div key={i} className="vault-domain-group">
                <input value={text} placeholder="example.com, example.net" aria-label={t('Equivalent domains')} autoComplete="off" spellCheck={false}
                  onChange={e => setGroups(shown.map((x, j) => (j === i ? e.target.value : x)))} />
                <button type="button" className="icon-button" aria-label={t('Remove')} title={t('Remove')} onClick={() => setGroups(shown.filter((_, j) => j !== i))}>
                  <Icon name="x" size="xs" />
                </button>
              </div>
            ))}
          </div>
        )}
        {problem && <p className="operation-error" role="alert">{problem}</p>}
        <div className="form-actions">
          <button type="button" className="button" disabled={!p || shown.length >= 100} onClick={() => setGroups([...shown, ''])}>
            <Icon name="plus" size="xs" /><span>{t('Add a group of domains')}</span>
          </button>
          <button type="submit" className="button primary" disabled={busy || groups === null}>{t('Save')}</button>
        </div>
      </form>
      <section className="panel panel-pad vault-report">
        <h2>{t('Global equivalent domains')}</h2>
        <p className="muted-text">{t('Groups Beacon knows, such as the sites of one company. Exclude a group to keep its domains apart.')}</p>
        <DataTable label={t('Global equivalent domains')} rows={p?.global_equivalent_domains} loading={preferences.loading} columns={columns}
          rowKey={g => g.id} searchPlaceholder={t('Search domains')} />
      </section>
    </div>
  )
}

// ---- reports

type ReportItem = { id: string; name: string; type: string; score?: number; uris?: string[]; changed_at?: string; days?: number; count?: number; domain?: string; documentation?: string }
type Report = {
  checked: number; weak: ReportItem[]; reused: { count: number; items: ReportItem[] }[]; unsecured: ReportItem[]; old: ReportItem[]
  old_days: number; exposed_enabled: boolean; exposed?: ReportItem[]
  two_factor_enabled: boolean; inactive_two_factor?: ReportItem[]; two_factor_unavailable?: boolean
}

// BreachReport is what Have I Been Pwned knows of an account's breaches (POST /vault/reports/breaches).
type BreachReport = { account: string; breaches: { name: string; title: string; domain?: string; breach_date: string; pwn_count: number; data_classes: string[]; verified: boolean; items: ReportItem[] }[] }

// Breaches checks an account (an email address or a username) against Have I Been Pwned, as Bitwarden's
// data breach report does, when an owner saved a key.
function Breaches({ enabled }: { enabled: boolean }) {
  const { t, format } = useI18n()
  const [account, setAccount] = useState('')
  const [busy, setBusy] = useState(false)
  const [result, setResult] = useState<BreachReport | null>(null)
  async function check(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    try {
      setResult(await api.post<BreachReport>('/vault/reports/breaches', { account: account.trim() }))
    } catch (err) {
      toast(errorText(err), 'danger')
    } finally {
      setBusy(false)
    }
  }
  return (
    <section className="panel panel-pad vault-report">
      <h2>{t('Data breach report')} {result && <span className="muted-text">{result.breaches.length}</span>}</h2>
      <p className="muted-text">{t('The breaches an email address or a username was in, as Have I Been Pwned knows them, with your logins under it whose password is older than the breach. Only the account leaves Beacon.')}</p>
      {!enabled ? <p className="vault-report-off">{t('An owner needs to save a Have I Been Pwned API key in the vault settings first.')}</p> : (
        <form className="ws-form inline-form" onSubmit={e => void check(e)}>
          <input type="text" value={account} placeholder="name@example.com" aria-label={t('Email address or username')} onChange={e => setAccount(e.target.value)} />
          <button type="submit" className="button" disabled={busy || !account.trim()}>{t('Check')}</button>
        </form>
      )}
      {result && (result.breaches.length === 0
        ? <p className="vault-ok"><Icon name="check-circle" size="xs" /> {t('{account} is in no known breach.', { account: result.account })}</p>
        : <ul>{result.breaches.map(b => (
          <li key={b.name}>
            <strong>{b.title}</strong>{b.domain && <small className="muted-text"> {b.domain}</small>}
            <small className="muted-text"> · {format.date(b.breach_date)} · {t('{count} accounts', { count: b.pwn_count })}{b.verified ? '' : ' · ' + t('unverified')}</small>
            {b.data_classes.length > 0 && <div className="muted-text">{b.data_classes.join(', ')}</div>}
            {b.items.length > 0 && <div>{t('Change the password of:')} {b.items.map((i, n) => <span key={i.id}>{n > 0 && ', '}<a href={href('/vault/items/' + encodeURIComponent(i.id))}>{i.name}</a></span>)}</div>}
          </li>
        ))}</ul>)}
    </section>
  )
}

export function ReportsPage() {
  const { t, format } = useI18n()
  const me = useMe()
  const status = useResource<{ breach_check?: boolean }>('/vault')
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
            {r.inactive_two_factor && <StatCard label={t('Two-step login off')} value={String(r.inactive_two_factor.length)} tone={r.inactive_two_factor.length ? 'warning' : 'success'} />}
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
            <h2>{t('Inactive two-step login')} {r.inactive_two_factor && <span className="muted-text">{r.inactive_two_factor.length}</span>}</h2>
            <p className="muted-text">{t('Logins for sites that offer two-step login with an authenticator app, as 2fa.directory lists them, where the item keeps no TOTP secret. Turn it on at the site and keep the secret in the item.')}</p>
            {!r.two_factor_enabled && <p className="vault-report-off">{t('The check is switched off, so Beacon reads nothing outside. An owner can switch it on below.')}</p>}
            {r.two_factor_unavailable && <p className="operation-error">{t('2fa.directory could not be read just now. Try again later.')}</p>}
            {r.inactive_two_factor && (r.inactive_two_factor.length === 0 ? <p className="vault-ok"><Icon name="check-circle" size="xs" /> {t('Nothing to do.')}</p>
              : <ul>{r.inactive_two_factor.map(i => link(i, <>{i.domain}{i.documentation && <> · <a href={i.documentation} target="_blank" rel="noopener noreferrer">{t('How to turn it on')}</a></>}</>))}</ul>)}
          </section>
          <Breaches enabled={!!status.data?.breach_check} />
          <section className="panel panel-pad vault-report">
            <h2>{t('Exposed passwords')} {r.exposed && <span className="muted-text">{r.exposed.length}</span>}</h2>
            <p className="muted-text">{t('Passwords found in known breaches, asked of the Have I Been Pwned range API with only the first five characters of each password\'s SHA-1.')}</p>
            {!r.exposed_enabled && <p className="vault-report-off">{t('The check is switched off, so Beacon asks nothing outside. An owner can switch it on below.')}</p>}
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

type Credentials = { allowed_hosts: string[]; exposed_password_check?: boolean; two_factor_directory_check?: boolean; policies?: VaultPolicies; admins?: string[]; attachment_max_mib?: number; attachment_vault_max_mib?: number; send_file_max_mib?: number }
type Settings = { version: number; settings: { credentials: Credentials }; configured_secrets?: Record<string, boolean> }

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
  const [hibpKey, setHibpKey] = useState('')
  const [admins, setAdmins] = useState<string | null>(null)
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

  async function save(next: Partial<Credentials>, e?: FormEvent, secrets?: Record<string, string>) {
    e?.preventDefault()
    setBusy(true)
    try {
      await unlock(() => api.patch('/settings/vault', { if_version: s.version, settings: { credentials: next }, secrets }))
      setHibpKey('')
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
      <label className="checkbox-row">
        <input type="checkbox" checked={!!current.two_factor_directory_check} disabled={busy}
          onChange={e => void save({ two_factor_directory_check: e.target.checked })} />
        <span>{t('Find logins without two-step login for sites that offer it (2fa.directory)')}</span>
      </label>
      <form className="ws-form" onSubmit={e => void save({}, e, { hibp_api_key: hibpKey.trim() })}>
        <Field label={t('Have I Been Pwned API key')} htmlFor="vault-hibp"
          help={s.configured_secrets?.hibp ? t('Set. The breach report asks Have I Been Pwned about the accounts people check. Enter a new key to replace it.') : t('For the breach report, which asks Have I Been Pwned which breaches an account was in. Without a key the report is off.')}>
          <input id="vault-hibp" type="password" autoComplete="off" value={hibpKey} onChange={e => setHibpKey(e.target.value)} />
        </Field>
        <div className="form-actions">
          <button type="submit" className="button" disabled={busy || !hibpKey.trim()}>{t('Save')}</button>
          {s.configured_secrets?.hibp && <button type="button" className="button" disabled={busy} onClick={() => void save({}, undefined, { hibp_api_key: '' })}>{t('Remove')}</button>}
        </div>
      </form>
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
      <form className="ws-form" onSubmit={e => void save({ admins: (admins ?? '').split('\n').map(a => a.trim()).filter(Boolean) }, e).then(() => setAdmins(null))}>
        <Field label={t('Vault admins')} htmlFor="vault-admins"
          help={t('Besides the owners, as Bitwarden\'s Admin role: they manage every collection and export the organisation. One per line: a username, or group:NAME for a group. These settings stay the owners\'.')}>
          <textarea id="vault-admins" rows={3} className="mono" spellCheck={false} placeholder={'alice\ngroup:security'}
            value={admins ?? (current.admins ?? []).join('\n')} onChange={e => setAdmins(e.target.value)} />
        </Field>
        <div className="form-actions">
          <button type="submit" className="button" disabled={busy || admins === null}>{t('Save')}</button>
        </div>
      </form>
      <PoliciesForm current={current.policies ?? {}} busy={busy} onSave={(policies, e) => void save({ policies }, e)} />
      {passwordDialog}
    </section>
  )
}

const lockLimits: [string, string][] = [['', msg('No limit')], ['1m', msg('1 minute')], ['5m', msg('5 minutes')], ['15m', msg('15 minutes')],
  ['30m', msg('30 minutes')], ['1h', msg('1 hour')], ['4h', msg('4 hours')]]
const matchDefaults: [string, string][] = [['', msg('Base domain')], ['host', msg('Host')], ['starts_with', msg('Starts with')], ['exact', msg('Exact')], ['never', msg('Never')]]

// PoliciesForm is the owners' policies for everyone's vault, as Bitwarden's organisation policies.
function PoliciesForm({ current, busy, onSave }: { current: VaultPolicies; busy: boolean; onSave: (p: VaultPolicies, e: FormEvent) => void }) {
  const { t } = useI18n()
  const [p, setP] = useState<VaultPolicies>(current)
  useEffect(() => setP(current), [JSON.stringify(current)]) // eslint-disable-line react-hooks/exhaustive-deps
  const g = p.generator ?? {}
  const gen = (next: Partial<NonNullable<VaultPolicies['generator']>>) => {
    const merged = { ...g, ...next }
    const empty = !merged.min_length && !merged.uppercase && !merged.lowercase && !merged.digits && !merged.symbols && !merged.min_digits && !merged.min_symbols
    setP({ ...p, generator: empty ? undefined : merged })
  }
  const num = (v: string) => (v.trim() === '' ? undefined : Math.max(0, Number(v)))
  return (
    <form className="ws-form vault-policies" onSubmit={e => onSave(p, e)}>
      <h3>{t('Policies')}</h3>
      <p className="muted-text">{t('Rules for everyone\'s vault, as Bitwarden\'s organisation policies. Beacon holds to them on the server.')}</p>
      <label className="checkbox-row">
        <input type="checkbox" checked={!!p.no_personal_vault} onChange={e => setP({ ...p, no_personal_vault: e.target.checked || undefined })} />
        <span>{t('Keep new items in collections (no personal vault)')}</span>
      </label>
      <label className="checkbox-row">
        <input type="checkbox" checked={!!p.no_send} onChange={e => setP({ ...p, no_send: e.target.checked || undefined })} />
        <span>{t('Turn Send off')}</span>
      </label>
      <div className="form-row">
        <Field label={t('Longest vault timeout')} htmlFor="pol-lock">
          <select id="pol-lock" value={p.max_lock_timeout ?? ''} onChange={e => setP({ ...p, max_lock_timeout: e.target.value || undefined })}>
            {lockLimits.map(([v, l]) => <option key={v} value={v}>{t(l)}</option>)}
          </select>
        </Field>
        <Field label={t('Default match for addresses')} htmlFor="pol-match">
          <select id="pol-match" value={p.default_match ?? ''} onChange={e => setP({ ...p, default_match: e.target.value || undefined })}>
            {matchDefaults.map(([v, l]) => <option key={v} value={v}>{t(l)}</option>)}
          </select>
        </Field>
      </div>
      <fieldset className="vault-policy-types">
        <legend>{t('Item types nobody may create')}</legend>
        <div className="vault-policy-checks">
        {itemTypes.map(x => (
          <label key={x.type} className="checkbox-row">
            <input type="checkbox" checked={!!p.removed_types?.includes(x.type)}
              onChange={e => {
                const next = (p.removed_types ?? []).filter(y => y !== x.type).concat(e.target.checked ? [x.type] : [])
                setP({ ...p, removed_types: next.length ? next : undefined })
              }} />
            <span>{t(x.label)}</span>
          </label>
        ))}
        </div>
      </fieldset>
      <fieldset className="vault-policy-generator">
        <legend>{t('Password generator')}</legend>
        <div className="form-row">
          <Field label={t('Least length')} htmlFor="pol-len">
            <input id="pol-len" type="number" min={0} max={128} value={g.min_length ?? ''} onChange={e => gen({ min_length: num(e.target.value) })} />
          </Field>
          <Field label={t('Least digits')} htmlFor="pol-dig">
            <input id="pol-dig" type="number" min={0} max={9} value={g.min_digits ?? ''} onChange={e => gen({ min_digits: num(e.target.value) })} />
          </Field>
          <Field label={t('Least symbols')} htmlFor="pol-sym">
            <input id="pol-sym" type="number" min={0} max={9} value={g.min_symbols ?? ''} onChange={e => gen({ min_symbols: num(e.target.value) })} />
          </Field>
        </div>
        <div className="vault-policy-checks">
        {(['uppercase', 'lowercase', 'digits', 'symbols'] as const).map(k => (
          <label key={k} className="checkbox-row">
            <input type="checkbox" checked={!!g[k]} onChange={e => gen({ [k]: e.target.checked || undefined })} />
            <span>{{ uppercase: 'A–Z', lowercase: 'a–z', digits: '0–9', symbols: '!@#$%^&*' }[k]}</span>
          </label>
        ))}
        </div>
      </fieldset>
      <div className="form-actions">
        <button type="submit" className="button" disabled={busy || JSON.stringify(p) === JSON.stringify(current)}>{t('Save')}</button>
      </div>
    </form>
  )
}
