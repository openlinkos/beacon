// The pages a one-time link opens, before anyone is signed in: setting Beacon up with its first owner
// (/setup, from beacon setup), joining with an invitation (/join), choosing a new password with a reset
// link (/reset) and confirming an email address (/verify). Each reads what its link is for (GET
// /api/v1/links/{code}) and uses it (POST), which signs the person in, or sends them to sign in when their
// account has two-factor sign-in; confirming an address signs nobody in. Setting Beacon up asks for the
// install's language and time zone too, those of the browser unless the person changes them, where it was
// not given its own (choose).
import { useState } from 'react'
import type { FormEvent } from 'react'
import { api, ApiError, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { Link } from '../../lib/router'
import { roleName } from '../../lib/session'
import { timeZoneNamed } from '../../lib/timezone'
import { AuthLayout } from './signin'

type LinkInfo = { kind: 'setup' | 'invite' | 'reset' | 'verify'; role?: string; note?: string; invited_by?: string; user?: string; email?: string; expires: string; tokens?: string[]; choose?: ('language' | 'timezone')[] }

type LinkRoute = 'setup' | 'join' | 'reset' | 'verify'

// The browser's language, the first of its languages Beacon speaks, else English; and its time zone.
function browserLanguage(): string {
  return (navigator.languages ?? [navigator.language]).map(l => l.toLowerCase().split('-')[0]).find(l => l === 'zh' || l === 'en') ?? 'en'
}

function browserTimeZone(): string {
  try {
    return timeZoneNamed(Intl.DateTimeFormat().resolvedOptions().timeZone) || 'UTC'
  } catch {
    return 'UTC'
  }
}

export function LinkPage({ route, code }: { route: LinkRoute; code: string }) {
  const { t, languages } = useI18n()
  const link = useResource<LinkInfo>(code ? '/links/' + encodeURIComponent(code) : null)
  const [username, setUsername] = useState('')
  const [displayName, setDisplayName] = useState('')
  const [password, setPassword] = useState('')
  const [again, setAgain] = useState('')
  const [revoke, setRevoke] = useState(false)
  const [language, setLanguage] = useState(browserLanguage)
  const [timezone, setTimezone] = useState(browserTimeZone)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [confirmed, setConfirmed] = useState(false)

  const heading = { setup: t('Set Beacon up'), join: t('Join Beacon'), reset: t('Choose a new password'), verify: t('Confirm your email address') }[route]

  function problem(err: unknown): string {
    const code = err instanceof ApiError ? err.code : ''
    switch (code) {
      case 'link.not_found': return route === 'verify' ? t('This link does not work: it was used already, the address changed since, or it is wrong.')
        : t('This link does not work: it was used already, or it is wrong. Ask an owner for a new one.')
      case 'link.expired': return route === 'setup' ? t('This link has expired. Run beacon setup to make a new one.')
        : route === 'verify' ? t('This link has expired: sign in and send a new one from My account.') : t('This link has expired. Ask an owner for a new one.')
      case 'link.withdrawn': return t('This link no longer works. Ask an owner for a new one.')
      case 'setup.done': return t('Beacon is set up already: sign in, or ask an owner for an invitation.')
      case 'user.bad_username': return t('2 to 32 lower-case letters, digits, dots, dashes or underscores, starting with a letter or digit.')
      case 'user.reserved': return t('That username is reserved. Choose another.')
      case 'user.exists': return t('That username is taken. Choose another.')
      case 'bad_input': return t('The display name is at most 64 characters.')
      case 'password.weak': return t('At least 10 characters, not your username or a common password.')
      case 'auth.too_many_failures': return t('Too many failed sign-ins. Try again in a few minutes.')
      case 'audit.not_recorded': return t('Nothing changed: the audit log cannot be written now. Try again later.')
    }
    return t('That did not work. Beacon’s log says why.')
  }

  async function submit(e: FormEvent) {
    e.preventDefault()
    setError('')
    if (password !== again) {
      setError(t('The passwords differ.'))
      return
    }
    const chosen: { language?: string; timezone?: string } = {}
    if (info?.choose?.includes('language')) chosen.language = language
    if (info?.choose?.includes('timezone')) {
      chosen.timezone = timeZoneNamed(timezone)
      if (!chosen.timezone) {
        setError(t('No time zone is called {name}.', { name: timezone }))
        return
      }
    }
    setBusy(true)
    try {
      const body = info?.kind === 'reset'
        ? { password, revoke_tokens: revoke }
        : { username: username.trim().toLowerCase(), display_name: displayName, password, ...chosen }
      const out = await api.post<{ status: string }>('/links/' + encodeURIComponent(code), body)
      location.assign(out.status === 'signed_in' ? '/workspace/' : '/workspace/sign-in')
    } catch (err) {
      setError(problem(err))
      if (err instanceof ApiError && err.status === 410) void link.reload()
    } finally {
      setBusy(false)
    }
  }

  async function confirmAddress() {
    setError('')
    setBusy(true)
    try {
      await api.post('/links/' + encodeURIComponent(code), {})
      setConfirmed(true)
    } catch (err) {
      setError(problem(err))
      if (err instanceof ApiError && err.status === 410) void link.reload()
    } finally {
      setBusy(false)
    }
  }

  const info = link.data
  if (confirmed) {
    return (
      <AuthLayout title={heading}>
        <p>{t('{address} is confirmed for {user}.', { user: info?.user ?? '', address: info?.email ?? '' })}</p>
        <Link className="button primary" href="/workspace/">{t('Open Beacon')}</Link>
      </AuthLayout>
    )
  }
  if (!code || (link.error && !info)) {
    return (
      <AuthLayout title={heading}>
        <p className="operation-error" role="alert">{code ? problem(link.error) : problem(new ApiError(404, 'link.not_found', ''))}</p>
        <Link className="button primary" href="/workspace/sign-in">{t('Sign in')}</Link>
      </AuthLayout>
    )
  }
  if (!info) return <AuthLayout title={heading}><p className="muted-text">{t('Loading…')}</p></AuthLayout>
  if (info.kind === 'verify') {
    return (
      <AuthLayout title={heading}>
        <p>{t('Confirm that {address} is the email address of {user}.', { address: info.email ?? '', user: info.user ?? '' })}</p>
        {error && <p className="operation-error" role="alert">{error}</p>}
        <div className="form-actions">
          <button type="button" className="button primary" disabled={busy} onClick={() => void confirmAddress()}>{t('Confirm the address')}</button>
        </div>
      </AuthLayout>
    )
  }

  let intro = ''
  if (info.kind === 'setup') intro = t('Make the first account, an owner.')
  else if (info.kind === 'invite') intro = t('{by} invites you as {role}.', { by: info.invited_by ?? '', role: roleName(t, info.role) })
  else intro = t('For {user}. This signs the account out everywhere and removes its SSH keys.', { user: info.user ?? '' })

  return (
    <AuthLayout title={heading}>
      <p>{intro}</p>
      {info.note && <p className="field-help">{info.note}</p>}
      {info.kind === 'invite' && info.email && <p className="field-help">{t('Joining with this link makes {address} your confirmed email address.', { address: info.email })}</p>}
      {error && <p className="operation-error" role="alert">{error}</p>}
      <form className="admin-form" onSubmit={e => void submit(e)} aria-busy={busy}>
        {info.kind !== 'reset' && (
          <>
            <label className="field">
              <span>{t('Username')}</span>
              <input name="username" value={username} onChange={e => setUsername(e.target.value)} autoComplete="username" autoCapitalize="none" spellCheck={false} required minLength={2} maxLength={32} autoFocus />
              <small>{t('2 to 32 lower-case letters, digits, dots, dashes or underscores. It cannot change later.')}</small>
            </label>
            <label className="field">
              <span>{t('Display name')}</span>
              <input name="display_name" value={displayName} onChange={e => setDisplayName(e.target.value)} autoComplete="name" maxLength={64} />
            </label>
          </>
        )}
        <label className="field">
          <span>{info.kind === 'reset' ? t('New password') : t('Password')}</span>
          <input name="password" type="password" value={password} onChange={e => setPassword(e.target.value)} autoComplete="new-password" required minLength={10} maxLength={1024} autoFocus={info.kind === 'reset'} />
          <small>{t('At least 10 characters, not your username or a common password.')}</small>
        </label>
        <label className="field">
          <span>{t('Password again')}</span>
          <input name="again" type="password" value={again} onChange={e => setAgain(e.target.value)} autoComplete="new-password" required minLength={10} maxLength={1024} />
        </label>
        {info.choose?.includes('language') && (
          <label className="field">
            <span>{t('Language')}</span>
            <select name="language" value={language} onChange={e => setLanguage(e.target.value)}>
              {languages.map(l => <option key={l.code} value={l.code}>{l.name}</option>)}
            </select>
            <small>{t('For alerts and messages.')}</small>
          </label>
        )}
        {info.choose?.includes('timezone') && (
          <label className="field">
            <span>{t('Time zone')}</span>
            <input name="timezone" value={timezone} onChange={e => setTimezone(e.target.value)} autoComplete="off" autoCapitalize="none" spellCheck={false} required />
            <small>{t('Such as Asia/Shanghai or Europe/London.')}</small>
          </label>
        )}
        {info.kind === 'reset' && info.tokens?.length ? (
          <label className="choice">
            <input type="checkbox" checked={revoke} onChange={e => setRevoke(e.target.checked)} />
            <span>{t('Also revoke its agents’ tokens {tokens}', { tokens: info.tokens.join(', ') })}</span>
          </label>
        ) : null}
        <div className="form-actions">
          <button type="submit" className="button primary" disabled={busy}>
            {{ setup: t('Set Beacon up'), invite: t('Join'), reset: t('Change the password'), verify: '' }[info.kind]}
          </button>
        </div>
      </form>
    </AuthLayout>
  )
}
