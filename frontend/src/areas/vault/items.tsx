// Items: the vault as Bitwarden lays it out, the filters (all, favourites, types, folders, collections, archive,
// trash) at the left and the list beside it, with quick copy and actions on several items at once. A row
// opens its item in a dialog over the list (item.tsx), at an address of its own (/vault/items/{id}); the list
// keeps its filters in its address (?type=login). Folders and collections are looked after where they are
// chosen: a collection's members stand beside its name and open its dialog (/vault/collections/{id}), and the
// agents let into the person's own vault beside My vault (/vault/collections/personal).
import { useEffect, useMemo, useState } from 'react'
import type { CSSProperties, ReactNode } from 'react'
import { Icon } from '../../icons'
import { api, errorText, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { openRow } from '../../lib/panels'
import { href, Link, navigate, useFormLink } from '../../lib/router'
import { useCalled } from '../../lib/session'
import { DataTable, Dialog, EmptyState, Menu, PageHeader, copyText, toast, useAsk, useConfirm, useNarrow } from '../../ui'
import type { Column, MenuItem } from '../../ui'
import { CollectionsDialog, FolderDialog, useBulk } from './bulk'
import { CollectionDialog, PersonalVaultDialog } from './collections'
import { EmergencyBanner } from './emergency'
import { ItemDialog } from './item'
import { ItemName, canEdit, canManage, canSeeSecrets, hostOf, itemTypes, nameTree, placeOf, typeOf, useManagesVault, usePassword } from './shared'
import type { Collection, Folder, Item, ItemType, TOTPCode, TreeNode } from './shared'
import { readSort, sortOf, writeSort } from './sort'

export { vaultActionWords } from './item'

// ItemsPage lists the items; selected is the one open over them, collection the collection whose dialog is.
export function ItemsPage({ selected, collection, query }: { selected?: string; collection?: string; query: URLSearchParams }) {
  const { t } = useI18n()
  const filter = {
    type: query.get('type') ?? '', folder: query.get('folder') ?? '', collection: query.get('collection') ?? '',
    favourite: query.get('favourite') === '1', archived: query.get('archived') === '1', trash: query.get('trash') === '1',
  }
  // a link to a collection has its items behind the dialog
  if (collection && !Object.values(filter).some(Boolean)) filter.collection = collection
  const items = useResource<{ items: Item[] }>('/vault/items', {
    interval: 60_000,
    query: { type: filter.type, folder: filter.folder, collection: filter.collection, nested: (filter.collection && filter.collection !== 'personal') || undefined, favourite: filter.favourite || undefined, archived: filter.archived || undefined, trash: filter.trash || undefined },
  })
  const folders = useResource<{ folders: Folder[] }>('/vault/folders')
  const collections = useResource<{ collections: Collection[] }>('/vault/collections')
  const allFolders = folders.data?.folders ?? []
  const allCollections = useMemo(() => collections.data?.collections ?? [], [collections.data])
  const editable = allCollections.filter(c => canEdit(c.permission))
  const manages = useManagesVault()
  const narrow = useNarrow()
  const [adding, setAdding] = useState<ItemType | null>(null)
  useFormLink('add', () => setAdding('login'))
  const [addingCollection, setAddingCollection] = useState(false)
  // The new item takes the empty form's place in the dialog.
  useEffect(() => { if (selected) setAdding(null) }, [selected])

  // go shows the items one filter admits, with the list's search and order as they are.
  const go = (changes: Record<string, string>) => {
    const next = new URLSearchParams()
    for (const k of ['q', 'sort']) if (query.get(k)) next.set(k, query.get(k)!)
    for (const [k, v] of Object.entries(changes)) next.set(k, v)
    const s = next.toString()
    navigate(href('/vault') + (s ? '?' + s : ''), true)
  }
  const open = (id: string) => navigate(href('/vault/items/' + encodeURIComponent(id)) + location.search)
  const close = () => navigate(href('/vault') + location.search)
  const manage = (id: string) => openRow('open', () => navigate(href('/vault/collections/' + encodeURIComponent(id)) + location.search))
  const closeCollection = () => navigate(href('/vault') + (filter.collection ? '?collection=' + encodeURIComponent(filter.collection) : ''))
  // a collection that is no more, or no more theirs, narrows nothing
  const gone = !collection && !!filter.collection && filter.collection !== 'personal' && !!collections.data && !allCollections.some(c => c.id === filter.collection)
  useEffect(() => { if (gone) go({}) }, [gone])

  const [order] = useState(readSort)
  const sorted = query.get('sort') ?? ''
  useEffect(() => { const s = sortOf(sorted); if (s) writeSort(s) }, [sorted])

  const [columns, passwordDialog] = useItemColumns(allCollections)
  const [filing, setFiling] = useState<{ to: 'folder' | 'collections'; items: Item[]; clear: () => void } | null>(null)
  const [confirm, confirmDialog] = useConfirm()
  const reload = () => { void items.reload(); void folders.reload(); void collections.reload() }
  const [bulk, bulkProblems] = useBulk(reload)
  const [folderMenu, addFolder, folderDialogs] = useFolders(folders.reload, id => { if (filter.folder === id) go({}) })

  function bulkActions(picked: Item[], clear: () => void) {
    const button = (icon: string, label: string, run: () => void, danger = false) => (
      <button key={label} type="button" className={danger ? 'button btn-sm danger' : 'button btn-sm'} onClick={run}><Icon name={icon} size="xs" /><span>{label}</span></button>
    )
    const after = (ok: boolean) => { if (ok) clear() }
    if (filter.trash) {
      return [
        button('refresh-cw', t('Restore'), () => void bulk('restore', picked, n => n === 1 ? t('Restored') : t('{count} items restored', { count: n })).then(after)),
        button('trash', t('Delete for good'), () => confirm({
          title: picked.length === 1 ? t('Delete {name} for good?', { name: picked[0].name }) : t('Delete {count} items for good?', { count: picked.length }),
          consequence: t('They cannot be brought back, and their agents\' grants go with them.'),
          confirmLabel: t('Delete for good'),
          run: async () => after(await bulk('purge', picked, n => n === 1 ? t('Deleted for good') : t('{count} items deleted for good', { count: n }))),
        }), true),
      ]
    }
    return [
      allFolders.length > 0 && button('folder', t('Move to folder'), () => setFiling({ to: 'folder', items: picked, clear })),
      editable.length > 0 && button('layers', t('Assign to collections'), () => setFiling({ to: 'collections', items: picked, clear })),
      filter.archived
        ? button('archive', t('Unarchive'), () => void bulk('unarchive', picked, n => n === 1 ? t('Taken out of the archive') : t('{count} items taken out of the archive', { count: n })).then(after))
        : button('archive', t('Archive'), () => void bulk('archive', picked, n => n === 1 ? t('Archived') : t('{count} items archived', { count: n })).then(after)),
      button('trash', t('Move to trash'), () => confirm({
        title: picked.length === 1 ? t('Move {name} to the trash?', { name: picked[0].name }) : t('Move {count} items to the trash?', { count: picked.length }),
        consequence: t('Agents that cannot edit them lose them at once. They are deleted for good after 30 days.'),
        confirmLabel: t('Move to trash'),
        run: async () => after(await bulk('trash', picked, n => n === 1 ? t('Moved to the trash') : t('{count} items moved to the trash', { count: n }))),
      }), true),
    ]
  }

  const heading = filter.trash ? t('Trash') : filter.archived ? t('Archive') : filter.favourite ? t('Favourites')
    : filter.type ? t(typeOf(filter.type as ItemType).label)
      : filter.folder ? (filter.folder === 'none' ? t('No folder') : allFolders.find(f => f.id === filter.folder)?.name ?? t('Folder'))
        : filter.collection ? (filter.collection === 'personal' ? t('My vault') : allCollections.find(c => c.id === filter.collection)?.name ?? t('Collection'))
          : t('All items')
  const add = () => setAdding((filter.type as ItemType) || 'login')
  const newItem = <button type="button" className="button primary" onClick={add}><Icon name="plus" size="xs" /><span>{t('New item')}</span></button>
  const chosen = allCollections.find(c => c.id === filter.collection)
  const folder = allFolders.find(f => f.id === filter.folder)
  // where each item lives, unless it is where all of them do
  const apart = filter.collection ? !!items.data?.items.some(i => placeOf(t, i, allCollections) !== heading) : allCollections.length > 0
  // In a narrow window the filters are a row of names, and what is done with them stands beside the page's name.
  const menu: MenuItem[] | undefined = narrow ? [
    ...(folder ? folderMenu(folder, allFolders.some(f => f.name.startsWith(folder.name + '/'))) : []),
    { label: t('Add folder'), icon: 'folder-plus', onSelect: () => void addFolder() },
    ...(manages ? [{ label: t('Add collection'), icon: 'layers', onSelect: () => setAddingCollection(true) }] : []),
  ] : undefined

  return (
    <>
      <div className="with-side">
        <VaultFilters filter={filter} folders={folders.data?.folders} collections={collections.data?.collections} go={go}
          folderMenu={folderMenu} onAddFolder={addFolder} onCollection={manage} onAddCollection={manages ? () => setAddingCollection(true) : undefined} />
        <div className="page-stack">
          <PageHeader title={heading} menu={menu} meta={chosen ? (
            <button type="button" className="link-button" onClick={() => manage(chosen.id)}>
              {chosen.members.length === 0 ? t('Owners only') : chosen.members.length === 1 ? t('1 member') : t('{count} members', { count: chosen.members.length })}
            </button>
          ) : filter.collection === 'personal' && <button type="button" className="link-button" onClick={() => manage('personal')}>{t('Agents')}</button>} actions={(
            <>
              {newItem}
              <Link className="button icon-only" href={href('/vault/tools/import')} aria-label={t('Import')} title={t('Import')}><Icon name="upload" size="xs" /></Link>
            </>
          )} />
          <EmergencyBanner />
          <DataTable
            label={heading}
            rows={items.data?.items}
            loading={items.loading}
            error={items.error && errorText(items.error)}
            columns={apart ? columns : columns.filter(c => c.key !== 'where')}
            rowKey={i => i.id}
            urlState
            defaultSort={order}
            searchPlaceholder={t('Search the vault')}
            selectable
            bulkActions={bulkActions}
            onRowClick={i => open(i.id)}
            activeKey={selected}
            empty={(
              <EmptyState icon={filter.trash ? 'trash' : filter.archived ? 'archive' : 'lock'}
                title={filter.trash ? t('The trash is empty') : filter.archived ? t('The archive is empty') : t('No items')} action={!filter.trash && !filter.archived && newItem} />
            )}
          />
        </div>
      </div>
      {(selected || adding) && (
        <ItemDialog id={selected} type={adding ?? undefined} listed={items.data?.items.find(i => i.id === selected)}
          defaults={{ folder_id: filter.folder && filter.folder !== 'none' ? filter.folder : undefined, collection_id: editable.find(c => c.id === filter.collection)?.id }}
          folders={allFolders} collections={allCollections} onClose={selected ? close : () => setAdding(null)} onChanged={reload} onOpen={id => openRow(selected ? 'swap' : 'open', () => open(id))} />
      )}
      {collection === 'personal' && <PersonalVaultDialog onClose={closeCollection} />}
      {collection && collection !== 'personal' && collections.data && (allCollections.some(c => c.id === collection)
        ? <CollectionDialog key={collection} collection={allCollections.find(c => c.id === collection)} all={allCollections} onClose={closeCollection} onSaved={async () => { closeCollection(); await collections.reload() }} />
        : (
          <Dialog title={t('Collection')} onClose={closeCollection}>
            <EmptyState icon="search" title={t('This collection is not here')} />
          </Dialog>
        ))}
      {addingCollection && <CollectionDialog onClose={() => setAddingCollection(false)} onSaved={async () => { setAddingCollection(false); await collections.reload() }} />}
      {folderDialogs}
      {filing?.to === 'folder' && (
        <FolderDialog count={filing.items.length} folders={allFolders} onClose={() => setFiling(null)}
          onMove={async folder => {
            const name = allFolders.find(f => f.id === folder)?.name ?? ''
            const ok = await bulk('folder', filing.items, n => folder
              ? (n === 1 ? t('Moved to {folder}', { folder: name }) : t('{count} items moved to {folder}', { count: n, folder: name }))
              : (n === 1 ? t('Taken out of its folder') : t('{count} items taken out of their folders', { count: n })), { folder_id: folder })
            setFiling(null)
            if (ok) filing.clear()
          }} />
      )}
      {filing?.to === 'collections' && (
        <CollectionsDialog items={filing.items} collections={allCollections} onClose={() => setFiling(null)}
          onSave={async (add, remove) => {
            const ok = await bulk('collections', filing.items, n => n === 1 ? t('Collections saved') : t('Collections saved for {count} items', { count: n }),
              { add_collection_ids: add, remove_collection_ids: remove })
            if (ok) filing.clear()
            return true
          }} />
      )}
      {passwordDialog}
      {confirmDialog}
      {bulkProblems}
    </>
  )
}

// ---- the list's columns

// useItemColumns are the columns of a list of items, each sorting it as in Bitwarden: the name, where the item
// lives (My vault or its collections; left out without collections) and when it was last edited, then quick copy.
// The dialog that asks for the password a copy may need goes on the page.
export function useItemColumns(collections?: Collection[]): [Column<Item>[], ReactNode] {
  const { t, format } = useI18n()
  const called = useCalled()
  const [unlock, passwordDialog] = usePassword()

  const columns = useMemo(() => {
    const copyPassword = async (item: Item) => {
      try {
        const revealed = await unlock(password => api.post<Item>(`/vault/items/${item.id}/reveal`, { field: 'password', purpose: 'copy', password }), item.reprompt)
        const value = revealed?.login?.password ?? revealed?.api?.secret
        if (value) await copyText(value, t('Password copied for 30 seconds'), true)
      } catch (err) {
        toast(errorText(err), 'danger')
      }
    }
    const copyCode = async (item: Item) => {
      try {
        const code = await unlock(password => api.post<TOTPCode>(`/vault/items/${item.id}/totp`, password ? { password } : undefined), item.reprompt)
        if (code) await copyText(code.code, t('Code copied'), true)
      } catch (err) {
        toast(errorText(err), 'danger')
      }
    }
    const list: Column<Item>[] = [{ key: 'name', header: t('Name'), primary: true, className: 'vault-col-name', render: item => <ItemName item={item} /> }]
    if (collections) {
      list.push({
        key: 'where', header: t('Collection'), value: item => placeOf(t, item, collections),
        render: item => {
          const place = placeOf(t, item, collections)
          return place && <span className="vault-place"><Icon name={item.owner ? 'user' : 'layers'} size="xs" /><span>{place}</span></span>
        },
      })
    }
    list.push(
      {
        key: 'edited', header: t('Last edited'), phone: false, searchable: false, value: item => item.updated_at,
        render: item => <time dateTime={item.updated_at} title={t('Changed {when} by {who}', { when: format.dateTime(item.updated_at), who: called(item.updated_by) || '–' })}>{format.relative(item.updated_at)}</time>,
      },
      {
        key: 'copy', header: '', sortable: false, align: 'end',
        // what the search looks through beside the name
        value: item => {
          const s = item.summary
          return [s.username, s.endpoint, s.identity_name, s.card_brand, s.card_last4, s.fingerprint, ...(s.uris ?? []).map(u => u.uri)].filter(Boolean).join('\n')
        },
        render: item => {
          const secrets = canSeeSecrets(item.permission) && !item.deleted_at
          const site = (item.summary.uris ?? []).find(u => /^https?:\/\//i.test(u.uri))?.uri
          return (
            <span className="vault-quick">
              {site && <a className="icon-button" href={site} target="_blank" rel="noopener noreferrer" title={t('Open {site}', { site: hostOf(site) })} aria-label={t('Open {site}', { site: hostOf(site) })}><Icon name="external-link" size="xs" /></a>}
              {item.summary.username && <Quick icon="user" label={t('Copy username')} run={() => void copyText(item.summary.username!, t('Username copied'))} />}
              {secrets && item.summary.has_password && <Quick icon="key-round" label={t('Copy password')} run={() => void copyPassword(item)} />}
              {secrets && item.summary.has_totp && <Quick icon="timer" label={t('Copy verification code')} run={() => void copyCode(item)} />}
            </span>
          )
        },
      },
    )
    return list
  }, [collections, t, format]) // eslint-disable-line react-hooks/exhaustive-deps
  return [columns, passwordDialog]
}

function Quick({ icon, label, run }: { icon: string; label: string; run: () => void }) {
  return <button type="button" className="icon-button" title={label} aria-label={label} onClick={run}><Icon name={icon} size="xs" /></button>
}

// ---- filters

type FolderMenu = (f: Folder, nested: boolean, added?: () => void) => MenuItem[]

// useFolders is what is done with a folder (its menu, which knows whether others are nested in it, and says when one
// was added to them), adding one, and the dialogs that ask for it.
function useFolders(reload: () => Promise<void>, onDeleted: (id: string) => void): [FolderMenu, () => Promise<void>, ReactNode] {
  const { t } = useI18n()
  const [confirm, confirmDialog] = useConfirm()
  const [ask, askDialog] = useAsk()
  async function add(inside?: Folder, added?: () => void) {
    const name = await ask({
      title: inside ? t('Add a folder inside {name}', { name: inside.name }) : t('Add folder'),
      label: t('Name'),
      confirmLabel: t('Add folder'),
    })
    if (!name) return
    try {
      await api.post('/vault/folders', { name: inside ? inside.name + '/' + name : name })
      added?.()
      await reload()
    } catch (err) {
      toast(errorText(err), 'danger')
    }
  }
  async function rename(f: Folder) {
    const name = await ask({ title: t('Rename {name}', { name: f.name }), label: t('New name'), value: f.name })
    if (!name) return
    try {
      await api.patch(`/vault/folders/${encodeURIComponent(f.id)}`, { name })
      await reload()
    } catch (err) {
      toast(errorText(err), 'danger')
    }
  }
  function remove(f: Folder, nested: boolean) {
    confirm({
      title: t('Delete the folder {name}?', { name: f.name }),
      consequence: nested ? t('Its items stay in the vault, in no folder. The folders inside it stay, under their whole names.') : t('Its items stay in the vault, in no folder.'),
      confirmLabel: t('Delete folder'),
      run: async () => {
        await api.del(`/vault/folders/${encodeURIComponent(f.id)}`)
        onDeleted(f.id)
        await reload()
      },
    })
  }
  const menu: FolderMenu = (f, nested, added) => [
    { label: t('Add a folder inside'), icon: 'plus', onSelect: () => void add(f, added) },
    { label: t('Rename'), icon: 'edit', onSelect: () => void rename(f) },
    { label: t('Delete'), icon: 'trash', danger: true, onSelect: () => remove(f, nested) },
  ]
  return [menu, add, <>{confirmDialog}{askDialog}</>]
}

function VaultFilters({ filter, folders, collections, go, folderMenu, onAddFolder, onCollection, onAddCollection }: {
  filter: { type: string; folder: string; collection: string; favourite: boolean; archived: boolean; trash: boolean }
  folders?: Folder[]
  collections?: Collection[]
  go: (changes: Record<string, string>) => void
  folderMenu: FolderMenu
  onAddFolder: () => Promise<void>
  onCollection: (id: string) => void // opens its dialog, or that of the person's own vault (personal)
  onAddCollection?: () => void // for whoever may
}) {
  const { t } = useI18n()
  const [collapsed, setCollapsed] = useState<Set<string>>(readCollapsed)
  const folderNodes = useMemo(() => nameTree(folders ?? []), [folders])
  const collectionNodes = useMemo(() => nameTree(collections ?? []), [collections])
  const none = !filter.type && !filter.folder && !filter.collection && !filter.favourite && !filter.archived && !filter.trash
  // entry is one filter; the one that narrows the list now, pressed again, shows all items.
  const entry = (key: string, label: string, icon: string, current: boolean, changes: Record<string, string>, hue?: number, action?: ReactNode) => (
    <li key={key}>
      <button type="button" className="vault-filter" aria-current={current ? 'true' : undefined} style={hue === undefined ? undefined : { '--hue': hue } as CSSProperties}
        data-hue={hue === undefined ? undefined : 'true'} onClick={() => go(current ? {} : changes)}>
        <Icon name={icon} size="xs" />
        <span>{label}</span>
      </button>
      {action}
    </li>
  )
  // part is a group of filters that folds under its name, as in Bitwarden.
  const part = (key: string, label: string, list: ReactNode, action?: ReactNode) => {
    const open = !collapsed.has(key)
    return (
      <>
        <h3>
          <button type="button" className="vault-filter-part" aria-expanded={open} onClick={() => toggle(key, open)}>
            <span>{label}</span><Icon name="chevron-right" size="xs" />
          </button>
          {action}
        </h3>
        <ul className={key === 'types' ? undefined : 'vault-folder-tree'} hidden={!open}>{list}</ul>
      </>
    )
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
  // branch is a folder or a collection and, unless it is collapsed, those nested inside it, each indented
  // a level. A collection's filter shows the items of those nested inside it too.
  function branch(kind: 'folder' | 'collection', n: TreeNode<Folder | Collection>, depth: number): ReactNode[] {
    const f = n.node
    const open = !collapsed.has(f.id)
    const current = filter[kind] === f.id
    const out: ReactNode[] = [(
      <li key={kind + '-' + f.id} className="vault-folder" style={{ '--depth': depth } as CSSProperties}>
        {n.children.length > 0
          ? (
            <button type="button" className="vault-folder-caret" aria-expanded={open} onClick={() => toggle(f.id, open)}
              aria-label={open ? t('Collapse {name}', { name: f.name }) : t('Expand {name}', { name: f.name })}>
              <Icon name={open ? 'chevron-down' : 'chevron-right'} size="xs" />
            </button>
          )
          : <span className="vault-folder-caret" aria-hidden="true" />}
        <button type="button" className="vault-filter" aria-current={current ? 'true' : undefined} title={f.name} onClick={() => go(current ? {} : { [kind]: f.id })}>
          <Icon name={kind === 'folder' ? 'folder' : 'layers'} size="xs" />
          <span className="vault-folder-label">{n.label}</span>
          <span className="vault-folder-full">{f.name}</span>
          {f.items > 0 && <small className="vault-filter-count">{f.items}</small>}
        </button>
        {kind === 'folder'
          ? <Menu label={t('Actions for {name}', { name: f.name })} items={folderMenu(f as Folder, n.children.length > 0, () => toggle(f.id, false))} />
          : canManage((f as Collection).permission) && (
            <div><button type="button" className="icon-button" aria-label={t('Edit {name}', { name: f.name })} title={t('Edit {name}', { name: f.name })} onClick={() => onCollection(f.id)}><Icon name="edit" size="xs" /></button></div>
          )}
      </li>
    )]
    if (open) for (const c of n.children) out.push(...branch(kind, c, depth + 1))
    return out
  }

  return (
    <nav className="vault-filters side-list" aria-label={t('Filters')}>
      <ul>
        {entry('all', t('All items'), 'lock', none, {})}
        {entry('favourites', t('Favourites'), 'star', filter.favourite, { favourite: '1' })}
      </ul>
      {part('types', t('Types'), itemTypes.map(x => entry(x.type, t(x.label), x.icon, filter.type === x.type, { type: x.type }, x.hue)))}
      {part('folders', t('Folders'), (
        <>
          {folderNodes.map(n => branch('folder', n, 0))}
          {folderNodes.length > 0 && entry('folder-none', t('No folder'), 'folder', filter.folder === 'none', { folder: 'none' })}
        </>
      ), (
        <button type="button" className="icon-button" onClick={() => void onAddFolder()} aria-label={t('Add folder')} title={t('Add folder')}>
          <Icon name="plus" size="xs" />
        </button>
      ))}
      {part('collections', t('Collections'), (
        <>
          {entry('personal', t('My vault'), 'user', filter.collection === 'personal', { collection: 'personal' }, undefined, (
            <div><button type="button" className="icon-button" aria-label={t('Edit {name}', { name: t('My vault') })} title={t('Edit {name}', { name: t('My vault') })} onClick={() => onCollection('personal')}><Icon name="edit" size="xs" /></button></div>
          ))}
          {collectionNodes.map(n => branch('collection', n, 0))}
        </>
      ), onAddCollection && (
        <button type="button" className="icon-button" onClick={onAddCollection} aria-label={t('Add collection')} title={t('Add collection')}>
          <Icon name="plus" size="xs" />
        </button>
      ))}
      <ul className="vault-filters-end">
        {entry('archive', t('Archive'), 'archive', filter.archived, { archived: '1' })}
        {entry('trash', t('Trash'), 'trash', filter.trash, { trash: '1' })}
      </ul>
    </nav>
  )
}

// What the person collapsed in the filters, kept in this browser: folders and collections by their id, and
// the groups of filters by their key.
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
