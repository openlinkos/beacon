// Acting on several items at once, as Bitwarden's web vault does from its list (POST
// /vault/items/bulk): filing them in a folder, assigning them to collections or taking them out,
// archiving them or taking them out of the archive, moving them to the trash, and in the trash restoring
// them or deleting them for good. The vault checks each item as the action on it alone would; those it
// left as they were are listed with the reason.
import { useState } from 'react'
import type { ReactNode } from 'react'
import { api, errorText } from '../../lib/api'
import { msg, useI18n } from '../../lib/i18n'
import { Field, Modal, toast } from '../../ui'
import { canEdit } from './shared'
import type { Collection, Folder, Item } from './shared'

export type BulkAction = 'folder' | 'collections' | 'archive' | 'unarchive' | 'trash' | 'restore' | 'purge'
type BulkOutcome = { id: string; item?: Item; code?: string; error?: string }
type BulkAnswer = { results: BulkOutcome[]; done: number; failed: number }

// The most items the vault takes in one call; more go in several.
const bulkMost = 1000

// Why an item was left as it was, in the person's language where the code says it; else the vault's words.
const refusals: Record<string, string> = {
  'vault.denied': msg('Your permission does not allow this.'),
  'vault.not_found': msg('It is not here any more, or no longer shared with you.'),
}

// useBulk runs an action on items and says what came of it: done (the toast's text for how many were
// changed) when all were, else the reason for one item, or a list of those left as they were.
export function useBulk(onChanged: () => void): [(action: BulkAction, items: Item[], done: (count: number) => string, extra?: object) => Promise<boolean>, ReactNode] {
  const { t } = useI18n()
  const [left, setLeft] = useState<{ name: string; error: string }[] | null>(null)
  const [total, setTotal] = useState(0)

  async function run(action: BulkAction, items: Item[], done: (count: number) => string, extra: object = {}): Promise<boolean> {
    const names = new Map(items.map(i => [i.id, i.name]))
    const ids = items.map(i => i.id)
    const out: BulkAnswer = { results: [], done: 0, failed: 0 }
    try {
      for (let i = 0; i < ids.length; i += bulkMost) {
        const a = await api.post<BulkAnswer>('/vault/items/bulk', { action, ids: ids.slice(i, i + bulkMost), ...extra })
        out.results.push(...a.results)
        out.done += a.done
        out.failed += a.failed
      }
    } catch (err) {
      toast(errorText(err), 'danger')
      return false
    } finally {
      if (out.done > 0) onChanged()
    }
    const refused = out.results.filter(r => r.error)
    if (refused.length === 0) {
      toast(done(out.done))
      return true
    }
    const why = (r: BulkOutcome) => refusals[r.code ?? ''] ? t(refusals[r.code!]) : r.error!
    if (items.length === 1) {
      toast(why(refused[0]), 'danger')
      return false
    }
    setTotal(items.length)
    setLeft(refused.map(r => ({ name: names.get(r.id) ?? r.id, error: why(r) })))
    return false
  }

  const dialog = left && (
    <Modal open title={left.length === 1 ? t('1 of {total} items was left as it was', { total }) : t('{count} of {total} items were left as they were', { count: left.length, total })}
      onClose={() => setLeft(null)} footer={<button type="button" className="button" onClick={() => setLeft(null)}>{t('Close')}</button>}>
      <p className="muted-text">{t('The others are done. These are as they were, for the reasons given:')}</p>
      <ul className="vault-problems">
        {left.map((r, i) => <li key={i}><strong>{r.name}</strong> — {r.error}</li>)}
      </ul>
    </Modal>
  )
  return [run, dialog]
}

