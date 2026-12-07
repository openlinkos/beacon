// Items: the vault in Bitwarden's layout. Filters on the left (all items, favourites, trash, types,
// folders, collections), the list in the middle with quick copy, and the open item on the right, with
// copy, show, the TOTP code counting down, its addresses, who can see it and what was done with it.
// The address carries the filter (?type=login) and the open item (/vault/items/{id}); below 900 px the
// open item is a page of its own with a way back.
import { useEffect, useMemo, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import { Icon } from '../../icons'
import { api, errorText, useResource } from '../../lib/api'
import { msg, useI18n } from '../../lib/i18n'
import { href, navigate } from '../../lib/router'
import { useMe } from '../../lib/session'
import { EmptyState, Menu, PageHeader, SkeletonRows, Tag, copyText, toast, useAsk, useConfirm } from '../../ui'
import { AttachmentsSection, useAttachmentUploads } from './attachments'
import { CollectionsDialog, FolderDialog, useBulk } from './bulk'
import { CloneDialog } from './clone'
import { ItemEditor } from './editor'
import { EmergencyBanner } from './emergency'
import { GrantsPanel } from './grants'
import { lockVault, lockedBy, useLock } from './lock'
import { ColouredPassword, ItemIcon, canEdit, canManage, canSeeSecrets, hostOf, itemTypes, nameTree, permissionLabels, placeOf, subtitle, typeOf, useManagesVault, usePassword } from './shared'
import type { Collection, Folder, Item, ItemType, Passkey, TOTPCode, TreeNode } from './shared'
import { readSort, sortItems, writeSort } from './sort'
import type { ListSort, SortKey } from './sort'

const filterKeys = ['type', 'folder', 'collection', 'favourite', 'archived', 'trash', 'q'] as const

function filterQuery(query: URLSearchParams): string {
  const out = new URLSearchParams()
  for (const k of filterKeys) {
    const v = query.get(k)
    if (v) out.set(k, v)
  }
  const s = out.toString()
  return s ? '?' + s : ''
}

export function ItemsPage({ selected, query }: { selected?: string; query: URLSearchParams }) {
  const { t } = useI18n()
  const qs = filterQuery(query)
  const filter = {
    type: query.get('type') ?? '', folder: query.get('folder') ?? '', collection: query.get('collection') ?? '',
    favourite: query.get('favourite') === '1', archived: query.get('archived') === '1', trash: query.get('trash') === '1', search: query.get('q') ?? '',
  }
  const items = useResource<{ items: Item[] }>('/vault/items', {
    interval: 60_000,
    query: { type: filter.type, folder: filter.folder, collection: filter.collection, nested: (filter.collection && filter.collection !== 'personal') || undefined, favourite: filter.favourite || undefined, archived: filter.archived || undefined, trash: filter.trash || undefined, search: filter.search },
  })
  const folders = useResource<{ folders: Folder[] }>('/vault/folders')
  const collections = useResource<{ collections: Collection[] }>('/vault/collections')
  const [editing, setEditing] = useState<{ item?: Item; type?: ItemType } | null>(null)
  const [search, setSearch] = useState(filter.search)
  const searchBox = useRef<HTMLInputElement>(null)
  const lock = useLock()

  useEffect(() => setSearch(filter.search), [filter.search])
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === '/' && !(e.target instanceof HTMLInputElement || e.target instanceof HTMLTextAreaElement)) {
        e.preventDefault()
        searchBox.current?.focus()
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [])

  // go shows the items one filter admits, keeping the search.
  const go = (changes: Record<string, string>) => {
    const next = new URLSearchParams()
    if (filter.search) next.set('q', filter.search)
    for (const [k, v] of Object.entries(changes)) if (v) next.set(k, v)
    const s = next.toString()
    navigate(href('/vault') + (s ? '?' + s : ''))
  }
  const open = (id: string) => navigate(href('/vault/items/' + encodeURIComponent(id)) + qs)
  const back = () => navigate(href('/vault') + qs)

  useEffect(() => {
    const id = window.setTimeout(() => {
      if (search !== filter.search) {
        const next = new URLSearchParams(qs)
        if (search) next.set('q', search)
        else next.delete('q')
        const s = next.toString()
        navigate(href(selected ? '/vault/items/' + encodeURIComponent(selected) : '/vault') + (s ? '?' + s : ''), true)
      }
    }, 250)
    return () => window.clearTimeout(id)
  }, [search]) // eslint-disable-line react-hooks/exhaustive-deps

  const editable = (collections.data?.collections ?? []).filter(c => canEdit(c.permission))
  const [sort, setSort] = useState<ListSort>(readSort)
  const list = useMemo(() => sortItems(items.data?.items ?? [], sort, item => placeOf(t, item, collections.data?.collections ?? [])),
    [items.data, collections.data, sort, t])
  const [chosen, setChosen] = useState<Set<string>>(new Set())
  const [bulkDialog, setBulkDialog] = useState<'' | 'folder' | 'collections'>('')
  const [confirm, confirmDialog] = useConfirm()
  const reload = () => { void items.reload(); void folders.reload() }
  const [bulk, bulkProblems] = useBulk(reload)
  // What is no longer listed (another filter, a search, a change elsewhere) drops out of the selection.
  useEffect(() => {
    setChosen(prev => {
      const next = new Set(list.filter(i => prev.has(i.id)).map(i => i.id))
      return next.size === prev.size ? prev : next
    })
  }, [items.data]) // eslint-disable-line react-hooks/exhaustive-deps
  const picked = list.filter(i => chosen.has(i.id))
  const pick = (id: string, on: boolean) => setChosen(prev => {
    const next = new Set(prev)
    if (on) next.add(id)
    else next.delete(id)
    return next
  })
  const all = list.length > 0 && picked.length === list.length
  const after = (ok: boolean) => { if (ok) setChosen(new Set()) }
  const bulkActions = filter.trash
    ? [
      { label: t('Restore'), icon: 'refresh-cw', onSelect: () => void bulk('restore', picked, n => n === 1 ? t('Restored') : t('{count} items restored', { count: n })).then(after) },
      {
        label: t('Delete for good'), icon: 'trash', danger: true, onSelect: () => confirm({
          title: picked.length === 1 ? t('Delete {name} for good?', { name: picked[0].name }) : t('Delete {count} items for good?', { count: picked.length }),
          consequence: t('They cannot be brought back, and their agents\' grants go with them.'),
          confirmLabel: t('Delete for good'),
          run: async () => after(await bulk('purge', picked, n => n === 1 ? t('Deleted for good') : t('{count} items deleted for good', { count: n }))),
        }),
      },
    ]
    : [
      ...((folders.data?.folders.length ?? 0) > 0 ? [{ label: t('Move to folder'), icon: 'folder', onSelect: () => setBulkDialog('folder') }] : []),
      ...(editable.length > 0 ? [{ label: t('Assign to collections'), icon: 'layers', onSelect: () => setBulkDialog('collections') }] : []),
      filter.archived
        ? { label: t('Unarchive'), icon: 'archive', onSelect: () => void bulk('unarchive', picked, n => n === 1 ? t('Taken out of the archive') : t('{count} items taken out of the archive', { count: n })).then(after) }
        : { label: t('Archive'), icon: 'archive', onSelect: () => void bulk('archive', picked, n => n === 1 ? t('Archived') : t('{count} items archived', { count: n })).then(after) },
      {
        label: t('Move to trash'), icon: 'trash', danger: true, onSelect: () => confirm({
          title: picked.length === 1 ? t('Move {name} to the trash?', { name: picked[0].name }) : t('Move {count} items to the trash?', { count: picked.length }),
          consequence: t('Agents lose them at once. They can be restored for 30 days, then they are deleted for good.'),
          confirmLabel: t('Move to trash'),
          run: async () => after(await bulk('trash', picked, n => n === 1 ? t('Moved to the trash') : t('{count} items moved to the trash', { count: n }))),
        }),
      },
    ]
  const heading = filter.trash ? t('Trash') : filter.archived ? t('Archive') : filter.favourite ? t('Favourites')
    : filter.type ? t(typeOf(filter.type as ItemType).label)
      : filter.folder ? (filter.folder === 'none' ? t('No folder') : folders.data?.folders.find(f => f.id === filter.folder)?.name ?? t('Folder'))
        : filter.collection ? (filter.collection === 'personal' ? t('My vault') : collections.data?.collections.find(c => c.id === filter.collection)?.name ?? t('Collection'))
          : t('All items')

  const newButton = (
    <Menu
      label={t('Choose the type of the new item')}
      items={itemTypes.map(x => ({ label: t(x.label), icon: x.icon, onSelect: () => setEditing({ type: x.type }) }))}
    />
  )

  return (
    <div className="vault-page" data-open={selected ? 'true' : undefined}>
      <PageHeader title={t('Items')} subtitle={t('Your own vault and the collections shared with you.')}
        actions={(
          <>
            {lock && (
              <button type="button" className="button" onClick={() => void lockVault()} title={t('Lock the vault now')}>
                <Icon name="lock" size="xs" />
                <span>{t('Lock')}</span>
              </button>
            )}
            <span className="vault-new">
              <button type="button" className="button primary" onClick={() => setEditing({ type: (filter.type as ItemType) || 'login' })}>
                <Icon name="plus" size="xs" />
                <span>{t('New item')}</span>
              </button>
              {newButton}
            </span>
          </>
        )} />
      <EmergencyBanner />
      <div className="vault-layout">
        <VaultFilters filter={filter} folders={folders.data?.folders} collections={collections.data?.collections} onFolders={folders.reload} go={go} />
        <section className="vault-list" aria-label={heading}>
          <div className="vault-list-head">
            <label className="search-input-wrap">
              <Icon name="search" size="xs" />
              <input ref={searchBox} type="search" value={search} placeholder={t('Search the vault')} aria-label={t('Search the vault')}
                onChange={e => setSearch(e.target.value)} />
            </label>
            <div className="vault-list-bar" data-picked={picked.length > 0 ? 'true' : undefined}>
              {list.length > 0 && (
                <input type="checkbox" checked={all} aria-label={all ? t('Clear selection') : t('Select all {count}', { count: list.length })}
                  ref={el => { if (el) el.indeterminate = picked.length > 0 && !all }}
                  onChange={() => setChosen(all ? new Set() : new Set(list.map(i => i.id)))} />
              )}
              {picked.length > 0
                ? (
                  <>
                    <span>{t('{count} selected', { count: picked.length })}</span>
                    <Menu label={t('Actions for the selected items')} items={bulkActions} />
                    <button type="button" className="icon-button" onClick={() => setChosen(new Set())} aria-label={t('Clear selection')} title={t('Clear selection')}>
                      <Icon name="x" size="xs" />
                    </button>
                  </>
                )
                : <small className="muted-text">{heading} · {list.length}</small>}
            </div>
            {list.length > 1 && <SortColumns sort={sort} onSort={next => { setSort(next); writeSort(next) }} />}
          </div>
          {items.loading && <SkeletonRows rows={8} />}
          {items.error && <p className="operation-error">{errorText(items.error)}</p>}
          {!items.loading && list.length === 0 && !items.error && (
            <EmptyState icon={filter.trash ? 'trash' : filter.archived ? 'archive' : 'lock'} title={filter.trash ? t('The trash is empty') : filter.archived ? t('The archive is empty') : t('No items here')}>
              {filter.trash ? t('Deleted items stay here for 30 days.') : filter.archived ? t('Archive what you no longer use but want to keep: it leaves your list, your search and the browser extension, without going to the trash.') : t('Keep logins, cards, notes, SSH keys and API credentials here. Agents use them only as you allow.')}
            </EmptyState>
          )}
          <ul className="vault-rows">
            {list.map(item => (
              <ItemRow key={item.id} item={item} active={item.id === selected} onOpen={() => open(item.id)}
                picked={chosen.has(item.id)} onPick={on => pick(item.id, on)} collections={collections.data?.collections ?? []} />
            ))}
          </ul>
        </section>
        <section className="vault-detail">
          {selected
            ? (
              <ItemDetail key={selected} id={selected} listed={list.find(i => i.id === selected)?.revision}
                folders={folders.data?.folders ?? []} collections={collections.data?.collections ?? []} onBack={back} onEdit={item => setEditing({ item })} onChanged={() => { void items.reload(); void folders.reload() }} onOpen={open} />
            )
            : <EmptyState icon="lock" title={t('No item open')}>{t('Choose an item to see it, or add a new one.')}</EmptyState>}
        </section>
      </div>
      {editing && (
        <ItemEditor
          item={editing.item}
          type={editing.type}
          folders={folders.data?.folders ?? []}
          collections={editable}
          defaults={{ folder_id: filter.folder && filter.folder !== 'none' ? filter.folder : undefined, collection_id: filter.collection && filter.collection !== 'personal' ? filter.collection : undefined }}
          onClose={() => setEditing(null)}
          onSaved={async saved => {
            setEditing(null)
            await items.reload()
            await folders.reload()
            navigate(href('/vault/items/' + encodeURIComponent(saved.id)) + qs)
          }}
        />
      )}
      {bulkDialog === 'folder' && (
        <FolderDialog count={picked.length} folders={folders.data?.folders ?? []} onClose={() => setBulkDialog('')}
          onMove={async folder => {
            const name = folders.data?.folders.find(f => f.id === folder)?.name ?? ''
            const ok = await bulk('folder', picked, n => folder
              ? (n === 1 ? t('Moved to {folder}', { folder: name }) : t('{count} items moved to {folder}', { count: n, folder: name }))
              : (n === 1 ? t('Taken out of its folder') : t('{count} items taken out of their folders', { count: n })), { folder_id: folder })
            setBulkDialog('')
            after(ok)
          }} />
      )}
      {bulkDialog === 'collections' && (
        <CollectionsDialog items={picked} collections={collections.data?.collections ?? []} onClose={() => setBulkDialog('')}
          onSave={async (add, remove) => {
            const ok = await bulk('collections', picked, n => n === 1 ? t('Collections saved') : t('Collections saved for {count} items', { count: n }),
              { add_collection_ids: add, remove_collection_ids: remove })
            after(ok)
            return true
          }} />
      )}
      {confirmDialog}
      {bulkProblems}
    </div>
  )
}

