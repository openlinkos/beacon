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
import { useI18n } from '../../lib/i18n'
import { nextPage } from '../../lib/next'
import * as webauthn from '../../lib/webauthn'
import { CopyLine } from './parts'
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
// joining, a new password): the form on one card.
// A browser keeps the session's cookie, which is Secure, only over HTTPS or on this machine itself.
const keepsSessions = window.isSecureContext

export function AuthLayout({ title, children }: { title: string; children: ReactNode }) {
  const { t } = useI18n()
  return (
    <div className="auth-shell">
      <div className="auth-card">
        <div className="auth-card-head">
          <a href="/" className="auth-brand"><BeaconMark /><span>Beacon</span></a>
          <h1>{title}</h1>
        </div>
        {!keepsSessions && <p className="callout callout-warning" role="alert">{t('Open Beacon at an https:// address to sign in.')}</p>}
        {children}
      </div>
    </div>
  )
}

export function SignInPage({ next: rawNext }: { next: string | null }) {
  const { t } = useI18n()
  const next = useMemo(() => nextPage(rawNext), [rawNext])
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
  // Whoever is signed in goes straight on. A link from a chat comes here because the browser keeps the session's
  // cookie from another site's link; this page's own requests carry it.
  const [asking, setAsking] = useState(false)
  useEffect(() => {
    api.get('/me').then(() => location.replace(next), () => setAsking(true))
  }, [next])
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
    if (!(err instanceof ApiError)) return t('Signing in failed. Try again.')
    switch (err.code) {
      case 'auth.bad_credentials': return t('Wrong username or password.')
      case 'auth.disabled': return t('This account is disabled. Ask an owner to enable it.')
      case 'auth.too_many_failures': return t('Too many failed sign-ins. Try again in a few minutes.')
      case 'auth.bad_code': return emailMode ? t('The code is wrong. Enter the latest code sent to your email.')
        : t('The code is wrong or was just used. Wait for the next one, or use a recovery code.')
      case 'auth.code_expired': case 'two_factor.email_unavailable': case 'two_factor.email_too_soon': case 'two_factor.email_limit': case 'mail.queue_full':
        return emailCodeProblem(err, t) ?? t('Signing in failed. Try again.')
      case 'auth.challenge_expired': return t('The sign-in has expired. Sign in again.')
      case 'auth.bad_key': return t('The passkey was not accepted. Try again, or sign in another way.')
      case 'webauthn.challenge_expired': return t('The key took too long to answer. Try again.')
      case 'webauthn.unavailable': return t('Passkeys need the public address, which an owner sets in System settings.')
      case 'webauthn.busy': return t('Too many passkey sign-ins at once. Try again in a few minutes.')
      default: return t('Signing in failed. Try again.')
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

  if (!asking) return null
  let body
  if (codes) {
    body = (
      <>
        <p>{t('Keep these codes somewhere safe. Each works once, and they are not shown again.')}</p>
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
              ? t('Two-factor sign-in is required. Add this key to an authenticator app and enter its code.')
              : emailMode && emailSent
                ? t('Code sent to {address}. It works for 10 minutes.', { address: emailSent })
                : emailMode
                  ? t('Ask for a code by email, then enter it here.')
                  : withCode
                    ? t('Enter the code from your authenticator app, or one of your recovery codes.')
                    : t('Use your passkey to finish signing in.')}</p>
            {step.status === 'two_factor_setup' && step.otpauth_uri && <QRCode text={step.otpauth_uri} secret={step.secret} />}
            {withCode && (
              <label className="field">
                <span>{emailMode ? t('Email code') : t('Code')}</span>
                <input name="code" value={code} onChange={e => setCode(e.target.value)} autoComplete="one-time-code" inputMode={emailMode ? 'numeric' : 'text'} autoCapitalize="none" spellCheck={false} required maxLength={32} autoFocus />
              </label>
            )}
            {methods.includes('security_key') && !canUseKeys && <p className="field-help">{t('This browser cannot use passkeys.')}</p>}
            <label className="choice">
              <input type="checkbox" checked={remember} onChange={e => setRemember(e.target.checked)} />
              <span>{t('Remember this device for 30 days')}</span>
            </label>
            <p className="field-help">{t('Do not tick it on a shared computer.')}</p>
          </>
        )}
        <div className="form-actions">
          {(!step || withCode) && <button type="submit" className="button primary" disabled={busy}>{step ? t('Verify') : t('Sign in')}</button>}
          {step && withEmail && (
            <button type="button" className={'button' + (withCode ? '' : ' primary')} onClick={() => void sendEmailCode()} disabled={busy}>
              <Icon name="mail" size="xs" /><span>{emailSent ? t('Send another code') : emailMode ? t('Email a code') : t('Use an email code')}</span>
            </button>
          )}
          {step && emailMode && methods.includes('totp') && (
            <button type="button" className="button" onClick={() => { setByEmail(false); setCode('') }} disabled={busy}>
              <Icon name="key-square" size="xs" /><span>{t('Use authenticator app')}</span>
            </button>
          )}
          {(step ? withKey : canUseKeys) && (
            <button type="button" className={'button' + (step && !withCode && !withEmail ? ' primary' : '')} onClick={() => void (step ? withSecurityKey() : withPasskey())} disabled={busy}>
              <Icon name="key-round" size="xs" /><span>{t('Use a passkey')}</span>
            </button>
          )}
          {step && <button type="button" className="auth-back" onClick={() => { reset(); setError('') }}>{t('Back')}</button>}
        </div>
      </form>
    )
  }

  return (
    <AuthLayout title={t('Sign in')}>
      {setupRequired && !step && !codes && (
        <div className="signin-setup" role="note">
          <p>{t('No accounts yet. To make the first owner, run this on Beacon’s machine:')}</p>
          <CopyLine text="beacon setup" />
          <p className="field-help">{t('In Docker: {command}. The link is also in Beacon’s log.', { command: 'docker exec beacon beacon setup' })}</p>
        </div>
      )}
      {error && <p className="operation-error" role="alert">{error}</p>}
      {body}
    </AuthLayout>
  )
}
