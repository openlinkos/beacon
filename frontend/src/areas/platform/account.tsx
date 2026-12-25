// My account, on cards: the profile (name, email address) and how one signs in (password, two-factor sign-in,
// email codes), each on a row with how it stands, changed in a dialog; then passkeys and security keys, one's own SSH
// keys, the devices signed in, connection tokens, remembered devices and browser extensions, a list each.
// All on REST: PATCH /me, /me/email/verify, PUT /me/password, /me/two-factor, /me/two-factor/email,
// /me/passkeys, /me/remembered-devices, /me/sessions, /ssh-keys.
import { useEffect, useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { api, ApiError, errorText, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { useOpen } from '../../lib/panels'
import { roleName, useCan, useMe } from '../../lib/session'
import { DataTable, Dialog, Field, Mono, PageHeader, toast, useConfirm } from '../../ui'
import type { Column } from '../../ui'
import { EmailRow } from './email'
import { BrowserExtensionsSection } from './extension'
import { SettingRow, SettingsGroup, SettingsPage } from './parts'
import { PasskeysSection, RememberedDevicesSection } from './passkeys'
import { EmailCodesRow, TwoFactorRow, useSignInAgain } from './twofactor'

export type SessionRow = {
  id: string; kind?: string; name?: string; current: boolean; address?: string; user_agent?: string; method?: string; created: string; last_seen?: string; expires: string
  // a connection token's: the machine and account it signs in to, the sign-ins it allows and has made, and by when its first had to come
  machine?: string; account?: string; uses?: number; used?: number; first_use?: string
}
type Key = { key: string; fingerprint: string; comment?: string; added?: string }

// device says a user agent in a few words: the browser and the system.
export function device(ua = ''): string {
  const browser = /Edg\//.test(ua) ? 'Edge' : /Firefox\//.test(ua) ? 'Firefox' : /Chrome\//.test(ua) ? 'Chrome' : /Safari\//.test(ua) ? 'Safari' : ua.split(/[ /]/)[0] || '?'
  const system = /iPhone|iPad/.test(ua) ? 'iOS' : /Android/.test(ua) ? 'Android' : /Mac OS X/.test(ua) ? 'macOS' : /Windows/.test(ua) ? 'Windows' : /Linux/.test(ua) ? 'Linux' : ''
  return system ? `${browser} · ${system}` : browser
}

export function useMethodName(): (m?: string) => string {
  const { t } = useI18n()
  return m => ({
    password: t('Password'), totp: t('Authenticator code'), recovery_code: t('Recovery code'), security_key: t('Security key'), passkey: t('Passkey'),
    email_code: t('Email code'),
    remembered_device: t('Remembered device'), token: t('Token'), public_key: t('SSH key'), approval: t('Approved in the console'),
    connection_token: t('Connection token'),
  } as Record<string, string>)[m ?? ''] ?? (m || '')
}

export const isToken = (s: SessionRow) => s.kind === 'connection_token'

// SessionsTable lists the devices a person is signed in on: the console's sign-ins and browser extensions (an
// extension shown by the name it gave). Their connection tokens, which are no sign-in of a device but a password for
// their own SSH client, are another list (ConnectionTokensTable).
export function SessionsTable({ rows, loading, onEnd, label }: { rows?: SessionRow[]; loading?: boolean; onEnd?: (s: SessionRow) => void; label: string }) {
  const { t, format } = useI18n()
  const methodName = useMethodName()
  const columns: Column<SessionRow>[] = [
    {
      key: 'device', header: t('Device'), primary: true, value: s => s.kind === 'extension' ? s.name ?? '' : device(s.user_agent),
      render: s => (
        <span className="session-device">
          <strong>{s.kind === 'extension' ? s.name : device(s.user_agent)}</strong>
          {s.kind === 'extension' && <span className="tag">{t('Browser extension')}</span>}
          {s.current && <span className="state-pill" data-tone="success">{t('This session')}</span>}
        </span>
      ),
    },
    { key: 'address', header: t('Address'), render: s => s.address ? <Mono>{s.address}</Mono> : '—' },
    { key: 'method', header: t('Signed in with'), value: s => methodName(s.method), phone: false },
    { key: 'created', header: t('Signed in'), render: s => <time dateTime={s.created} title={format.dateTime(s.created)}>{format.relative(s.created)}</time> },
    { key: 'last_seen', header: t('Last used'), render: s => s.last_seen ? <time dateTime={s.last_seen}>{format.relative(s.last_seen)}</time> : '—', phone: false },
  ]
  if (onEnd) {
    columns.push({
      key: 'actions', header: '', sortable: false, searchable: false, align: 'end', width: '120px',
      render: s => s.current ? null : <button type="button" className="button btn-sm stays" onClick={() => onEnd(s)}>{t('Sign out')}</button>,
    })
  }
  // This session first, then the newest: ten to a page, as someone signed in from scripts has many.
  const sorted = rows && rows.filter(s => !isToken(s)).sort((a, b) => Number(b.current) - Number(a.current) || Date.parse(b.created) - Date.parse(a.created))
  return <DataTable label={label} rows={sorted} loading={loading} columns={columns} rowKey={s => s.id} search={false} pageSize={10} />
}

// ConnectionTokensTable lists connection tokens: what each signs in to (a machine, as one of its accounts),
// when it was made, how many of the sign-ins it allows it has made and the latest, and when it ends; one
// that signs in no more, its sign-ins made or its first not made in time, says so.
export function ConnectionTokensTable({ tokens, onEnd }: { tokens: SessionRow[]; onEnd?: (s: SessionRow) => void }) {
  const { t, format } = useI18n()
  const now = Date.now()
  const when = (d: string) => <time className="nowrap" dateTime={d} title={format.dateTime(d)}>{format.relative(d)}</time>
  const columns: Column<SessionRow>[] = [
    {
      key: 'target', header: t('Signs in to'), primary: true, width: '40%', value: s => (s.machine ?? s.name ?? '') + ' ' + (s.account ?? ''),
      render: s => (
        <span className="machine-name">
          <span className="machine-title"><strong title={s.name}>{s.machine ?? s.name}</strong></span>
          {s.account && <small>{t('as {account}', { account: s.account })}</small>}
        </span>
      ),
    },
    { key: 'created', header: t('Created'), value: s => s.created, render: s => when(s.created) },
    { key: 'used', header: t('Times used'), value: s => s.used ?? 0, render: s => s.uses === undefined ? '—' : t('{used} of {uses}', { used: s.used ?? 0, uses: s.uses }) },
    { key: 'last_seen', header: t('Last used'), phone: false, value: s => s.last_seen ?? '', render: s => s.last_seen ? when(s.last_seen) : '—' },
    {
      key: 'expires', header: t('Ends'), value: s => s.expires,
      render: s => (
        <span className="session-device">
          {when(s.expires)}
          {s.uses !== undefined && (s.used ?? 0) >= s.uses && <span className="state-pill">{t('All sign-ins made')}</span>}
          {!s.used && !!s.first_use && Date.parse(s.first_use) < now && <span className="state-pill">{t('Not used in time')}</span>}
        </span>
      ),
    },
  ]
  if (onEnd) {
    columns.push({
      key: 'actions', header: '', sortable: false, searchable: false, align: 'end', width: '120px',
      render: s => <button type="button" className="button btn-sm stays" onClick={() => onEnd(s)}>{t('Revoke')}</button>,
    })
  }
  const sorted = [...tokens].sort((a, b) => Date.parse(b.created) - Date.parse(a.created))
  return <DataTable label={t('Connection tokens')} rows={sorted} columns={columns} rowKey={s => s.id} search={false} pageSize={10} />
}

function passwordProblem(err: unknown, t: (s: string) => string): string {
  if (err instanceof ApiError) {
    if (err.code === 'auth.bad_password') return t('The current password is wrong.')
    if (err.code === 'password.weak') return err.message.includes('shorter') ? t('Use at least 10 characters.') : err.message.includes('username') ? t('The password cannot be the username.') : t('That password is too common. Choose another.')
    if (err.code === 'auth.too_many_failures') return t('Too many failed sign-ins. Try again in a few minutes.')
  }
  return errorText(err)
}

export function AccountPage() {
  const { t, format } = useI18n()
  const me = useMe()
  const canSSH = useCan('machines:ssh')
  const sessions = useResource<{ sessions: SessionRow[] }>(me.kind === 'person' ? '/me/sessions' : null, { interval: 60_000 })
  const keys = useResource<{ keys: Key[] }>(canSSH ? '/ssh-keys' : null)
  const [confirm, confirmDialog] = useConfirm()
  const [name, setName] = useState(me.display_name ?? '')
  const [open, toggle, close] = useOpen<'name' | 'password' | 'key'>()
  const [devicesChanged, setDevicesChanged] = useState(0)
  const [rememberedChanged, setRememberedChanged] = useState(0)
  const secondFactorChanged = () => setRememberedChanged(n => n + 1)

  useEffect(() => { if (location.hash) document.getElementById(location.hash.slice(1))?.scrollIntoView() }, [])

  if (me.kind !== 'person') {
    return (
      <div className="page-stack">
        <PageHeader title={t('My account')} />
        <p>{t('You signed in with the token {name}, not an account.', { name: me.name })}</p>
      </div>
    )
  }

  function endSession(s: SessionRow) {
    const token = s.kind === 'connection_token'
    confirm({
      title: token ? t('Revoke the connection token for {user}?', { user: s.name ?? '' }) : t('Sign out of {device}?', { device: s.kind === 'extension' ? s.name ?? '' : device(s.user_agent) }),
      consequence: token ? t('It signs in no more, and what it opened closes at once.') : t('That browser has to sign in again.'),
      confirmLabel: token ? t('Revoke') : t('Sign out'),
      run: async () => {
        await api.del('/me/sessions/' + encodeURIComponent(s.id))
        await sessions.reload()
        if (s.kind === 'extension') setDevicesChanged(n => n + 1)
      },
    })
  }

  function endOthers() {
    confirm({
      title: t('Sign out elsewhere?'),
      consequence: t('Every other browser has to sign in again.'),
      confirmLabel: t('Sign out elsewhere'),
      run: async () => {
        const out = await api.del<{ ended: number }>('/me/sessions')
        toast(t('{count} sessions ended', { count: out.ended }))
        await sessions.reload()
      },
    })
  }

  function removeKey(k: Key) {
    confirm({
      title: t('Remove the key {fingerprint}?', { fingerprint: k.fingerprint }),
      consequence: t('Connections signed in with it close, and it no longer signs you in.'),
      confirmLabel: t('Remove key'),
      run: async () => {
        await api.del('/ssh-keys', { query: { fingerprint: k.fingerprint } })
        await keys.reload()
      },
    })
  }

  // a browser extension has its own list below
  const signedIn = sessions.data?.sessions.filter(s => !isToken(s) && s.kind !== 'extension')
  const tokens = sessions.data?.sessions.filter(isToken) ?? []

  return (
    <div className="page-stack">
      <PageHeader title={t('My account')} meta={t('{username} · {role}', { username: me.username ?? '', role: roleName(t, me.role) })} />

      <SettingsPage>
        <SettingsGroup title={t('Profile')}>
          <SettingRow id="profile" label={t('Display name')} value={name || <span className="muted-text">{t('None')}</span>}
            actions={<button type="button" className="button btn-sm" onClick={() => toggle('name')}>{t('Edit')}</button>} />
          <EmailRow />
        </SettingsGroup>
        <SettingsGroup title={t('Sign-in')}>
          <SettingRow id="password" label={t('Password')}
            actions={<button type="button" className="button btn-sm" onClick={() => toggle('password')}>{t('Change password')}</button>} />
          <TwoFactorRow onChange={secondFactorChanged} changed={rememberedChanged} />
          <EmailCodesRow onChange={secondFactorChanged} changed={rememberedChanged} />
        </SettingsGroup>

        <PasskeysSection onChange={secondFactorChanged} />

        {canSSH && (
          <SettingsGroup id="ssh-keys" title={t('SSH keys')} actions={<button type="button" className="button btn-sm" onClick={() => toggle('key')}><Icon name="plus" size="xs" /><span>{t('Add SSH key')}</span></button>}>
            <DataTable
              label={t('SSH keys')}
              rows={keys.data?.keys}
              loading={keys.loading}
              search={false}
              pageSize={0}
              rowKey={k => k.fingerprint}
              columns={[
                { key: 'fingerprint', header: t('Fingerprint'), primary: true, render: k => <Mono>{k.fingerprint}</Mono> },
                { key: 'comment', header: t('Comment'), render: k => k.comment || '—' },
                { key: 'added', header: t('Added'), render: k => k.added ? format.date(k.added) : '—', phone: false },
                { key: 'actions', header: '', sortable: false, searchable: false, align: 'end', width: '120px', render: k => <button type="button" className="button btn-sm danger stays" onClick={() => removeKey(k)}>{t('Remove')}</button> },
              ]}
              empty={<p className="data-none">{t('No SSH keys')}</p>}
            />
          </SettingsGroup>
        )}

        <SettingsGroup id="sessions" title={t('Signed-in devices')} actions={(signedIn?.length ?? 0) > 1 && <button type="button" className="button btn-sm" onClick={endOthers}>{t('Sign out elsewhere')}</button>}>
          <SessionsTable label={t('Signed-in devices')} rows={signedIn} loading={sessions.loading} onEnd={endSession} />
        </SettingsGroup>

        {tokens.length > 0 && <SettingsGroup title={t('Connection tokens')}><ConnectionTokensTable tokens={tokens} onEnd={endSession} /></SettingsGroup>}

        <RememberedDevicesSection changed={rememberedChanged} />

        <BrowserExtensionsSection changed={devicesChanged} onChange={() => void sessions.reload()} />
      </SettingsPage>

      {open === 'name' && <NameDialog name={name} onClose={close} onSaved={n => { setName(n); close() }} />}
      {open === 'password' && <PasswordDialog onClose={close} onSaved={() => { close(); void sessions.reload(); secondFactorChanged() }} />}
      {open === 'key' && <KeyDialog path="/ssh-keys" onClose={close} onAdded={async () => { close(); await keys.reload() }} />}
      {confirmDialog}
    </div>
  )
}

function NameDialog({ name: was, onClose, onSaved }: { name: string; onClose: () => void; onSaved: (name: string) => void }) {
  const { t } = useI18n()
  const [name, setName] = useState(was)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      await api.patch('/me', { display_name: name })
      toast(t('Saved'))
      onSaved(name.trim())
    } catch (err) {
      setError(errorText(err))
      setBusy(false)
    }
  }

  return (
    <Dialog title={t('Display name')} onClose={onClose}
      footer={(
        <>
          <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
          <button type="submit" form="name-form" className="button primary" disabled={busy || name === was}>{t('Save')}</button>
        </>
      )}>
      <form id="name-form" className="admin-form" onSubmit={e => void save(e)}>
        {error && <p className="operation-error" role="alert">{error}</p>}
        <Field label={t('Display name')} htmlFor="display-name">
          <input id="display-name" value={name} onChange={e => setName(e.target.value)} maxLength={64} autoComplete="name" />
        </Field>
      </form>
    </Dialog>
  )
}