// ---- filters

function VaultFilters({ filter, folders, collections, onFolders, go }: {
  filter: { type: string; folder: string; collection: string; favourite: boolean; archived: boolean; trash: boolean }
  folders?: Folder[]
  collections?: Collection[]
  onFolders: () => Promise<void>
  go: (changes: Record<string, string>) => void
}) {
  const { t } = useI18n()
  const [confirm, confirmDialog] = useConfirm()
  const [ask, askDialog] = useAsk()
  const [collapsed, setCollapsed] = useState<Set<string>>(readCollapsed)
  const folderNodes = useMemo(() => nameTree(folders ?? []), [folders])
  const collectionNodes = useMemo(() => nameTree(collections ?? []), [collections])
  const none = !filter.type && !filter.folder && !filter.collection && !filter.favourite && !filter.archived && !filter.trash
  const entry = (key: string, label: string, icon: string, current: boolean, changes: Record<string, string>, extra?: ReactNode) => (
    <li key={key}>
      <button type="button" className="vault-filter" aria-current={current ? 'true' : undefined} onClick={() => go(changes)}>
        <Icon name={icon} size="xs" />
        <span>{label}</span>
      </button>
      {extra}
    </li>
  )

  async function addFolder(parent?: Folder) {
    const name = await ask({
      title: parent ? t('Add a folder inside {name}', { name: parent.name }) : t('Add folder'),
      label: parent ? t('Name of the new folder') : t('Name of the new folder; a / nests it inside another, as in Work/Clients'),
      confirmLabel: t('Add folder'),
    })
    if (!name) return
    try {
      await api.post('/vault/folders', { name: parent ? parent.name + '/' + name : name })
      if (parent) toggle(parent.id, false)
      await onFolders()
    } catch (err) {
      toast(errorText(err), 'danger')
    }
  }
  function toggle(id: string, collapse: boolean) {
    setCollapsed(prev => {
      const next = new Set(prev)
      if (collapse) next.add(id)
      else next.delete(id)
      writeCollapsed(next)
      return next
    })
  }
  async function renameFolder(f: Folder) {
    const name = await ask({ title: t('Rename {name}', { name: f.name }), label: t('New name; the folders inside it move with it, and a / nests it inside another'), value: f.name })
    if (!name) return
    try {
      await api.patch(`/vault/folders/${encodeURIComponent(f.id)}`, { name })
      await onFolders()
    } catch (err) {
      toast(errorText(err), 'danger')
    }
  }
  function deleteFolder(f: Folder, nested: boolean) {
    confirm({
      title: t('Delete the folder {name}?', { name: f.name }),
      consequence: nested ? t('Its items stay in the vault, in no folder. The folders inside it stay, under their whole names.') : t('Its items stay in the vault, in no folder.'),
      confirmLabel: t('Delete folder'),
      run: async () => {
        await api.del(`/vault/folders/${encodeURIComponent(f.id)}`)
        if (filter.folder === f.id) go({})
        await onFolders()
      },
    })
  }

  // branch is a folder or a collection and, unless it is collapsed, those nested inside it, each indented
  // a level. A collection's filter shows the items of those nested inside it too.
  function branch(kind: 'folder' | 'collection', n: TreeNode<Folder | Collection>, depth: number): ReactNode[] {
    const f = n.node
    const open = !collapsed.has(f.id)
    const current = filter[kind] === f.id
    const out: ReactNode[] = [(
      <li key={kind + '-' + f.id} className="vault-folder" style={{ '--depth': depth } as React.CSSProperties}>
        {n.children.length > 0
          ? (
            <button type="button" className="vault-folder-caret" aria-expanded={open} onClick={() => toggle(f.id, open)}
              aria-label={open ? t('Collapse {name}', { name: f.name }) : t('Expand {name}', { name: f.name })}>
              <Icon name={open ? 'chevron-down' : 'chevron-right'} size="xs" />
            </button>
          )
          : <span className="vault-folder-caret" aria-hidden="true" />}
        <button type="button" className="vault-filter" aria-current={current ? 'true' : undefined} title={f.name} onClick={() => go({ [kind]: f.id })}>
          <Icon name={kind === 'folder' ? 'folder' : 'layers'} size="xs" />
          <span className="vault-folder-label">{n.label}</span>
          <span className="vault-folder-full">{f.name}</span>
          {f.items > 0 && <small className="vault-filter-count">{f.items}</small>}
        </button>
        {kind === 'folder' && (
          <Menu label={t('Actions for {name}', { name: f.name })} items={[
            { label: t('Add a folder inside'), icon: 'plus', onSelect: () => void addFolder(f as Folder) },
            { label: t('Rename'), icon: 'edit', onSelect: () => void renameFolder(f as Folder) },
            { label: t('Delete'), icon: 'trash', danger: true, onSelect: () => deleteFolder(f as Folder, n.children.length > 0) },
          ]} />
        )}
      </li>
    )]
    if (open) for (const c of n.children) out.push(...branch(kind, c, depth + 1))
    return out
  }

  return (
    <nav className="vault-filters" aria-label={t('Filters')}>
      <ul>
        {entry('all', t('All items'), 'lock', none, {})}
        {entry('favourites', t('Favourites'), 'star', filter.favourite, { favourite: '1' })}
        {entry('archive', t('Archive'), 'archive', filter.archived, { archived: '1' })}
        {entry('trash', t('Trash'), 'trash', filter.trash, { trash: '1' })}
      </ul>
      <h3>{t('Types')}</h3>
      <ul>
        {itemTypes.map(x => entry(x.type, t(x.label), x.icon, filter.type === x.type, { type: x.type }))}
      </ul>
      <h3>
        <span>{t('Folders')}</span>
        <button type="button" className="icon-button" onClick={() => void addFolder()} aria-label={t('Add folder')} title={t('Add folder')}>
          <Icon name="plus" size="xs" />
        </button>
      </h3>
      <ul className="vault-folder-tree">
        {folderNodes.map(n => branch('folder', n, 0))}
        {entry('folder-none', t('No folder'), 'folder', filter.folder === 'none', { folder: 'none' })}
      </ul>
      <h3>{t('Collections')}</h3>
      <ul className="vault-folder-tree">
        {entry('personal', t('My vault'), 'user', filter.collection === 'personal', { collection: 'personal' })}
        {collectionNodes.map(n => branch('collection', n, 0))}
      </ul>
      {confirmDialog}
      {askDialog}
    </nav>
  )
}