// FolderDialog files items in one of the person's folders, or in none.
export function FolderDialog({ count, folders, onClose, onMove }: { count: number; folders: Folder[]; onClose: () => void; onMove: (folder: string) => Promise<unknown> }) {
  const { t } = useI18n()
  const [folder, setFolder] = useState(folders[0]?.id ?? '')
  const [busy, setBusy] = useState(false)
  return (
    <Modal open title={count === 1 ? t('Move 1 item to a folder') : t('Move {count} items to a folder', { count })} onClose={onClose}
      footer={(
        <>
          <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
          <button type="button" className="button primary" disabled={busy}
            onClick={() => { setBusy(true); void onMove(folder).finally(() => setBusy(false)) }}>{t('Move')}</button>
        </>
      )}>
      <Field label={t('Folder')} htmlFor="bulk-folder" help={t('Your own; others file shared items their way.')}>
        <select id="bulk-folder" value={folder} autoFocus onChange={e => setFolder(e.target.value)}>
          {folders.map(f => <option key={f.id} value={f.id}>{f.name}</option>)}
          <option value="">{t('No folder')}</option>
        </select>
      </Field>
    </Modal>
  )
}

// CollectionsDialog assigns items to the collections the person may edit, or takes them out: a box is
// ticked when every item is in the collection, half-ticked when some are; only what is changed is sent.
// Collections an item is in that the person may not edit are shown, and left as they are.
export function CollectionsDialog({ items, collections, onClose, onSave }: {
  items: Item[]
  collections: Collection[] // all the person's
  onClose: () => void
  onSave: (add: string[], remove: string[]) => Promise<boolean>
}) {
  const { t } = useI18n()
  const [chosen, setChosen] = useState<Record<string, boolean>>({})
  const [busy, setBusy] = useState(false)
  const shown = collections.filter(c => canEdit(c.permission) || items.some(i => i.collection_ids.includes(c.id)))
  const holding = (c: Collection) => items.filter(i => i.collection_ids.includes(c.id)).length
  const add = shown.filter(c => chosen[c.id] === true && holding(c) < items.length).map(c => c.id)
  const remove = shown.filter(c => chosen[c.id] === false && holding(c) > 0).map(c => c.id)
  const personal = items.some(i => i.owner)
  // a shared item that would be left in no collection, which the vault refuses
  const emptied = items.some(i => !i.owner && add.length === 0 && i.collection_ids.every(c => remove.includes(c)))

  async function save() {
    setBusy(true)
    try {
      if (await onSave(add, remove)) onClose()
    } finally {
      setBusy(false)
    }
  }

  return (
    <Modal open title={items.length === 1 ? t('Collections of {name}', { name: items[0].name }) : t('Assign {count} items to collections', { count: items.length })} onClose={onClose}
      footer={(
        <>
          <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
          <button type="button" className="button primary" disabled={busy || add.length + remove.length === 0 || emptied && items.length === 1} onClick={() => void save()}>{t('Save')}</button>
        </>
      )}>
      <div className="vault-collections-choice">
        {shown.map(c => {
          const n = holding(c)
          const editable = canEdit(c.permission)
          return (
            <label key={c.id} className="checkbox-row" data-disabled={editable ? undefined : 'true'}>
              <input type="checkbox" disabled={!editable || busy} checked={chosen[c.id] ?? n === items.length}
                ref={el => { if (el) el.indeterminate = chosen[c.id] === undefined && n > 0 && n < items.length }}
                onChange={e => setChosen(prev => ({ ...prev, [c.id]: e.target.checked }))} />
              <span>{c.name}</span>
              {items.length > 1 && n > 0 && n < items.length && <small className="muted-text">{t('{count} of them', { count: n })}</small>}
              {!editable && <small className="muted-text">{t('You may not change it')}</small>}
            </label>
          )
        })}
        {shown.length === 0 && <small className="muted-text">{t('No collection you may add to.')}</small>}
      </div>
      {personal && add.length > 0 && <p className="field-help">{t('An item from your own vault added to a collection is shared from then on, with everyone in it.')}</p>}
      {remove.length > 0 && <p className={emptied && items.length === 1 ? 'operation-error' : 'field-help'}>{t('A shared item stays in at least one collection.')}</p>}
    </Modal>
  )
}
