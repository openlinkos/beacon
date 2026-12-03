// Two-factor sign-in on My account: its state, setting up an authenticator (password, QR code, first
// code, recovery codes), new recovery codes, turning it off; and email codes, turned on with a code
// sent to the confirmed address (POST /me/two-factor/email, then /confirm) and off again. The QR code is
// drawn here, from the otpauth URI the API gives, so the secret never leaves the browser for a picture.
// SecondFactorCode is the code every form that asks for the password again takes: the authenticator's,
// a recovery code, or one sent by email for this session (POST /sign-in/confirm/email).
import { useEffect, useMemo, useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { api, ApiError, errorText, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { encode, svgPath } from '../../lib/qr'
import { copyText, Field, Modal, toast } from '../../ui'

export type TwoFactorStatus = {
  enabled: boolean
  since?: string
  recovery_codes_left: number
  security_keys?: number
  email_codes?: boolean
  email_codes_since?: string
  email_codes_available?: boolean
  required: boolean
}

// needsCode reports whether entering the password again takes a code too: with an authenticator app or
// email codes.
export function needsCode(s?: TwoFactorStatus | null): boolean {
  return !!s && (s.enabled || !!s.email_codes)
}

export function QRCode({ text, secret }: { text: string; secret?: string }) {
  const { t } = useI18n()
  const qr = useMemo(() => svgPath(encode(text)), [text])
  return (
    <div className="qr-block">
      <svg className="qr-code" viewBox={`0 0 ${qr.size} ${qr.size}`} role="img" aria-label={t('QR code for an authenticator app')} shapeRendering="crispEdges">
        <rect width={qr.size} height={qr.size} fill="#fff" />
        <path d={qr.path} fill="#000" />
      </svg>
      {secret && (
        <div className="qr-secret">
          <small>{t('Or type this key into the app')}</small>
          <code>{secret.replace(/(.{4})/g, '$1 ').trim()}</code>
          <button type="button" className="button btn-sm" onClick={() => void copyText(secret, t('Copied'), true)}>
            <Icon name="copy" size="xs" /><span>{t('Copy')}</span>
          </button>
        </div>
      )}
    </div>
  )
}

export function RecoveryCodes({ codes }: { codes: string[] }) {
  const { t } = useI18n()
  return (
    <div className="recovery-codes">
      <ol>{codes.map(c => <li key={c}><code>{c}</code></li>)}</ol>
      <button type="button" className="button btn-sm" onClick={() => void copyText(codes.join('\n'), t('Copied'), true)}>
        <Icon name="copy" size="xs" /><span>{t('Copy the codes')}</span>
      </button>
    </div>
  )
}

// emailCodeProblem says why an email code was not sent or not taken; null for anything else.
export function emailCodeProblem(err: unknown, t: (s: string) => string): string | null {
  if (!(err instanceof ApiError)) return null
  switch (err.code) {
    case 'auth.code_expired': return t('The code has expired or was used; ask for a new one.')
    case 'two_factor.email_unavailable': return t('Email codes cannot be sent now: Beacon has no mail server, or your address is not confirmed. Sign in another way, or ask an owner to reset your two-factor sign-in.')
    case 'two_factor.email_too_soon': return t('A code was sent moments ago; wait for it, or ask again in half a minute.')
    case 'two_factor.email_limit': return t('As many codes were sent as Beacon sends at a time; wait ten minutes, or sign in again with your password.')
    case 'two_factor.email_off': return t('Email codes are not on for your account.')
    case 'mail.off': return t('No mail server is set: an owner sets one in Settings › Email.')
    case 'mail.no_address': return t('Email codes need an address you confirmed: add yours under Email address and open the link Beacon sends there.')
    case 'mail.queue_full': return t('Too many messages are waiting for the mail server; try again later.')
  }
  return null
}

// codeError says why a password and code were not taken.
export function codeError(err: unknown, t: (s: string) => string): string {
  const email = emailCodeProblem(err, t)
  if (email) return email
  if (!(err instanceof ApiError)) return t('Request failed')
  switch (err.code) {
    case 'auth.bad_password': return t('The password is wrong.')
    case 'auth.bad_code': return t('The code is wrong, or it was just used. Use the current code from your authenticator app, a recovery code, or the latest code Beacon emailed you.')
    case 'two_factor.required': return t('The owner requires two-factor sign-in, so your last second factor stays; add another first.')
    case 'two_factor.not_pending': return t('The new authenticator waited too long; set it up again.')
    case 'auth.too_many_failures': return t('Too many failed sign-ins; try again in a few minutes.')
    default: return errorText(err)
  }
}

// SecondFactorCode is the code a sensitive action asks for with the password, as the person signs in:
// from their authenticator app, a recovery code, or one Beacon emails them for this session. It shows
// nothing for someone who signs in without codes.
export function SecondFactorCode({ id, status, value, onChange }: { id: string; status?: TwoFactorStatus | null; value: string; onChange: (v: string) => void }) {
  const { t } = useI18n()
  const [sentTo, setSentTo] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  if (!needsCode(status)) return null

  async function send() {
    setBusy(true)
    setError('')
    try {
      const out = await api.post<{ email: string }>('/sign-in/confirm/email')
      setSentTo(out.email)
    } catch (err) {
      setError(emailCodeProblem(err, t) ?? errorText(err))
    } finally {
      setBusy(false)
    }
  }

  const label = status?.enabled && status.email_codes ? t('Code from your authenticator, a recovery code, or a code by email')
    : status?.enabled ? t('Code from your authenticator, or a recovery code') : t('Code sent to your email')
  return (
    <>
      <Field label={label} htmlFor={id} error={error || undefined}
        help={sentTo ? t('A code is on its way to {address}. It works for 10 minutes; only the latest one does.', { address: sentTo }) : undefined}>
        <input id={id} value={value} onChange={e => onChange(e.target.value)} autoComplete="one-time-code" autoCapitalize="none" spellCheck={false} required maxLength={32} />
      </Field>
      {status?.email_codes && (
        <div className="form-actions">
          <button type="button" className="button btn-sm" onClick={() => void send()} disabled={busy}>
            <Icon name="mail" size="xs" /><span>{sentTo ? t('Send another code') : t('Email me a code')}</span>
          </button>
        </div>
      )}
    </>
  )
}

type Flow = 'enable' | 'replace' | 'codes' | 'disable' | null

// TwoFactorSection is the authenticator app on My account; onChange runs after a change, which may have
// forgotten the remembered devices, and changed reloads it after a key was added or removed.
export function TwoFactorSection({ onChange, changed = 0 }: { onChange?: () => void; changed?: number }) {
  const { t, format } = useI18n()
  const status = useResource<TwoFactorStatus>('/me/two-factor')
  const reload = status.reload
  useEffect(() => { if (changed) void reload() }, [changed, reload])
  const [flow, setFlow] = useState<Flow>(null)
  const [password, setPassword] = useState('')
  const [code, setCode] = useState('')
  const [setup, setSetup] = useState<{ secret: string; otpauth_uri: string } | null>(null)
  const [codes, setCodes] = useState<string[] | null>(null)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const s = status.data

  function close() {
    setFlow(null); setPassword(''); setCode(''); setSetup(null); setCodes(null); setError('')
    void status.reload()
    onChange?.()
  }

  async function submit(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      if ((flow === 'enable' || flow === 'replace') && !setup) {
        setSetup(await api.post<{ secret: string; otpauth_uri: string }>('/me/two-factor', { password, code: code.trim() }))
        setCode('')
      } else if (flow === 'enable' || flow === 'replace') {
        const out = await api.post<{ recovery_codes: string[] }>('/me/two-factor/confirm', { code: code.trim() })
        setCodes(out.recovery_codes)
        toast(t('Two-factor sign-in is on'))
      } else if (flow === 'codes') {
        const out = await api.post<{ recovery_codes: string[] }>('/me/two-factor/recovery-codes', { password, code: code.trim() })
        setCodes(out.recovery_codes)
      } else if (flow === 'disable') {
        await api.del('/me/two-factor', undefined, { password, code: code.trim() })
        toast(t('Two-factor sign-in is off'))
        close()
      }
    } catch (err) {
      setError(codeError(err, t))
    } finally {
      setBusy(false)
    }
  }

  const titles: Record<Exclude<Flow, null>, string> = {
    enable: t('Set up two-factor sign-in'),
    replace: t('Move to a new authenticator'),
    codes: t('New recovery codes'),
    disable: t('Turn two-factor sign-in off'),
  }
  const others = (s?.security_keys ?? 0) > 0 || !!s?.email_codes

  return (
    <section className="page-section" id="two-factor">
      <div className="section-heading">
        <h2>{t('Two-factor sign-in')}</h2>
        <div className="page-actions">
          {s && !s.enabled && <button type="button" className="button primary btn-sm" onClick={() => setFlow('enable')}>{t('Set up')}</button>}
          {s?.enabled && (
            <>
              <button type="button" className="button btn-sm" onClick={() => setFlow('codes')}>{t('New recovery codes')}</button>
              <button type="button" className="button btn-sm" onClick={() => setFlow('replace')}>{t('New authenticator')}</button>
              {(!s.required || others) && <button type="button" className="button btn-sm danger" onClick={() => setFlow('disable')}>{t('Turn off')}</button>}
            </>
          )}
        </div>
      </div>
      {s && (
        <p className="field-help">
          {s.enabled
            ? t('On since {date}. {count} recovery codes left.', { date: s.since ? format.date(s.since) : '', count: s.recovery_codes_left })
            : others
              ? t('No authenticator app: your passkeys, security keys or email codes are your second step. An app adds recovery codes, in case you lose them.')
              : t('Off: you sign in with your password alone. With it on, you also enter a code from an authenticator app.')}
          {s.required && ' ' + t('The owner requires it of everyone.')}
        </p>
      )}
      <Modal
        open={flow !== null}
        title={flow ? titles[flow] : ''}
        onClose={close}
        footer={codes
          ? <button type="button" className="button primary" onClick={close}>{t('Done')}</button>
          : (
            <>
              <button type="button" className="button" onClick={close}>{t('Cancel')}</button>
              <button type="submit" form="two-factor-form" className={flow === 'disable' ? 'button danger' : 'button primary'} disabled={busy}>
                {flow === 'disable' ? t('Turn off') : setup || flow === 'codes' ? t('Confirm') : t('Continue')}
              </button>
            </>
          )}
      >
        {codes ? (
          <>
            <p>{t('Keep these recovery codes somewhere safe. Each signs you in once if you lose your authenticator; they are not shown again.')}</p>
            <RecoveryCodes codes={codes} />
          </>
        ) : (
          <form id="two-factor-form" className="admin-form" onSubmit={e => void submit(e)}>
            {error && <p className="operation-error" role="alert">{error}</p>}
            {!setup && (
              <>
                <Field label={t('Your password')} htmlFor="tf-password">
                  <input id="tf-password" type="password" value={password} onChange={e => setPassword(e.target.value)} autoComplete="current-password" required autoFocus />
                </Field>
                <SecondFactorCode id="tf-code" status={s} value={code} onChange={setCode} />
              </>
            )}
            {setup && (
              <>
                <p>{t('Scan this code with your authenticator app, then enter the six digits it shows.')}</p>
                <QRCode text={setup.otpauth_uri} secret={setup.secret} />
                <Field label={t('Code from the new authenticator')} htmlFor="tf-new-code">
                  <input id="tf-new-code" value={code} onChange={e => setCode(e.target.value)} autoComplete="one-time-code" autoCapitalize="none" spellCheck={false} required maxLength={32} />
                </Field>
              </>
            )}
          </form>
        )}
      </Modal>
    </section>
  )
}

type EmailFlow = { action: 'on' | 'off'; confirming: boolean; sentTo: string } | null

// EmailCodesSection is email codes on My account: turning them on sends a code to the confirmed address,
// which the person enters, so that only a mailbox that works turns them on. Both ways take a recent
// sign-in: when the API asks for one (auth.recent_sign_in), the password and a code are asked here and
// the change goes on. onChange runs after a change, which may have forgotten the remembered devices, and
// changed reloads it after a change elsewhere on the page.
export function EmailCodesSection({ onChange, changed = 0 }: { onChange?: () => void; changed?: number }) {
  const { t, format } = useI18n()
  const status = useResource<TwoFactorStatus>('/me/two-factor')
  const reload = status.reload
  useEffect(() => { if (changed) void reload() }, [changed, reload])
  const [flow, setFlow] = useState<EmailFlow>(null)
  const [password, setPassword] = useState('')
  const [code, setCode] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const s = status.data
  const lastFactor = !!s?.required && !s.enabled && (s.security_keys ?? 0) === 0

  function open(action: 'on' | 'off') {
    setFlow({ action, confirming: false, sentTo: '' }); setPassword(''); setCode(''); setError('')
  }

  function close() {
    if (busy) return
    setFlow(null)
    void status.reload()
  }

  // act sends the code to turn them on, or turns them off, asking for a recent sign-in first when the
  // API does.
  async function act(f: Exclude<EmailFlow, null>) {
    if (f.confirming) {
      await api.post('/sign-in/confirm', { password, code: code.trim() })
      setPassword(''); setCode('')
    }
    if (f.action === 'off') {
      await api.del('/me/two-factor/email')
      toast(t('Email codes are off'))
      setFlow(null)
      void status.reload()
      onChange?.()
      return
    }
    const out = await api.post<{ email: string }>('/me/two-factor/email')
    setFlow({ ...f, confirming: false, sentTo: out.email })
  }

  async function submit(e: FormEvent) {
    e.preventDefault()
    if (!flow) return
    setBusy(true)
    setError('')
    try {
      if (flow.action === 'on' && flow.sentTo) {
        await api.post('/me/two-factor/email/confirm', { code: code.trim() })
        toast(t('Email codes are on'))
        setFlow(null)
        void status.reload()
        onChange?.()
      } else {
        await act(flow)
      }
    } catch (err) {
      if (err instanceof ApiError && err.code === 'auth.recent_sign_in') setFlow({ ...flow, confirming: true })
      else setError(codeError(err, t))
    } finally {
      setBusy(false)
    }
  }

  async function sendAgain() {
    if (!flow) return
    setBusy(true)
    setError('')
    try {
      await act({ ...flow, confirming: false })
      toast(t('Another code is on its way'))
    } catch (err) {
      setError(codeError(err, t))
    } finally {
      setBusy(false)
    }
  }

  let state = ''
  if (s?.email_codes) {
    state = t('On since {date}: signing in may ask for a code Beacon sends to your confirmed address.', { date: s.email_codes_since ? format.date(s.email_codes_since) : '' })
    if (!s.email_codes_available) state += ' ' + t('No code can be sent now: Beacon has no mail server, or your address is not confirmed. Until one can, sign in another way, or ask an owner to reset your two-factor sign-in.')
  } else if (s?.email_codes_available) {
    state = t('Off. With them on, signing in can ask for a code Beacon emails to your confirmed address, besides or instead of an authenticator app.')
  } else if (s) {
    state = t('Email codes need a mail server, which an owner sets in Settings › Email, and an address you confirmed.')
  }

  return (
    <section className="page-section" id="email-codes">
      <div className="section-heading">
        <h2>{t('Email codes')}</h2>
        <div className="page-actions">
          {s && !s.email_codes && s.email_codes_available && <button type="button" className="button btn-sm" onClick={() => open('on')}>{t('Turn on')}</button>}
          {s?.email_codes && !lastFactor && <button type="button" className="button btn-sm danger" onClick={() => open('off')}>{t('Turn off')}</button>}
        </div>
      </div>
      {state && <p className="field-help">{state}</p>}
      <Modal
        open={flow !== null}
        title={flow?.action === 'off' ? t('Turn email codes off?') : t('Turn email codes on')}
        onClose={close}
        footer={(
          <>
            <button type="button" className="button" onClick={close} disabled={busy}>{t('Cancel')}</button>
            <button type="submit" form="email-codes-form" className={flow?.action === 'off' ? 'button danger' : 'button primary'} disabled={busy}>
              {flow?.action === 'off' ? t('Turn off') : flow?.sentTo ? t('Turn on') : t('Send the code')}
            </button>
          </>
        )}
      >
        {flow && (
          <form id="email-codes-form" className="admin-form" onSubmit={e => void submit(e)} aria-busy={busy}>
            {error && <p className="operation-error" role="alert">{error}</p>}
            {flow.action === 'off' && !flow.confirming && <p>{t('Signing in no longer offers a code by email, and your remembered devices are forgotten.')}</p>}
            {flow.action === 'on' && !flow.confirming && !flow.sentTo && <p>{t('Beacon emails a code to your confirmed address; entering it turns email codes on, so you know the mail reaches you.')}</p>}
            {flow.confirming && (
              <>
                <p className="field-help">{t('This needs a recent sign-in. Enter your password again.')}</p>
                <Field label={t('Your password')} htmlFor="email-codes-password">
                  <input id="email-codes-password" type="password" value={password} onChange={e => setPassword(e.target.value)} autoComplete="current-password" required autoFocus />
                </Field>
                <SecondFactorCode id="email-codes-confirm-code" status={s} value={code} onChange={setCode} />
              </>
            )}
            {flow.sentTo && (
              <>
                <p>{t('A code is on its way to {address}. It works for 10 minutes; only the latest one does.', { address: flow.sentTo })}</p>
                <Field label={t('Code sent to your email')} htmlFor="email-codes-code">
                  <input id="email-codes-code" value={code} onChange={e => setCode(e.target.value)} autoComplete="one-time-code" inputMode="numeric" required maxLength={12} autoFocus />
                </Field>
                <div className="form-actions">
                  <button type="button" className="button btn-sm" onClick={() => void sendAgain()} disabled={busy}>
                    <Icon name="mail" size="xs" /><span>{t('Send another code')}</span>
                  </button>
                </div>
              </>
            )}
          </form>
        )}
      </Modal>
    </section>
  )
}