// The folders and collections the person collapsed in the filters, kept in this browser.
const collapsedKey = 'beacon.vault.collapsed-folders'

function readCollapsed(): Set<string> {
  try {
    const ids = JSON.parse(localStorage.getItem(collapsedKey) ?? '[]') as unknown
    return new Set(Array.isArray(ids) ? ids.filter((x): x is string => typeof x === 'string') : [])
  } catch {
    return new Set()
  }
}

function writeCollapsed(ids: Set<string>) {
  try {
    localStorage.setItem(collapsedKey, JSON.stringify([...ids]))
  } catch {
    // not kept; the tree still folds now
  }
}

// ---- the list's columns, each sorting it (sort.ts)

const sortColumns: { key: SortKey; label: string; first: 'asc' | 'desc' }[] = [
  { key: 'name', label: msg('Name'), first: 'asc' },
  { key: 'where', label: msg('Where'), first: 'asc' },
  { key: 'edited', label: msg('Last edited'), first: 'desc' },
]

// SortColumns heads the list's columns: choosing one sorts by it, choosing it again turns the order round.
function SortColumns({ sort, onSort }: { sort: ListSort; onSort: (s: ListSort) => void }) {
  const { t } = useI18n()
  return (
    <div className="vault-list-columns" role="group" aria-label={t('Sort the list')}>
      {sortColumns.map(c => {
        const on = sort.key === c.key
        const next: ListSort = on ? { key: c.key, dir: sort.dir === 'asc' ? 'desc' : 'asc' } : { key: c.key, dir: c.first }
        const column = t(c.label)
        const label = !on ? t('Sort by {column}', { column }) : sort.dir === 'asc' ? t('{column}, ascending', { column }) : t('{column}, descending', { column })
        return (
          <button key={c.key} type="button" className={'vault-sort vault-sort-' + c.key} aria-pressed={on} onClick={() => onSort(next)}
            aria-label={label} title={label}>
            <span>{column}</span>
            {on && <Icon name={sort.dir === 'asc' ? 'arrow-up' : 'arrow-down'} size="xs" />}
          </button>
        )
      })}
    </div>
  )
}

