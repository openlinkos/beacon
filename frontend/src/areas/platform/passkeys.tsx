// Passkeys (a security key is one kind), and remembered devices, on cards of My account. A key is made by the
// browser (navigator.credentials.create(), lib/webauthn) with the options POST /me/passkeys/options
// gives, and kept with POST /me/passkeys; Beacon keeps its public key only. Adding and removing a key
// take a recent sign-in: when the API asks for one (auth.recent_sign_in), the person enters their
// password (and code) again in the same dialog, and the change goes on. Remembered devices are the
// browsers that skip the second step: GET and DELETE /me/remembered-devices.
import { useEffect, useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { api, ApiError, errorText, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import * as webauthn from '../../lib/webauthn'
import { DataTable, Field, Modal, Mono, toast, useConfirm } from '../../ui'
import { device } from './account'
import { SettingsGroup } from './parts'
import { codeError, SecondFactorCode } from './twofactor'
import type { TwoFactorStatus } from './twofactor'

type Passkey = { id: string; name: string; discoverable: boolean; transports?: string[]; aaguid?: string; created: string; last_used?: string }
type Remembered = { id: string; current: boolean; address?: string; user_agent?: string; created: string; expires: string; last_used?: string }

type Flow = { action: 'add'; kind: 'passkey' | 'security_key' } | { action: 'remove'; key: Passkey }

export function PasskeysSection({ onChange }: { onChange?: () => void }) {
  const { t, format } = useI18n()
  const list = useResource<{ available: boolean; passkeys: Passkey[] }>('/me/passkeys')
  const twoFactor = useResource<TwoFactorStatus>('/me/two-factor')
  const [flow, setFlow] = useState<Flow | null>(null)
  const [name, setName] = useState('')
  const [confirming, setConfirming] = useState(false)
  const [password, setPassword] = useState('')
  const [code, setCode] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const supported = webauthn.supported()
  const available = list.data?.available ?? false

  function open(f: Flow) {
    setFlow(f); setName(''); setConfirming(false); setPassword(''); setCode(''); setError('')
  }

  function close() {
    if (!busy) setFlow(null)
  }

  function problem(err: unknown): string {
    if (webauthn.cancelled(err)) return t('The browser did not make or use a key: it was cancelled, or it timed out.')
    if (webauthn.known(err)) return t('This key is registered already.')
    if (!(err instanceof ApiError)) return errorText(err)
    switch (err.code) {
      case 'auth.bad_password': case 'auth.bad_code': case 'auth.code_expired': case 'auth.too_many_failures': return codeError(err, t)
      case 'webauthn.exists': return t('This key is registered already.')
      case 'webauthn.challenge_expired': return t('The key took too long to answer. Try again.')
      case 'webauthn.unavailable': return t('Passkeys need the public address, which an owner sets in System settings.')
      case 'webauthn.too_many': return t('You have 20 keys already. Remove one first.')
      case 'two_factor.required': return t('Two-factor sign-in is required. Set up an authenticator app or email codes first.')
      default: return errorText(err)
    }
  }

  async function act(f: Flow) {
    if (f.action === 'add') {
      const options = await api.post<{ publicKey: webauthn.CreationOptionsJSON }>('/me/passkeys/options', { kind: f.kind })
      const credential = await webauthn.create(options.publicKey)
      await api.post('/me/passkeys', { name: name.trim(), credential })
      toast(f.kind === 'passkey' ? t('Passkey added') : t('Security key added'))
    } else {
      await api.del('/me/passkeys/' + encodeURIComponent(f.key.id))
      toast(t('{name} removed', { name: f.key.name }))
    }
  }

  async function submit(e: FormEvent) {
    e.preventDefault()
    if (!flow) return
    setBusy(true)
    setError('')
    try {
      if (confirming) {
        await api.post('/sign-in/confirm', { password, code: code.trim() })
        setConfirming(false); setPassword(''); setCode('')
      }
      await act(flow)
      setFlow(null)
      await list.reload()
      onChange?.()
    } catch (err) {
      if (err instanceof ApiError && err.code === 'auth.recent_sign_in') setConfirming(true)
      else setError(problem(err))
    } finally {
      setBusy(false)
    }
  }

  const keys = list.data?.passkeys
  const title = !flow ? '' : flow.action === 'remove' ? t('Remove {name}?', { name: flow.key.name })
    : flow.kind === 'passkey' ? t('Add passkey') : t('Add security key')

  return (
    <SettingsGroup id="passkeys" title={t('Passkeys')} actions={available && supported && (
      <>
        <button type="button" className="button btn-sm" onClick={() => open({ action: 'add', kind: 'security_key' })}><Icon name="key-round" size="xs" /><span>{t('Add security key')}</span></button>
        <button type="button" className="button btn-sm" onClick={() => open({ action: 'add', kind: 'passkey' })}><Icon name="plus" size="xs" /><span>{t('Add passkey')}</span></button>
      </>
    )}>
      {list.data && !available && <p className="setting-line">{t('Passkeys need the public address, which an owner sets in System settings.')}</p>}
      {available && !supported && <p className="setting-line">{t('This browser cannot use passkeys.')}</p>}
      {(available || !!keys?.length) && <DataTable
        label={t('Passkeys')}
        rows={keys}
        loading={list.loading}
        search={false}
        pageSize={0}
        rowKey={k => k.id}
        columns={[
          {
            key: 'name', header: t('Name'), primary: true, value: k => k.name,
            render: k => (
              <span className="session-device">
                <strong>{k.name}</strong>
                <span className="tag">{k.discoverable ? t('Passkey') : t('Security key')}</span>
              </span>
            ),
          },
          { key: 'created', header: t('Added'), render: k => <time dateTime={k.created}>{format.date(k.created)}</time> },
          { key: 'last_used', header: t('Last used'), render: k => k.last_used ? <time dateTime={k.last_used} title={format.dateTime(k.last_used)}>{format.relative(k.last_used)}</time> : t('Never'), phone: false },
          {
            key: 'actions', header: '', sortable: false, searchable: false, align: 'end', width: '120px',
            render: k => <button type="button" className="button btn-sm danger stays" onClick={() => open({ action: 'remove', key: k })}>{t('Remove')}</button>,
          },
        ]}
        empty={<p className="data-none">{t('No passkeys')}</p>}
      />}
      <Modal
        open={flow !== null}
        title={title}
        onClose={close}
        footer={(
          <>
            <button type="button" className="button" onClick={close} disabled={busy}>{t('Cancel')}</button>
            <button type="submit" form="passkey-form" className={flow?.action === 'remove' ? 'button danger' : 'button primary'} disabled={busy}>
              {flow?.action === 'remove' ? t('Remove') : t('Continue')}
            </button>
          </>
        )}
      >
        {flow && (
          <form id="passkey-form" className="admin-form" onSubmit={e => void submit(e)} aria-busy={busy}>
            {error && <p className="operation-error" role="alert">{error}</p>}
            {flow.action === 'remove' && <p>{t('It no longer signs you in.')}</p>}
            {flow.action === 'add' && !confirming && (
              <Field label={t('Name')} help={t('Such as YubiKey or Work laptop.')} htmlFor="passkey-name">
                <input id="passkey-name" value={name} onChange={e => setName(e.target.value)} maxLength={64} autoFocus />
              </Field>
            )}
            {confirming && (
              <>
                <p className="field-help">{t('This needs a recent sign-in. Enter your password again.')}</p>
                <Field label={t('Your password')} htmlFor="passkey-password">
                  <input id="passkey-password" type="password" value={password} onChange={e => setPassword(e.target.value)} autoComplete="current-password" required autoFocus />
                </Field>
                <SecondFactorCode id="passkey-code" status={twoFactor.data} value={code} onChange={setCode} />
              </>
            )}
          </form>
        )}
      </Modal>
    </SettingsGroup>
  )
}

// RememberedDevicesSection lists the browsers that skip the second step; changed reloads it after a
// change elsewhere on the page that forgets them (the last key removed, a new password).
export function RememberedDevicesSection({ changed }: { changed: number }) {
  const { t, format } = useI18n()
  const list = useResource<{ devices: Remembered[] }>('/me/remembered-devices')
  const reload = list.reload
  useEffect(() => { if (changed) void reload() }, [changed, reload])
  const [confirm, confirmDialog] = useConfirm()
  const rows = list.data?.devices

  function forget(d: Remembered) {
    confirm({
      title: t('Forget {device}?', { device: device(d.user_agent) }),
      consequence: t('That browser asks for your second step again.'),
      confirmLabel: t('Forget'),
      run: async () => {
        await api.del('/me/remembered-devices/' + encodeURIComponent(d.id))
        await list.reload()
      },
    })
  }

  function forgetAll() {
    confirm({
      title: t('Forget every remembered device?'),
      consequence: t('Every browser asks for your second step again, this one too.'),
      confirmLabel: t('Forget all'),
      run: async () => {
        await api.del('/me/remembered-devices')
        await list.reload()
      },
    })
  }

  return (
    <SettingsGroup id="remembered-devices" title={t('Remembered devices')} actions={!!rows?.length && <button type="button" className="button btn-sm" onClick={forgetAll}>{t('Forget all')}</button>}>
      <DataTable
        label={t('Remembered devices')}
        rows={rows}
        loading={list.loading}
        search={false}
        pageSize={10}
        rowKey={d => d.id}
        columns={[
          {
            key: 'device', header: t('Device'), primary: true, value: d => device(d.user_agent),
            render: d => (
              <span className="session-device">
                <strong>{device(d.user_agent)}</strong>
                {d.current && <span className="state-pill" data-tone="success">{t('This browser')}</span>}
              </span>
            ),
          },
          { key: 'address', header: t('Address'), render: d => d.address ? <Mono>{d.address}</Mono> : '—' },
          { key: 'created', header: t('Remembered'), render: d => <time dateTime={d.created} title={format.dateTime(d.created)}>{format.relative(d.created)}</time> },
          { key: 'last_used', header: t('Last used'), render: d => d.last_used ? <time dateTime={d.last_used}>{format.relative(d.last_used)}</time> : t('Never'), phone: false },
          { key: 'expires', header: t('Until'), render: d => format.date(d.expires), phone: false },
          {
            key: 'actions', header: '', sortable: false, searchable: false, align: 'end', width: '120px',
            render: d => <button type="button" className="button btn-sm stays" onClick={() => forget(d)}>{t('Forget')}</button>,
          },
        ]}
        empty={<p className="data-none">{t('No remembered devices')}</p>}
      />
      {confirmDialog}
    </SettingsGroup>
  )
}
