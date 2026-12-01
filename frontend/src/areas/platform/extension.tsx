// Browser extensions: connecting Beacon's extension to the person's vault, and the extensions they have
// connected (My account). The extension opens /workspace/connect-extension with its PKCE challenge, a
// state and its name; the person approves here (POST /devices/authorise, after their password again when
// their sign-in is not recent), and this tab goes to /workspace/connect-extension/done with the one-time
// code in its fragment, where the extension, watching the tab it opened, reads it. Nothing here ever sees
// the extension's credential.
import { useEffect, useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { api, ApiError, errorText, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { useMe } from '../../lib/session'
import { DataTable, Mono, toast, useConfirm } from '../../ui'
import { device } from './account'
import { AuthLayout } from './signin'

export type Device = { id: string; name: string; address?: string; user_agent?: string; created: string; last_seen?: string; expires: string }

const challengeRE = /^[A-Za-z0-9_-]{43}$/
const stateRE = /^[A-Za-z0-9._~-]{8,128}$/

// done is where the approval sends the extension's tab; the fragment never reaches a server.
function done(fragment: Record<string, string>) {
  location.replace('/workspace/connect-extension/done#' + new URLSearchParams(fragment).toString())
}

export function ConnectExtensionPage({ query }: { query: URLSearchParams }) {
  const { t } = useI18n()
  const me = useMe()
  const challenge = query.get('challenge') ?? ''
  const state = query.get('state') ?? ''
  const name = (query.get('name') ?? '').trim().slice(0, 64) || t('Browser extension')
  const twoFactor = useResource<{ enabled: boolean }>(me.kind === 'person' ? '/me/two-factor' : null)
  const [confirming, setConfirming] = useState(false)
  const [password, setPassword] = useState('')
  const [code, setCode] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  if (me.kind !== 'person') {
    return (
      <AuthLayout title={t('Connect a browser extension')}>
        <p>{t('Only a person signed in with their account can connect a browser extension to their vault.')}</p>
      </AuthLayout>
    )
  }
  if (!challengeRE.test(challenge) || !stateRE.test(state)) {
    return (
      <AuthLayout title={t('Connect a browser extension')}>
        <p className="operation-error" role="alert">{t('This address is not a connection request from the Beacon extension. Start again from the extension\'s settings.')}</p>
      </AuthLayout>
    )
  }

  async function approve(e?: FormEvent) {
    e?.preventDefault()
    setBusy(true)
    setError('')
    try {
      if (confirming) {
        await api.post('/sign-in/confirm', { password, code: code.trim() })
      }
      const out = await api.post<{ code: string }>('/devices/authorise', { challenge, name })
      done({ code: out.code, state })
    } catch (err) {
      if (err instanceof ApiError && err.code === 'auth.recent_sign_in') {
        setConfirming(true)
      } else if (err instanceof ApiError && err.code === 'auth.bad_password') {
        setError(t('The password is wrong.'))
      } else if (err instanceof ApiError && err.code === 'auth.bad_code') {
        setError(t('The code is wrong, or it was just used. Wait for the next code in your authenticator app, or use a recovery code.'))
      } else if (err instanceof ApiError && err.code === 'auth.too_many_failures') {
        setError(t('Too many failed sign-ins; try again in a few minutes.'))
      } else {
        setError(errorText(err))
      }
      setBusy(false)
    }
  }

  return (
    <AuthLayout title={t('Connect a browser extension')}>
      {error && <p className="operation-error" role="alert">{error}</p>}
      <p>{t('The Beacon extension in this browser asks to fill logins from your vault.')}</p>
      <dl className="facts connect-facts">
        <div><dt>{t('Extension')}</dt><dd>{name}</dd></div>
        <div><dt>{t('Account')}</dt><dd>{me.display_name ? `${me.display_name} (${me.username})` : me.username}</dd></div>
        <div><dt>{t('Connected for')}</dt><dd>{t('30 days after its last use')}</dd></div>
      </dl>
      <ul className="connect-may">
        <li><Icon name="search" size="xs" /><span>{t('It sees your logins\' names, usernames and addresses.')}</span></li>
        <li><Icon name="key-round" size="xs" /><span>{t('It copies or fills one login\'s password or TOTP code when you ask, each recorded in the audit log.')}</span></li>
        <li><Icon name="shield" size="xs" /><span>{t('Nothing else: not your notes, cards or other items, machines or settings.')}</span></li>
      </ul>
      <p className="notice connect-warning">
        <Icon name="triangle-alert" size="sm" />
        <span>{t('Connect only if you started this from the Beacon extension in this browser just now.')}</span>
      </p>
      <form className="admin-form" onSubmit={e => void approve(e)} aria-busy={busy}>
        {confirming && (
          <>
            <p className="field-help">{t('Connecting needs a recent sign-in. Enter your password again.')}</p>
            <label className="field">
              <span>{t('Password')}</span>
              <input type="password" value={password} onChange={e => setPassword(e.target.value)} autoComplete="current-password" required maxLength={1024} autoFocus />
            </label>
            {twoFactor.data?.enabled && (
              <label className="field">
                <span>{t('Code')}</span>
                <input value={code} onChange={e => setCode(e.target.value)} autoComplete="one-time-code" autoCapitalize="none" spellCheck={false} required maxLength={32} />
              </label>
            )}
          </>
        )}
        <div className="form-actions">
          <button type="button" className="button" disabled={busy} onClick={() => done({ error: 'access_denied', state })}>{t('Cancel')}</button>
          <button type="submit" className="button primary" disabled={busy || confirming && !password}>{t('Connect')}</button>
        </div>
      </form>
    </AuthLayout>
  )
}

// ConnectedExtensionPage is where the approval leaves the extension's tab: the extension reads the code
// from the fragment and closes the tab; if it does not, this says what happened. The fragment is cleared
// soon after, so that the code does not stay in the tab.
export function ConnectedExtensionPage({ hash }: { hash: string }) {
  const { t } = useI18n()
  const [fragment] = useState(() => new URLSearchParams(hash.replace(/^#/, '')))
  useEffect(() => {
    const timer = window.setTimeout(() => history.replaceState(null, '', location.pathname), 10_000)
    return () => window.clearTimeout(timer)
  }, [])
  const approved = fragment.has('code')
  return (
    <AuthLayout title={approved ? t('Browser extension approved') : t('Not connected')}>
      <p>{approved
        ? t('The extension finishes connecting and closes this tab. If the tab stays open, start again from the extension\'s settings.')
        : t('You did not connect the browser extension. You can close this tab.')}</p>
    </AuthLayout>
  )
}

// BrowserExtensionsSection is My account's list of the extensions connected to the person's vault.
export function BrowserExtensionsSection({ changed, onChange }: { changed: number; onChange: () => void }) {
  const { t, format } = useI18n()
  const me = useMe()
  const devices = useResource<{ devices: Device[] }>('/devices', { interval: 60_000 })
  const reload = devices.reload
  useEffect(() => { if (changed) void reload() }, [changed, reload])
  const [confirm, confirmDialog] = useConfirm()
  const docs = me.links.docs.replace(/\/$/, '') + '/guide/vault#browser'

  function disconnect(d: Device) {
    confirm({
      title: t('Disconnect {name}?', { name: d.name }),
      consequence: t('The extension can no longer fill logins from your vault; connect it again from its settings.'),
      confirmLabel: t('Disconnect'),
      run: async () => {
        await api.del('/devices/' + encodeURIComponent(d.id))
        toast(t('Disconnected'))
        await devices.reload()
        onChange()
      },
    })
  }

  return (
    <section className="page-section" id="browser-extensions">
      <div className="section-heading"><h2>{t('Browser extensions')}</h2></div>
      <p className="field-help">
        {t('Beacon\'s browser extension fills logins from your vault. Install it, enter {address} in its settings and choose Connect.', { address: location.origin })}{' '}
        <a href={docs} target="_blank" rel="noreferrer">{t('How to install it')}</a>
      </p>
      <DataTable
        label={t('Browser extensions')}
        rows={devices.data?.devices}
        loading={devices.loading}
        search={false}
        pageSize={0}
        rowKey={d => d.id}
        defaultSort={{ key: 'created', dir: 'desc' }}
        columns={[
          { key: 'name', header: t('Extension'), primary: true, value: d => d.name, render: d => <span className="session-device"><strong>{d.name}</strong><span className="row-sub">{device(d.user_agent)}</span></span> },
          { key: 'address', header: t('Address'), render: d => d.address ? <Mono>{d.address}</Mono> : '—', phone: false },
          { key: 'created', header: t('Connected'), render: d => <time dateTime={d.created} title={format.dateTime(d.created)}>{format.relative(d.created)}</time> },
          { key: 'last_seen', header: t('Last used'), render: d => d.last_seen ? <time dateTime={d.last_seen}>{format.relative(d.last_seen)}</time> : '—', phone: false },
          { key: 'expires', header: t('Ends'), render: d => <time dateTime={d.expires} title={format.dateTime(d.expires)}>{format.date(d.expires)}</time>, phone: false },
          { key: 'actions', header: '', sortable: false, searchable: false, align: 'end', width: '130px', render: d => <button type="button" className="button btn-sm danger" onClick={() => disconnect(d)}>{t('Disconnect')}</button> },
        ]}
        empty={<p className="field-help">{t('No browser extension is connected to your vault.')}</p>}
      />
      {confirmDialog}
    </section>
  )
}
