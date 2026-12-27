// The vault's tools: the generator, import (preview, then commit), export, the person's domain rules, and the
// vault's settings.
import { useEffect, useMemo, useRef, useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { api, ApiError, errorText, useResource } from '../../lib/api'
import { msg, useI18n } from '../../lib/i18n'
import { leave } from '../../lib/panels'
import { href, Link } from '../../lib/router'
import { Card, DataTable, Dialog, EmptyState, Field, FormProblem, PageHeader, SecretInput, SkeletonRows, StatCard, copyText, saveFile, toast, useConfirm, useDraft } from '../../ui'
import { SettingsGroup, SettingsPage as Groups } from '../platform/parts'
import { PasswordOptionsForm, RangeField } from './editor'
import { ForwarderSettings, GeneratorHistoryCard, Strength, UsernameOptionsForm, useUsername, useUsernameOptions } from './generator'
import { FirstClick, StatePill, ColouredPassword, useManagesVault, canEdit, canManage, defaultPasswordOptions, generatePassword, rememberGenerated, typeOf, usePassword } from './shared'
import { LinkedSecret, tokenItems, useSecretSources } from './linked-secrets'
import type { Collection, Folder, GeneratedKind, ItemType, PasswordOptions, Permission, VaultLink, VaultPreferences } from './shared'

// ---- generator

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
  const strength = shown && kind !== 'username'
  const services = preferences.data?.forwarders ?? []
  const canForward = !!services.find(f => f.service === usernameOptions.forwarder)?.token_set
  const kinds: { kind: GeneratedKind; label: string }[] = [{ kind: 'password', label: t('Password') }, { kind: 'passphrase', label: t('Passphrase') }, { kind: 'username', label: t('Username') }]
  return (
    <div className="page-stack vault-lists">
      <PageHeader title={t('Generator')} actions={(
        <div className="segmented-choice" role="radiogroup" aria-label={t('Type')}>
          {kinds.map(k => <label key={k.kind}><input type="radio" name="gen-kind" checked={kind === k.kind} onChange={() => setKind(k.kind)} /><span>{k.label}</span></label>)}
        </div>
      )} />
      <div className="vault-generator">
        <Card>
          <output className="vault-result" data-long={(shown?.value.length ?? 0) > 44 ? 'true' : undefined} data-empty={shown ? undefined : 'true'}>
            {shown
              ? <span>{kind === 'username' ? shown.value : <ColouredPassword value={shown.value} />}</span>
              : forwarding ? t('No alias yet') : kind === 'username' ? t('Fill in the options below.') : t('These options cannot be met.')}
          </output>
          {shownProblem && <p className="operation-error" role="alert">{shownProblem}</p>}
          <Strength bits={strength ? shown.bits : undefined}>
            <button type="button" className="button" disabled={username.busy || (forwarding && !canForward)} onClick={() => (kind === 'username' ? username.again() : void generate())}>
              <Icon name={forwarding ? 'wand' : 'refresh-cw'} size="xs" /><span>{forwarding ? t('Create an alias') : t('Generate again')}</span>
            </button>
            <button type="button" className="button primary" disabled={!shown}
              onClick={() => { if (shown) { rememberGenerated(shown.value, kind); void copyText(shown.value, t('Copied for 30 seconds'), true) } }}>
              <Icon name="copy" size="xs" /><span>{t('Copy')}</span>
            </button>
          </Strength>
          <h2>{t('Options')}</h2>
          {kind === 'username' && (
            <UsernameOptionsForm o={usernameOptions} onChange={setUsernameOptions} forwarders={forwarding ? services : undefined} website={website} onWebsite={setWebsite} />
          )}
          {kind === 'password' && <PasswordOptionsForm o={o} onChange={setO} />}
          {kind === 'passphrase' && (
            <div className="vault-generator-options">
              <RangeField id="gen-words" label={t('Words')} min={3} max={20} value={words} onChange={setWords} />
              <div className="vault-generator-checks">
                <label className="checkbox-row"><input type="checkbox" checked={capitalise} onChange={e => setCapitalise(e.target.checked)} /><span>{t('Capitalise each word')}</span></label>
                <label className="checkbox-row"><input type="checkbox" checked={number} onChange={e => setNumber(e.target.checked)} /><span>{t('Add a number')}</span></label>
              </div>
              <div className="form-row">
                <Field label={t('Separator')} htmlFor="gen-sep">
                  <input id="gen-sep" value={separator} maxLength={3} onChange={e => setSeparator(e.target.value)} />
                </Field>
              </div>
            </div>
          )}
        </Card>
        <GeneratorHistoryCard />
      </div>
      {forwarding && <ForwarderSettings preferences={preferences} />}
    </div>
  )
}