// shortDate is when an item was last edited, as a column shows it: the day this year, the month before.
function shortDate(language: string, iso: string): string {
  const d = new Date(iso)
  const thisYear = d.getFullYear() === new Date().getFullYear()
  return new Intl.DateTimeFormat(language === 'zh' ? 'zh-CN' : 'en-GB', thisYear ? { day: 'numeric', month: 'short' } : { month: 'short', year: 'numeric' }).format(d)
}

// ---- list rows, with quick copy

// ItemRow is an item in a list; with onPick, a box to choose it for an action on several items; with
// collections, the list's columns: where it lives (My vault or its collections), as Bitwarden's list
// shows it, and when it was last edited.
export function ItemRow({ item, active, onOpen, picked, onPick, collections }: {
  item: Item; active: boolean; onOpen: () => void; picked?: boolean; onPick?: (on: boolean) => void; collections?: Collection[]
}) {
  const { t, language, format } = useI18n()
  const [unlock, passwordDialog] = usePassword()
  const sub = subtitle(item)
  const place = collections && placeOf(t, item, collections)
  const canSecrets = canSeeSecrets(item.permission) && !item.deleted_at

  async function copyPassword() {
    try {
      const revealed = await unlock(password => api.post<Item>(`/vault/items/${item.id}/reveal`, { field: 'password', purpose: 'copy', password }), item.reprompt)
      const value = revealed?.login?.password ?? revealed?.api?.secret
      if (value) await copyText(value, t('Password copied; the clipboard clears in 30 seconds'), true)
    } catch (err) {
      toast(errorText(err), 'danger')
    }
  }

  async function copyCode() {
    try {
      const code = await unlock(password => api.post<TOTPCode>(`/vault/items/${item.id}/totp`, password ? { password } : undefined), item.reprompt)
      if (code) await copyText(code.code, t('Code copied'), true)
    } catch (err) {
      toast(errorText(err), 'danger')
    }
  }

  return (
    <li className="vault-row" aria-current={active ? 'true' : undefined} data-picked={picked ? 'true' : undefined} data-columns={collections ? 'true' : undefined}>
      {onPick && <input type="checkbox" className="vault-row-pick" checked={!!picked} aria-label={t('Select {name}', { name: item.name })} onChange={e => onPick(e.target.checked)} />}
      <button type="button" className="vault-row-main" onClick={onOpen}>
        <ItemIcon item={item} />
        <span className="vault-row-text">
          <strong>
            <span>{item.name}</span>
            {item.favourite && <Icon name="star" size="xs" className="vault-star" />}
            {(item.attachments?.length ?? 0) > 0 && <Icon name="paperclip" size="xs" className="vault-shared" />}
          </strong>
          {(sub || place) && (
            <small>
              {sub && <span>{sub}</span>}
              {place && <span className="vault-row-place"><Icon name={item.owner ? 'user' : 'layers'} size="xs" /><span>{place}</span></span>}
            </small>
          )}
        </span>
        {collections && (
          <>
            <span className="vault-row-where">{place && <><Icon name={item.owner ? 'user' : 'layers'} size="xs" /><span>{place}</span></>}</span>
            <time className="vault-row-when" dateTime={item.updated_at} title={t('Changed {when} by {who}', { when: format.dateTime(item.updated_at), who: item.updated_by || '–' })}>
              {shortDate(language, item.updated_at)}
            </time>
          </>
        )}
      </button>
      <span className="vault-row-actions">
        {item.summary.username && (
          <button type="button" className="icon-button" title={t('Copy username')} aria-label={t('Copy username')}
            onClick={() => void copyText(item.summary.username!, t('Username copied'))}>
            <Icon name="user" size="xs" />
          </button>
        )}
        {canSecrets && item.summary.has_password && (
          <button type="button" className="icon-button" title={t('Copy password')} aria-label={t('Copy password')} onClick={() => void copyPassword()}>
            <Icon name="key-round" size="xs" />
          </button>
        )}
        {canSecrets && item.summary.has_totp && (
          <button type="button" className="icon-button" title={t('Copy verification code')} aria-label={t('Copy verification code')} onClick={() => void copyCode()}>
            <Icon name="timer" size="xs" />
          </button>
        )}
      </span>
      {passwordDialog}
    </li>
  )
}