function PasswordDialog({ onClose, onSaved }: { onClose: () => void; onSaved: () => void }) {
  const { t } = useI18n()
  const [pw, setPw] = useState({ current: '', next: '', again: '' })
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  async function save(e: FormEvent) {
    e.preventDefault()
    setError('')
    if (pw.next !== pw.again) {
      setError(t('The passwords differ.'))
      return
    }
    setBusy(true)
    try {
      await api.put('/me/password', { current_password: pw.current, new_password: pw.next })
      toast(t('Password changed. Your other sessions ended.'))
      onSaved()
    } catch (err) {
      setError(passwordProblem(err, t))
      setBusy(false)
    }
  }

  return (
    <Dialog title={t('Change password')} onClose={onClose}
      footer={(
        <>
          <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
          <button type="submit" form="password-form" className="button primary" disabled={busy || !pw.current || !pw.next || !pw.again}>{t('Change password')}</button>
        </>
      )}>
      <form id="password-form" className="admin-form" onSubmit={e => void save(e)}>
        {error && <p className="operation-error" role="alert">{error}</p>}
        <Field label={t('Current password')} htmlFor="pw-current">
          <input id="pw-current" type="password" value={pw.current} onChange={e => setPw({ ...pw, current: e.target.value })} autoComplete="current-password" required />
        </Field>
        <Field label={t('New password')} help={t('At least 10 characters.')} htmlFor="pw-new">
          <input id="pw-new" type="password" value={pw.next} onChange={e => setPw({ ...pw, next: e.target.value })} autoComplete="new-password" minLength={10} required />
        </Field>
        <Field label={t('New password again')} htmlFor="pw-again">
          <input id="pw-again" type="password" value={pw.again} onChange={e => setPw({ ...pw, again: e.target.value })} autoComplete="new-password" minLength={10} required />
        </Field>
      </form>
    </Dialog>
  )
}

