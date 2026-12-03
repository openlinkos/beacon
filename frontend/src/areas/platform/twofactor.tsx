// Two-factor sign-in on My account: its state, setting up an authenticator (password, QR code, first
// code, recovery codes), new recovery codes, turning it off. The QR code is drawn here, from the
// otpauth URI the API gives, so the secret never leaves the browser for a picture.
import { useEffect, useMemo, useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { api, ApiError, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { encode, svgPath } from '../../lib/qr'
import { copyText, Field, Modal, toast } from '../../ui'

type Status = { enabled: boolean; since?: string; recovery_codes_left: number; security_keys?: number; required: boolean }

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

function codeError(err: unknown, t: (s: string) => string): string {
  if (!(err instanceof ApiError)) return t('Request failed')
  switch (err.code) {
    case 'auth.bad_password': return t('The password is wrong.')
    case 'auth.bad_code': return t('The code is wrong, or it was just used. Wait for the next code in your authenticator app, or use a recovery code.')
    case 'two_factor.required': return t('The owner requires two-factor sign-in, so it cannot be turned off; set up a new authenticator instead.')
    case 'two_factor.not_pending': return t('The new authenticator waited too long; set it up again.')
    case 'auth.too_many_failures': return t('Too many failed sign-ins; try again in a few minutes.')
    default: return err.message
  }
}

type Flow = 'enable' | 'replace' | 'codes' | 'disable' | null

// TwoFactorSection is the authenticator app on My account; onChange runs after a change, which may have
// forgotten the remembered devices, and changed reloads it after a key was added or removed.
export function TwoFactorSection({ onChange, changed = 0 }: { onChange?: () => void; changed?: number }) {
  const { t, format } = useI18n()
  const status = useResource<Status>('/me/two-factor')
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
  const needsCurrentCode = flow === 'codes' || flow === 'disable' || flow === 'replace'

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
              {(!s.required || (s.security_keys ?? 0) > 0) && <button type="button" className="button btn-sm danger" onClick={() => setFlow('disable')}>{t('Turn off')}</button>}
            </>
          )}
        </div>
      </div>
      {s && (
        <p className="field-help">
          {s.enabled
            ? t('On since {date}. {count} recovery codes left.', { date: s.since ? format.date(s.since) : '', count: s.recovery_codes_left })
            : (s.security_keys ?? 0) > 0
              ? t('No authenticator app: your passkeys and security keys are your second step. An app adds recovery codes, in case you lose them.')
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
              <Field label={t('Your password')} htmlFor="tf-password">
                <input id="tf-password" type="password" value={password} onChange={e => setPassword(e.target.value)} autoComplete="current-password" required autoFocus />
              </Field>
            )}
            {setup && (
              <>
                <p>{t('Scan this code with your authenticator app, then enter the six digits it shows.')}</p>
                <QRCode text={setup.otpauth_uri} secret={setup.secret} />
              </>
            )}
            {(setup || needsCurrentCode) && (
              <Field label={setup ? t('Code from the new authenticator') : t('Code from your authenticator, or a recovery code')} htmlFor="tf-code">
                <input id="tf-code" value={code} onChange={e => setCode(e.target.value)} autoComplete="one-time-code" autoCapitalize="none" spellCheck={false} required maxLength={32} />
              </Field>
            )}
          </form>
        )}
      </Modal>
    </section>
  )
}
