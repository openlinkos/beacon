// Send: a text or a file shared by a link. The browser encrypts it with AES-256-GCM under a random key
// that goes only in the link's fragment (/send/{id}#key), which browsers never send to a server, so
// Beacon stores ciphertext it cannot read. A file Send keeps the file's name and size in the Send's
// ciphertext and uploads the encrypted file after it (a fresh IV, then the ciphertext and tag). Beacon
// cannot show the link again; the browser that made the Send can, from the key it wrapped under a key of
// its own (sendlink.ts). A Send's settings change without its content. The public page (/send/{id})
// decrypts it in the recipient's browser.
import { useEffect, useState } from 'react'
import type { FormEvent } from 'react'
import { Icon, BeaconMark } from '../../icons'
import { api, ApiError, errorText, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { useMe } from '../../lib/session'
import { DataTable, EmptyState, Field, Menu, Modal, PageHeader, SecretInput, Tag, copyText, toast, useConfirm } from '../../ui'
import type { Column } from '../../ui'
import { heldHere, unwrapLinkKey, wrapLinkKey } from './sendlink'
import { formatBytes, fromBase64URL, toBase64URL, uploadSendFile } from './shared'

type Send = {
  id: string; type: 'text' | 'file'; file_size?: number; file_uploaded?: boolean
  name?: string; has_password: boolean; hide_sender: boolean; disabled: boolean; max_views?: number; views: number
  notes?: string // the owner's private note: never the recipient's, nor part of what the link encrypts
  hide_text?: boolean // a text Send's text is hidden on the recipient's page until they show it
  available: boolean; revision: number; created_at: string; expires_at?: string; deletion_at: string
  link_key?: string // its key, wrapped by the browser that made it
}

// The most a Send may live, as Beacon allows it.
const maxLifetime = 31 * 24 * 3600_000

// localInput is a time as a datetime-local field takes it; fromLocalInput the other way.
function localInput(iso: string | number): string {
  const d = new Date(iso)
  return new Date(d.getTime() - d.getTimezoneOffset() * 60_000).toISOString().slice(0, 16)
}
const fromLocalInput = (v: string) => new Date(v).toISOString()

// The file's own details, encrypted as the Send's ciphertext.
type FileMeta = { name: string; type?: string; size: number }

// What encryption adds to a file: the IV before it and the tag after.
const fileOverhead = 28

const lifetimes = [{ hours: 1 }, { hours: 24 }, { hours: 72 }, { hours: 168 }, { hours: 720 }]

async function encrypt(key: CryptoKey, plain: BufferSource): Promise<{ iv: Uint8Array<ArrayBuffer>; ct: Uint8Array<ArrayBuffer> }> {
  const iv = crypto.getRandomValues(new Uint8Array(12))
  return { iv, ct: new Uint8Array(await crypto.subtle.encrypt({ name: 'AES-GCM', iv }, key, plain)) }
}

export function SendsPage() {
  const { t, format } = useI18n()
  const me = useMe()
  const sends = useResource<{ sends: Send[] }>('/vault/sends', { interval: 60_000 })
  const [making, setMaking] = useState(false)
  const [editing, setEditing] = useState<Send | null>(null)
  const [link, setLink] = useState<{ url: string; kept: boolean } | null>(null)
  const [confirm, confirmDialog] = useConfirm()
  // The Sends whose links this browser can rebuild: it wrapped their keys.
  const [held, setHeld] = useState<Set<string>>(new Set())
  useEffect(() => {
    let live = true
    const list = sends.data?.sends ?? []
    void Promise.all(list.map(async s => [s.id, await heldHere(me.username ?? '', s.link_key)] as const)).then(found => {
      if (live) setHeld(new Set(found.filter(([, ok]) => ok).map(([id]) => id)))
    })
    return () => { live = false }
  }, [sends.data, me.username])

  async function copyLink(s: Send) {
    const key = s.link_key ? await unwrapLinkKey(me.username ?? '', s.id, s.link_key) : null
    if (!key) {
      toast(t('Only the browser that made this Send can copy its link again.'), 'danger')
      return
    }
    await copyText(`${location.origin}/send/${s.id}#${key}`, t('Link copied'))
  }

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
    consequence: s.type === 'file' ? t('Its link stops working at once, and its file is deleted.') : t('Its link stops working at once.'),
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
        <span className="send-name">
          <Icon name={s.type === 'file' ? 'paperclip' : 'file-text'} size="xs" />
          <span className="group-name">
            <strong>{s.name || (s.type === 'file' ? t('Untitled file') : t('Untitled'))}</strong>
            <small className="mono">/send/{s.id}</small>
            {s.notes && <small className="send-note" title={s.notes}>{s.notes}</small>}
          </span>
        </span>
      ),
    },
    {
      key: 'kind', header: t('What'), width: '130px', phone: false, value: s => (s.type === 'file' ? s.file_size ?? 0 : 0),
      render: s => (s.type === 'file' ? t('File, {size}', { size: formatBytes(Math.max(0, (s.file_size ?? 0) - fileOverhead)) }) : t('Text')),
    },
    {
      key: 'state', header: t('State'), width: '160px', value: s => (s.available ? 1 : 0),
      render: s => s.type === 'file' && !s.file_uploaded ? <Tag name={t('Upload unfinished')} color="#b45309" />
        : s.disabled ? <Tag name={t('Disabled')} /> : s.available ? <Tag name={t('Available')} color="#047857" /> : <Tag name={t('Ended')} />,
    },
    { key: 'views', header: t('Views'), width: '100px', value: s => s.views, render: s => (s.max_views ? `${s.views} / ${s.max_views}` : String(s.views)) },
    { key: 'expires', header: t('Expires'), width: '170px', value: s => s.expires_at ?? s.deletion_at, render: s => format.dateTime(s.expires_at || s.deletion_at), phone: false },
    {
      key: 'flags', header: '', sortable: false, searchable: false, width: '70px', phone: false,
      render: s => <span className="tag-list">{s.has_password && <Icon name="lock" size="xs" />}{s.hide_sender && <Icon name="eye-off" size="xs" />}</span>,
    },
    {
      key: 'actions', header: '', sortable: false, searchable: false, align: 'end', width: '56px',
      render: s => (
        <Menu label={t('Actions')} items={[
          held.has(s.id)
            ? { label: t('Copy link'), icon: 'copy', onSelect: () => void copyLink(s) }
            : { label: t('Copy link: only in the browser that made it'), icon: 'copy', disabled: true, onSelect: () => undefined },
          ...(s.type === 'file' && !s.file_uploaded ? [] : [{ label: t('Edit'), icon: 'edit', onSelect: () => setEditing(s) }]),
          ...(s.type === 'file' && !s.file_uploaded ? [] : [s.disabled
            ? { label: t('Enable'), icon: 'play', onSelect: () => void setDisabled(s, false) }
            : { label: t('Disable'), icon: 'pause', onSelect: () => void setDisabled(s, true) }]),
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
      <PageHeader title={t('Send')} subtitle={t('Share a text or a file by a link that expires. It is encrypted in your browser; Beacon cannot read it.')} actions={newButton} />
      <DataTable label={t('Sends')} rows={sends.data?.sends} loading={sends.loading} error={sends.error && errorText(sends.error)} columns={columns}
        rowKey={s => s.id} urlState defaultSort={{ key: 'expires', dir: 'desc' }} searchPlaceholder={t('Search Sends')}
        empty={<EmptyState icon="send" title={t('No Sends')} action={newButton}>{t('A Send shares a password, a note or a file with someone once, without putting it in a chat.')}</EmptyState>} />
      {making && <NewSend onClose={() => { setMaking(false); void sends.reload() }} onMade={async l => { setMaking(false); setLink(l); await sends.reload() }} />}
      {editing && <EditSend send={editing} onClose={() => setEditing(null)} onSaved={async () => { setEditing(null); await sends.reload() }} />}
      {link && (
        <Modal open title={t('Your Send link')} onClose={() => setLink(null)}
          footer={<button type="button" className="button primary" onClick={() => setLink(null)}>{t('Done')}</button>}>
          <p className="muted-text">{link.kept
            ? t('The key is only in this link. This browser can copy it again from the list of Sends; Beacon cannot read it.')
            : t('Copy it now: the key is only in this link, and Beacon cannot show it again.')}</p>
          <div className="vault-generated">
            <span className="mono vault-link">{link.url}</span>
            <button type="button" className="icon-button" aria-label={t('Copy the link')} onClick={() => void copyText(link.url, t('Link copied'))}>
              <Icon name="copy" size="xs" />
            </button>
          </div>
        </Modal>
      )}
      {confirmDialog}
    </div>
  )
}

function NewSend({ onClose, onMade }: { onClose: () => void; onMade: (link: { url: string; kept: boolean }) => void | Promise<void> }) {
  const { t } = useI18n()
  const me = useMe()
  const status = useResource<{ send_file_max_bytes?: number }>('/vault')
  const limit = status.data?.send_file_max_bytes ?? 100 << 20
  const [kind, setKind] = useState<'text' | 'file'>('text')
  const [text, setText] = useState('')
  const [file, setFile] = useState<File | null>(null)
  const [name, setName] = useState('')
  const [hours, setHours] = useState(168)
  const [expires, setExpires] = useState(0) // hours until the link stops working; 0: when it is deleted
  const expiresAfter = expires < hours ? expires : 0
  const lifetime = (h: number) => (h < 24 ? t('{count} hour', { count: h }) : h === 24 ? t('1 day') : t('{count} days', { count: h / 24 }))
  const [maxViews, setMaxViews] = useState(0)
  const [password, setPassword] = useState('')
  const [hideSender, setHideSender] = useState(false)
  const [notes, setNotes] = useState('')
  const [hideText, setHideText] = useState(false)
  const [busy, setBusy] = useState(false)
  const [progress, setProgress] = useState<number | null>(null)
  const [problem, setProblem] = useState('')
  const [dragging, setDragging] = useState(false)
  const tooLarge = !!file && file.size > limit
  const ready = kind === 'text' ? text.trim() !== '' : !!file && !tooLarge

  async function make(e: FormEvent) {
    e.preventDefault()
    if (!ready) return
    setBusy(true)
    setProblem('')
    let made: Send | null = null
    try {
      const key = crypto.getRandomValues(new Uint8Array(32))
      const cryptoKey = await crypto.subtle.importKey('raw', key, 'AES-GCM', false, ['encrypt'])
      const deletion = new Date(Date.now() + hours * 3600_000).toISOString()
      const expiry = expiresAfter ? new Date(Date.now() + expiresAfter * 3600_000).toISOString() : deletion
      const settings = {
        name: name.trim() || undefined, deletion_at: deletion, expires_at: expiry,
        max_views: maxViews || undefined, password: password || undefined, hide_sender: hideSender,
        notes: notes.trim() || undefined, hide_text: kind === 'text' && hideText ? true : undefined,
      }
      // keep (wrapLinkKey) the key wrapped for this browser, bound to the Send's id, once Beacon has made it
      const keep = async (s: Send) => {
        const linkKey = await wrapLinkKey(me.username ?? '', s.id, key)
        return linkKey ? api.patch<Send>(`/vault/sends/${s.id}`, { link_key: linkKey, revision: s.revision }).catch(() => s) : s
      }
      let blob: Blob | null = null
      if (kind === 'text') {
        const { iv, ct } = await encrypt(cryptoKey, new TextEncoder().encode(JSON.stringify({ text })))
        made = await api.post<Send>('/vault/sends', { ...settings, ciphertext: toBase64URL(ct), iv: toBase64URL(iv) })
      } else {
        const f = file!
        const meta: FileMeta = { name: f.name, type: f.type || undefined, size: f.size }
        const head = await encrypt(cryptoKey, new TextEncoder().encode(JSON.stringify({ file: meta })))
        const body = await encrypt(cryptoKey, await f.arrayBuffer())
        blob = new Blob([body.iv, body.ct], { type: 'application/octet-stream' })
        made = await api.post<Send>('/vault/sends', {
          ...settings, type: 'file', file_size: blob.size, ciphertext: toBase64URL(head.ct), iv: toBase64URL(head.iv),
        })
      }
      const kept = await keep(made)
      if (blob) {
        setProgress(0)
        await uploadSendFile(made.id, blob, setProgress)
      }
      await onMade({ url: `${location.origin}/send/${made.id}#${toBase64URL(key)}`, kept: kept !== made })
    } catch (err) {
      if (made && kind === 'file') await api.del(`/vault/sends/${made.id}`).catch(() => undefined)
      setProblem(errorText(err))
      setProgress(null)
    } finally {
      setBusy(false)
    }
  }

  return (
    <Modal open wide title={t('New Send')} onClose={onClose}
      footer={(
        <>
          <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
          <button type="submit" form="send-form" className="button primary" disabled={busy || !ready}>{t('Make the link')}</button>
        </>
      )}>
      <form id="send-form" className="ws-form" onSubmit={make}>
        <div className="vault-type-switch" role="radiogroup" aria-label={t('What')}>
          {(['text', 'file'] as const).map(k => (
            <button key={k} type="button" role="radio" aria-checked={kind === k} className="vault-type-choice" disabled={busy} onClick={() => setKind(k)}>
              <Icon name={k === 'file' ? 'paperclip' : 'file-text'} size="xs" />
              <span>{k === 'file' ? t('File') : t('Text')}</span>
            </button>
          ))}
        </div>
        {kind === 'text'
          ? (
            <Field label={t('Text')} htmlFor="send-text" help={t('Encrypted in this browser before it leaves it.')}>
              <textarea id="send-text" rows={6} maxLength={30000} value={text} autoFocus onChange={e => setText(e.target.value)} />
            </Field>
          )
          : (
            <Field label={t('File')} htmlFor="send-file" error={tooLarge ? t('The file is larger than {size}, the most a Send may share.', { size: formatBytes(limit) }) : undefined}
              help={t('At most {size}. Encrypted in this browser before it leaves it; its name is encrypted too.', { size: formatBytes(limit) })}>
              <label className="vault-file-drop" data-dragging={dragging || undefined} data-chosen={file ? true : undefined}
                onDragOver={e => { e.preventDefault(); setDragging(true) }} onDragLeave={() => setDragging(false)}
                onDrop={e => { e.preventDefault(); setDragging(false); if (!busy && e.dataTransfer.files[0]) setFile(e.dataTransfer.files[0]) }}>
                <Icon name={file ? 'paperclip' : 'upload'} size="sm" />
                <span>{file ? file.name : t('Choose a file, or drop it here')}</span>
                {file && <small className="muted-text">{formatBytes(file.size)}</small>}
                <input id="send-file" type="file" className="sr-only" disabled={busy} onChange={e => setFile(e.target.files?.[0] ?? null)} />
              </label>
            </Field>
          )}
        <Field label={t('Name')} htmlFor="send-name" help={t('For your list only; the recipient does not see it.')}>
          <input id="send-name" value={name} maxLength={200} onChange={e => setName(e.target.value)} />
        </Field>
        <Field label={t('Private note')} htmlFor="send-notes" help={t('Only you see it; it is not part of the encrypted content, and the recipient never sees it.')}>
          <textarea id="send-notes" rows={2} maxLength={1000} value={notes} onChange={e => setNotes(e.target.value)} />
        </Field>
        <div className="form-row">
          <Field label={t('Deleted after')} htmlFor="send-hours">
            <select id="send-hours" value={hours} onChange={e => setHours(Number(e.target.value))}>
              {lifetimes.map(l => <option key={l.hours} value={l.hours}>{lifetime(l.hours)}</option>)}
            </select>
          </Field>
          <Field label={t('Expires after')} htmlFor="send-expires" help={t('The link stops working then; the Send stays in your list until it is deleted.')}>
            <select id="send-expires" value={expiresAfter} onChange={e => setExpires(Number(e.target.value))}>
              <option value={0}>{t('When it is deleted')}</option>
              {lifetimes.filter(l => l.hours < hours).map(l => <option key={l.hours} value={l.hours}>{lifetime(l.hours)}</option>)}
            </select>
          </Field>
          <Field label={t('Most views')} htmlFor="send-views" help={kind === 'file' ? t('0: no limit. Each download counts.') : t('0: no limit')}>
            <input id="send-views" type="number" min={0} max={10000} value={maxViews} onChange={e => setMaxViews(Number(e.target.value))} />
          </Field>
        </div>
        <Field label={t('Password')} htmlFor="send-password" help={t('Optional; the recipient needs it as well as the link.')}>
          <SecretInput id="send-password" value={password} onChange={setPassword} />
        </Field>
        <label className="checkbox-row">
          <input type="checkbox" checked={hideSender} onChange={e => setHideSender(e.target.checked)} />
          <span>{t('Do not show who sent it')}</span>
        </label>
        {kind === 'text' && (
          <label className="checkbox-row">
            <input type="checkbox" checked={hideText} onChange={e => setHideText(e.target.checked)} />
            <span>{t('Hide the text until the recipient shows it')}</span>
          </label>
        )}
        {progress !== null && (
          <div className="send-progress" role="progressbar" aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.round(progress * 100)} aria-label={t('Uploading')}>
            <span style={{ width: `${Math.round(progress * 100)}%` }} />
            <small className="muted-text">{t('Uploading the encrypted file… {percent}%', { percent: Math.round(progress * 100) })}</small>
          </div>
        )}
        {problem && <p className="operation-error" role="alert">{problem}</p>}
      </form>
    </Modal>
  )
}

// EditSend changes a Send's settings, as Bitwarden's edit does, without its text or file: its name and
// private note, deletion date and expiry, the most views, its password (set, changed or removed), whether
// it shows who sent it, whether a text is hidden until shown, and whether it is disabled.
function EditSend({ send, onClose, onSaved }: { send: Send; onClose: () => void; onSaved: () => void | Promise<void> }) {
  const { t } = useI18n()
  const [name, setName] = useState(send.name ?? '')
  const [deletion, setDeletion] = useState(localInput(send.deletion_at))
  const expiresEarlier = !!send.expires_at && send.expires_at < send.deletion_at
  const [expiry, setExpiry] = useState(expiresEarlier ? localInput(send.expires_at!) : '')
  const [maxViews, setMaxViews] = useState(send.max_views ?? 0)
  const [password, setPassword] = useState('')
  const [removePassword, setRemovePassword] = useState(false)
  const [hideSender, setHideSender] = useState(send.hide_sender)
  const [notes, setNotes] = useState(send.notes ?? '')
  const [hideText, setHideText] = useState(!!send.hide_text)
  const [disabled, setDisabled] = useState(send.disabled)
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState('')
  const now = Date.now()

  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setProblem('')
    try {
      const deletionAt = fromLocalInput(deletion)
      await api.patch(`/vault/sends/${send.id}`, {
        name: name.trim(), deletion_at: deletionAt, expires_at: expiry ? fromLocalInput(expiry) : deletionAt,
        max_views: maxViews, hide_sender: hideSender, disabled, notes: notes.trim(),
        hide_text: send.type === 'text' ? hideText : undefined,
        password: removePassword ? '' : password || undefined, revision: send.revision,
      })
      toast(t('Send saved'))
      await onSaved()
    } catch (err) {
      setProblem(err instanceof ApiError && err.code === 'vault.conflict' ? t('Someone changed this Send meanwhile. Close it and open it again.') : errorText(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Modal open wide title={t('Edit Send')} onClose={onClose}
      footer={(
        <>
          <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
          <button type="submit" form="send-edit-form" className="button primary" disabled={busy || !deletion}>{t('Save')}</button>
        </>
      )}>
      <form id="send-edit-form" className="ws-form" onSubmit={save}>
        <p className="muted-text">{send.type === 'file' ? t('Its file stays as it was made; make a new Send for another.') : t('Its text stays as it was made; make a new Send for another.')}</p>
        <Field label={t('Name')} htmlFor="send-edit-name" help={t('For your list only; the recipient does not see it.')}>
          <input id="send-edit-name" value={name} maxLength={200} onChange={e => setName(e.target.value)} />
        </Field>
        <Field label={t('Private note')} htmlFor="send-edit-notes" help={t('Only you see it; it is not part of the encrypted content, and the recipient never sees it.')}>
          <textarea id="send-edit-notes" rows={2} maxLength={1000} value={notes} onChange={e => setNotes(e.target.value)} />
        </Field>
        <div className="form-row">
          <Field label={t('Deleted at')} htmlFor="send-edit-deletion" help={t('Within 31 days from now.')}>
            <input id="send-edit-deletion" type="datetime-local" required value={deletion} min={localInput(now)} max={localInput(now + maxLifetime)}
              onChange={e => setDeletion(e.target.value)} />
          </Field>
          <Field label={t('Expires at')} htmlFor="send-edit-expiry" help={t('Empty: when it is deleted.')}>
            <input id="send-edit-expiry" type="datetime-local" value={expiry} min={localInput(now)} max={deletion} onChange={e => setExpiry(e.target.value)} />
          </Field>
          <Field label={t('Most views')} htmlFor="send-edit-views" help={t('0: no limit. Viewed {count} times so far.', { count: send.views })}>
            <input id="send-edit-views" type="number" min={0} max={10000} value={maxViews} onChange={e => setMaxViews(Number(e.target.value))} />
          </Field>
        </div>
        <Field label={send.has_password ? t('New password') : t('Password')} htmlFor="send-edit-password"
          help={send.has_password ? t('It has a password. Leave this empty to keep it.') : t('Optional; the recipient needs it as well as the link.')}>
          <SecretInput id="send-edit-password" value={removePassword ? '' : password} onChange={setPassword} />
        </Field>
        {send.has_password && (
          <label className="checkbox-row">
            <input type="checkbox" checked={removePassword} onChange={e => setRemovePassword(e.target.checked)} />
            <span>{t('Remove the password')}</span>
          </label>
        )}
        <label className="checkbox-row">
          <input type="checkbox" checked={hideSender} onChange={e => setHideSender(e.target.checked)} />
          <span>{t('Do not show who sent it')}</span>
        </label>
        {send.type === 'text' && (
          <label className="checkbox-row">
            <input type="checkbox" checked={hideText} onChange={e => setHideText(e.target.checked)} />
            <span>{t('Hide the text until the recipient shows it')}</span>
          </label>
        )}
        <label className="checkbox-row">
          <input type="checkbox" checked={disabled} onChange={e => setDisabled(e.target.checked)} />
          <span>{t('Disabled: nobody can open it')}</span>
        </label>
        {problem && <p className="operation-error" role="alert">{problem}</p>}
      </form>
    </Modal>
  )
}

type Access = {
  type?: 'text' | 'file'; file_size?: number
  hide_text?: boolean // the sender hid the text until the recipient shows it
  ciphertext: string; iv: string; sender?: string; expires_at?: string; deletion_at: string; views_left?: number
}

// saveBlob offers a decrypted file to the recipient under its own name.
function saveBlob(name: string, blob: Blob) {
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = name || 'download'
  document.body.appendChild(a)
  a.click()
  a.remove()
  window.setTimeout(() => URL.revokeObjectURL(url), 10_000)
}

// PublicSendPage is a Send's link, outside the console: it asks before opening, then decrypts in the
// browser with the key in the fragment. Showing a text counts a view; a file shows its name and size,
// and downloading it counts.
export function PublicSendPage({ id }: { id: string }) {
  const { t, format } = useI18n()
  const key = location.hash.slice(1)
  const [state, setState] = useState<'ready' | 'password' | 'busy' | 'shown' | 'gone' | 'broken'>(key ? 'ready' : 'broken')
  const [password, setPassword] = useState('')
  const [problem, setProblem] = useState('')
  const [shown, setShown] = useState<{ text?: string; file?: FileMeta; access: Access } | null>(null)
  const [download, setDownload] = useState<number | null>(null)
  const [downloaded, setDownloaded] = useState(false)
  const [revealed, setRevealed] = useState(false) // a hidden text, shown

  const importKey = () => crypto.subtle.importKey('raw', fromBase64URL(key), 'AES-GCM', false, ['decrypt'])

  async function post(path: string): Promise<Response> {
    return fetch(`/api/v1/vault/sends/${encodeURIComponent(id)}/${path}`, {
      method: 'POST', headers: { 'Content-Type': 'application/json', Accept: 'application/json' }, credentials: 'omit',
      body: JSON.stringify(password ? { password } : {}),
    })
  }

  // refused handles an answer that is not the Send; true when it was one.
  async function refused(res: Response): Promise<boolean> {
    if (res.ok) return false
    const body = await res.json().catch(() => ({})) as { code?: string; error?: string }
    if (body.code === 'send.password_required') { setState('password'); return true }
    if (body.code === 'send.password_wrong') { setState('password'); setProblem(t('The password is not right.')); return true }
    if (body.code === 'send.not_found') { setState('gone'); return true }
    throw new Error(body.error || res.statusText)
  }

  async function open(e?: FormEvent) {
    e?.preventDefault()
    setState('busy')
    setProblem('')
    try {
      const res = await post('access')
      if (await refused(res)) return
      const access = await res.json() as Access
      const plain = await crypto.subtle.decrypt({ name: 'AES-GCM', iv: fromBase64URL(access.iv) }, await importKey(), fromBase64URL(access.ciphertext))
      const parsed = JSON.parse(new TextDecoder().decode(plain)) as { text?: string; file?: FileMeta }
      setShown(access.type === 'file' ? { file: parsed.file ?? { name: '', size: 0 }, access } : { text: parsed.text ?? '', access })
      setState('shown')
    } catch (err) {
      setProblem(err instanceof DOMException ? t('The link\'s key does not open this Send. Check that you copied the whole link.') : errorText(err))
      setState('ready')
    }
  }

  async function fetchFile() {
    if (!shown?.file) return
    setProblem('')
    setDownload(0)
    try {
      const res = await post('access/file')
      if (await refused(res)) return
      const total = Number(res.headers.get('Content-Length')) || shown.access.file_size || 0
      const chunks: Uint8Array[] = []
      let got = 0
      const reader = res.body!.getReader()
      for (;;) {
        const { done, value } = await reader.read()
        if (done) break
        chunks.push(value)
        got += value.length
        if (total) setDownload(got / total)
      }
      const blob = new Uint8Array(new ArrayBuffer(got))
      let at = 0
      for (const c of chunks) { blob.set(c, at); at += c.length }
      const plain = await crypto.subtle.decrypt({ name: 'AES-GCM', iv: blob.subarray(0, 12) }, await importKey(), blob.subarray(12))
      saveBlob(shown.file.name, new Blob([plain], { type: shown.file.type || 'application/octet-stream' }))
      setDownloaded(true)
      if (shown.access.views_left !== undefined) setShown({ ...shown, access: { ...shown.access, views_left: Math.max(0, shown.access.views_left - 1) } })
    } catch (err) {
      setProblem(err instanceof DOMException ? t('The file does not open with this link\'s key: it may have been changed on the way. Try again.') : errorText(err))
    } finally {
      setDownload(null)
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
            <p className="muted-text">{t('It is decrypted in this browser. Showing a text or downloading a file counts as one view, and it may stop working after that.')}</p>
            <button type="button" className="button primary" disabled={state === 'busy'} onClick={() => void open()}>{t('Open')}</button>
          </>
        )}
        {state === 'password' && (
          <form className="ws-form" onSubmit={open}>
            <Field label={t('This Send is protected by a password')} htmlFor="send-access-password" error={problem || undefined}>
              <input id="send-access-password" type="password" autoFocus value={password} onChange={e => setPassword(e.target.value)} />
            </Field>
            <button type="submit" className="button primary" disabled={!password}>{t('Open')}</button>
          </form>
        )}
        {problem && state !== 'password' && <p className="operation-error" role="alert">{problem}</p>}
        {state === 'shown' && shown?.text !== undefined && (
          <>
            {shown.access.hide_text && !revealed
              ? (
                <>
                  <p className="muted-text">{t('The sender hid the text until you show it.')}</p>
                  <p className="send-text send-text-hidden" aria-label={t('The text is hidden')}>{'•'.repeat(12)}</p>
                </>
              )
              : <pre className="send-text">{shown.text}</pre>}
            <div className="send-actions">
              {shown.access.hide_text && (
                <button type="button" className="button" aria-pressed={revealed} onClick={() => setRevealed(!revealed)}>
                  <Icon name={revealed ? 'eye-off' : 'eye'} size="xs" /><span>{revealed ? t('Hide the text') : t('Show the text')}</span>
                </button>
              )}
              <button type="button" className="button" onClick={() => void copyText(shown.text!, t('Copied'), true)}>
                <Icon name="copy" size="xs" /><span>{t('Copy')}</span>
              </button>
            </div>
          </>
        )}
        {state === 'shown' && shown?.file && (
          <>
            <div className="send-file">
              <span className="send-file-icon" aria-hidden="true"><Icon name="paperclip" size="sm" /></span>
              <span className="send-file-text">
                <strong>{shown.file.name}</strong>
                <small className="muted-text">{formatBytes(shown.file.size)}</small>
              </span>
              <button type="button" className="button primary" disabled={download !== null || shown.access.views_left === 0} onClick={() => void fetchFile()}>
                <Icon name="download" size="xs" /><span>{t('Download')}</span>
              </button>
            </div>
            {download !== null && (
              <div className="send-progress" role="progressbar" aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.round(download * 100)} aria-label={t('Downloading')}>
                <span style={{ width: `${Math.round(download * 100)}%` }} />
                <small className="muted-text">{t('Downloading and decrypting… {percent}%', { percent: Math.round(download * 100) })}</small>
              </div>
            )}
            {downloaded && <p className="vault-ok"><Icon name="check-circle" size="xs" /> {t('Downloaded and decrypted in this browser.')}</p>}
          </>
        )}
        {state === 'shown' && shown && (
          <p className="muted-text send-meta">
            {shown.access.sender && <span>{t('Sent by {who}.', { who: shown.access.sender })}</span>}
            <span>{t('Available until {when}.', { when: format.dateTime(shown.access.expires_at || shown.access.deletion_at) })}</span>
            {shown.access.views_left !== undefined && <span>{shown.access.views_left === 1 ? t('1 view left.') : t('{count} views left.', { count: shown.access.views_left })}</span>}
          </p>
        )}
        <footer className="muted-text send-foot">{t('Shared with Beacon. The key never left the sender\'s and your browsers.')}</footer>
      </div>
    </main>
  )
}
