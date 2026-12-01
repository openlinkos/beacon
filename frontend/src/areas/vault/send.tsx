// Send: a text shared by a link. The browser encrypts the text with AES-256-GCM under a random key
// that goes only in the link's fragment (/send/{id}#key), which browsers never send to a server, so
// Beacon stores ciphertext it cannot read. The link is shown once, when the Send is made: Beacon cannot
// show it again. The public page (/send/{id}) decrypts it in the recipient's browser.
import { useState } from 'react'
import type { FormEvent } from 'react'
import { Icon, BeaconMark } from '../../icons'
import { api, errorText, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { DataTable, EmptyState, Field, Menu, Modal, PageHeader, Tag, copyText, toast, useConfirm } from '../../ui'
import type { Column } from '../../ui'
import { fromBase64URL, toBase64URL } from './shared'

type Send = {
  id: string; name?: string; has_password: boolean; hide_sender: boolean; disabled: boolean; max_views?: number; views: number
  available: boolean; revision: number; created_at: string; expires_at?: string; deletion_at: string
}

const lifetimes = [{ hours: 1 }, { hours: 24 }, { hours: 72 }, { hours: 168 }, { hours: 720 }]

export function SendsPage() {
  const { t, format } = useI18n()
  const sends = useResource<{ sends: Send[] }>('/vault/sends', { interval: 60_000 })
  const [making, setMaking] = useState(false)
  const [link, setLink] = useState('')
  const [confirm, confirmDialog] = useConfirm()

  async function setDisabled(s: Send, disabled: boolean) {
    try {
      await api.patch(`/vault/sends/${s.id}`, { disabled, revision: s.revision })
      await sends.reload()
    } catch (err) {
      toast(errorText(err), 'danger')
    }
  }
  const remove = (s: Send) => confirm({
    title: t('Delete this Send?'),
    consequence: t('Its link stops working at once.'),
    confirmLabel: t('Delete Send'),
    run: async () => {
      await api.del(`/vault/sends/${s.id}`)
      toast(t('Send deleted'))
      await sends.reload()
    },
  })

  const columns: Column<Send>[] = [
    {
      key: 'name', header: t('Name'), primary: true, value: s => s.name ?? '',
      render: s => (
        <span className="group-name">
          <strong>{s.name || t('Untitled')}</strong>
          <small className="mono">/send/{s.id}</small>
        </span>
      ),
    },
    {
      key: 'state', header: t('State'), width: '140px', value: s => (s.available ? 1 : 0),
      render: s => s.disabled ? <Tag name={t('Disabled')} /> : s.available ? <Tag name={t('Available')} color="#047857" /> : <Tag name={t('Ended')} />,
    },
    { key: 'views', header: t('Views'), width: '110px', value: s => s.views, render: s => (s.max_views ? `${s.views} / ${s.max_views}` : String(s.views)) },
    { key: 'expires', header: t('Expires'), width: '170px', value: s => s.expires_at ?? s.deletion_at, render: s => format.dateTime(s.expires_at || s.deletion_at), phone: false },
    {
      key: 'flags', header: '', sortable: false, searchable: false, width: '110px', phone: false,
      render: s => <span className="tag-list">{s.has_password && <Icon name="lock" size="xs" />}{s.hide_sender && <Icon name="eye-off" size="xs" />}</span>,
    },
    {
      key: 'actions', header: '', sortable: false, searchable: false, align: 'end', width: '56px',
      render: s => (
        <Menu label={t('Actions')} items={[
          s.disabled
            ? { label: t('Enable'), icon: 'play', onSelect: () => void setDisabled(s, false) }
            : { label: t('Disable'), icon: 'pause', onSelect: () => void setDisabled(s, true) },
          { label: t('Delete'), icon: 'trash', danger: true, onSelect: () => remove(s) },
        ]} />
      ),
    },
  ]

  const newButton = (
    <button type="button" className="button primary" onClick={() => setMaking(true)}>
      <Icon name="plus" size="xs" /><span>{t('New Send')}</span>
    </button>
  )
  return (
    <div className="page-stack">
      <PageHeader title={t('Send')} subtitle={t('Share a text by a link that expires. It is encrypted in your browser; Beacon cannot read it.')} actions={newButton} />
      <DataTable label={t('Sends')} rows={sends.data?.sends} loading={sends.loading} error={sends.error && errorText(sends.error)} columns={columns}
        rowKey={s => s.id} urlState defaultSort={{ key: 'expires', dir: 'desc' }} searchPlaceholder={t('Search Sends')}
        empty={<EmptyState icon="send" title={t('No Sends')} action={newButton}>{t('A Send shares a password or a note with someone once, without putting it in a chat.')}</EmptyState>} />
      {making && <NewSend onClose={() => setMaking(false)} onMade={async l => { setMaking(false); setLink(l); await sends.reload() }} />}
      {link && (
        <Modal open title={t('Your Send link')} onClose={() => setLink('')}
          footer={<button type="button" className="button primary" onClick={() => setLink('')}>{t('Done')}</button>}>
          <p className="muted-text">{t('Copy it now: the key is only in this link, and Beacon cannot show it again.')}</p>
          <div className="vault-generated">
            <span className="mono vault-link">{link}</span>
            <button type="button" className="icon-button" aria-label={t('Copy the link')} onClick={() => void copyText(link, t('Link copied'))}>
              <Icon name="copy" size="xs" />
            </button>
          </div>
        </Modal>
      )}
      {confirmDialog}
    </div>
  )
}

function NewSend({ onClose, onMade }: { onClose: () => void; onMade: (link: string) => void | Promise<void> }) {
  const { t } = useI18n()
  const [text, setText] = useState('')
  const [name, setName] = useState('')
  const [hours, setHours] = useState(168)
  const [maxViews, setMaxViews] = useState(0)
  const [password, setPassword] = useState('')
  const [hideSender, setHideSender] = useState(false)
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState('')

  async function make(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setProblem('')
    try {
      const key = crypto.getRandomValues(new Uint8Array(32))
      const iv = crypto.getRandomValues(new Uint8Array(12))
      const cryptoKey = await crypto.subtle.importKey('raw', key, 'AES-GCM', false, ['encrypt'])
      const plain = new TextEncoder().encode(JSON.stringify({ text }))
      const ct = new Uint8Array(await crypto.subtle.encrypt({ name: 'AES-GCM', iv }, cryptoKey, plain))
      const deletion = new Date(Date.now() + hours * 3600_000).toISOString()
      const made = await api.post<Send>('/vault/sends', {
        name: name.trim() || undefined, ciphertext: toBase64URL(ct), iv: toBase64URL(iv), deletion_at: deletion, expires_at: deletion,
        max_views: maxViews || undefined, password: password || undefined, hide_sender: hideSender,
      })
      await onMade(`${location.origin}/send/${made.id}#${toBase64URL(key)}`)
    } catch (err) {
      setProblem(errorText(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Modal open wide title={t('New Send')} onClose={onClose}
      footer={(
        <>
          <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
          <button type="submit" form="send-form" className="button primary" disabled={busy || text.trim() === ''}>{t('Make the link')}</button>
        </>
      )}>
      <form id="send-form" className="ws-form" onSubmit={make}>
        <Field label={t('Text')} htmlFor="send-text" help={t('Encrypted in this browser before it leaves it.')}>
          <textarea id="send-text" rows={6} maxLength={30000} value={text} autoFocus onChange={e => setText(e.target.value)} />
        </Field>
        <Field label={t('Name')} htmlFor="send-name" help={t('For your list only; the recipient does not see it.')}>
          <input id="send-name" value={name} maxLength={200} onChange={e => setName(e.target.value)} />
        </Field>
        <div className="form-row">
          <Field label={t('Deleted after')} htmlFor="send-hours">
            <select id="send-hours" value={hours} onChange={e => setHours(Number(e.target.value))}>
              {lifetimes.map(l => <option key={l.hours} value={l.hours}>{l.hours < 24 ? t('{count} hour', { count: l.hours }) : l.hours === 24 ? t('1 day') : t('{count} days', { count: l.hours / 24 })}</option>)}
            </select>
          </Field>
          <Field label={t('Most views')} htmlFor="send-views" help={t('0: no limit')}>
            <input id="send-views" type="number" min={0} max={10000} value={maxViews} onChange={e => setMaxViews(Number(e.target.value))} />
          </Field>
        </div>
        <Field label={t('Password')} htmlFor="send-password" help={t('Optional; the recipient needs it as well as the link.')}>
          <input id="send-password" type="password" autoComplete="new-password" value={password} onChange={e => setPassword(e.target.value)} />
        </Field>
        <label className="checkbox-row">
          <input type="checkbox" checked={hideSender} onChange={e => setHideSender(e.target.checked)} />
          <span>{t('Do not show who sent it')}</span>
        </label>
        {problem && <p className="operation-error" role="alert">{problem}</p>}
      </form>
    </Modal>
  )
}

type Access = { ciphertext: string; iv: string; sender?: string; expires_at?: string; deletion_at: string; views_left?: number }

// PublicSendPage is a Send's link, outside the console: it asks before opening (each opening counts a
// view), then decrypts in the browser with the key in the fragment.
export function PublicSendPage({ id }: { id: string }) {
  const { t, format } = useI18n()
  const key = location.hash.slice(1)
  const [state, setState] = useState<'ready' | 'password' | 'busy' | 'shown' | 'gone' | 'broken'>(key ? 'ready' : 'broken')
  const [password, setPassword] = useState('')
  const [problem, setProblem] = useState('')
  const [shown, setShown] = useState<{ text: string; access: Access } | null>(null)

  async function open(e?: FormEvent) {
    e?.preventDefault()
    setState('busy')
    setProblem('')
    try {
      const res = await fetch(`/api/v1/vault/sends/${encodeURIComponent(id)}/access`, {
        method: 'POST', headers: { 'Content-Type': 'application/json', Accept: 'application/json' }, credentials: 'omit',
        body: JSON.stringify(password ? { password } : {}),
      })
      const body = await res.json().catch(() => ({}))
      if (!res.ok) {
        if (body.code === 'send.password_required') { setState('password'); return }
        if (body.code === 'send.password_wrong') { setState('password'); setProblem(t('The password is not right.')); return }
        if (body.code === 'send.not_found') { setState('gone'); return }
        throw new Error(body.error || res.statusText)
      }
      const access = body as Access
      const cryptoKey = await crypto.subtle.importKey('raw', fromBase64URL(key), 'AES-GCM', false, ['decrypt'])
      const plain = await crypto.subtle.decrypt({ name: 'AES-GCM', iv: fromBase64URL(access.iv) }, cryptoKey, fromBase64URL(access.ciphertext))
      const parsed = JSON.parse(new TextDecoder().decode(plain)) as { text?: string }
      setShown({ text: parsed.text ?? '', access })
      setState('shown')
    } catch (err) {
      setProblem(err instanceof DOMException ? t('The link\'s key does not open this Send. Check that you copied the whole link.') : errorText(err))
      setState('ready')
    }
  }

  return (
    <main className="send-public">
      <div className="send-card">
        <header className="send-head">
          <BeaconMark />
          <h1>{t('Someone sent you a secret')}</h1>
        </header>
        {state === 'broken' && <p>{t('The link is incomplete: the part after # holds the key. Ask for the whole link again.')}</p>}
        {state === 'gone' && <p>{t('This Send does not exist or is no longer available.')}</p>}
        {(state === 'ready' || state === 'busy') && (
          <>
            <p className="muted-text">{t('It is decrypted in this browser. Opening it counts as one view, and it may stop working after that.')}</p>
            <button type="button" className="button primary" disabled={state === 'busy'} onClick={() => void open()}>{t('Show the text')}</button>
          </>
        )}
        {state === 'password' && (
          <form className="ws-form" onSubmit={open}>
            <Field label={t('This Send is protected by a password')} htmlFor="send-access-password" error={problem || undefined}>
              <input id="send-access-password" type="password" autoFocus value={password} onChange={e => setPassword(e.target.value)} />
            </Field>
            <button type="submit" className="button primary" disabled={!password}>{t('Show the text')}</button>
          </form>
        )}
        {problem && state !== 'password' && <p className="operation-error" role="alert">{problem}</p>}
        {state === 'shown' && shown && (
          <>
            <pre className="send-text">{shown.text}</pre>
            <div className="send-actions">
              <button type="button" className="button" onClick={() => void copyText(shown.text, t('Copied'), true)}>
                <Icon name="copy" size="xs" /><span>{t('Copy')}</span>
              </button>
            </div>
            <p className="muted-text send-meta">
              {shown.access.sender && <span>{t('Sent by {who}.', { who: shown.access.sender })}</span>}
              <span>{t('Available until {when}.', { when: format.dateTime(shown.access.expires_at || shown.access.deletion_at) })}</span>
              {shown.access.views_left !== undefined && <span>{t('{count} views left.', { count: shown.access.views_left })}</span>}
            </p>
          </>
        )}
        <footer className="muted-text send-foot">{t('Shared with Beacon. The key never left the sender\'s and your browsers.')}</footer>
      </div>
    </main>
  )
}
