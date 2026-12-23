// Clone: a copy of an item as a new one, made by the vault (POST /vault/items/{id}/clone), in the
// person's own vault or a collection they may edit. It takes the secrets only when the person may see
// them (asking for the password as a reveal does), never the attachments or the password history. The item's
// dialog (item.tsx) turns into this form, whose foot it holds, and shows the copy afterwards.
import { useEffect, useRef, useState } from 'react'
import type { FormEvent } from 'react'
import { api, errorText } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { Field, toast } from '../../ui'
import type { FormState } from './item'
import { canSeeSecrets, usePassword } from './shared'
import type { Collection, Folder, Item } from './shared'

export function CloneForm({ item, folders, collections, onState, onCloned }: {
  item: Item
  folders: Folder[]
  collections: Collection[] // those the person may edit
  onState: (s: FormState) => void
  onCloned: (clone: Item) => void
}) {
  const { t } = useI18n()
  const [name, setName] = useState(() => t('{name} - Clone', { name: item.name }).slice(0, 200))
  const [where, setWhere] = useState('')
  const [folder, setFolder] = useState(item.folder_id ?? '')
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState('')
  const [unlock, passwordDialog] = usePassword()
  const secrets = canSeeSecrets(item.permission)
  const files = item.attachments?.length ?? 0
  const ready = name.trim() !== ''
  useEffect(() => onState({ ready, busy }), [ready, busy]) // eslint-disable-line react-hooks/exhaustive-deps

  // sent once, as the item's form is
  const sent = useRef(false)
  const again = () => { sent.current = false; setBusy(false) }

  async function clone(e: FormEvent) {
    e.preventDefault()
    if (sent.current) return
    sent.current = true
    setBusy(true)
    setProblem('')
    try {
      const made = await unlock(password => api.post<Item>(`/vault/items/${encodeURIComponent(item.id)}/clone`, {
        name: name.trim(), collection_ids: where ? [where] : [], folder_id: folder, password,
      }), item.reprompt && secrets)
      if (!made) return again()
      toast(t('{name} added', { name: made.name }))
      onCloned(made)
    } catch (err) {
      again()
      setProblem(errorText(err))
    }
  }

  return (
    <>
      <form id="vault-clone-form" className="ws-form" onSubmit={clone}>
        <Field label={t('Name')} htmlFor="clone-name">
          <input id="clone-name" value={name} maxLength={200} autoFocus onChange={e => setName(e.target.value)} />
        </Field>
        <div className="form-row">
          <Field label={t('Owner')} htmlFor="clone-where">
            <select id="clone-where" value={where} onChange={e => setWhere(e.target.value)}>
              <option value="">{t('My vault')}</option>
              {collections.map(c => <option key={c.id} value={c.id}>{c.name}</option>)}
            </select>
          </Field>
          {folders.length > 0 && (
            <Field label={t('Folder')} htmlFor="clone-folder">
              <select id="clone-folder" value={folder} onChange={e => setFolder(e.target.value)}>
                <option value="">{t('No folder')}</option>
                {folders.map(f => <option key={f.id} value={f.id}>{f.name}</option>)}
              </select>
            </Field>
          )}
        </div>
        {(!secrets || files > 0) && (
          <ul className="vault-clone-notes muted-text">
            {!secrets && <li>{t('Its secrets are not copied.')}</li>}
            {files > 0 && <li>{t('Its attachments are not copied.')}</li>}
          </ul>
        )}
        {problem && <p className="operation-error" role="alert">{problem}</p>}
      </form>
      {passwordDialog}
    </>
  )
}
