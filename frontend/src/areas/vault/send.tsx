// Send: a text or a file shared by a link. The browser encrypts it with AES-256-GCM under a random key
// that goes only in the link's fragment (/send/{id}#key), which browsers never send to a server, so
// Beacon stores ciphertext it cannot read. A file Send keeps the file's name and size in the Send's
// ciphertext and uploads the encrypted file after it (a fresh IV, then the ciphertext and tag). Beacon
// cannot show the link again; the browser that made the Send can, from the key it wrapped under a key of
// its own (sendlink.ts). A row opens the Send in a dialog (/vault/sends/{id}), where its settings change without
// its content; a new one is made in a dialog too. The public page (/send/{id}) decrypts it in the recipient's
// browser.
import { useEffect, useState } from 'react'
import type { FormEvent } from 'react'
import { Icon, BeaconMark } from '../../icons'
import { api, ApiError, errorText, useResource } from '../../lib/api'
import { bytesText } from '../../lib/bytes'
import { useI18n } from '../../lib/i18n'
import { leave } from '../../lib/panels'
import { href, navigate } from '../../lib/router'
import { useMe } from '../../lib/session'
import { DataTable, Dialog, EmptyState, Field, Fold, FormProblem, Mark, Menu, Modal, PageHeader, SecretInput, copyText, saveFile, toast, useConfirm, useDraft } from '../../ui'
import type { Column } from '../../ui'
import { heldHere, unwrapLinkKey, wrapLinkKey } from './sendlink'
import { FirstClick, StatePill, fromBase64URL, toBase64URL, uploadSendFile } from './shared'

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

// The mark of each kind of Send.
const sendMarks = { text: { icon: 'file-text' }, file: { icon: 'paperclip' } }

// unfinished is a file Send whose file never came: there is nothing to share, only to delete.
const unfinished = (s: Send) => s.type === 'file' && !s.file_uploaded

