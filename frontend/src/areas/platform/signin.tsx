// Signing in, over REST: the password (POST /sign-in), then, when the account has a second factor or
// the owner requires one, the code from the authenticator app or a recovery code, a passkey or security
// key (POST /sign-in/two-factor, after /sign-in/two-factor/options for a key), or a code sent by email
// (after /sign-in/two-factor/email, with method email), with the choice to remember this browser for 30
// days. Or a passkey alone (POST /sign-in/passkey/options, then
// /sign-in/passkey), which counts as both factors. Setting up an authenticator on the way shows its QR
// code and then the recovery codes, once. The session's cookie is set by the answer; the console then
// loads as usual.
import { useEffect, useMemo, useState } from 'react'
import type { FormEvent, ReactNode } from 'react'
import { BeaconMark, Icon } from '../../icons'
import { api, ApiError } from '../../lib/api'
import { useI18n, useT } from '../../lib/i18n'
import * as webauthn from '../../lib/webauthn'
import { emailCodeProblem, QRCode, RecoveryCodes } from './twofactor'

type Step = {
  status: 'signed_in' | 'two_factor' | 'two_factor_setup'
  challenge?: string
  methods?: ('totp' | 'security_key' | 'email')[]
  secret?: string
  otpauth_uri?: string
  recovery_codes?: string[]
  next?: string
}

