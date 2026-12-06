// Connect with your own client: a connection token for a machine as one of the accounts the person may
// use there (POST /connection-tokens). Its password signs their own ssh, sftp, scp or any SSH client in to
// the channel as ACCOUNT@MACHINE and nothing else; it is shown once, with the lines to copy, the channel's
// host key and how long it lasts. The person's tokens for the machine are listed, each revocable, which
// closes what it opened. Making one asks for the password again when the sign-in is not recent. Used from
// the machine's drawer and the terminal's toolbar.
import { useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { ApiError, api, errorText, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { Field, Modal, Mono, copyText, toast, useConfirm } from '../../ui'
import { enc } from './types'

export type ConnectToken = {
  id: string; kind: string; machine: string; account: string; user: string
  created: string; first_use: string; expires: string; uses: number; used: number; last_used?: string
}

type Issued = {
  token: ConnectToken; password: string; host?: string; port?: number; known_hosts?: string; host_key_fingerprint: string
  commands?: { ssh: string; sftp?: string; scp?: string; forward?: string }
}

const lifetimes = [15, 60, 480, 1440] // minutes
const signIns = [1, 10, 100]

export function ConnectWithClient({ machine, accounts, account, onClose }: {
  machine: string
  accounts: string[] // the accounts the person may use there, the default first
  account?: string
  onClose: () => void
}) {
  const { t, format } = useI18n()
  const tokens = useResource<{ tokens: ConnectToken[] }>('/connection-tokens')
  const [acc, setAcc] = useState(account && accounts.includes(account) ? account : accounts[0] ?? '')
  const [minutes, setMinutes] = useState(60)
  const [uses, setUses] = useState(10)
  const [issued, setIssued] = useState<Issued | null>(null)
  const [confirming, setConfirming] = useState(false)
  const [password, setPassword] = useState('')
  const [code, setCode] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [confirm, confirmDialog] = useConfirm()
  const mine = (tokens.data?.tokens ?? []).filter(x => x.machine === machine)

  const lifeText = (m: number) => ({ 15: t('15 minutes'), 60: t('An hour'), 480: t('8 hours'), 1440: t('24 hours') } as Record<number, string>)[m] ?? String(m)
  const usesText = (n: number) => (n === 1 ? t('Once') : t('Up to {count} times', { count: n }))

  async function make(e?: FormEvent) {
    e?.preventDefault()
    setBusy(true)
    setError('')
    try {
      if (confirming) {
        await api.post('/sign-in/confirm', { password, code: code.trim() })
        setConfirming(false); setPassword(''); setCode('')
      }
      setIssued(await api.post<Issued>('/connection-tokens', { machine, account: acc, minutes, uses }))
      void tokens.reload()
    } catch (err) {
      if (err instanceof ApiError && err.code === 'auth.recent_sign_in') setConfirming(true)
      else setError(errorText(err))
    } finally {
      setBusy(false)
    }
  }

  function revoke(x: ConnectToken) {
    confirm({
      title: t('Revoke the connection token for {user}?', { user: x.user }),
      consequence: t('It signs in no more, and what it opened closes at once.'),
      confirmLabel: t('Revoke'),
      run: async () => {
        await api.del('/connection-tokens/' + enc(x.id))
        toast(t('Connection token revoked'))
        if (issued?.token.id === x.id) setIssued(null)
        await tokens.reload()
      },
    })
  }

  const line = (label: string, text?: string) => text && (
    <Field label={label}>
      <div className="connect-line">
        <pre className="mono-block">{text}</pre>
        <button type="button" className="button btn-sm" onClick={() => void copyText(text, t('Copied'))}><Icon name="copy" size="xs" /><span>{t('Copy')}</span></button>
      </div>
    </Field>
  )

  return (
    <Modal open wide title={t('Connect to {name} with your own client', { name: machine })} onClose={onClose}
      footer={<button type="button" className="button primary" onClick={onClose}>{t('Done')}</button>}>
      {issued ? (
        <div className="admin-form">
          <p>{t('The password is shown only now; Beacon keeps only its hash. Paste it when your client asks for the password or the connection token.')}</p>
          <Field label={t('User name')}><Mono copy={s => void copyText(s, t('Copied'))}>{issued.token.user}</Mono></Field>
          <Field label={t('Password')}>
            <div className="connect-line">
              <Mono>{issued.password}</Mono>
              <button type="button" className="button btn-sm" onClick={() => void copyText(issued.password, t('Copied'), true)}><Icon name="copy" size="xs" /><span>{t('Copy')}</span></button>
            </div>
          </Field>
          <p className="muted-text">{issued.token.uses === 1
            ? t('Sign in by {first}. It signs in once and ends {expires}; what it opened closes then.', {
              first: format.time(issued.token.first_use), expires: format.dateTime(issued.token.expires),
            })
            : t('Sign in for the first time by {first}. It signs in up to {count} times and ends {expires}; what it opened closes then.', {
              first: format.time(issued.token.first_use), count: issued.token.uses, expires: format.dateTime(issued.token.expires),
            })}</p>
          {issued.commands ? (
            <>
              {line('ssh', issued.commands.ssh)}
              {line('sftp', issued.commands.sftp)}
              {line(t('scp (FILE is the file to send)'), issued.commands.scp)}
              {line(t('A forwarded port, to a database on the machine (ssh -L)'), issued.commands.forward)}
              {line(t('The channel\'s host key, for known_hosts'), issued.known_hosts)}
            </>
          ) : (
            <p className="muted-text">{t('Beacon has no public address for the SSH channel (Settings › SSH channel), so it cannot write the lines to copy: connect to the channel\'s port as {user}.', { user: issued.token.user })}</p>
          )}
          <p className="muted-text">{t('When your client asks whether to trust the channel, its host key\'s fingerprint is {fingerprint}.', { fingerprint: issued.host_key_fingerprint })}</p>
          <button type="button" className="button btn-sm" onClick={() => setIssued(null)}><Icon name="plus" size="xs" /><span>{t('Make another')}</span></button>
        </div>
      ) : (
        <form className="ws-form" onSubmit={make}>
          <p className="muted-text">{t('A connection token is a password for your own ssh, sftp, scp or any SSH client, for this machine as one account and nothing else. The session is yours, checked against the access rules and recorded like any other.')}</p>
          <div className="connect-choices">
            <Field label={t('Account')} htmlFor="ct-account">
              <select id="ct-account" value={acc} onChange={e => setAcc(e.target.value)} disabled={accounts.length < 2}>
                {accounts.map(a => <option key={a} value={a}>{a}</option>)}
              </select>
            </Field>
            <Field label={t('Lasts')} htmlFor="ct-minutes" help={t('What it opened closes when it ends.')}>
              <select id="ct-minutes" value={minutes} onChange={e => setMinutes(Number(e.target.value))}>
                {lifetimes.map(m => <option key={m} value={m}>{lifeText(m)}</option>)}
              </select>
            </Field>
            <Field label={t('Sign-ins allowed')} htmlFor="ct-uses" help={t('The first within 5 minutes.')}>
              <select id="ct-uses" value={uses} onChange={e => setUses(Number(e.target.value))}>
                {signIns.map(n => <option key={n} value={n}>{usesText(n)}</option>)}
              </select>
            </Field>
          </div>
          {confirming && (
            <>
              <p className="muted-text">{t('A connection token needs a recent sign-in: enter your password again.')}</p>
              <div className="field-pair">
                <Field label={t('Password')} htmlFor="ct-password"><input id="ct-password" type="password" autoComplete="current-password" value={password} autoFocus onChange={e => setPassword(e.target.value)} /></Field>
                <Field label={t('Code')} htmlFor="ct-code" help={t('If you sign in with a second step.')}><input id="ct-code" inputMode="numeric" autoComplete="one-time-code" value={code} onChange={e => setCode(e.target.value)} /></Field>
              </div>
            </>
          )}
          {error && <p className="operation-error" role="alert">{error}</p>}
          <button type="submit" className="button primary" disabled={busy || !acc || (confirming && !password)}><Icon name="key-round" size="xs" /><span>{t('Make connection token')}</span></button>
        </form>
      )}
      {mine.length > 0 && (
        <section className="drawer-section">
          <header><h3>{t('Your connection tokens for {name}', { name: machine })}</h3></header>
          <table className="mini-table">
            <thead><tr><th>{t('User name')}</th><th>{t('Ends')}</th><th>{t('Times used')}</th><th /></tr></thead>
            <tbody>
              {mine.map(x => (
                <tr key={x.id}>
                  <td><code className="mono-text">{x.user}</code></td>
                  <td><time dateTime={x.expires} title={format.dateTime(x.expires)}>{format.relative(x.expires)}</time></td>
                  <td>{t('{used} of {uses}', { used: x.used, uses: x.uses })}</td>
                  <td><button type="button" className="button btn-sm" onClick={() => revoke(x)}>{t('Revoke')}</button></td>
                </tr>
              ))}
            </tbody>
          </table>
        </section>
      )}
      {confirmDialog}
    </Modal>
  )
}