// ---- import

const formats: { id: string; label: string; accept: string }[] = [
  { id: 'bitwarden_json', label: msg('Bitwarden (JSON)'), accept: '.json,.zip' },
  { id: 'bitwarden_csv', label: msg('Bitwarden (CSV)'), accept: '.csv' },
  { id: '1password_csv', label: msg('1Password (CSV)'), accept: '.csv' },
  { id: '1password_1pux', label: msg('1Password 8 (1PUX)'), accept: '.1pux,.zip' },
  { id: '1password_1pif', label: msg('1Password 7 (1PIF)'), accept: '.1pif' },
  { id: 'chrome_csv', label: msg('Chromium browsers (CSV)'), accept: '.csv' },
  { id: 'firefox_csv', label: msg('Firefox (CSV)'), accept: '.csv' },
  { id: 'keepass_xml', label: msg('KeePass 2 (XML)'), accept: '.xml' },
  { id: 'keepass1_xml', label: msg('KeePass 1.x (XML)'), accept: '.xml' },
  { id: 'keepassxc_csv', label: msg('KeePassXC (CSV)'), accept: '.csv' },
  { id: 'lastpass_csv', label: msg('LastPass (CSV)'), accept: '.csv' },
  { id: 'apple_csv', label: msg('Apple Passwords (CSV)'), accept: '.csv' },
  { id: 'dashlane_csv', label: msg('Dashlane (CSV)'), accept: '.csv,.zip' },
  { id: 'protonpass_csv', label: msg('Proton Pass (CSV)'), accept: '.csv' },
  { id: 'protonpass_json', label: msg('Proton Pass (JSON)'), accept: '.json,.zip' },
  { id: 'nordpass_csv', label: msg('NordPass (CSV)'), accept: '.csv' },
  { id: 'keeper_csv', label: msg('Keeper (CSV)'), accept: '.csv' },
  { id: 'enpass_json', label: msg('Enpass (JSON)'), accept: '.json' },
  { id: 'roboform_csv', label: msg('RoboForm (CSV)'), accept: '.csv' },
  { id: 'zohovault_csv', label: msg('Zoho Vault (CSV)'), accept: '.csv' },
  { id: 'safeincloud_xml', label: msg('SafeInCloud (XML)'), accept: '.xml' },
  { id: 'stickypassword_xml', label: msg('Sticky Password (XML)'), accept: '.xml' },
  { id: 'passworddepot_xml', label: msg('Password Depot 17 (XML)'), accept: '.xml' },
  { id: 'passbolt_csv', label: msg('Passbolt (CSV)'), accept: '.csv' },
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
  { id: 'passman_json', label: msg('Passman (JSON)'), accept: '.json' },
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
    <div className="page-stack">
      <PageHeader title={t('Import')} />
      <Card>
        <form className="vault-import" onSubmit={e => void run(e, false)}>
          <div className="ws-form">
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
            {format === 'bitwarden_json' && (
              <Field label={t('Export password')} htmlFor="imp-password" help={t('For a password-protected export')}>
                <SecretInput id="imp-password" value={password} onChange={setPassword} />
              </Field>
            )}
          </div>
          <div className="ws-form">
            <Field label={t('File')} htmlFor="imp-file">
              <label className="vault-file-drop" data-dragging={dragging || undefined} data-chosen={file ? true : undefined}
                onDragOver={e => { e.preventDefault(); setDragging(true) }} onDragLeave={() => setDragging(false)}
                onDrop={e => { e.preventDefault(); setDragging(false); void read(e.dataTransfer.files[0]) }}>
                <Icon name={file ? 'paperclip' : 'upload'} size="sm" />
                <span>{file || t('Choose a file, or drop it here')}</span>
                <input id="imp-file" type="file" className="sr-only" accept={formats.find(f => f.id === format)?.accept}
                  onChange={e => { void read(e.target.files?.[0]); e.target.value = '' }} />
              </label>
            </Field>
            {!zipped && (
              <Field label={t('Text')} htmlFor="imp-text">
                <textarea id="imp-text" rows={6} className="mono" value={content} spellCheck={false} onChange={e => { setContent(e.target.value); setPreview(null) }} />
              </Field>
            )}
          </div>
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
      </Card>
      {done && <ImportDone done={done} collections={collections} folders={folders.data?.folders ?? []} />}
      {preview && (
        <Card title={t('What the file holds')}>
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
        </Card>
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
  const shown = useRef<HTMLDivElement>(null)
  useEffect(() => { shown.current?.scrollIntoView({ block: 'nearest', behavior: 'smooth' }) }, [])
  return (
    <div ref={shown} aria-live="polite">
    <Card title={t('Imported')} actions={<Link className="button" href={there}>{t('See them')}</Link>}>
      <div className="stat-row">
        {Object.entries(done.by_type).map(([type, count]) => <StatCard key={type} label={t(typeOf(type as ItemType).label)} value={String(count)} />)}
        {(done.attachments ?? 0) > 0 && <StatCard label={t('Attachments')} value={String(done.attachments)} />}
        {done.problems.length > 0 && <StatCard label={t('Cannot be imported')} value={String(done.problems.length)} tone="warning" />}
      </div>
      <p>
        {n === 1 ? t('1 item went into {place}.', { place }) : t('{count} items went into {place}.', { count: n, place })}
      </p>
      {(done.collections ?? []).length > 0 && <p>{t('Collections: {names}', { names: done.collections!.join(', ') })}</p>}
      {done.folders.length > 0 && (
        <p>
          {t('In your folders:')}{' '}
          {done.folders.map((name, i) => {
            const f = folders.find(x => x.name === name)
            return <span key={name}>{i > 0 && ', '}{f ? <Link href={href('/vault') + '?folder=' + encodeURIComponent(f.id)}>{name}</Link> : name}</span>
          })}
        </p>
      )}
    </Card>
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
      const out = await api.post<{ filename: string; content: string; items: number; attachments_left_out?: number; items_left_out?: number; passkeys_left_out?: number }>('/vault/export', {
        format, password, export_password: format === 'encrypted_json' ? exportPassword : undefined,
        ...(scope === organisation ? { organization: true } : { collection_id: scope || undefined }),
      })
      saveFile(new Blob([out.content], { type: format === 'csv' ? 'text/csv' : 'application/json' }), out.filename)
      toast(out.items === 1 ? t('1 item exported') : t('{count} items exported', { count: out.items }))
      if (out.items_left_out) toast(out.items_left_out === 1 ? t('1 card, identity or SSH key is not in the CSV file: export JSON for it') : t('{count} cards, identities and SSH keys are not in the CSV file: export JSON for them', { count: out.items_left_out }), 'info')
      if (out.attachments_left_out) toast(out.attachments_left_out === 1 ? t('1 attachment is not in the file: download it from its item') : t('{count} attachments are not in the file: download them from their items', { count: out.attachments_left_out }), 'info')
      if (out.passkeys_left_out) toast(out.passkeys_left_out === 1 ? t('1 passkey is not in the file: use password-protected JSON for it') : t('{count} passkeys are not in the file: use password-protected JSON for them', { count: out.passkeys_left_out }), 'info')
      setPassword('')
    } catch (err) {
      setProblem(err instanceof ApiError && err.code === 'vault.password_wrong' ? t('The password is not right.') : errorText(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="page-stack">
      <PageHeader title={t('Export')} />
      <Groups>
        <form onSubmit={run}>
          <SettingsGroup title={t('File')}>
            <Field label={t('What')} htmlFor="exp-scope">
              <select id="exp-scope" value={scope} onChange={e => setScope(e.target.value)}>
                <option value="">{t('My vault')}</option>
                {manages && <option value={organisation}>{t('All collections')}</option>}
                {collections.map(c => <option key={c.id} value={c.id}>{c.name}</option>)}
              </select>
            </Field>
            <Field label={t('Format')} htmlFor="exp-format" help={format === 'csv' ? t('CSV holds only logins and secure notes.') : undefined}>
              <select id="exp-format" value={format} onChange={e => setFormat(e.target.value as 'encrypted_json' | 'json' | 'csv')}>
                <option value="encrypted_json">{t('Password-protected JSON (Bitwarden)')}</option>
                <option value="json">{t('Plain JSON (Bitwarden)')}</option>
                <option value="csv">{t('CSV (Bitwarden)')}</option>
              </select>
            </Field>
            {format !== 'encrypted_json'
              ? <div className="form-field"><p className="callout callout-warning">{t('Anyone who gets a plain export can read every secret in it.')}</p></div>
              : (
                <>
                  <Field label={t('Export password')} htmlFor="exp-pw" help={t('At least 8 characters.')}>
                    <SecretInput id="exp-pw" value={exportPassword} onChange={setExportPassword} />
                  </Field>
                  <Field label={t('Export password again')} htmlFor="exp-pw2">
                    <SecretInput id="exp-pw2" value={again} onChange={setAgain} />
                  </Field>
                </>
              )}
          </SettingsGroup>
          <SettingsGroup title={t('Your password')}>
            <div className="form-field">
              <input type="password" autoComplete="current-password" aria-label={t('Your password')} value={password} onChange={e => setPassword(e.target.value)} />
            </div>
          </SettingsGroup>
          <footer className="settings-save">
            {problem && <p className="operation-error" role="alert">{problem}</p>}
            <button type="submit" className="button primary" disabled={busy || !password || (format === 'encrypted_json' && exportPassword.length < 8)}>
              <Icon name="download" size="xs" /><span>{t('Export')}</span>
            </button>
          </footer>
        </form>
      </Groups>
    </div>
  )
}

// ---- domain rules: which domains count as one site, as Bitwarden's equivalent domains

type GlobalDomains = VaultPreferences['global_equivalent_domains'][number]

// DomainRulesPage is the person's custom groups of equivalent domains, each edited in a dialog, and the global
// groups Beacon knows with a way to exclude each (PATCH /vault/preferences). The vault cleans the domains up
// (lower case, each its base domain), so the page shows what it answers.
export function DomainRulesPage() {
  const { t } = useI18n()
  const preferences = useResource<VaultPreferences>('/vault/preferences')
  const [editing, setEditing] = useState<number | null>(null) // a custom group by its place; one past the last is a new one
  const [confirm, confirmDialog] = useConfirm()
  const [busy, setBusy] = useState(false)
  const p = preferences.data
  const custom = useMemo(() => (p?.equivalent_domains ?? []).map((domains, at) => ({ at, domains })), [p])
  const excluded = new Set(p?.excluded_global_equivalent_domains ?? [])
  const save = async (groups: string[][]) => preferences.setData(await api.patch<VaultPreferences>('/vault/preferences', { equivalent_domains: groups }))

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
  const remove = (g: { at: number; domains: string[] }) => confirm({
    title: t('Delete this group of domains?'),
    consequence: g.domains.join(', '),
    confirmLabel: t('Delete'),
    run: async () => { await save(custom.filter(x => x.at !== g.at).map(x => x.domains)); toast(t('Domain rules saved')) },
  })

  const isExcluded = (g: GlobalDomains) => excluded.has(g.id) || !!g.excluded
  const domains = (list: string[], quiet = false) => <span className={quiet ? 'vault-domains muted-text' : 'vault-domains'}>{list.join(', ')}</span>
  const add = <button type="button" className="button primary" disabled={!p || custom.length >= 100} onClick={() => setEditing(custom.length)}><Icon name="plus" size="xs" /><span>{t('Add domains')}</span></button>
  return (
    <div className="page-stack vault-lists">
      <PageHeader title={t('Domain rules')} actions={add} />
      {preferences.error && <p className="operation-error">{errorText(preferences.error)}</p>}
      <h2>{t('Custom equivalent domains')}</h2>
      <DataTable label={t('Custom equivalent domains')} rows={p && custom} loading={preferences.loading} rowKey={g => String(g.at)} search={false} onRowClick={g => setEditing(g.at)}
        columns={[
          { key: 'domains', header: t('Domains'), primary: true, sortable: false, render: g => domains(g.domains) },
          {
            key: 'actions', header: '', sortable: false, align: 'end',
            render: g => <button type="button" className="icon-button" aria-label={t('Delete')} title={t('Delete')} onClick={() => remove(g)}><Icon name="trash" size="xs" /></button>,
          },
        ]}
        empty={<EmptyState icon="globe" title={t('No custom groups')} action={add} />} />
      <h2>{t('Global equivalent domains')}</h2>
      <DataTable label={t('Global equivalent domains')} rows={p?.global_equivalent_domains} loading={preferences.loading} rowKey={g => g.id} searchPlaceholder={t('Search domains')}
        columns={[
          { key: 'domains', header: t('Domains'), primary: true, sortable: false, value: g => g.domains.join(', '), render: g => domains(g.domains, isExcluded(g)) },
          { key: 'state', header: t('State'), searchable: false, value: g => (isExcluded(g) ? 1 : 0), render: g => isExcluded(g) && <StatePill tone="neutral">{t('Excluded')}</StatePill> },
          {
            key: 'actions', header: '', sortable: false, searchable: false, align: 'end',
            render: g => <button type="button" className="button btn-sm" disabled={busy} onClick={() => void exclude(g, !isExcluded(g))}>{isExcluded(g) ? t('Include') : t('Exclude')}</button>,
          },
        ]} />
      {editing !== null && p && (
        <DomainsDialog domains={custom[editing]?.domains} onClose={() => setEditing(null)}
          onSave={async list => {
            const all = custom.map(g => g.domains)
            all[editing] = list
            await save(all)
            setEditing(null)
            toast(t('Domain rules saved'))
          }} />
      )}
      {confirmDialog}
    </div>
  )
}

// DomainsDialog is one custom group of domains.
function DomainsDialog({ domains, onClose, onSave }: { domains?: string[]; onClose: () => void; onSave: (domains: string[]) => Promise<void> }) {
  const { t } = useI18n()
  const [text, setText] = useState((domains ?? []).join('\n'))
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState('')
  const list = text.split(/[\s,]+/).filter(Boolean)
  async function submit(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setProblem('')
    try {
      await onSave(list)
    } catch (err) {
      setBusy(false) // not after a success: the form stays shut until it is gone
      setProblem(errorText(err))
    }
  }
  return (
    <Dialog title={domains ? t('Edit domains') : t('Add domains')} onClose={onClose}
      footer={(
        <>
          <button type="button" className="button" onClick={() => leave(onClose)} disabled={busy}>{t('Cancel')}</button>
          <button type="submit" form="vault-domains-form" className="button primary" disabled={busy || list.length < 2}>{t('Save')}</button>
        </>
      )}>
      <FirstClick />
      <form id="vault-domains-form" className="ws-form" onSubmit={submit}>
        <Field label={t('Equivalent domains')} htmlFor="vault-domains-text" help={t('One per line, 2 to 50 domains')} error={problem || undefined}>
          <textarea id="vault-domains-text" rows={5} className="mono" value={text} placeholder={'example.com\nexample.net'} spellCheck={false} onChange={e => setText(e.target.value)} />
        </Field>
      </form>
    </Dialog>
  )
}

// ---- the vault's settings

type Credentials = { allowed_hosts: string[]; exposed_password_check?: boolean; two_factor_directory_check?: boolean; admins?: string[]; attachment_max_mib?: number; attachment_vault_max_mib?: number; send_file_max_mib?: number }
type Settings = { version: number; settings: { credentials: Credentials }; configured_secrets?: Record<string, boolean>; links?: Record<string, VaultLink> }

// Typed is what the form holds, as it is typed, a list by its lines.
type Typed = { exposed: boolean; twoFactor: boolean; file: string; send: string; vault: string; hosts: string[]; admins: string[] }

const typedOf = (c: Credentials): Typed => ({
  exposed: !!c.exposed_password_check, twoFactor: !!c.two_factor_directory_check,
  file: String(c.attachment_max_mib || ''), send: String(c.send_file_max_mib || ''), vault: String(c.attachment_vault_max_mib || ''),
  hosts: c.allowed_hosts, admins: c.admins ?? [],
})
const linesOf = (list: string[]) => list.map(x => x.trim()).filter(Boolean)

// SettingsPage is for owners: what the reports may ask others, the limits, where API credentials may go and the
// vault's administrators, saved together as the other settings are.
export function SettingsPage() {
  const { t } = useI18n()
  const settings = useResource<Settings>('/settings/vault')
  const s = settings.data
  return (
    <div className="page-stack">
      <PageHeader title={t('Settings')} />
      {settings.error && <p className="operation-error" role="alert">{errorText(settings.error)}</p>}
      {!s && !settings.error && <SkeletonRows rows={4} />}
      {s && <SettingsForm s={s} reload={settings.reload} />}
    </div>
  )
}

function SettingsForm({ s, reload }: { s: Settings; reload: () => Promise<unknown> }) {
  const { t } = useI18n()
  const [key, setKey] = useState('')
  const from = useSecretSources()
  const link = s.links?.hibp_api_key
  const typed = from.isTyped('hibp_api_key')
  const [round, setRound] = useState(0) // the item chosen is of one round: the next begins as the settings stand
  const draft = useDraft(typedOf(s.settings.credentials), s.version, from.chosen || typed && key.trim() !== '')
  const { value: v, own, changed, set } = draft
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState('')
  const [unlock, passwordDialog] = usePassword()
  const differs = (...keys: (keyof Typed)[]) => keys.some(k => k in own)
  const hasKey = !!s.configured_secrets?.hibp

  async function save(send: () => Promise<unknown>) {
    setBusy(true)
    setProblem('')
    try {
      const out = await unlock(async () => { await send(); return true })
      if (!out) return
      toast(t('Vault settings saved'))
      await reload()
    } catch (err) {
      setProblem(errorText(err))
    } finally {
      setBusy(false)
    }
  }

  async function submit(e: FormEvent) {
    e.preventDefault()
    const credentials: Partial<Credentials> = {
      ...(differs('exposed', 'twoFactor') ? { exposed_password_check: v.exposed, two_factor_directory_check: v.twoFactor } : {}),
      ...(differs('file', 'send', 'vault') ? { attachment_max_mib: Number(v.file || 0), attachment_vault_max_mib: Number(v.vault || 0), send_file_max_mib: Number(v.send || 0) } : {}),
      ...(differs('hosts') ? { allowed_hosts: linesOf(v.hosts) } : {}),
      ...(differs('admins') ? { admins: linesOf(v.admins) } : {}),
    }
    const secrets = typed && key.trim() ? { hibp_api_key: key.trim() } : undefined
    await save(async () => {
      await draft.save((_, version) => api.patch('/settings/vault', { if_version: version, settings: { credentials }, secrets, vault_secrets: from.body() }))
      setKey('')
      setRound(n => n + 1)
    })
  }

  const limit = (key: 'file' | 'send' | 'vault', label: string, help: string, min: number, max: number, placeholder?: string) => (
    <Field label={label} htmlFor={'vault-limit-' + key} help={help}>
      <input id={'vault-limit-' + key} className="mono-input setting-short" type="number" min={min} max={max} placeholder={placeholder} value={v[key]} onChange={e => set({ [key]: e.target.value })} />
    </Field>
  )
  // a list has its group's name, and stands where the other fields do
  const lines = (key: 'hosts' | 'admins', title: string, help: string, placeholder: string) => (
    <SettingsGroup title={title}>
      <div className="form-field">
        <textarea rows={4} className="mono" spellCheck={false} aria-label={title} placeholder={placeholder} value={v[key].join('\n')} onChange={e => set({ [key]: e.target.value.split('\n') })} />
        <small className="form-field-help">{help}</small>
      </div>
    </SettingsGroup>
  )
  return (
    <>
      <Groups>
        <form onSubmit={e => void submit(e)}>
          <SettingsGroup title={t('Reports')}
            actions={hasKey && <button type="button" className="button btn-sm" disabled={busy}
              onClick={() => void save(() => api.patch('/settings/vault', { if_version: s.version, settings: {}, secrets: { hibp_api_key: '' } }))}>{t('Remove API key')}</button>}>
            <label className="choice">
              <input type="checkbox" checked={v.exposed} onChange={e => set({ exposed: e.target.checked })} />
              <span>{t('Check passwords against known breaches (Have I Been Pwned)')}</span>
            </label>
            <label className="choice">
              <input type="checkbox" checked={v.twoFactor} onChange={e => set({ twoFactor: e.target.checked })} />
              <span>{t('Check sites for two-step login (2fa.directory)')}</span>
            </label>
            <LinkedSecret key={round} id="vault-hibp" name="hibp_api_key" label={t('Have I Been Pwned API key')} types={tokenItems} link={link} onChange={from.take}>
              <Field label={t('Have I Been Pwned API key')} htmlFor="vault-hibp" help={hasKey ? t('Saved. Enter a new key to replace it.') : t('Without a key the breach report is off.')}>
                <SecretInput id="vault-hibp" required={!!link} value={key} onChange={setKey} />
              </Field>
            </LinkedSecret>
          </SettingsGroup>
          <SettingsGroup title={t('Size limits')}>
            {limit('file', t('Largest attachment (MiB)'), t('1 to 4096'), 1, 4096, '100')}
            {limit('send', t('Largest file Send (MiB)'), t('1 to 4096'), 1, 4096, '100')}
            {limit('vault', t('Attachments per vault (MiB)'), '', 0, 1048576, t('No limit'))}
          </SettingsGroup>
          {lines('hosts', t('Allowed API hosts'), t('One per line, with the port if the endpoint names one. Empty: any public host.'), 'api.example.com')}
          {lines('admins', t('Vault admins'), t('One per line, a username or group:NAME'), 'alice\ngroup:security')}
          <footer className="settings-save">
            <FormProblem draft={draft} error={problem} labels={{
              exposed: t('Check passwords against known breaches (Have I Been Pwned)'), twoFactor: t('Check sites for two-step login (2fa.directory)'), file: t('Largest attachment (MiB)'),
              send: t('Largest file Send (MiB)'), vault: t('Attachments per vault (MiB)'), hosts: t('Allowed API hosts'), admins: t('Vault admins'),
            }} />
            <button type="submit" className="button primary" disabled={busy || !changed || !from.ready}>{t('Save')}</button>
            {changed && <button type="button" className="button" disabled={busy} onClick={() => { draft.reset(); setKey(''); setRound(n => n + 1); setProblem('') }}>{t('Discard')}</button>}
          </footer>
        </form>
      </Groups>
      {passwordDialog}
    </>
  )
}
