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
import { SettingRow } from './parts'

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
    case 'auth.code_expired': return t('The code has expired or was used. Ask for a new one.')
    case 'two_factor.email_unavailable': return t('Email codes cannot be sent now. Sign in another way, or ask an owner to reset two-factor sign-in.')
    case 'two_factor.email_too_soon': return t('A code was sent moments ago. Wait for it, or ask again in 30 seconds.')
    case 'two_factor.email_limit': return t('Too many codes sent. Wait ten minutes, or sign in again.')
    case 'two_factor.email_off': return t('Email codes are not on for your account.')
    case 'mail.off': return t('No mail server is set: an owner sets one in System settings › Email.')
    case 'mail.no_address': return t('Email codes need a confirmed email address.')
    case 'mail.queue_full': return t('Too many messages are waiting for the mail server. Try again later.')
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
    case 'auth.bad_code': return t('The code is wrong or was just used. Enter the latest one.')
    case 'two_factor.required': return t('Two-factor sign-in is required. Add another second step first.')
    case 'two_factor.not_pending': return t('The setup took too long. Start again.')
    case 'auth.too_many_failures': return t('Too many failed sign-ins. Try again in a few minutes.')
    default: return errorText(err)
  }
}

// useSignInAgain is for a form whose action takes a recent sign-in. When the API asks for one
// (auth.recent_sign_in), problem shows fields for the password and a code, and run sends them before the
// action the next time the form is sent.
export function useSignInAgain(id: string) {
  const { t } = useI18n()
  const [confirming, setConfirming] = useState(false)
  const [password, setPassword] = useState('')
  const [code, setCode] = useState('')
  const twoFactor = useResource<TwoFactorStatus>(confirming ? '/me/two-factor' : null)

  async function run<T>(act: () => Promise<T>): Promise<T> {
    if (confirming) {
      await api.post('/sign-in/confirm', { password, code: code.trim() })
      setConfirming(false); setPassword(''); setCode('')
    }
    return act()
  }

  function problem(err: unknown): string {
    if (!(err instanceof ApiError)) return errorText(err)
    switch (err.code) {
      case 'auth.recent_sign_in': setConfirming(true); return ''
      case 'auth.bad_password': case 'auth.bad_code': case 'auth.code_expired': case 'auth.too_many_failures': return codeError(err, t)
      default: return errorText(err)
    }
  }

  const fields = confirming && (
    <>
      <p className="field-help">{t('This needs a recent sign-in. Enter your password again.')}</p>
      <Field label={t('Password')} htmlFor={id + '-password'}>
        <input id={id + '-password'} type="password" value={password} onChange={e => setPassword(e.target.value)} autoComplete="current-password" required maxLength={1024} autoFocus />
      </Field>
      <SecondFactorCode id={id + '-code'} status={twoFactor.data} value={code} onChange={setCode} />
    </>
  )
  return { run, problem, fields }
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

  const label = status?.enabled ? t('Two-factor code') : t('Email code')
  return (
    <>
      <Field label={label} htmlFor={id} error={error || undefined}
        help={sentTo ? t('Code sent to {address}. It works for 10 minutes.', { address: sentTo }) : undefined}>
        <input id={id} value={value} onChange={e => onChange(e.target.value)} autoComplete="one-time-code" autoCapitalize="none" spellCheck={false} required maxLength={32} />
      </Field>
      {status?.email_codes && (
        <div className="form-actions">
          <button type="button" className="button btn-sm" onClick={() => void send()} disabled={busy}>
            <Icon name="mail" size="xs" /><span>{sentTo ? t('Send another code') : t('Email a code')}</span>
          </button>
        </div>
      )}
    </>
  )
}

type Flow = 'enable' | 'replace' | 'codes' | 'disable' | null

