// Clone: a copy of an item as a new one, made by the vault (POST /vault/items/{id}/clone), in the
// person's own vault or a collection they may edit. It takes the secrets only when the person may see
// them (asking for the password as a reveal does), never the attachments or the password history.
import { useState } from 'react'
import type { FormEvent } from 'react'
import { api, errorText } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { Field, Modal, toast } from '../../ui'
import { canEdit, canSeeSecrets, usePassword } from './shared'
import type { Collection, Folder, Item } from './shared'

export function CloneDialog({ item, folders, collections, onClose, onCloned }: {
  item: Item
  folders: Folder[]
  collections: Collection[] // all the person's; those they may edit are offered
  onClose: () => void
  onCloned: (clone: Item) => void
}) {
  const { t } = useI18n()
  const [name, setName] = useState(() => t('{name} - Clone', { name: item.name }).slice(0, 200))
  const [where, setWhere] = useState('')
  const [folder, setFolder] = useState(item.folder_id ?? '')
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState('')
  const [unlock, passwordDialog] = usePassword()
  const editable = collections.filter(c => canEdit(c.permission))
  const secrets = canSeeSecrets(item.permission)
  const files = item.attachments?.length ?? 0

  async function clone(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setProblem('')
    try {
      const made = await unlock(password => api.post<Item>(`/vault/items/${encodeURIComponent(item.id)}/clone`, {
        name: name.trim(), collection_ids: where ? [where] : [], folder_id: folder, password,
      }), item.reprompt && secrets)
      if (!made) return
      toast(t('{name} added', { name: made.name }))
      onCloned(made)
    } catch (err) {
      setProblem(errorText(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Modal open title={t('Clone {name}', { name: item.name })} onClose={onClose}
      footer={(
        <>
          <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
          <button type="submit" form="vault-clone-form" className="button primary" disabled={busy || name.trim() === ''}>{t('Clone')}</button>
        </>
      )}>
      <form id="vault-clone-form" className="ws-form" onSubmit={clone}>
        <Field label={t('Name')} htmlFor="clone-name">
          <input id="clone-name" value={name} maxLength={200} autoFocus onChange={e => setName(e.target.value)} />
        </Field>
        <div className="form-row">
          <Field label={t('Owner')} htmlFor="clone-where">
            <select id="clone-where" value={where} onChange={e => setWhere(e.target.value)}>
              <option value="">{t('My vault')}</option>
              {editable.map(c => <option key={c.id} value={c.id}>{c.name}</option>)}
            </select>
          </Field>
          <Field label={t('Folder')} htmlFor="clone-folder" help={t('Your own; others file it their way.')}>
            <select id="clone-folder" value={folder} onChange={e => setFolder(e.target.value)}>
              <option value="">{t('No folder')}</option>
              {folders.map(f => <option key={f.id} value={f.id}>{f.name}</option>)}
            </select>
          </Field>
        </div>
        <ul className="vault-clone-notes muted-text">
          <li>{secrets ? t('Its secrets are copied too; this is recorded, as showing them would be.') : t('Its secrets stay behind: you may see this item without them.')}</li>
          <li>{files === 1 ? t('Its attachment stays with the original.') : files > 0 ? t('Its {count} attachments stay with the original.', { count: files }) : t('Attachments are never copied.')}</li>
          <li>{t('The password history starts afresh.')}</li>
        </ul>
        {problem && <p className="operation-error" role="alert">{problem}</p>}
      </form>
      {passwordDialog}
    </Modal>
  )
}
