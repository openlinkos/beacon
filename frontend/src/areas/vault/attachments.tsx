// Attachments: an item's files, as in Bitwarden. Upload with the button or by dropping files on the
// open item, with progress; download, which counts as revealing a secret (a recent sign-in, the
// password again for a reprompt item, recorded before the file leaves); delete. The vault encrypts
// each file as it arrives (POST /api/v1/vault/items/{id}/attachments). Uploading needs a permission that
// edits, as does deleting one; downloading one that sees secrets.
import { useRef, useState } from 'react'
import type { DragEvent } from 'react'
import { Icon } from '../../icons'
import { api, errorText, useResource } from '../../lib/api'
import { bytesText } from '../../lib/bytes'
import { useI18n } from '../../lib/i18n'
import { toast, useConfirm } from '../../ui'
import { downloadAttachment, uploadAttachment } from './shared'
import type { Attachment, Item } from './shared'

type Upload = { key: number; name: string; progress: number; error?: string }

type Unlock = <T>(call: (password?: string) => Promise<T>, reprompt?: boolean) => Promise<T | null>

// useAttachmentUploads sends files to item one after another, keeping their progress; onDone runs
// after each one that arrived. drop are the handlers that let files be dropped on the open item.
export function useAttachmentUploads(item: string, enabled: boolean, onDone: () => void) {
  const { t } = useI18n()
  const status = useResource<{ attachment_max_bytes?: number }>(enabled ? '/vault' : null)
  const [uploads, setUploads] = useState<Upload[]>([])
  const [dragging, setDragging] = useState(false)
  const seq = useRef(0)
  const depth = useRef(0)

  async function add(files: FileList | File[]) {
    const max = status.data?.attachment_max_bytes ?? 0
    for (const file of Array.from(files)) {
      const key = ++seq.current
      if (max > 0 && file.size > max) {
        setUploads(u => [...u, { key, name: file.name, progress: 0, error: t('Larger than {limit}, the most one attachment may hold', { limit: bytesText(max) }) }])
        continue
      }
      setUploads(u => [...u, { key, name: file.name, progress: 0 }])
      try {
        await uploadAttachment(item, file, p => setUploads(u => u.map(x => (x.key === key ? { ...x, progress: p } : x))))
        setUploads(u => u.filter(x => x.key !== key))
        toast(t('{name} attached', { name: file.name }))
        onDone()
      } catch (err) {
        setUploads(u => u.map(x => (x.key === key ? { ...x, error: errorText(err) } : x)))
      }
    }
  }

  const hasFiles = (e: DragEvent) => Array.from(e.dataTransfer.types).includes('Files')
  const drop = enabled
    ? {
        onDragEnter: (e: DragEvent) => { if (hasFiles(e)) { e.preventDefault(); depth.current++; setDragging(true) } },
        onDragOver: (e: DragEvent) => { if (hasFiles(e)) { e.preventDefault(); e.dataTransfer.dropEffect = 'copy' } },
        onDragLeave: () => { depth.current = Math.max(0, depth.current - 1); if (depth.current === 0) setDragging(false) },
        onDrop: (e: DragEvent) => {
          if (!hasFiles(e)) return
          e.preventDefault()
          depth.current = 0
          setDragging(false)
          void add(e.dataTransfer.files)
        },
      }
    : {}
  return { uploads, add, dismiss: (key: number) => setUploads(u => u.filter(x => x.key !== key)), dragging, drop }
}