// ---- the open item

type Activity = { time: string; actor: string; via: string; action: string; detail?: string }

// vaultActionWords names what was done to an item, as its activity and the timeline say it.
export const vaultActionWords: Record<string, string> = {
  'vault.item.create': msg('Created'),
  'vault.item.update': msg('Changed'),
  'vault.item.trash': msg('Moved to the trash'),
  'vault.item.restore': msg('Restored'),
  'vault.item.archive': msg('Archived, for whoever did it'),
  'vault.item.unarchive': msg('Taken out of the archive, for whoever did it'),
  'vault.item.clone': msg('Cloned'),
  'vault.item.reveal': msg('Revealed'),
  'vault.item.copy': msg('Copied'),
  'vault.item.fill': msg('Filled'),
  'vault.item.read': msg('Read by an agent'),
  'vault.item.use': msg('Used'),
  'vault.item.totp': msg('TOTP code shown'),
  'vault.item.takeover': msg('Taken over through emergency access'),
  'vault.attachment.upload': msg('File attached'),
  'vault.attachment.download': msg('File downloaded'),
  'vault.attachment.delete': msg('File deleted'),
  'vault.passkey.create': msg('Passkey saved'),
  'vault.passkey.sign': msg('Signed in with the passkey'),
  'vault.passkey.delete': msg('Passkey deleted'),
}

