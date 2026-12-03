// My account: the profile, the email address, the password (with the owner's password rules, and a note
// when the password no longer meets them), two-factor sign-in, email codes, passkeys and security keys,
// remembered devices, one's own SSH keys, the console sessions, the vault's lock and the browser
// extensions, as sections of one page (settings skeleton without the section list: it is one person's).
// All on REST: PATCH /me, /me/email/verify, PUT /me/password, /me/two-factor, /me/two-factor/email,
// /me/passkeys, /me/remembered-devices, /me/sessions, /ssh-keys, /vault/preferences.
import { useEffect, useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { api, ApiError, errorText, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { useCan, useMe } from '../../lib/session'
import { DataTable, Field, Modal, Mono, PageHeader, toast, useConfirm } from '../../ui'
import type { Column } from '../../ui'
import { VaultLockSection } from '../vault/lock'
import { EmailSection } from './email'
import { BrowserExtensionsSection } from './extension'
import { PasskeysSection, RememberedDevicesSection } from './passkeys'
import { minLength, PasswordRulesHelp, passwordProblemText, usePasswordProblem } from './passwordrules'
import { EmailCodesSection, TwoFactorSection } from './twofactor'

export type SessionRow = { id: string; kind?: string; name?: string; current: boolean; address?: string; user_agent?: string; method?: string; created: string; last_seen?: string; expires: string }
type Key = { key: string; fingerprint: string; comment?: string; added?: string }

// device says a user agent in a few words: the browser and the system.
export function device(ua = ''): string {
  const browser = /Edg\//.test(ua) ? 'Edge' : /Firefox\//.test(ua) ? 'Firefox' : /Chrome\//.test(ua) ? 'Chrome' : /Safari\//.test(ua) ? 'Safari' : ua.split(/[ /]/)[0] || '?'
  const system = /iPhone|iPad/.test(ua) ? 'iOS' : /Android/.test(ua) ? 'Android' : /Mac OS X/.test(ua) ? 'macOS' : /Windows/.test(ua) ? 'Windows' : /Linux/.test(ua) ? 'Linux' : ''
  return system ? `${browser} · ${system}` : browser
}

// roleName says a role in the console's words.
export function roleName(t: (s: string) => string, role?: string): string {
  return ({ viewer: t('Viewer'), oncall: t('On call'), operator: t('Operator'), owner: t('Owner') } as Record<string, string>)[role ?? ''] ?? (role || '')
}

export function useMethodName(): (m?: string) => string {
  const { t } = useI18n()
  return m => ({
    password: t('Password'), totp: t('Authenticator code'), recovery_code: t('Recovery code'), security_key: t('Security key'), passkey: t('Passkey'),
    email_code: t('Email code'),
    remembered_device: t('Remembered device'), token: t('Token'), public_key: t('SSH key'), approval: t('Approved in the console'),
  } as Record<string, string>)[m ?? ''] ?? (m || '')
}

export function SessionsTable({ rows, loading, onEnd, label }: { rows?: SessionRow[]; loading?: boolean; onEnd?: (s: SessionRow) => void; label: string }) {
  const { t, format } = useI18n()
  const methodName = useMethodName()
  const columns: Column<SessionRow>[] = [
    {
      key: 'device', header: t('Device'), primary: true, value: s => s.kind === 'extension' ? s.name ?? '' : device(s.user_agent),
      render: s => (
        <span className="session-device">
          <strong>{s.kind === 'extension' ? s.name : device(s.user_agent)}</strong>
          {s.kind === 'extension' && <span className="state-pill" data-tone="info">{t('Browser extension')}</span>}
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
      render: s => s.current ? null : <button type="button" className="button btn-sm" onClick={() => onEnd(s)}>{t('Sign out')}</button>,
    })
  }
  // This session first, then the newest: ten to a page, as someone signed in from scripts has many.
  const sorted = rows && [...rows].sort((a, b) => Number(b.current) - Number(a.current) || Date.parse(b.created) - Date.parse(a.created))
  return <DataTable label={label} rows={sorted} loading={loading} columns={columns} rowKey={s => s.id} search={false} pageSize={10} />
}

function passwordProblem(err: unknown, t: (s: string) => string, rules: (err: unknown) => string | null): string {
  if (err instanceof ApiError) {
    if (err.code === 'auth.bad_password') return t('The current password is wrong.')
    if (err.code === 'password.weak') return err.message.includes('shorter') ? t('Use at least 10 characters.') : err.message.includes('username') ? t('The password cannot be the username.') : t('That password is one of the commonest; choose another.')
    if (err.code === 'auth.too_many_failures') return t('Too many failed sign-ins; try again in a few minutes.')
  }
  return passwordProblemText(rules, err)
}

export function AccountPage() {
  const { t, format } = useI18n()
  const me = useMe()
  const canSSH = useCan('machines:ssh')
  const sessions = useResource<{ sessions: SessionRow[] }>(me.kind === 'person' ? '/me/sessions' : null, { interval: 60_000 })
  const keys = useResource<{ keys: Key[] }>(canSSH ? '/ssh-keys' : null)
  const [confirm, confirmDialog] = useConfirm()
  const [displayName, setDisplayName] = useState(me.display_name ?? '')
  const [pw, setPw] = useState({ current: '', next: '', again: '' })
  const [pwError, setPwError] = useState('')
  const [keyForm, setKeyForm] = useState<{ key: string; comment: string } | null>(null)
  const [keyError, setKeyError] = useState('')
  const [devicesChanged, setDevicesChanged] = useState(0)
  const [rememberedChanged, setRememberedChanged] = useState(0)
  const secondFactorChanged = () => setRememberedChanged(n => n + 1)
  const rulesProblem = usePasswordProblem()
  const [renewed, setRenewed] = useState(false)

  useEffect(() => { if (location.hash) document.getElementById(location.hash.slice(1))?.scrollIntoView() }, [])

  if (me.kind !== 'person') {
    return (
      <div className="page-stack">
        <PageHeader title={t('My account')} />
        <p>{t('You signed in with a token, {name}. People sign in with an account: an owner invites you from People, or with beacon user invite on the host.', { name: me.name })}</p>
      </div>
    )
  }

  async function saveProfile(e: FormEvent) {
    e.preventDefault()
    try {
      await api.patch('/me', { display_name: displayName })
      toast(t('Saved'))
    } catch (err) {
      toast(errorText(err), 'danger')
    }
  }

  async function changePassword(e: FormEvent) {
    e.preventDefault()
    setPwError('')
    if (pw.next !== pw.again) {
      setPwError(t('The passwords differ.'))
      return
    }
    try {
      await api.put('/me/password', { current_password: pw.current, new_password: pw.next })
      setPw({ current: '', next: '', again: '' })
      setRenewed(true)
      toast(t('Password changed; your other sessions ended.'))
      void sessions.reload()
      secondFactorChanged()
    } catch (err) {
      setPwError(passwordProblem(err, t, rulesProblem))
    }
  }

  function endSession(s: SessionRow) {
    confirm({
      title: t('Sign out of {device}?', { device: s.kind === 'extension' ? s.name ?? '' : device(s.user_agent) }),
      consequence: t('That browser has to sign in again.'),
      confirmLabel: t('Sign out'),
      run: async () => {
        await api.del('/me/sessions/' + encodeURIComponent(s.id))
        await sessions.reload()
        if (s.kind === 'extension') setDevicesChanged(n => n + 1)
      },
    })
  }

  function endOthers() {
    confirm({
      title: t('Sign out everywhere else?'),
      consequence: t('Every other browser signed in as you has to sign in again. This one stays.'),
      confirmLabel: t('Sign out everywhere else'),
      run: async () => {
        const out = await api.del<{ ended: number }>('/me/sessions')
        toast(t('{count} sessions ended', { count: out.ended }))
        await sessions.reload()
      },
    })
  }

  async function addKey(e: FormEvent) {
    e.preventDefault()
    if (!keyForm) return
    setKeyError('')
    try {
      await api.post('/ssh-keys', { key: keyForm.key.trim(), comment: keyForm.comment.trim() })
      setKeyForm(null)
      toast(t('SSH key added'))
      await keys.reload()
    } catch (err) {
      setKeyError(err instanceof ApiError && err.code === 'key.exists' ? t('This key is registered to someone else already; use a key of your own.') : errorText(err))
    }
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

  const others = (sessions.data?.sessions ?? []).filter(s => !s.current).length

  return (
    <div className="page-stack settings-width">
      <PageHeader title={t('My account')} subtitle={t('{username} · {role}', { username: me.username ?? '', role: roleName(t, me.role) })} />

      <section className="page-section" id="profile">
        <div className="section-heading"><h2>{t('Profile')}</h2></div>
        <form className="admin-form" onSubmit={e => void saveProfile(e)}>
          <Field label={t('Display name')} help={t('How the console shows you; the audit log keeps your username, {username}.', { username: me.username ?? '' })} htmlFor="display-name">
            <input id="display-name" value={displayName} onChange={e => setDisplayName(e.target.value)} maxLength={64} autoComplete="name" />
          </Field>
          <div className="form-actions">
            <button type="submit" className="button primary" disabled={displayName === (me.display_name ?? '')}>{t('Save')}</button>
          </div>
        </form>
      </section>

      <EmailSection />

      <section className="page-section" id="password">
        <div className="section-heading"><h2>{t('Password')}</h2></div>
        {me.password_below_rules && !renewed && (
          <p className="notice" role="status">
            <Icon name="triangle-alert" size="sm" />
            <span>{t('Your password does not meet the password rules an owner set since it was chosen. It still works; change it below.')}</span>
          </p>
        )}
        <form className="admin-form" onSubmit={e => void changePassword(e)}>
          {pwError && <p className="operation-error" role="alert">{pwError}</p>}
          <Field label={t('Current password')} htmlFor="pw-current">
            <input id="pw-current" type="password" value={pw.current} onChange={e => setPw({ ...pw, current: e.target.value })} autoComplete="current-password" required />
          </Field>
          <div className="form-grid">
            <Field label={t('New password')} help={<PasswordRulesHelp rules={me.password_rules} />} htmlFor="pw-new">
              <input id="pw-new" type="password" value={pw.next} onChange={e => setPw({ ...pw, next: e.target.value })} autoComplete="new-password" minLength={minLength(me.password_rules)} required />
            </Field>
            <Field label={t('New password again')} htmlFor="pw-again">
              <input id="pw-again" type="password" value={pw.again} onChange={e => setPw({ ...pw, again: e.target.value })} autoComplete="new-password" minLength={minLength(me.password_rules)} required />
            </Field>
          </div>
          <div className="form-actions">
            <button type="submit" className="button primary" disabled={!pw.current || !pw.next}>{t('Change password')}</button>
          </div>
        </form>
      </section>

      <TwoFactorSection onChange={secondFactorChanged} changed={rememberedChanged} />

      <EmailCodesSection onChange={secondFactorChanged} changed={rememberedChanged} />

      <PasskeysSection onChange={secondFactorChanged} />

      <RememberedDevicesSection changed={rememberedChanged} />

      <section className="page-section account-keys" id="ssh-keys">
        <div className="section-heading">
          <h2>{t('SSH keys')}</h2>
          {canSSH && (
            <button type="button" className="button btn-sm" onClick={() => { setKeyError(''); setKeyForm({ key: '', comment: '' }) }}>
              <Icon name="plus" size="xs" /><span>{t('Add SSH key')}</span>
            </button>
          )}
        </div>
        {!canSSH ? <p className="field-help">{t('Your role does not reach machines, so you have no SSH keys here.')}</p> : (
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
              { key: 'actions', header: '', sortable: false, searchable: false, align: 'end', width: '120px', render: k => <button type="button" className="button btn-sm danger" onClick={() => removeKey(k)}>{t('Remove')}</button> },
            ]}
            empty={<p className="field-help">{t('No SSH keys of yours yet. With one, your own ssh, scp and rsync reach machines through Beacon.')}</p>}
          />
        )}
      </section>

      <section className="page-section" id="sessions">
        <div className="section-heading">
          <h2>{t('Sessions')}</h2>
          {others > 0 && <button type="button" className="button btn-sm" onClick={endOthers}>{t('Sign out everywhere else')}</button>}
        </div>
        <SessionsTable label={t('Sessions')} rows={sessions.data?.sessions} loading={sessions.loading} onEnd={endSession} />
      </section>

      {me.features.vault && <VaultLockSection />}

      <BrowserExtensionsSection changed={devicesChanged} onChange={() => void sessions.reload()} />

      <Modal
        open={keyForm !== null}
        title={t('Add SSH key')}
        onClose={() => setKeyForm(null)}
        footer={(
          <>
            <button type="button" className="button" onClick={() => setKeyForm(null)}>{t('Cancel')}</button>
            <button type="submit" form="key-form" className="button primary" disabled={!keyForm?.key.trim()}>{t('Add SSH key')}</button>
          </>
        )}
      >
        {keyForm && (
          <form id="key-form" className="admin-form" onSubmit={e => void addKey(e)}>
            {keyError && <p className="operation-error" role="alert">{keyError}</p>}
            <Field label={t('Public key')} help={t('An authorized_keys line, such as the content of ~/.ssh/id_ed25519.pub; never a private key.')} htmlFor="key-line">
              <textarea id="key-line" className="mono-textarea" rows={4} value={keyForm.key} onChange={e => setKeyForm({ ...keyForm, key: e.target.value })} required />
            </Field>
            <Field label={t('Comment')} htmlFor="key-comment">
              <input id="key-comment" value={keyForm.comment} onChange={e => setKeyForm({ ...keyForm, comment: e.target.value })} maxLength={100} />
            </Field>
          </form>
        )}
      </Modal>
      {confirmDialog}
    </div>
  )
}