type Options = { publicKey: webauthn.RequestOptionsJSON }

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
  const [remember, setRemember] = useState(false)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [emailSent, setEmailSent] = useState('') // where the email code went, masked
  const [byEmail, setByEmail] = useState(false) // the code entered is the one sent by email
  const canUseKeys = useMemo(() => webauthn.supported(), [])
  // A Beacon without accounts makes its first with a one-time link from beacon setup, not here.
  const [setupRequired, setSetupRequired] = useState(false)
  useEffect(() => {
    api.get<{ setup_required: boolean }>('/sign-in').then(out => setSetupRequired(out.setup_required), () => {})
  }, [])
  const methods = step?.status === 'two_factor' ? step.methods ?? ['totp'] : []
  const withEmail = methods.includes('email')
  const emailMode = withEmail && (byEmail || !methods.includes('totp'))
  const withCode = step !== null && (step.status === 'two_factor_setup' || methods.includes('totp') && !emailMode || emailMode && emailSent !== '')
  const withKey = methods.includes('security_key') && canUseKeys

  function problem(err: unknown): string {
    if (webauthn.cancelled(err)) return t('The browser did not use a key: it was cancelled, or it timed out.')
    if (!(err instanceof ApiError)) return t('Signing in failed; try again.')
    switch (err.code) {
      case 'auth.bad_credentials': return t('Wrong username or password.')
      case 'auth.disabled': return t('This account is disabled; an owner can enable it.')
      case 'auth.too_many_failures': return t('Too many failed sign-ins; try again in a few minutes.')
      case 'auth.bad_code': return emailMode ? t('The code is wrong; enter the latest code Beacon sent to your email.')
        : t('The code is wrong, or it was just used. Wait for the next code in your authenticator app, or use a recovery code.')
      case 'auth.code_expired': case 'two_factor.email_unavailable': case 'two_factor.email_too_soon': case 'two_factor.email_limit': case 'mail.queue_full':
        return emailCodeProblem(err, t) ?? t('Signing in failed; try again.')
      case 'auth.challenge_expired': return t('The sign-in has expired; sign in again with your password.')
      case 'auth.bad_key': return t('The passkey or security key was not accepted. Try again, or sign in another way.')
      case 'webauthn.challenge_expired': return t('The key took too long to answer; try again.')
      case 'webauthn.unavailable': return t('Passkeys are not set up on this Beacon: an owner sets its public URL first.')
      case 'webauthn.busy': return t('Too many passkey sign-ins are under way; try again in a few minutes.')
      default: return t('Signing in failed; try again.')
    }
  }

  function failed(err: unknown) {
    setError(problem(err))
    if (err instanceof ApiError && err.code === 'auth.challenge_expired') {
      reset()
      setPassword('')
    }
  }

  // reset goes back to the first step.
  function reset() {
    setStep(null)
    setCode('')
    setEmailSent('')
    setByEmail(false)
  }

  // sendEmailCode asks for a code by email for this sign-in's second step.
  async function sendEmailCode() {
    if (!step) return
    setBusy(true)
    setError('')
    try {
      const out = await api.post<{ email: string }>('/sign-in/two-factor/email', { challenge: step.challenge })
      setEmailSent(out.email)
      setByEmail(true)
      setCode('')
    } catch (err) {
      failed(err)
    } finally {
      setBusy(false)
    }
  }

  // withPasskey signs in with a passkey alone: the person picks one, and it verifies them.
  async function withPasskey() {
    setBusy(true)
    setError('')
    try {
      const options = await api.post<Options>('/sign-in/passkey/options')
      const credential = await webauthn.get(options.publicKey)
      done(await api.post<Step>('/sign-in/passkey', { credential, next }))
    } catch (err) {
      failed(err)
    } finally {
      setBusy(false)
    }
  }

  // withSecurityKey answers the second step with a passkey or a security key of the account's.
  async function withSecurityKey() {
    if (!step) return
    setBusy(true)
    setError('')
    try {
      const options = await api.post<Options>('/sign-in/two-factor/options', { challenge: step.challenge })
      const credential = await webauthn.get(options.publicKey)
      done(await api.post<Step>('/sign-in/two-factor', { challenge: step.challenge, credential, remember, next }))
    } catch (err) {
      failed(err)
    } finally {
      setBusy(false)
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
        const out = await api.post<Step>('/sign-in/two-factor', { challenge: step.challenge, code: code.trim(), method: emailMode ? 'email' : undefined, remember, next })
        done(out)
      }
    } catch (err) {
      failed(err)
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
              : emailMode && emailSent
                ? t('A code is on its way to {address}. It works for 10 minutes; only the latest one does.', { address: emailSent })
                : emailMode
                  ? t('Beacon can email a code to the address you confirmed. Ask for one, then enter it here.')
                  : withCode
                    ? t('Enter the code from your authenticator app, or one of your recovery codes.')
                    : t('Use your passkey or security key to finish signing in.')}</p>
            {step.status === 'two_factor_setup' && step.otpauth_uri && <QRCode text={step.otpauth_uri} secret={step.secret} />}
            {withCode && (
              <label className="field">
                <span>{emailMode ? t('Code sent to your email') : t('Code')}</span>
                <input name="code" value={code} onChange={e => setCode(e.target.value)} autoComplete="one-time-code" inputMode={emailMode ? 'numeric' : 'text'} autoCapitalize="none" spellCheck={false} required maxLength={32} autoFocus />
              </label>
            )}
            {withEmail && (
              <button type="button" className="button" onClick={() => void sendEmailCode()} disabled={busy}>
                <Icon name="mail" size="xs" /><span>{emailSent ? t('Send another code') : emailMode ? t('Email me a code') : t('Email me a code instead')}</span>
              </button>
            )}
            {emailMode && methods.includes('totp') && (
              <button type="button" className="button" onClick={() => { setByEmail(false); setCode('') }} disabled={busy}>
                <Icon name="key-square" size="xs" /><span>{t('Use my authenticator app instead')}</span>
              </button>
            )}
            {withKey && (
              <button type="button" className="button" onClick={() => void withSecurityKey()} disabled={busy}>
                <Icon name="key-round" size="xs" /><span>{t('Use a passkey or security key')}</span>
              </button>
            )}
            {methods.includes('security_key') && !canUseKeys && <p className="field-help">{t('This browser cannot use passkeys or security keys.')}</p>}
            <label className="choice">
              <input type="checkbox" checked={remember} onChange={e => setRemember(e.target.checked)} />
              <span>{t('Remember this device for 30 days')}</span>
            </label>
            <p className="field-help">{t('Your password is still asked here; only this step is skipped. Do not tick it on a shared computer.')}</p>
          </>
        )}
        <div className="form-actions">
          {step && <button type="button" className="button" onClick={() => { reset(); setError('') }}>{t('Back')}</button>}
          {(!step || withCode) && <button type="submit" className="button primary" disabled={busy}>{step ? t('Verify') : t('Sign in')}</button>}
        </div>
        {!step && canUseKeys && (
          <div className="form-actions">
            <button type="button" className="button" onClick={() => void withPasskey()} disabled={busy}>
              <Icon name="key-round" size="xs" /><span>{t('Sign in with a passkey')}</span>
            </button>
          </div>
        )}
      </form>
    )
  }

  return (
    <AuthLayout title={t('Sign in')}>
      {setupRequired && !step && !codes && (
        <div className="notice signin-setup" role="note">
          <Icon name="info" size="sm" />
          <div>
            <p>{t('Beacon has no accounts yet. The first, an owner, is made with a one-time link: on the machine Beacon runs on, run')}</p>
            <p><code>beacon setup</code></p>
            <p className="field-help">{t('In the reference deployment: {command}. Beacon also wrote a link to its log when it started.', { command: 'docker exec beacon beacon setup' })}</p>
          </div>
        </div>
      )}
      {error && <p className="operation-error" role="alert">{error}</p>}
      {body}
    </AuthLayout>
  )
}