export function AttachmentsSection({ item, canUpload, canDownload, canDelete, uploads, onAdd, onDismiss, onChanged, unlock }: {
  item: Item
  canUpload: boolean
  canDownload: boolean
  canDelete: boolean
  uploads: Upload[]
  onAdd: (files: FileList) => void
  onDismiss: (key: number) => void
  onChanged: () => void
  unlock: Unlock
}) {
  const { t, format } = useI18n()
  const input = useRef<HTMLInputElement>(null)
  const [confirm, confirmDialog] = useConfirm()
  const [busy, setBusy] = useState('')
  const list = item.attachments ?? []
  if (!list.length && !uploads.length && !canUpload) return null

  async function download(a: Attachment) {
    setBusy(a.id)
    try {
      await unlock(password => downloadAttachment(item.id, a, password), item.reprompt)
    } catch (err) {
      toast(errorText(err), 'danger')
    } finally {
      setBusy('')
    }
  }

  const remove = (a: Attachment) => confirm({
    title: t('Delete {name}?', { name: a.name }),
    consequence: t('The file is deleted for good; the item stays.'),
    confirmLabel: t('Delete attachment'),
    run: async () => {
      await api.del(`/vault/items/${encodeURIComponent(item.id)}/attachments/${encodeURIComponent(a.id)}`)
      toast(t('Attachment deleted'))
      onChanged()
    },
  })

  return (
    <section className="vault-notes vault-attachments">
      <h3>
        <span>{t('Attachments')}{list.length > 0 && <span className="muted-text"> · {list.length}</span>}</span>
        {canUpload && (
          <button type="button" className="button btn-sm" onClick={() => input.current?.click()}>
            <Icon name="upload" size="xs" />
            <span>{t('Upload')}</span>
          </button>
        )}
      </h3>
      {canUpload && (
        <input ref={input} type="file" multiple hidden aria-hidden="true" tabIndex={-1}
          onChange={e => { if (e.target.files?.length) onAdd(e.target.files); e.target.value = '' }} />
      )}
      {(list.length > 0 || uploads.length > 0) && (
        <ul className="vault-attachment-list">
          {list.map(a => (
            <li key={a.id}>
              <Icon name="paperclip" size="xs" />
              <span className="vault-attachment-text">
                <span className="vault-attachment-name">{a.name}</span>
                <small className="muted-text">
                  {t('{size}, uploaded {when} by {who}', { size: bytesText(a.size), when: format.dateTime(a.uploaded_at), who: a.uploaded_by || '–' })}
                </small>
              </span>
              <span className="vault-value-actions">
                {canDownload && (
                  <button type="button" className="icon-button" disabled={busy === a.id} onClick={() => void download(a)}
                    title={t('Download {name}', { name: a.name })} aria-label={t('Download {name}', { name: a.name })}>
                    <Icon name="download" size="xs" />
                  </button>
                )}
                {canDelete && (
                  <button type="button" className="icon-button" onClick={() => remove(a)}
                    title={t('Delete {name}', { name: a.name })} aria-label={t('Delete {name}', { name: a.name })}>
                    <Icon name="trash" size="xs" />
                  </button>
                )}
              </span>
            </li>
          ))}
          {uploads.map(u => (
            <li key={'upload-' + u.key} data-error={u.error ? 'true' : undefined}>
              <Icon name={u.error ? 'circle-alert' : 'upload'} size="xs" />
              <span className="vault-attachment-text">
                <span className="vault-attachment-name">{u.name}</span>
                {u.error
                  ? <small className="vault-attachment-error">{u.error}</small>
                  : <progress max={1} value={u.progress} aria-label={t('Uploading {name}', { name: u.name })} />}
              </span>
              {u.error && (
                <span className="vault-value-actions">
                  <button type="button" className="icon-button" onClick={() => onDismiss(u.key)} title={t('Dismiss')} aria-label={t('Dismiss')}>
                    <Icon name="x" size="xs" />
                  </button>
                </span>
              )}
            </li>
          ))}
        </ul>
      )}
      {list.length === 0 && uploads.length === 0 && (
        <p className="muted-text">{t('Drop files on the item, or upload them. Each is encrypted, and downloading one is recorded like revealing a secret.')}</p>
      )}
      {list.length > 0 && !canDownload && <p className="muted-text">{t('Your permission shows the files but does not let you download them.')}</p>}
      {confirmDialog}
    </section>
  )
}