// KeyDialog adds an SSH key: one's own (/ssh-keys), or an agent's, which takes a recent sign-in.
export function KeyDialog({ path, onClose, onAdded }: { path: string; onClose: () => void; onAdded: () => void | Promise<void> }) {
  const { t } = useI18n()
  const [key, setKey] = useState('')
  const [comment, setComment] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const again = useSignInAgain('key')

  async function add(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      await again.run(() => api.post(path, { key: key.trim(), comment: comment.trim() }))
      toast(t('SSH key added'))
      await onAdded()
    } catch (err) {
      setError(err instanceof ApiError && err.code === 'key.exists' ? t('This key belongs to someone else. Use your own.') : again.problem(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog title={t('Add SSH key')} onClose={onClose}
      footer={(
        <>
          <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
          <button type="submit" form="key-form" className="button primary" disabled={busy || !key.trim()}>{t('Add SSH key')}</button>
        </>
      )}>
      <form id="key-form" className="admin-form" onSubmit={e => void add(e)}>
        {error && <p className="operation-error" role="alert">{error}</p>}
        <Field label={t('Public key')} help={t('Such as the content of ~/.ssh/id_ed25519.pub, never a private key.')} htmlFor="key-line">
          <textarea id="key-line" className="mono-textarea" rows={4} value={key} autoFocus onChange={e => setKey(e.target.value)} required />
        </Field>
        <Field label={t('Comment')} htmlFor="key-comment">
          <input id="key-comment" value={comment} onChange={e => setComment(e.target.value)} maxLength={100} />
        </Field>
        {again.fields}
      </form>
    </Dialog>
  )
}
