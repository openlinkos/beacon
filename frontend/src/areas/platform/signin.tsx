// Signing in, over REST: the password (POST /sign-in), then, when the account has two-factor sign-in or
// the owner requires it, the code from the authenticator app or a recovery code (POST
// /sign-in/two-factor). Setting up an authenticator on the way shows its QR code and then the recovery
// codes, once. The session's cookie is set by the answer; the console then loads as usual.
import { useMemo, useState } from 'react'
import type { FormEvent, ReactNode } from 'react'
import { BeaconMark, Icon } from '../../icons'
import { api, ApiError } from '../../lib/api'
import { useI18n, useT } from '../../lib/i18n'
import { QRCode, RecoveryCodes } from './twofactor'

type Step = { status: 'signed_in' | 'two_factor' | 'two_factor_setup'; challenge?: string; secret?: string; otpauth_uri?: string; recovery_codes?: string[]; next?: string }

// AuthLayout is the frame of the pages people open before they are signed in (signing in, setting up,
// joining, a new password): Beacon beside the form.
export function AuthLayout({ title, children }: { title: string; children: ReactNode }) {
  const t = useT()
  return (
    <div className="auth-shell">
      <div className="auth-split">
        <aside className="auth-showcase">
          <div className="auth-showcase-top">
            <a href="/" className="auth-brand">
              <BeaconMark />
              <span>Beacon</span>
            </a>
            <a href="/" className="auth-home-link">
              <Icon name="home" size="xs" />
              <span>{t('Beacon home')}</span>
            </a>
          </div>
          <div className="auth-showcase-body">
            <span className="auth-pill">
              <span className="signal-dot" aria-hidden="true" />
              <span>{t('Operations infrastructure for people and AI agents')}</span>
            </span>
            <h2>Beacon</h2>
            <p>{t('Monitoring from many locations, an SSH channel, a password vault and a full audit log.')}</p>
            <ul className="auth-highlights">
              <li><Icon name="globe" size="sm" /><span>{t('Multi-location probing')}</span></li>
              <li><Icon name="terminal" size="sm" /><span>{t('5-min SSH certificates')}</span></li>
              <li><Icon name="layers" size="sm" /><span>{t('Native MCP + OAuth 2.1')}</span></li>
            </ul>
          </div>
        </aside>
        <div className="auth-card-col">
          <div className="auth-card">
            <div className="auth-card-head">
              <div className="auth-brand-inline"><BeaconMark /><span>Beacon</span></div>
              <h1>{title}</h1>
            </div>
            {children}
          </div>
        </div>
      </div>
    </div>
  )
}

// localNext keeps a next path on this site, else the console's start.
function localNext(raw: string | null): string {
  if (!raw || !raw.startsWith('/') || raw.startsWith('//') || /[\s\\]/.test(raw)) return '/workspace/'
  return raw
}

export function SignInPage({ next: rawNext }: { next: string | null }) {
  const { t } = useI18n()
  const next = useMemo(() => localNext(rawNext), [rawNext])
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [code, setCode] = useState('')
  const [step, setStep] = useState<Step | null>(null)
  const [codes, setCodes] = useState<string[] | null>(null)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  function problem(err: unknown): string {
    if (!(err instanceof ApiError)) return t('Signing in failed; try again.')
    switch (err.code) {
      case 'auth.bad_credentials': return t('Wrong username or password.')
      case 'auth.disabled': return t('This account is disabled; an owner can enable it.')
      case 'auth.too_many_failures': return t('Too many failed sign-ins; try again in a few minutes.')
      case 'auth.bad_code': return t('The code is wrong, or it was just used. Wait for the next code in your authenticator app, or use a recovery code.')
      case 'auth.challenge_expired': return t('The sign-in has expired; sign in again with your password.')
      default: return t('Signing in failed; try again.')
    }
  }

  function done(out: Step) {
    if (out.recovery_codes?.length) {
      setCodes(out.recovery_codes)
      return
    }
    location.assign(out.next || next)
  }

  async function submit(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      if (!step) {
        const out = await api.post<Step>('/sign-in', { username: username.trim().toLowerCase(), password, next })
        if (out.status === 'signed_in') done(out)
        else setStep(out)
      } else {
        const out = await api.post<Step>('/sign-in/two-factor', { challenge: step.challenge, code: code.trim(), next })
        done(out)
      }
    } catch (err) {
      setError(problem(err))
      if (err instanceof ApiError && err.code === 'auth.challenge_expired') {
        setStep(null)
        setCode('')
        setPassword('')
      }
    } finally {
      setBusy(false)
    }
  }

  let body
  if (codes) {
    body = (
      <>
        <p>{t('Keep these recovery codes somewhere safe. Each signs you in once if you lose your authenticator; they are not shown again.')}</p>
        <RecoveryCodes codes={codes} />
        <div className="form-actions">
          <button type="button" className="button primary" onClick={() => location.assign(next)}>{t('Continue')}</button>
        </div>
      </>
    )
  } else {
    body = (
      <form className="admin-form" onSubmit={e => void submit(e)} aria-busy={busy}>
        {!step && (
          <>
            <label className="field">
              <span>{t('Username')}</span>
              <input name="username" value={username} onChange={e => setUsername(e.target.value)} autoComplete="username" autoCapitalize="none" spellCheck={false} required maxLength={32} autoFocus />
            </label>
            <label className="field">
              <span>{t('Password')}</span>
              <input name="password" type="password" value={password} onChange={e => setPassword(e.target.value)} autoComplete="current-password" required maxLength={1024} />
            </label>
          </>
        )}
        {step && (
          <>
            <p>{step.status === 'two_factor_setup'
              ? t('The owner requires two-factor sign-in. Add this key to an authenticator app, then enter the code it shows.')
              : t('Enter the code from your authenticator app, or one of your recovery codes.')}</p>
            {step.status === 'two_factor_setup' && step.otpauth_uri && <QRCode text={step.otpauth_uri} secret={step.secret} />}
            <label className="field">
              <span>{t('Code')}</span>
              <input name="code" value={code} onChange={e => setCode(e.target.value)} autoComplete="one-time-code" inputMode="text" autoCapitalize="none" spellCheck={false} required maxLength={32} autoFocus />
            </label>
          </>
        )}
        <div className="form-actions">
          {step && <button type="button" className="button" onClick={() => { setStep(null); setCode(''); setError('') }}>{t('Back')}</button>}
          <button type="submit" className="button primary" disabled={busy}>{step ? t('Verify') : t('Sign in')}</button>
        </div>
      </form>
    )
  }

  return (
    <AuthLayout title={t('Sign in')}>
      {error && <p className="operation-error" role="alert">{error}</p>}
      {body}
    </AuthLayout>
  )
}
