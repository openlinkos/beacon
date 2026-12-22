// A person's email address, a row of My account, changed in a dialog: PATCH /me {email}, which takes a recent
// sign-in (when the API asks for one, auth.recent_sign_in, the person enters their password, and code, there and
// the change goes on), and POST /me/email/verify, which sends the link that confirms it again. The
// address and whether it is confirmed come from GET /users/{name}, the person's own record.
import { useState } from 'react'
import type { FormEvent } from 'react'
import { api, ApiError, errorText, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { useMe } from '../../lib/session'
import { useOpen } from '../../lib/panels'
import { Dialog, Field, toast } from '../../ui'
import { SettingRow } from './parts'
import { codeError, SecondFactorCode } from './twofactor'
import type { TwoFactorStatus } from './twofactor'

type Own = { email?: string; email_verified?: boolean }

type Translate = (s: string) => string

function problem(err: unknown, t: Translate): string {
  if (!(err instanceof ApiError)) return errorText(err)
  switch (err.code) {
    case 'auth.bad_password': case 'auth.bad_code': case 'auth.code_expired': case 'auth.too_many_failures': return codeError(err, t)
    case 'two_factor.email_on': return t('Email codes are on. Change the address, or turn email codes off first.')
    case 'bad_input': return t('Give one email address, such as alice@example.com.')
    case 'mail.too_soon': return t('A link was sent less than a minute ago. Wait for it.')
    case 'mail.off': return t('No mail server is set: an owner sets one in System settings › Email.')
    default: return errorText(err)
  }
}

export function EmailRow() {
  const { t } = useI18n()
  const me = useMe()
  const own = useResource<Own>('/users/' + encodeURIComponent(me.username ?? ''))
  const [open, toggle, close] = useOpen()
  const current = own.data?.email ?? ''

  async function sendAgain() {
    try {
      await api.post('/me/email/verify')
      toast(t('Confirmation link sent to {address}', { address: current }))
    } catch (err) {
      toast(problem(err, t), 'danger')
    }
  }

  return (
    <>
      <SettingRow id="email" label={t('Email address')}
        value={current ? <EmailState email={current} confirmed={own.data?.email_verified} /> : own.data && <span className="muted-text">{t('None')}</span>}
        actions={(
          <>
            {current && !own.data?.email_verified && me.features.mail && <button type="button" className="button btn-sm" onClick={() => void sendAgain()}>{t('Resend link')}</button>}
            <button type="button" className="button btn-sm" disabled={!own.data} onClick={() => toggle()}>{t('Edit')}</button>
          </>
        )} />
      {open && <EmailDialog current={current} onClose={close} onSaved={async () => { close(); await own.reload() }} />}
    </>
  )
}

function EmailDialog({ current, onClose, onSaved }: { current: string; onClose: () => void; onSaved: () => Promise<void> }) {
  const { t } = useI18n()
  const me = useMe()
  const twoFactor = useResource<TwoFactorStatus>('/me/two-factor')
  const [email, setEmail] = useState(current)
  const [confirming, setConfirming] = useState(false)
  const [password, setPassword] = useState('')
  const [code, setCode] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      if (confirming) {
        await api.post('/sign-in/confirm', { password, code: code.trim() })
        setConfirming(false); setPassword(''); setCode('')
      }
      await api.patch('/me', { email: email.trim() })
      toast(email.trim() ? (me.features.mail ? t('Email address saved. A confirmation link is on its way.') : t('Email address saved')) : t('Email address removed'))
      await onSaved()
    } catch (err) {
      if (err instanceof ApiError && err.code === 'auth.recent_sign_in') setConfirming(true)
      else setError(problem(err, t))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog title={t('Email address')} onClose={onClose}
      footer={(
        <>
          <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
          <button type="submit" form="email-form" className="button primary" disabled={busy || email.trim() === current}>{t('Save')}</button>
        </>
      )}>
      <form id="email-form" className="admin-form" onSubmit={e => void save(e)} aria-busy={busy}>
        {error && <p className="operation-error" role="alert">{error}</p>}
        <Field label={t('Email address')} help={current ? t('Empty removes it.') : undefined} htmlFor="own-email">
          <input id="own-email" type="email" value={email} onChange={e => setEmail(e.target.value)} maxLength={254} autoComplete="email" />
        </Field>
        {confirming && (
          <>
            <p className="field-help">{t('This needs a recent sign-in. Enter your password again.')}</p>
            <Field label={t('Password')} htmlFor="email-password">
              <input id="email-password" type="password" value={password} onChange={e => setPassword(e.target.value)} autoComplete="current-password" required autoFocus />
            </Field>
            <SecondFactorCode id="email-code" status={twoFactor.data} value={code} onChange={setCode} />
          </>
        )}
      </form>
    </Dialog>
  )
}

// EmailState is an address with whether its person confirmed it.
export function EmailState({ email, confirmed }: { email: string; confirmed?: boolean }) {
  const { t } = useI18n()
  return (
    <span className="session-device">
      <span>{email}</span>
      {confirmed
        ? <span className="state-pill" data-tone="success">{t('Confirmed')}</span>
        : <span className="state-pill" data-tone="warning">{t('Unconfirmed')}</span>}
    </span>
  )
}