// TwoFactorRow is the authenticator app on My account; onChange runs after a change, which may have
// forgotten the remembered devices, and changed reloads it after a key was added or removed.
export function TwoFactorRow({ onChange, changed = 0 }: { onChange?: () => void; changed?: number }) {
  const { t } = useI18n()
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
    replace: t('Change authenticator'),
    codes: t('New recovery codes'),
    disable: t('Turn two-factor sign-in off'),
  }
  const others = (s?.security_keys ?? 0) > 0 || !!s?.email_codes

  return (
    <>
      <SettingRow id="two-factor" label={t('Two-factor sign-in')}
        value={s && (
          <span className="session-device">
            {s.enabled ? <span className="pill-status success">{t('On')}</span> : <span className="pill-status neutral">{others ? t('No authenticator app') : t('Off')}</span>}
            {s.enabled && <span>{t('{count} recovery codes left', { count: s.recovery_codes_left })}</span>}
            {s.required && <span>{t('Required for everyone')}</span>}
          </span>
        )}
        actions={s && !s.enabled
          ? <button type="button" className="button btn-sm" onClick={() => setFlow('enable')}>{t('Set up')}</button>
          : s && (
            <>
              <button type="button" className="button btn-sm" onClick={() => setFlow('codes')}>{t('New recovery codes')}</button>
              <button type="button" className="button btn-sm" onClick={() => setFlow('replace')}>{t('Change authenticator')}</button>
              {(!s.required || others) && <button type="button" className="button btn-sm danger" onClick={() => setFlow('disable')}>{t('Turn off')}</button>}
            </>
          )} />
      <Modal
        open={flow !== null}
        title={flow ? titles[flow] : ''}
        onClose={close}
        once={codes !== null}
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
            <p>{t('Keep these codes somewhere safe. Each works once, and they are not shown again.')}</p>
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
                <Field label={t('Code')} htmlFor="tf-new-code">
                  <input id="tf-new-code" value={code} onChange={e => setCode(e.target.value)} autoComplete="one-time-code" autoCapitalize="none" spellCheck={false} required maxLength={32} />
                </Field>
              </>
            )}
          </form>
        )}
      </Modal>
    </>
  )
}

type EmailFlow = { action: 'on' | 'off'; confirming: boolean; sentTo: string } | null

// EmailCodesRow is email codes on My account: turning them on sends a code to the confirmed address,
// which the person enters, so that only a mailbox that works turns them on. Both ways take a recent
// sign-in: when the API asks for one (auth.recent_sign_in), the password and a code are asked here and
// the change goes on. onChange runs after a change, which may have forgotten the remembered devices, and
// changed reloads it after a change elsewhere on the page.
export function EmailCodesRow({ onChange, changed = 0 }: { onChange?: () => void; changed?: number }) {
  const { t } = useI18n()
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

  const why = !s || s.email_codes_available ? '' : s.email_codes
    ? t('Codes cannot be sent now: no mail server, or no confirmed address.')
    : t('Needs a mail server and a confirmed email address.')

  return (
    <>
      <SettingRow id="email-codes" label={t('Email codes')}
        value={s && (
          <span className="session-device">
            {s.email_codes ? <span className="pill-status success">{t('On')}</span> : <span className="pill-status neutral">{t('Off')}</span>}
            {why && <span>{why}</span>}
          </span>
        )}
        actions={(
          <>
            {s && !s.email_codes && s.email_codes_available && <button type="button" className="button btn-sm" onClick={() => open('on')}>{t('Turn on')}</button>}
            {s?.email_codes && !lastFactor && <button type="button" className="button btn-sm danger" onClick={() => open('off')}>{t('Turn off')}</button>}
          </>
        )} />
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
            {flow.action === 'off' && !flow.confirming && <p>{t('Your remembered devices are forgotten too.')}</p>}
            {flow.action === 'on' && !flow.confirming && !flow.sentTo && <p>{t('A code goes to your confirmed address. Enter it to turn email codes on.')}</p>}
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
                <p>{t('Code sent to {address}. It works for 10 minutes.', { address: flow.sentTo })}</p>
                <Field label={t('Email code')} htmlFor="email-codes-code">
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
    </>
  )
}
