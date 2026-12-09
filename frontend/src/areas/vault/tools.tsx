// The vault's tools: the generator, import (preview, then commit), export, the person's domain rules,
// and the health reports with the vault's settings (the exposed-password check, the hosts API
// credentials may go to).
import { useEffect, useRef, useState } from 'react'
import type { FormEvent, ReactNode } from 'react'
import { Icon } from '../../icons'
import { api, ApiError, errorText, useResource } from '../../lib/api'
import { msg, useI18n } from '../../lib/i18n'
import { href, Link, useLocation, workspacePath } from '../../lib/router'
import { useMe } from '../../lib/session'
import { DataTable, EmptyState, Field, PageHeader, SecretInput, StatCard, Tag, copyText, saveFile, toast } from '../../ui'
import type { Column } from '../../ui'
import { PasswordOptionsForm, RangeField } from './editor'
import { ForwarderSettings, GeneratorHistory, UsernameOptionsForm, useUsername, useUsernameOptions } from './generator'
import { lockedBy } from './lock'
import { ColouredPassword, useManagesVault, canEdit, canManage, defaultPasswordOptions, generatePassword, placeOf, rememberGenerated, strengthOf, typeOf, usePassword } from './shared'
import type { Collection, Folder, GeneratedKind, ItemType, PasswordOptions, Permission, VaultPreferences } from './shared'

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
          <span className="mono">{shown && kind !== 'username' ? <ColouredPassword value={shown.value} /> : shown?.value ?? (forwarding ? t('Create an alias: each one is made at your service.') : kind === 'username' ? t('Fill in the options below.') : t('These options cannot be met.'))}</span>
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
        {kind === 'passphrase' && (
            <div className="vault-generator-options">
              <RangeField id="gen-words" label={t('Words')} min={3} max={20} value={words} onChange={setWords} />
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
  { id: 'bitwarden_json', label: msg('Bitwarden (JSON, or the zip with attachments)'), accept: '.json,.zip' },
  { id: 'bitwarden_csv', label: msg('Bitwarden (CSV)'), accept: '.csv' },
  { id: '1password_csv', label: msg('1Password (CSV)'), accept: '.csv' },
  { id: '1password_1pux', label: msg('1Password 8 (1PUX)'), accept: '.1pux,.zip' },
  { id: '1password_1pif', label: msg('1Password 7 (1PIF)'), accept: '.1pif' },
  { id: 'chrome_csv', label: msg('Chrome, Edge and other Chromium browsers (CSV)'), accept: '.csv' },
  { id: 'firefox_csv', label: msg('Firefox (CSV)'), accept: '.csv' },
  { id: 'keepass_xml', label: msg('KeePass 2 (XML)'), accept: '.xml' },
  { id: 'keepass1_xml', label: msg('KeePass 1.x (XML)'), accept: '.xml' },
  { id: 'keepassxc_csv', label: msg('KeePassXC and KeePassX (CSV)'), accept: '.csv' },
  { id: 'lastpass_csv', label: msg('LastPass (CSV)'), accept: '.csv' },
  { id: 'apple_csv', label: msg('Apple Passwords and Safari (CSV)'), accept: '.csv' },
  { id: 'dashlane_csv', label: msg('Dashlane (CSV: the zip, or one of its files)'), accept: '.csv,.zip' },
  { id: 'protonpass_csv', label: msg('Proton Pass (CSV)'), accept: '.csv' },
  { id: 'protonpass_json', label: msg('Proton Pass (JSON: the zip, or its data.json)'), accept: '.json,.zip' },
  { id: 'nordpass_csv', label: msg('NordPass (CSV)'), accept: '.csv' },
  { id: 'keeper_csv', label: msg('Keeper (CSV)'), accept: '.csv' },
  { id: 'enpass_json', label: msg('Enpass (JSON)'), accept: '.json' },
  { id: 'roboform_csv', label: msg('RoboForm (CSV)'), accept: '.csv' },
  { id: 'zohovault_csv', label: msg('Zoho Vault (CSV)'), accept: '.csv' },
  { id: 'safeincloud_xml', label: msg('SafeInCloud (XML)'), accept: '.xml' },
  { id: 'stickypassword_xml', label: msg('Sticky Password (XML)'), accept: '.xml' },
  { id: 'passworddepot_xml', label: msg('Password Depot 17 (XML)'), accept: '.xml' },
  { id: 'passbolt_csv', label: msg('Passbolt (CSV, as LastPass)'), accept: '.csv' },
  { id: 'msecure_csv', label: msg('mSecure (CSV)'), accept: '.csv' },
  { id: 'avira_csv', label: msg('Avira Password Manager (CSV)'), accept: '.csv' },
  { id: 'truekey_csv', label: msg('True Key (CSV)'), accept: '.csv' },
  { id: 'myki_csv', label: msg('Myki (CSV)'), accept: '.csv' },
  { id: 'buttercup_csv', label: msg('Buttercup (CSV)'), accept: '.csv' },
  { id: 'padlock_csv', label: msg('Padlock (CSV)'), accept: '.csv' },
  { id: 'psono_json', label: msg('Psono (JSON)'), accept: '.json' },
  { id: 'passwordboss_json', label: msg('Password Boss (JSON)'), accept: '.json' },
  { id: 'kaspersky_txt', label: msg('Kaspersky Password Manager (TXT)'), accept: '.txt' },
  { id: 'delinea_csv', label: msg('Delinea Secret Server (CSV)'), accept: '.csv' },
  { id: 'netwrix_csv', label: msg('Netwrix Password Secure (CSV)'), accept: '.csv' },
  { id: 'pwsafe_xml', label: msg('Password Safe (XML)'), accept: '.xml' },
  { id: 'codebook_csv', label: msg('Codebook (CSV)'), accept: '.csv' },
  { id: 'logmeonce_csv', label: msg('LogMeOnce (CSV)'), accept: '.csv' },
  { id: 'passman_json', label: msg('Passman for Nextcloud (JSON)'), accept: '.json' },
]

type Preview = { total: number; by_type: Record<string, number>; folders: string[]; names: string[]; problems: { record: number; name?: string; message: string }[]; imported?: number; attachments?: number; collections?: string[] }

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
  const [zipped, setZipped] = useState(false) // the file is a zip (Bitwarden's, 1PUX, Proton's, Dashlane's), sent base64-encoded
  const [password, setPassword] = useState('')
  const [preview, setPreview] = useState<Preview | null>(null)
  const [done, setDone] = useState<(Preview & { into: string }) | null>(null)
  const [dragging, setDragging] = useState(false)
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState('')
  const folders = useResource<{ folders: Folder[] }>('/vault/folders')
  const body = () => ({ format, content, collection_id: target || undefined, password: password || undefined })

  async function read(f: File | undefined) {
    if (!f) return
    const bytes = new Uint8Array(await f.arrayBuffer())
    const zip = bytes[0] === 0x50 && bytes[1] === 0x4b && bytes[2] === 3 && bytes[3] === 4
    let text = ''
    if (zip) for (let i = 0; i < bytes.length; i += 0x8000) text += String.fromCharCode(...bytes.subarray(i, i + 0x8000))
    setFile(f.name)
    setZipped(zip)
    setContent(zip ? btoa(text) : new TextDecoder().decode(bytes))
    setPreview(null)
  }

  async function run(e: FormEvent, commit: boolean) {
    e.preventDefault()
    setBusy(true)
    setProblem('')
    try {
      const out = await api.post<Preview>(commit ? '/vault/import' : '/vault/import/preview', body())
      if (commit) {
        toast(out.imported === 1 ? t('1 item imported') : t('{count} items imported', { count: out.imported ?? 0 }))
        setDone({ ...out, into: target })
        setPreview(null)
        setContent('')
        setZipped(false)
        setFile('')
        void folders.reload()
      } else {
        setDone(null)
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
        <Field label={t('File')} htmlFor="imp-file" help={t('Or paste the file\'s text below.')}>
          <label className="vault-file-drop" data-dragging={dragging || undefined} data-chosen={file ? true : undefined}
            onDragOver={e => { e.preventDefault(); setDragging(true) }} onDragLeave={() => setDragging(false)}
            onDrop={e => { e.preventDefault(); setDragging(false); void read(e.dataTransfer.files[0]) }}>
            <Icon name={file ? 'paperclip' : 'upload'} size="sm" />
            <span>{file || t('Choose a file, or drop it here')}</span>
            <input id="imp-file" type="file" className="sr-only" accept={formats.find(f => f.id === format)?.accept}
              onChange={e => { void read(e.target.files?.[0]); e.target.value = '' }} />
          </label>
        </Field>
        {zipped
          ? <p className="muted-text">{t('{file} is a zip file: Beacon reads what it needs from it.', { file })}</p>
          : (
            <Field label={t('Text')} htmlFor="imp-text">
              <textarea id="imp-text" rows={5} className="mono" value={content} spellCheck={false} onChange={e => { setContent(e.target.value); setPreview(null) }} />
            </Field>
          )}
        {format === 'bitwarden_json' && (
          <Field label={t('Export password')} htmlFor="imp-password" help={t('Only for a password-protected Bitwarden export.')}>
            <SecretInput id="imp-password" value={password} onChange={setPassword} />
          </Field>
        )}
        {problem && <p className="operation-error" role="alert">{problem}</p>}
        <div className="form-actions">
          <button type="submit" className="button" disabled={busy || content.trim() === ''}>{t('Preview')}</button>
          {preview && (
            <button type="button" className="button primary" disabled={busy || preview.total === 0} onClick={e => void run(e as unknown as FormEvent, true)}>
              {preview.total === 1 ? t('Import 1 item') : t('Import {count} items', { count: preview.total })}
            </button>
          )}
        </div>
      </form>
      {done && <ImportDone done={done} collections={collections} folders={folders.data?.folders ?? []} />}
      {preview && (
        <section className="panel panel-pad">
          <h2>{t('What the file holds')}</h2>
          <div className="stat-row">
            {Object.entries(preview.by_type).map(([type, n]) => <StatCard key={type} label={t(typeOf(type as ItemType).label)} value={String(n)} />)}
            {(preview.attachments ?? 0) > 0 && <StatCard label={t('Attachments')} value={String(preview.attachments)} />}
            <StatCard label={t('Cannot be imported')} value={String(preview.problems.length)} tone={preview.problems.length ? 'warning' : 'neutral'} />
          </div>
          {(preview.collections ?? []).length > 0 && <p>{t('Collections: {names}', { names: preview.collections!.join(', ') })}</p>}
          {preview.folders.length > 0 && <p>{t('Folders: {names}', { names: preview.folders.join(', ') })}</p>}
          {preview.names.length > 0 && <p className="muted-text">{preview.names.join(' · ')}{preview.total > preview.names.length ? ' …' : ''}</p>}
          {preview.problems.length > 0 && (
            <ul className="vault-problems">
              {preview.problems.map((p, i) => (
                // A problem with a file of a zip, rather than a record, is named by the file alone.
                <li key={i}>{p.record > 0 && <strong>{t('Record {n}', { n: p.record })}</strong>} {p.record > 0 ? p.name : <code>{p.name}</code>} — {p.message}</li>
              ))}
            </ul>
          )}
        </section>
      )}
    </div>
  )
}

// ImportDone says what an import brought in, by type, where it went and into which folders, as
// Bitwarden's import summary does, with links to see them.
function ImportDone({ done, collections, folders }: { done: Preview & { into: string }; collections: Collection[]; folders: Folder[] }) {
  const { t } = useI18n()
  const n = done.imported ?? 0
  const place = done.into ? collections.find(c => c.id === done.into)?.name ?? t('Collection') : t('My vault')
  const there = href('/vault') + '?collection=' + encodeURIComponent(done.into || 'personal')
  const shown = useRef<HTMLElement>(null)
  useEffect(() => shown.current?.scrollIntoView({ block: 'nearest', behavior: 'smooth' }), [])
  return (
    <section ref={shown} className="panel panel-pad vault-import-done" aria-live="polite">
      <h2>{t('What came in')}</h2>
      <div className="stat-row">
        {Object.entries(done.by_type).map(([type, count]) => <StatCard key={type} label={t(typeOf(type as ItemType).label)} value={String(count)} />)}
        {(done.attachments ?? 0) > 0 && <StatCard label={t('Attachments')} value={String(done.attachments)} />}
        {done.problems.length > 0 && <StatCard label={t('Cannot be imported')} value={String(done.problems.length)} tone="warning" />}
      </div>
      <p>
        {n === 1 ? t('1 item went into {place}.', { place }) : t('{count} items went into {place}.', { count: n, place })}{' '}
        <a href={there}>{t('See them')}</a>
      </p>
      {(done.collections ?? []).length > 0 && <p>{t('Collections: {names}', { names: done.collections!.join(', ') })}</p>}
      {done.folders.length > 0 && (
        <p>
          {t('In your folders:')}{' '}
          {done.folders.map((name, i) => {
            const f = folders.find(x => x.name === name)
            return <span key={name}>{i > 0 && ', '}{f ? <a href={href('/vault') + '?folder=' + encodeURIComponent(f.id)}>{name}</a> : name}</span>
          })}
        </p>
      )}
    </section>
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
      const out = await api.post<{ filename: string; content: string; items: number; attachments_left_out?: number; items_left_out?: number; passkeys_left_out?: number }>('/vault/export', {
        format, password, export_password: format === 'encrypted_json' ? exportPassword : undefined,
        ...(scope === organisation ? { organization: true } : { collection_id: scope || undefined }),
      })
      saveFile(new Blob([out.content], { type: format === 'csv' ? 'text/csv' : 'application/json' }), out.filename)
      toast(out.items === 1 ? t('1 item exported') : t('{count} items exported', { count: out.items }))
      if (out.items_left_out) toast(out.items_left_out === 1 ? t('1 card, identity or SSH key is not in the CSV file: export JSON for it') : t('{count} cards, identities and SSH keys are not in the CSV file: export JSON for them', { count: out.items_left_out }), 'info')
      if (out.attachments_left_out) toast(out.attachments_left_out === 1 ? t('1 attachment is not in the file: download it from its item') : t('{count} attachments are not in the file: download them from their items', { count: out.attachments_left_out }), 'info')
      if (out.passkeys_left_out) toast(out.passkeys_left_out === 1 ? t('1 passkey is not in the file: its private key leaves Beacon only in a password-protected JSON export') : t('{count} passkeys are not in the file: their private keys leave Beacon only in a password-protected JSON export', { count: out.passkeys_left_out }), 'info')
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
              <SecretInput id="exp-pw" value={exportPassword} onChange={setExportPassword} />
            </Field>
            <Field label={t('Export password again')} htmlFor="exp-pw2">
              <SecretInput id="exp-pw2" value={again} onChange={setAgain} />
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

type ReportItem = { id: string; name: string; type: string; username?: string; owner?: string; collection_ids?: string[]; score?: number; uris?: string[]; changed_at?: string; days?: number; count?: number; domain?: string; documentation?: string }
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
  const collections = useCollectionsWhere(() => true)
  const r = report.data
  // link is an item of a report, with its username and where it is, as Bitwarden's reports show them,
  // to tell apart items of one name, and what the report says of it.
  const link = (i: ReportItem, extra?: ReactNode) => {
    const where = placeOf(t, i, collections)
    return (
      <li key={i.id + String(extra)}>
        <a href={href('/vault/items/' + encodeURIComponent(i.id))}>{i.name}</a>
        <small className="muted-text">{[i.username, where].filter(Boolean).join(' · ')}</small>
        {extra && <small className="vault-report-what">{extra}</small>}
      </li>
    )
  }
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
            r.weak.map(i => link(i, (i.score ?? 0) <= 1 ? t('Very weak') : t('Weak'))))}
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
              : <ul>{r.exposed.map(i => link(i, i.count === 1 ? t('seen once') : t('seen {count} times', { count: i.count ?? 0 })))}</ul>)}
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

type Credentials = { allowed_hosts: string[]; exposed_password_check?: boolean; two_factor_directory_check?: boolean; admins?: string[]; attachment_max_mib?: number; attachment_vault_max_mib?: number; send_file_max_mib?: number }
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
          <SecretInput id="vault-hibp" value={hibpKey} onChange={setHibpKey} />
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
      {passwordDialog}
    </section>
  )
}