// ItemDetail is the open item. listed is its revision as the list has it: a newer one, after an edit
// in the form or elsewhere, reads the item again. borrowed: someone else's personal item, seen through
// emergency access: read only, without the owner's folders, favourites and sharing.
export function ItemDetail({ id, listed, folders, collections, onBack, onEdit, onChanged, onOpen, borrowed = false }: {
  id: string
  listed?: number
  folders: Folder[]
  collections: Collection[]
  onBack: () => void
  onEdit: (item: Item) => void
  onChanged: () => void
  onOpen?: (id: string) => void
  borrowed?: boolean
}) {
  const { t, format } = useI18n()
  const me = useMe()
  const manages = useManagesVault()
  const detail = useResource<Item>('/vault/items/' + encodeURIComponent(id))
  const [revealed, setRevealed] = useState<Item | null>(null)
  const [shown, setShown] = useState<Record<string, boolean>>({})
  const [unlock, passwordDialog] = usePassword()
  const [confirm, confirmDialog] = useConfirm()
  const [section, setSection] = useState<'' | 'history' | 'access'>('')
  const [cloning, setCloning] = useState(false)
  const [assigning, setAssigning] = useState(false)
  const [bulk, bulkProblems] = useBulk(() => { void detail.reload(); onChanged() })
  const [test, setTest] = useState<string>('')
  const item = detail.data
  const attachable = !!item && !borrowed && !item.deleted_at && canEdit(item.permission)
  const files = useAttachmentUploads(id, attachable, () => { void detail.reload(); onChanged() })

  useEffect(() => {
    setRevealed(null)
    setShown({})
  }, [id, item?.revision])
  useEffect(() => {
    if (listed !== undefined && item && listed > item.revision) void detail.reload()
  }, [listed]) // eslint-disable-line react-hooks/exhaustive-deps

  if (detail.loading) return <SkeletonRows rows={6} />
  if (detail.error || !item) {
    return (
      <EmptyState icon="search" title={t('This item is not here')}>
        {detail.error ? errorText(detail.error) : t('It may have been deleted, or it is no longer shared with you.')}
      </EmptyState>
    )
  }

  const secrets = canSeeSecrets(item.permission)
  const editable = canEdit(item.permission) && !borrowed
  const manageable = canManage(item.permission) && !borrowed
  const trashed = !!item.deleted_at

  async function reveal(field: string, purpose: 'view' | 'copy'): Promise<Item | null> {
    if (!item) return null
    if (purpose === 'view' && revealed) return revealed
    try {
      const out = await unlock(password => api.post<Item>(`/vault/items/${item.id}/reveal`, { field, purpose, password }), item.reprompt)
      if (out) setRevealed(out)
      return out
    } catch (err) {
      toast(errorText(err), 'danger')
      return null
    }
  }

  async function toggle(key: string, field: string) {
    if (shown[key]) {
      setShown(s => ({ ...s, [key]: false }))
      return
    }
    if (await reveal(field, 'view')) setShown(s => ({ ...s, [key]: true }))
  }

  async function copySecret(field: string, pick: (i: Item) => string | undefined) {
    const out = await reveal(field, 'copy')
    const value = out && pick(out)
    if (value) await copyText(value, t('Copied; the clipboard clears in 30 seconds'), true)
  }

  const favourite = async () => {
    try {
      await api.patch(`/vault/items/${item.id}`, { favourite: !item.favourite })
      await detail.reload()
      onChanged()
    } catch (err) {
      toast(errorText(err), 'danger')
    }
  }

  const setFolder = async (folder: string) => {
    try {
      await api.patch(`/vault/items/${item.id}`, { folder_id: folder })
      await detail.reload()
      onChanged()
    } catch (err) {
      toast(errorText(err), 'danger')
    }
  }

  // archive puts the item in the person's archive or takes it out: it leaves the list it was opened
  // from, as in Bitwarden.
  const archive = async (archived: boolean) => {
    try {
      await api.patch(`/vault/items/${item.id}`, { archived })
      toast(archived ? t('Archived') : t('Taken out of the archive'))
      onChanged()
      onBack()
    } catch (err) {
      toast(errorText(err), 'danger')
    }
  }

  const trash = () => confirm({
    title: t('Move {name} to the trash?', { name: item.name }),
    consequence: t('Agents lose it at once. It can be restored for 30 days, then it is deleted for good.'),
    confirmLabel: t('Move to trash'),
    run: async () => {
      await api.del(`/vault/items/${item.id}`)
      toast(t('Moved to the trash'))
      onChanged()
      onBack() // the item has left the list it was opened from, as in Bitwarden
    },
  })
  const deletePasskey = (k: Passkey) => confirm({
    title: t('Delete the passkey for {site}?', { site: k.rp_id }),
    consequence: t('Nobody can sign in to {site} with it any more. The site still lists it until you remove it there too.', { site: k.rp_id }),
    confirmLabel: t('Delete passkey'),
    run: async () => {
      await api.del(`/vault/items/${item.id}/passkeys/${encodeURIComponent(k.credential_id)}`)
      toast(t('Passkey deleted'))
      await detail.reload()
      onChanged()
    },
  })
  const restore = async () => {
    try {
      await api.post(`/vault/items/${item.id}/restore`)
      toast(t('Restored'))
      await detail.reload()
      onChanged()
    } catch (err) {
      toast(errorText(err), 'danger')
    }
  }
  const purge = () => confirm({
    title: t('Delete {name} for good?', { name: item.name }),
    consequence: t('It cannot be brought back, and its agents\' grants go with it.'),
    confirmLabel: t('Delete for good'),
    run: async () => {
      await api.post(`/vault/items/${item.id}/purge`)
      toast(t('Deleted for good'))
      onChanged()
      onBack()
    },
  })

  const sendTest = async () => {
    setTest(t('Sending…'))
    try {
      const out = await api.post<{ status: number }>(`/vault/items/${item.id}/use`)
      setTest(t('The service answered HTTP {status}', { status: out.status }))
    } catch (err) {
      if (!lockedBy(err)) setTest(errorText(err))
    }
  }

  const r = revealed ?? item
  const holds = (field: string) => !item.summary.empty_secrets?.includes(field)
  const secretRow = (key: string, label: string, field: string, value: (i: Item) => string | undefined, present: boolean, mono = true) => present && (
    <Row label={label} key={key}>
      <span className={mono ? 'vault-value mono' : 'vault-value'}>{!shown[key] ? '••••••••••' : key === 'password' ? <ColouredPassword value={value(r) ?? ''} /> : value(r) ?? ''}</span>
      {secrets && !trashed && (
        <span className="vault-value-actions">
          <IconButton icon={shown[key] ? 'eye-off' : 'eye'} label={shown[key] ? t('Hide') : t('Show')} onClick={() => void toggle(key, field)} />
          <IconButton icon="copy" label={t('Copy {what}', { what: label })} onClick={() => void copySecret(field, value)} />
        </span>
      )}
    </Row>
  )
  const plainRow = (label: string, value?: string, copy = true, mono = false) => value ? (
    <Row label={label} key={label}>
      <span className={mono ? 'vault-value mono' : 'vault-value'}>{value}</span>
      {copy && <span className="vault-value-actions"><IconButton icon="copy" label={t('Copy {what}', { what: label })} onClick={() => void copyText(value, t('Copied'))} /></span>}
    </Row>
  ) : null

  const inCollections = collections.filter(c => item.collection_ids.includes(c.id))
  return (
    <article className="vault-item" data-dragging={files.dragging ? 'true' : undefined} {...files.drop}>
      {files.dragging && (
        <div className="vault-drop" aria-hidden="true">
          <Icon name="upload" size="lg" />
          <span>{t('Drop to attach to {name}', { name: item.name })}</span>
        </div>
      )}
      <header className="vault-item-head">
        <button type="button" className="icon-button vault-back" onClick={onBack} aria-label={t('Back to the list')}>
          <Icon name="arrow-left" size="sm" />
        </button>
        <ItemIcon item={item} />
        <div className="vault-item-title">
          <h2>{item.name}</h2>
          <span className="tag-list">
            <Tag name={t(typeOf(item.type).label)} />
            {borrowed ? <Tag name={t('Emergency access')} value={item.owner} />
              : item.owner ? <Tag name={t('My vault')} /> : inCollections.map(c => <Tag key={c.id} name={c.name} />)}
            {item.permission && item.permission !== 'manage' && !borrowed && <Tag name={t(permissionLabels[item.permission])} />}
            {item.reprompt && <Tag name={t('Asks for the password')} />}
            {item.archived_at && !trashed && <Tag name={t('Archived')} />}
            {trashed && <Tag name={t('In the trash')} />}
          </span>
        </div>
        <div className="vault-item-actions">
          {!trashed && !borrowed && (
            <button type="button" className="icon-button" onClick={() => void favourite()} aria-pressed={item.favourite}
              aria-label={item.favourite ? t('Remove from favourites') : t('Add to favourites')} title={item.favourite ? t('Remove from favourites') : t('Add to favourites')}>
              <Icon name="star" size="sm" className={item.favourite ? 'vault-star' : ''} />
            </button>
          )}
          {editable && !trashed && (
            <button type="button" className="button" onClick={() => onEdit(item)}>
              <Icon name="edit" size="xs" />
              <span>{t('Edit')}</span>
            </button>
          )}
          {editable && trashed && <button type="button" className="button" onClick={() => void restore()}>{t('Restore')}</button>}
          <Menu label={t('More actions')} items={[
            ...(editable && !trashed && collections.some(c => canEdit(c.permission)) ? [{ label: t('Assign to collections'), icon: 'layers', onSelect: () => setAssigning(true) }] : []),
            ...(!trashed && !borrowed && onOpen ? [{ label: t('Clone'), icon: 'copy', onSelect: () => setCloning(true) }] : []),
            { label: t('What was done with it'), icon: 'history', onSelect: () => setSection('history') },
            ...(borrowed ? [] : [{ label: t('Who can see it'), icon: 'users', onSelect: () => setSection('access') }]),
            ...(!trashed && !borrowed ? [{ label: item.archived_at ? t('Unarchive') : t('Archive'), icon: 'archive', onSelect: () => void archive(!item.archived_at) }] : []),
            ...(editable && !trashed ? [{ label: t('Move to trash'), icon: 'trash', danger: true, onSelect: trash }] : []),
            ...(manageable && trashed ? [{ label: t('Delete for good'), icon: 'trash', danger: true, onSelect: purge }] : []),
          ]} />
        </div>
      </header>

      <dl className="vault-fields">
        {item.type === 'login' && item.login && (
          <>
            {plainRow(t('Username'), item.login.username)}
            {secretRow('password', t('Password'), 'password', i => i.login?.password, !!item.summary.has_password)}
            {item.summary.has_totp && secrets && !trashed && <TOTPRow item={item} unlock={unlock} />}
            {(item.login.uris ?? []).map((u, i) => (
              <Row key={'uri' + i} label={i === 0 ? t('Website') : ''}>
                <span className="vault-value">{u.uri}</span>
                <span className="vault-value-actions">
                  {/^https?:\/\//i.test(u.uri) && (
                    <a className="icon-button" href={u.uri} target="_blank" rel="noopener noreferrer" title={t('Open')} aria-label={t('Open {site}', { site: hostOf(u.uri) })}>
                      <Icon name="external-link" size="xs" />
                    </a>
                  )}
                  <IconButton icon="copy" label={t('Copy {what}', { what: u.uri })} onClick={() => void copyText(u.uri, t('Copied'))} />
                </span>
              </Row>
            ))}
            {(item.login.passkeys ?? []).map((k, i) => (
              <Row key={'passkey' + k.credential_id} label={i === 0 ? t('Passkey') : ''}>
                <span className="vault-value vault-passkey">
                  <span>{[k.rp_id, k.user_name || k.user_display_name].filter(Boolean).join(' · ')}</span>
                  <small>{t('Created {date}', { date: format.date(k.created) })}</small>
                </span>
                {editable && !trashed && (
                  <span className="vault-value-actions">
                    <IconButton icon="trash" label={t('Delete the passkey for {site}', { site: k.rp_id })} onClick={() => deletePasskey(k)} />
                  </span>
                )}
              </Row>
            ))}
          </>
        )}
        {item.type === 'card' && item.card && (
          <>
            {plainRow(t('Cardholder'), item.card.cardholder_name)}
            {plainRow(t('Brand'), item.card.brand, false)}
            {secretRow('number', t('Number'), 'number', i => i.card?.number, !!item.summary.card_last4)}
            {plainRow(t('Expires'), [item.card.exp_month, item.card.exp_year].filter(Boolean).join(' / '), false)}
            {secretRow('code', t('Security code'), 'code', i => i.card?.code, holds('code'))}
          </>
        )}
        {item.type === 'identity' && item.identity && (
          <>
            {plainRow(t('Name'), [item.identity.title, item.identity.first_name, item.identity.middle_name, item.identity.last_name].filter(Boolean).join(' '))}
            {plainRow(t('Username'), item.identity.username)}
            {plainRow(t('Company'), item.identity.company)}
            {plainRow(t('Email'), item.identity.email)}
            {plainRow(t('Phone'), item.identity.phone)}
            {plainRow(t('Address'), [item.identity.address1, item.identity.address2, item.identity.address3,
              [item.identity.postal_code, item.identity.city].filter(Boolean).join(' '), item.identity.state, item.identity.country].filter(Boolean).join(', '))}
            {secretRow('ssn', t('National insurance or social security number'), 'ssn', i => i.identity?.ssn, holds('ssn'))}
            {secretRow('passport', t('Passport number'), 'passport_number', i => i.identity?.passport_number, holds('passport_number'))}
            {secretRow('licence', t('Licence number'), 'license_number', i => i.identity?.license_number, holds('license_number'))}
          </>
        )}
        {item.type === 'ssh_key' && item.ssh_key && (
          <>
            {plainRow(t('Public key'), item.ssh_key.public_key, true, true)}
            {plainRow(t('Fingerprint'), item.ssh_key.fingerprint, true, true)}
            {secretRow('private', t('Private key'), 'private_key', i => i.ssh_key?.private_key, true)}
          </>
        )}
        {item.type === 'api' && item.api && (
          <>
            {plainRow(t('Endpoint'), item.api.endpoint, true, true)}
            {plainRow(t('Method'), item.api.method || 'GET', false)}
            {plainRow(t('Header'), item.api.header_name || 'Authorization: Bearer', false, true)}
            {secretRow('secret', t('Secret'), 'secret', i => i.api?.secret, !!item.summary.has_password)}
            {item.api.endpoint && !trashed && (
              <Row label={t('Test')}>
                <span className="vault-value">{test || t('Send the request once, as yourself, without seeing the secret.')}</span>
                <span className="vault-value-actions"><button type="button" className="button btn-sm" onClick={() => void sendTest()}>{t('Send')}</button></span>
              </Row>
            )}
          </>
        )}
        {(item.fields ?? []).map((f, i) => f.type === 'hidden'
          ? secretRow('field' + i, f.name, f.name, x => x.fields?.[i]?.value, true)
          : plainRow(f.name, f.type === 'boolean' ? (f.value === 'true' ? t('Yes') : t('No'))
            : f.type === 'linked' ? (f.value === 'password' ? t('Linked to the password') : t('Linked to the username')) : f.value, f.type === 'text'))}
      </dl>

      {item.notes && (
        <section className="vault-notes">
          <h3>{t('Notes')}</h3>
          <p>{item.notes}</p>
        </section>
      )}

      {(item.password_history_count ?? 0) > 0 && secrets && (
        <section className="vault-notes">
          <h3>{t('Password history')}</h3>
          {shown.history && revealed?.password_history
            ? (
              <ul className="vault-history">
                {revealed.password_history.map((h, i) => (
                  <li key={i}><span className="mono"><ColouredPassword value={h.password} /></span><small className="muted-text">{t('Replaced {when}', { when: format.dateTime(h.last_used) })}</small></li>
                ))}
              </ul>
            )
            : (
              <button type="button" className="button btn-sm" onClick={() => void toggle('history', 'password_history')}>
                {item.password_history_count === 1 ? t('Show the earlier password') : t('Show {count} earlier passwords', { count: item.password_history_count ?? 0 })}
              </button>
            )}
        </section>
      )}

      <AttachmentsSection item={item} canUpload={attachable} canDownload={secrets} canDelete={attachable} uploads={files.uploads}
        onAdd={list => void files.add(list)} onDismiss={files.dismiss} onChanged={() => { void detail.reload(); onChanged() }} unlock={unlock} />

      {!trashed && !borrowed && folders.length > 0 && (
        <section className="vault-notes">
          <h3>{t('Folder')}</h3>
          <select value={item.folder_id ?? ''} aria-label={t('Folder')} onChange={e => void setFolder(e.target.value)}>
            <option value="">{t('No folder')}</option>
            {folders.map(f => <option key={f.id} value={f.id}>{f.name}</option>)}
          </select>
        </section>
      )}

      {section === 'access' && (
        <section className="vault-notes">
          <h3>{t('Who can see it')}</h3>
          {item.owner
            ? <p className="muted-text">{item.owner === me.username ? t('Only you: it is in your own vault.') : item.owner}</p>
            : inCollections.map(c => (
              <div key={c.id} className="vault-access">
                <strong>{c.name}</strong>
                <span className="tag-list">
                  {manages && <Tag name={t('Owners and vault admins manage every collection')} />}
                  {c.members.map(m => <Tag key={m.kind + m.name} name={(m.kind === 'group' ? t('Group') + ' ' : '') + m.name} value={t(permissionLabels[m.permission])} />)}
                </span>
              </div>
            ))}
          <h3>{t('Agents')}</h3>
          <GrantsPanel target={{ item_id: item.id }} manage={manageable && !trashed} />
        </section>
      )}
      {section === 'history' && <ItemHistory id={item.id} />}

      <footer className="vault-item-meta muted-text">
        <span>{t('Created {when} by {who}', { when: format.dateTime(item.created_at), who: item.created_by || '–' })}</span>
        <span>{t('Changed {when} by {who}', { when: format.dateTime(item.updated_at), who: item.updated_by || '–' })}</span>
        {item.password_changed_at && <span>{t('Password changed {when}', { when: format.dateTime(item.password_changed_at) })}</span>}
        {item.deleted_at && <span>{t('Moved to the trash {when} by {who}', { when: format.dateTime(item.deleted_at), who: item.deleted_by || '–' })}</span>}
      </footer>
      {assigning && (
        <CollectionsDialog items={[item]} collections={collections} onClose={() => setAssigning(false)}
          onSave={(add, remove) => bulk('collections', [item], () => t('Collections saved'), { add_collection_ids: add, remove_collection_ids: remove })} />
      )}
      {bulkProblems}
      {cloning && (
        <CloneDialog item={item} folders={folders} collections={collections} onClose={() => setCloning(false)}
          onCloned={made => { setCloning(false); onChanged(); onOpen?.(made.id) }} />
      )}
      {passwordDialog}
      {confirmDialog}
    </article>
  )
}