export function SendsPage({ selected }: { selected?: string }) {
  const { t, format } = useI18n()
  const me = useMe()
  const sends = useResource<{ sends: Send[] }>('/vault/sends', { interval: 60_000 })
  const [making, setMaking] = useState(false) // not a toggle: a double click leaves it open
  const open = selected ? sends.data?.sends.find(s => s.id === selected) : undefined
  const close = () => navigate(href('/vault/sends') + location.search)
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
      if (s.id === selected) close()
      await sends.reload()
    },
  })
  const nameOf = (s: Send) => s.name || (s.type === 'file' ? t('Untitled file') : t('Untitled'))
  const sizeOf = (s: Send) => (s.type === 'file' ? bytesText(Math.max(0, (s.file_size ?? 0) - fileOverhead)) : '')
  const stateOf = (s: Send): [tone: string, words: string] => unfinished(s) ? ['warning', t('Upload unfinished')]
    : s.disabled ? ['neutral', t('Disabled')] : s.available ? ['success', t('Available')] : ['neutral', t('Ended')]
  const hint = (icon: string, label: string) => <i role="img" aria-label={label} title={label}><Icon name={icon} size="xs" /></i>

  const columns: Column<Send>[] = [
    {
      key: 'name', header: t('Name'), primary: true, value: s => nameOf(s) + ' ' + (s.notes ?? ''),
      render: s => {
        const about = [sizeOf(s), s.notes].filter(Boolean).join(' · ')
        return (
          <span className="vault-name">
            <Mark {...sendMarks[s.type]} size="sm" quiet />
            <span className="vault-name-text">
              <span className="vault-name-line">
                <strong>{nameOf(s)}</strong>
                {s.has_password && hint('lock', t('Asks for a password'))}
                {s.hide_sender && hint('eye-off', t('Does not show who sent it'))}
              </span>
              {about && <small>{about}</small>}
            </span>
          </span>
        )
      },
    },
    { key: 'state', header: t('State'), searchable: false, value: s => stateOf(s)[1], render: s => <StatePill tone={stateOf(s)[0]}>{stateOf(s)[1]}</StatePill> },
    { key: 'views', header: t('Views'), align: 'end', searchable: false, value: s => s.views, render: s => (s.max_views ? `${s.views} / ${s.max_views}` : String(s.views)), phone: false },
    { key: 'expires', header: t('Expires'), searchable: false, value: s => s.expires_at ?? s.deletion_at, render: s => <time dateTime={s.expires_at || s.deletion_at}>{format.dateTime(s.expires_at || s.deletion_at)}</time> },
    {
      key: 'actions', header: '', sortable: false, searchable: false, align: 'end',
      render: s => (
        <span className="vault-quick" data-kept="true">
          {held.has(s.id) && !unfinished(s) && (
            <button type="button" className="icon-button" aria-label={t('Copy link')} title={t('Copy link')} onClick={() => void copyLink(s)}><Icon name="copy" size="xs" /></button>
          )}
          <Menu label={t('Actions for {name}', { name: nameOf(s) })} items={[
            ...(unfinished(s) ? [] : [s.disabled
              ? { label: t('Enable'), icon: 'play', onSelect: () => void setDisabled(s, false) }
              : { label: t('Disable'), icon: 'pause', onSelect: () => void setDisabled(s, true) }]),
            { label: t('Delete'), icon: 'trash', danger: true, onSelect: () => remove(s) },
          ]} />
        </span>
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
      <PageHeader title={t('Send')} actions={newButton} />
      <DataTable label={t('Sends')} rows={sends.data?.sends} loading={sends.loading} error={sends.error && errorText(sends.error)} columns={columns}
        rowKey={s => s.id} urlState defaultSort={{ key: 'expires', dir: 'desc' }} searchPlaceholder={t('Search Sends')}
        onRowClick={s => navigate(href('/vault/sends/' + encodeURIComponent(s.id)) + location.search)} activeKey={selected}
        empty={<EmptyState icon="send" title={t('No Sends')} action={newButton} />} />
      {open && (
        <SendDialog key={open.id} send={open} title={nameOf(open)} state={stateOf(open)}
          onCopy={held.has(open.id) ? () => void copyLink(open) : undefined} onDelete={() => remove(open)} onClose={close}
          onSaved={async () => { close(); await sends.reload() }} />
      )}
      {selected && sends.data && !open && (
        <Dialog title={t('Send')} onClose={close}><EmptyState icon="send" title={t('This Send is not here')} /></Dialog>
      )}
      {making && <NewSend onClose={() => setMaking(false)} onMade={async l => { setMaking(false); setLink(l); await sends.reload() }} />}
      {link && (
        <Modal open title={t('Your Send link')} onClose={() => setLink(null)}
          footer={(
            <>
              <button type="button" className="button" onClick={() => setLink(null)}>{t('Done')}</button>
              <button type="button" className="button primary" onClick={() => void copyText(link.url, t('Link copied'))}><Icon name="copy" size="xs" /><span>{t('Copy link')}</span></button>
            </>
          )}>
          <p className="vault-link mono">{link.url}</p>
          {!link.kept && <p className="field-help">{t('Copy it now. It cannot be shown again.')}</p>}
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
      setBusy(false) // not after a success: the form stays shut until it is gone
      if (made && kind === 'file') await api.del(`/vault/sends/${made.id}`).catch(() => undefined)
      setProblem(errorText(err))
      setProgress(null)
    }
  }

  return (
    <Dialog title={t('New Send')} onClose={onClose}
      footer={(
        <>
          <button type="button" className="button" onClick={() => leave(onClose)} disabled={busy}>{t('Cancel')}</button>
          <button type="submit" form="send-form" className="button primary" disabled={busy || !ready}>{t('Make the link')}</button>
        </>
      )}>
      <FirstClick />
      <form id="send-form" className="ws-form" onSubmit={make}>
        <div className="segmented-choice" role="radiogroup" aria-label={t('Type')}>
          {(['text', 'file'] as const).map(k => (
            <label key={k}>
              <input type="radio" name="send-kind" checked={kind === k} disabled={busy} onChange={() => setKind(k)} />
              <Icon name={sendMarks[k].icon} size="xs" />
              <span>{k === 'file' ? t('File') : t('Text')}</span>
            </label>
          ))}
        </div>
        {kind === 'text'
          ? (
            <Field label={t('Text')} htmlFor="send-text">
              <textarea id="send-text" rows={6} maxLength={30000} value={text} autoFocus onChange={e => setText(e.target.value)} />
            </Field>
          )
          : (
            <Field label={t('File')} htmlFor="send-file" error={tooLarge ? t('Larger than the limit of {limit}', { limit: bytesText(limit) }) : undefined}
              help={t('At most {size}', { size: bytesText(limit) })}>
              <label className="vault-file-drop" data-dragging={dragging || undefined} data-chosen={file ? true : undefined}
                onDragOver={e => { e.preventDefault(); setDragging(true) }} onDragLeave={() => setDragging(false)}
                onDrop={e => { e.preventDefault(); setDragging(false); if (!busy && e.dataTransfer.files[0]) setFile(e.dataTransfer.files[0]) }}>
                <Icon name={file ? 'paperclip' : 'upload'} size="sm" />
                <span>{file ? file.name : t('Choose a file, or drop it here')}</span>
                {file && <small className="muted-text">{bytesText(file.size)}</small>}
                <input id="send-file" type="file" className="sr-only" disabled={busy} onChange={e => setFile(e.target.files?.[0] ?? null)} />
              </label>
            </Field>
          )}
        <div className="form-row">
          <Field label={t('Name')} htmlFor="send-name" help={t('The recipient does not see it')}>
            <input id="send-name" value={name} maxLength={200} onChange={e => setName(e.target.value)} />
          </Field>
          <Field label={t('Deleted after')} htmlFor="send-hours">
            <select id="send-hours" value={hours} onChange={e => setHours(Number(e.target.value))}>
              {lifetimes.map(l => <option key={l.hours} value={l.hours}>{lifetime(l.hours)}</option>)}
            </select>
          </Field>
        </div>
        <Fold title={t('Additional options')}>
          <div className="form-row">
            <Field label={t('Expires after')} htmlFor="send-expires" help={t('The link stops working then')}>
              <select id="send-expires" value={expiresAfter} onChange={e => setExpires(Number(e.target.value))}>
                <option value={0}>{t('When it is deleted')}</option>
                {lifetimes.filter(l => l.hours < hours).map(l => <option key={l.hours} value={l.hours}>{lifetime(l.hours)}</option>)}
              </select>
            </Field>
            <Field label={t('Most views')} htmlFor="send-views" help={kind === 'file' ? t('Each download counts.') : undefined}>
              <input id="send-views" type="number" min={0} max={10000} placeholder={t('No limit')} value={maxViews || ''} onChange={e => setMaxViews(Number(e.target.value))} />
            </Field>
          </div>
          <Field label={t('Password')} htmlFor="send-password">
            <SecretInput id="send-password" value={password} onChange={setPassword} />
          </Field>
          <Field label={t('Private note')} htmlFor="send-notes">
            <textarea id="send-notes" rows={2} maxLength={1000} value={notes} onChange={e => setNotes(e.target.value)} />
          </Field>
          {kind === 'text' && (
            <label className="checkbox-row">
              <input type="checkbox" checked={hideText} onChange={e => setHideText(e.target.checked)} />
              <span>{t('Hide the text until the recipient shows it')}</span>
            </label>
          )}
          <label className="checkbox-row">
            <input type="checkbox" checked={hideSender} onChange={e => setHideSender(e.target.checked)} />
            <span>{t('Do not show who sent it')}</span>
          </label>
        </Fold>
        {progress !== null && (
          <div className="send-progress">
            <progress max={1} value={progress} aria-label={t('Uploading')} />
            <small className="muted-text">{t('Uploading the encrypted file… {percent}%', { percent: Math.round(progress * 100) })}</small>
          </div>
        )}
        {problem && <p className="operation-error" role="alert">{problem}</p>}
      </form>
    </Dialog>
  )
}

// SendDialog is a Send with its settings to change, as Bitwarden's edit has them, without its text or file:
// its name and private note, deletion date and expiry, the most views, its password (set, changed or
// removed), whether it shows who sent it, whether a text is hidden until shown, and whether it is disabled.
function SendDialog({ send, title, state: [tone, words], onCopy, onDelete, onClose, onSaved }: {
  send: Send
  title: string
  state: [tone: string, words: string]
  onCopy?: () => void // where this browser made the Send
  onDelete: () => void
  onClose: () => void
  onSaved: () => void | Promise<void>
}) {
  const { t } = useI18n()
  const [password, setPassword] = useState('')
  const [removePassword, setRemovePassword] = useState(false)
  const expiresEarlier = !!send.expires_at && send.expires_at < send.deletion_at
  const draft = useDraft({
    name: send.name ?? '', notes: send.notes ?? '', deletion: localInput(send.deletion_at), expiry: expiresEarlier ? localInput(send.expires_at!) : '', max_views: send.max_views ?? 0,
    hide_sender: send.hide_sender, hide_text: !!send.hide_text, disabled: send.disabled,
  }, send.revision, password !== '' || removePassword)
  const { value: v, set } = draft
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState('')
  const now = Date.now()
  const local = (s: string) => s.replace('T', ' ')

  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setProblem('')
    try {
      await draft.save(({ deletion, expiry, ...own }, revision) => {
        // it expires when it is deleted, unless it has a time of its own before
        const deletionAt = deletion === undefined ? send.deletion_at : fromLocalInput(v.deletion)
        const times = (deletion !== undefined || expiry !== undefined) && { deletion_at: deletionAt, expires_at: v.expiry ? fromLocalInput(v.expiry) : deletionAt }
        return api.patch(`/vault/sends/${send.id}`, { ...own, ...times, password: removePassword ? '' : password || undefined, revision })
      })
      toast(t('Send saved'))
      await onSaved()
    } catch (err) {
      setBusy(false) // not after a success: the form stays shut until it is gone
      setProblem(errorText(err))
    }
  }

  return (
    <Dialog title={title} subtitle={<span className="vault-item-facts"><span className={'pill-status ' + tone}>{words}</span></span>} onClose={onClose}
      actions={onCopy && !unfinished(send) && <button type="button" className="button" onClick={onCopy}><Icon name="copy" size="xs" /><span>{t('Copy link')}</span></button>}
      footer={(
        <>
          <button type="button" className="button danger dialog-foot-start" onClick={onDelete} disabled={busy}><Icon name="trash" size="xs" /><span>{t('Delete Send')}</span></button>
          <button type="button" className="button" onClick={() => leave(onClose)} disabled={busy}>{t('Cancel')}</button>
          {!unfinished(send) && <button type="submit" form="send-edit-form" className="button primary" disabled={busy || !v.deletion}>{t('Save')}</button>}
        </>
      )}>
      <FirstClick />
      {!unfinished(send) && (
        <form id="send-edit-form" className="ws-form" onSubmit={save}>
          <Field label={t('Name')} htmlFor="send-edit-name" help={t('The recipient does not see it')}>
            <input id="send-edit-name" value={v.name} maxLength={200} onChange={e => set({ name: e.target.value })} />
          </Field>
          <Field label={t('Private note')} htmlFor="send-edit-notes">
            <textarea id="send-edit-notes" rows={2} maxLength={1000} value={v.notes} onChange={e => set({ notes: e.target.value })} />
          </Field>
          <div className="form-row">
            <Field label={t('Deleted at')} htmlFor="send-edit-deletion" help={t('Within 31 days from now.')}>
              <input id="send-edit-deletion" type="datetime-local" required value={v.deletion} min={localInput(now)} max={localInput(now + maxLifetime)}
                onChange={e => set({ deletion: e.target.value })} />
            </Field>
            <Field label={t('Expires at')} htmlFor="send-edit-expiry" help={t('Empty: when it is deleted.')}>
              <input id="send-edit-expiry" type="datetime-local" value={v.expiry} min={localInput(now)} max={v.deletion} onChange={e => set({ expiry: e.target.value })} />
            </Field>
          </div>
          <div className="form-row">
            <Field label={t('Most views')} htmlFor="send-edit-views" help={t('Viewed {count} times so far.', { count: send.views })}>
              <input id="send-edit-views" type="number" min={0} max={10000} placeholder={t('No limit')} value={v.max_views || ''} onChange={e => set({ max_views: Number(e.target.value) })} />
            </Field>
          </div>
          <Field label={send.has_password ? t('New password') : t('Password')} htmlFor="send-edit-password"
            help={send.has_password ? t('Leave empty to keep the current value') : undefined}>
            <SecretInput id="send-edit-password" value={removePassword ? '' : password} onChange={setPassword} />
          </Field>
          {send.has_password && (
            <label className="checkbox-row">
              <input type="checkbox" checked={removePassword} onChange={e => setRemovePassword(e.target.checked)} />
              <span>{t('Remove the password')}</span>
            </label>
          )}
          <label className="checkbox-row">
            <input type="checkbox" checked={v.hide_sender} onChange={e => set({ hide_sender: e.target.checked })} />
            <span>{t('Do not show who sent it')}</span>
          </label>
          {send.type === 'text' && (
            <label className="checkbox-row">
              <input type="checkbox" checked={v.hide_text} onChange={e => set({ hide_text: e.target.checked })} />
              <span>{t('Hide the text until the recipient shows it')}</span>
            </label>
          )}
          <label className="checkbox-row">
            <input type="checkbox" checked={v.disabled} onChange={e => set({ disabled: e.target.checked })} />
            <span>{t('Disabled')}</span>
          </label>
          <FormProblem draft={draft} error={problem} labels={{
            name: t('Name'), notes: t('Private note'), deletion: [t('Deleted at'), local], expiry: [t('Expires at'), local], max_views: [t('Most views'), n => (n ? String(n) : t('No limit'))],
            hide_sender: t('Do not show who sent it'), hide_text: t('Hide the text until the recipient shows it'), disabled: t('Disabled'),
          }} />
        </form>
      )}
    </Dialog>
  )
}

type Access = {
  type?: 'text' | 'file'; file_size?: number
  hide_text?: boolean // the sender hid the text until the recipient shows it
  ciphertext: string; iv: string; sender?: string; expires_at?: string; deletion_at: string; views_left?: number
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
    throw new ApiError(res.status, body.code ?? '', body.error || res.statusText)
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
      saveFile(new Blob([plain], { type: shown.file.type || 'application/octet-stream' }), shown.file.name || 'download')
      setDownloaded(true)
      if (shown.access.views_left !== undefined) setShown({ ...shown, access: { ...shown.access, views_left: Math.max(0, shown.access.views_left - 1) } })
    } catch (err) {
      setProblem(err instanceof DOMException ? t('The file could not be decrypted. Try again.') : errorText(err))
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
        {state === 'broken' && <p>{t('The link is incomplete. Ask the sender for the whole link.')}</p>}
        {state === 'gone' && <p>{t('This Send does not exist or is no longer available.')}</p>}
        {(state === 'ready' || state === 'busy') && (
          <>
            <p className="muted-text">{t('Opening it counts as a view, after which the link may stop working.')}</p>
            <button type="button" className="button primary" disabled={state === 'busy'} onClick={() => void open()}>{t('Open')}</button>
          </>
        )}
        {state === 'password' && (
          <form className="ws-form" onSubmit={open}>
            <Field label={t('Password')} htmlFor="send-access-password" error={problem || undefined}>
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
                <p className="send-text send-text-hidden" aria-label={t('The text is hidden')}>{'•'.repeat(12)}</p>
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
              <Mark {...sendMarks.file} />
              <span className="send-file-text">
                <strong>{shown.file.name}</strong>
                <small className="muted-text">{bytesText(shown.file.size)}</small>
              </span>
              <button type="button" className="button primary" disabled={download !== null || shown.access.views_left === 0} onClick={() => void fetchFile()}>
                <Icon name="download" size="xs" /><span>{t('Download')}</span>
              </button>
            </div>
            {download !== null && (
              <div className="send-progress">
                <progress max={1} value={download} aria-label={t('Downloading')} />
                <small className="muted-text">{t('Downloading and decrypting… {percent}%', { percent: Math.round(download * 100) })}</small>
              </div>
            )}
            {downloaded && <p><span className="pill-status success">{t('Downloaded')}</span></p>}
          </>
        )}
        {state === 'shown' && shown && (
          <p className="muted-text send-meta">
            {shown.access.sender && <span>{t('Sent by {who}.', { who: shown.access.sender })}</span>}
            <span>{t('Available until {when}.', { when: format.dateTime(shown.access.expires_at || shown.access.deletion_at) })}</span>
            {shown.access.views_left !== undefined && <span>{shown.access.views_left === 1 ? t('1 view left.') : t('{count} views left.', { count: shown.access.views_left })}</span>}
          </p>
        )}
        <footer className="muted-text send-foot">{t('Shared with Beacon')}</footer>
      </div>
    </main>
  )
}
