// A person's email address, as a section of My account: PATCH /me {email}, which takes a recent sign-in
// (when the API asks for one, auth.recent_sign_in, the person enters their password, and code, here and
// the change goes on), and POST /me/email/verify, which sends the link that confirms it again. The
// address and whether it is confirmed come from GET /users/{name}, the person's own record.
import { useEffect, useState } from 'react'
import type { FormEvent } from 'react'
import { api, ApiError, errorText, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { useMe } from '../../lib/session'
import { Field, toast } from '../../ui'

type Own = { email?: string; email_verified?: boolean }

export function EmailSection() {
  const { t } = useI18n()
  const me = useMe()
  const own = useResource<Own>('/users/' + encodeURIComponent(me.username ?? ''))
  const twoFactor = useResource<{ enabled: boolean }>('/me/two-factor')
  const [email, setEmail] = useState('')
  const [confirming, setConfirming] = useState(false)
  const [password, setPassword] = useState('')
  const [code, setCode] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const current = own.data?.email ?? ''
  useEffect(() => { setEmail(current) }, [current])

  function problem(err: unknown): string {
    if (!(err instanceof ApiError)) return errorText(err)
    switch (err.code) {
      case 'auth.bad_password': return t('The password is wrong.')
      case 'auth.bad_code': return t('The code is wrong, or it was just used. Wait for the next code in your authenticator app, or use a recovery code.')
      case 'auth.too_many_failures': return t('Too many failed sign-ins; try again in a few minutes.')
      case 'bad_input': return t('Give one email address, such as alice@example.com.')
      case 'mail.too_soon': return t('A link was sent less than a minute ago; wait for it.')
      case 'mail.off': return t('No mail server is set: an owner sets one in Settings › Email.')
      default: return errorText(err)
    }
  }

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
      toast(email.trim() ? (me.features.mail ? t('Email address saved; the link that confirms it is on its way.') : t('Email address saved')) : t('Email address removed'))
      await own.reload()
    } catch (err) {
      if (err instanceof ApiError && err.code === 'auth.recent_sign_in') setConfirming(true)
      else setError(problem(err))
    } finally {
      setBusy(false)
    }
  }

  async function sendAgain() {
    setError('')
    try {
      await api.post('/me/email/verify')
      toast(t('The link that confirms {address} is on its way.', { address: current }))
    } catch (err) {
      setError(problem(err))
    }
  }

  const changed = email.trim() !== current
  return (
    <section className="page-section" id="email">
      <div className="section-heading"><h2>{t('Email address')}</h2></div>
      <p className="field-help">
        {me.features.mail
          ? t('Beacon sends its security notices here once you confirm it: new sign-ins, a new password, changes to two-factor sign-in and your keys, and emergency access. They never hold a link that signs you in.')
          : t('No mail server is set yet, so Beacon sends nothing for now; an owner sets one in Settings › Email.')}
      </p>
      {current && (
        <p className="session-device">
          <EmailState email={current} confirmed={own.data?.email_verified} />
          {!own.data?.email_verified && me.features.mail && <button type="button" className="button btn-sm" onClick={() => void sendAgain()}>{t('Send the link again')}</button>}
        </p>
      )}
      <form className="admin-form" onSubmit={e => void save(e)} aria-busy={busy}>
        {error && <p className="operation-error" role="alert">{error}</p>}
        <Field label={t('Email address')} help={t('A new address is unconfirmed until you open the link Beacon sends there. Empty removes it.')} htmlFor="own-email">
          <input id="own-email" type="email" value={email} onChange={e => setEmail(e.target.value)} maxLength={254} autoComplete="email" />
        </Field>
        {confirming && (
          <>
            <p className="field-help">{t('Changing your address needs a recent sign-in: enter your password again.')}</p>
            <div className="form-grid">
              <Field label={t('Password')} htmlFor="email-password">
                <input id="email-password" type="password" value={password} onChange={e => setPassword(e.target.value)} autoComplete="current-password" required />
              </Field>
              {twoFactor.data?.enabled && (
                <Field label={t('Authenticator code')} htmlFor="email-code">
                  <input id="email-code" value={code} onChange={e => setCode(e.target.value)} autoComplete="one-time-code" inputMode="numeric" required />
                </Field>
              )}
            </div>
          </>
        )}
        <div className="form-actions">
          <button type="submit" className="button primary" disabled={busy || !changed || own.loading}>{t('Save')}</button>
        </div>
      </form>
    </section>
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