function Row({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="vault-field">
      <dt>{label}</dt>
      <dd>{children}</dd>
    </div>
  )
}

function IconButton({ icon, label, onClick }: { icon: string; label: string; onClick: () => void }) {
  return (
    <button type="button" className="icon-button" onClick={onClick} title={label} aria-label={label}>
      <Icon name={icon} size="xs" />
    </button>
  )
}

// TOTPRow shows the current code with the seconds it still holds, once asked, and fetches the next one
// when it runs out.
function TOTPRow({ item, unlock }: { item: Item; unlock: <T>(call: (password?: string) => Promise<T>, reprompt?: boolean) => Promise<T | null> }) {
  const { t } = useI18n()
  const [code, setCode] = useState<{ totp: TOTPCode; at: number } | null>(null)
  const [now, setNow] = useState(Date.now())
  const password = useRef<string | undefined>(undefined)

  const fetchCode = async () => {
    try {
      const out = await unlock(async p => {
        if (p !== undefined) password.current = p
        return api.post<TOTPCode>(`/vault/items/${item.id}/totp`, password.current ? { password: password.current } : undefined)
      }, item.reprompt && password.current === undefined)
      if (out) setCode({ totp: out, at: Date.now() })
    } catch (err) {
      toast(errorText(err), 'danger')
    }
  }

  useEffect(() => {
    if (!code) return
    const id = window.setInterval(() => setNow(Date.now()), 1000)
    return () => window.clearInterval(id)
  }, [code])

  const left = code ? code.totp.remaining - Math.floor((now - code.at) / 1000) : 0
  useEffect(() => {
    if (code && left <= 0) void fetchCode()
  }, [left <= 0]) // eslint-disable-line react-hooks/exhaustive-deps

  if (!code) {
    return (
      <Row label={t('Verification code (TOTP)')}>
        <span className="vault-value muted-text">••• •••</span>
        <span className="vault-value-actions"><button type="button" className="button btn-sm" onClick={() => void fetchCode()}>{t('Show code')}</button></span>
      </Row>
    )
  }
  const c = code.totp.code
  const split = c.length === 6 ? c.slice(0, 3) + ' ' + c.slice(3) : c
  const fraction = Math.max(0, left) / code.totp.period
  return (
    <Row label={t('Verification code (TOTP)')}>
      <span className="vault-value mono vault-totp">{split}</span>
      <span className="vault-value-actions">
        <span className="vault-countdown" data-low={left <= 5 || undefined} title={t('{count} seconds left', { count: Math.max(0, left) })}>
          <svg viewBox="0 0 36 36" aria-hidden="true">
            <circle cx="18" cy="18" r="15" />
            <circle cx="18" cy="18" r="15" strokeDasharray={`${(fraction * 94.2).toFixed(1)} 94.2`} />
          </svg>
          <span>{Math.max(0, left)}</span>
        </span>
        <IconButton icon="copy" label={t('Copy the code')} onClick={() => void copyText(c, t('Code copied'), true)} />
      </span>
    </Row>
  )
}

function ItemHistory({ id }: { id: string }) {
  const { t, format } = useI18n()
  const history = useResource<{ activity: Activity[] }>(`/vault/items/${encodeURIComponent(id)}/history`)
  const list = useMemo(() => history.data?.activity ?? [], [history.data])
  return (
    <section className="vault-notes">
      <h3>{t('What was done with it')}</h3>
      {history.error && <p className="operation-error">{errorText(history.error)}</p>}
      <ul className="vault-activity">
        {list.map((a, i) => (
          <li key={i}>
            <time dateTime={a.time} title={format.dateTime(a.time)}>{format.relative(a.time)}</time>
            <span><strong>{a.actor}</strong> {vaultActionWords[a.action] ? t(vaultActionWords[a.action]) : a.action}</span>
            {a.detail && <small className="muted-text">{a.detail}</small>}
          </li>
        ))}
      </ul>
    </section>
  )
}
