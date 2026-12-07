// Collections: the vault's shared sets of items. A table of the collections the person is in (an owner
// sees all), whose rows open a drawer with the members and their permissions and the agents given the
// collection. Owners add collections; whoever manages one changes its members and grants.
import { useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { api, ApiError, errorText, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { href, navigate } from '../../lib/router'
import { useMe } from '../../lib/session'
import { DataTable, Drawer, EmptyState, Field, PageHeader, Tag, toast, useConfirm } from '../../ui'
import type { Column } from '../../ui'
import { GrantsPanel } from './grants'
import { canManage, permissionLabels, permissions, useManagesVault } from './shared'
import type { Collection, Member, Permission } from './shared'

export function CollectionsPage({ selected }: { selected?: string }) {
  const { t, format } = useI18n()
  const owner = useManagesVault()
  const collections = useResource<{ collections: Collection[] }>('/vault/collections', { interval: 60_000 })
  const [adding, setAdding] = useState(false)
  const open = selected ? collections.data?.collections.find(c => c.id === selected) : undefined
  const close = () => navigate(href('/vault/collections'))

  const columns: Column<Collection>[] = [
    {
      key: 'name', header: t('Name'), primary: true, width: '32%', value: c => c.name + ' ' + (c.description ?? ''),
      render: c => <span className="group-name"><strong>{c.name}</strong>{c.description && <small>{c.description}</small>}</span>,
    },
    { key: 'items', header: t('Items'), width: '90px', value: c => c.items, render: c => format.number(c.items), align: 'end' },
    {
      key: 'members', header: t('Members'), sortable: false, value: c => c.members.length,
      render: c => c.members.length === 0
        ? <span className="muted-text">{t('Owners only')}</span>
        : <span className="tag-list">{c.members.slice(0, 4).map(m => <Tag key={m.kind + m.name} name={m.name} value={t(permissionLabels[m.permission])} />)}
          {c.members.length > 4 && <Tag name={t('+{count} more', { count: c.members.length - 4 })} />}</span>,
      phone: false,
    },
    { key: 'permission', header: t('Your permission'), width: '170px', value: c => c.permission, render: c => <Tag name={t(permissionLabels[c.permission])} /> },
  ]

  const addButton = owner && (
    <button type="button" className="button primary" onClick={() => setAdding(true)}>
      <Icon name="plus" size="xs" />
      <span>{t('Add collection')}</span>
    </button>
  )

  return (
    <div className="page-stack">
      <PageHeader title={t('Collections')} subtitle={t('Shared sets of items, with a permission for each person or group.')} actions={addButton} />
      <DataTable
        label={t('Collections')}
        rows={collections.data?.collections}
        loading={collections.loading}
        error={collections.error && errorText(collections.error)}
        columns={columns}
        rowKey={c => c.id}
        urlState
        defaultSort={{ key: 'name', dir: 'asc' }}
        searchPlaceholder={t('Search collections')}
        onRowClick={c => navigate(href('/vault/collections/' + encodeURIComponent(c.id)))}
        activeKey={selected}
        empty={(
          <EmptyState icon="layers" title={t('No collections yet')} action={addButton}>
            {owner ? t('Make a collection for each team or service, and give its people and groups the permission they need.') : t('Nobody has shared a collection with you yet.')}
          </EmptyState>
        )}
      />
      {adding && <CollectionDrawer onClose={() => setAdding(false)} onSaved={async c => { setAdding(false); await collections.reload(); navigate(href('/vault/collections/' + c.id)) }} />}
      {selected && collections.data && (open
        ? <CollectionDrawer key={open.id + open.revision} collection={open} all={collections.data.collections} onClose={close} onSaved={async () => { await collections.reload() }}
          onDeleted={async () => { close(); await collections.reload() }} />
        : (
          <Drawer open title={t('Collection')} onClose={close}>
            <EmptyState icon="search" title={t('This collection is not here')}>{t('It may have been deleted, or you are no longer in it.')}</EmptyState>
          </Drawer>
        ))}
    </div>
  )
}

type Person = { username: string; display_name: string; disabled: boolean }
type Group = { name: string }

function CollectionDrawer({ collection, all = [], onClose, onSaved, onDeleted }: {
  collection?: Collection
  all?: Collection[] // every collection the person sees, for those nested under this one
  onClose: () => void
  onSaved: (c: Collection) => void | Promise<void>
  onDeleted?: () => void | Promise<void>
}) {
  const { t, format } = useI18n()
  const me = useMe()
  const manage = !collection || canManage(collection.permission)
  const people = useResource<{ users: Person[] }>(manage && me.role === 'owner' ? '/users' : null)
  const groups = useResource<{ groups: Group[] }>(manage ? '/groups' : null)
  const [name, setName] = useState(collection?.name ?? '')
  const [description, setDescription] = useState(collection?.description ?? '')
  const [members, setMembers] = useState<Member[]>(collection?.members ?? [])
  const [who, setWho] = useState('')
  const [perm, setPerm] = useState<Permission>('view')
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState('')
  const [confirm, confirmDialog] = useConfirm()
  // Renaming offers to rename the collections nested under it (Ops/Databases under Ops) that the person
  // manages; each keeps its own members.
  const nested = collection ? all.filter(c => c.id !== collection.id && c.name.startsWith(collection.name + '/') && canManage(c.permission)) : []
  const [renameNested, setRenameNested] = useState(true)
  const renaming = !!collection && name.trim() !== '' && name.trim() !== collection.name && nested.length > 0

  const changed = !collection || name !== collection.name || description !== (collection.description ?? '') ||
    JSON.stringify(members) !== JSON.stringify(collection.members) || who.trim() !== ''

  // withTyped is the members with the person or @group typed in the field, not yet added, at perm.
  function withTyped(): Member[] {
    const raw = who.trim()
    if (!raw) return members
    const group = raw.startsWith('@')
    const m: Member = { kind: group ? 'group' : 'person', name: group ? raw.slice(1) : raw, permission: perm }
    return [...members.filter(x => !(x.kind === m.kind && x.name === m.name)), m]
  }
  function addMember() {
    setMembers(withTyped())
    setWho('')
  }

  async function save(e: FormEvent) {
    e.preventDefault()
    // one typed and left without Add is meant to be a member too, as a picker that keeps what was typed
    const members = withTyped()
    setMembers(members)
    setWho('')
    setBusy(true)
    setProblem('')
    try {
      const saved = collection
        ? await api.patch<Collection>(`/vault/collections/${collection.id}`, { name, description, members, rename_nested: (renaming && renameNested) || undefined, revision: collection.revision })
        : await api.post<Collection>('/vault/collections', { name, description, members })
      toast(collection ? t('{name} saved', { name: saved.name }) : t('{name} added', { name: saved.name }))
      await onSaved(saved)
    } catch (err) {
      setProblem(err instanceof ApiError && err.code === 'vault.conflict' ? t('Someone changed this collection meanwhile. Close it and open it again.') : errorText(err))
    } finally {
      setBusy(false)
    }
  }

  const remove = () => collection && confirm({
    title: t('Delete the collection {name}?', { name: collection.name }),
    consequence: t('Its items stay in their other collections, and agents given the collection lose it. A collection that is the only home of an item cannot be deleted.'),
    confirmLabel: t('Delete collection'),
    run: async () => {
      await api.del(`/vault/collections/${collection.id}`)
      toast(t('Collection deleted'))
      await onDeleted?.()
    },
  })

  return (
    <Drawer open wide title={collection ? collection.name : t('Add collection')}
      subtitle={collection ? (collection.items === 1 ? t('1 item · changed {when}', { when: format.dateTime(collection.updated_at) }) : t('{count} items · changed {when}', { count: collection.items, when: format.dateTime(collection.updated_at) })) : undefined}
      onClose={onClose}
      footer={manage && (
        <>
          {collection && (
            <button type="button" className="button danger drawer-foot-start" onClick={remove} disabled={busy}>
              <Icon name="trash" size="xs" /><span>{t('Delete collection')}</span>
            </button>
          )}
          <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
          <button type="submit" form="collection-form" className="button primary" disabled={busy || !changed || name.trim() === ''}>
            {collection ? t('Save') : t('Add collection')}
          </button>
        </>
      )}>
      <form id="collection-form" className="ws-form" onSubmit={save}>
        {manage && (
          <>
            <Field label={t('Name')} htmlFor="coll-name" help={t('A / nests it under another, as in Ops/Databases; it keeps its own members.')}>
              <input id="coll-name" value={name} autoFocus={!collection} onChange={e => setName(e.target.value)} />
            </Field>
            {renaming && (
              <label className="checkbox-row">
                <input type="checkbox" checked={renameNested} onChange={e => setRenameNested(e.target.checked)} />
                <span>{nested.length === 1
                  ? t('Rename {name} too', { name: nested[0].name })
                  : t('Rename the {count} collections nested under it too', { count: nested.length })}</span>
              </label>
            )}
            <Field label={t('Description')} htmlFor="coll-description">
              <input id="coll-description" value={description} onChange={e => setDescription(e.target.value)} />
            </Field>
          </>
        )}
        {!manage && collection?.description && <p>{collection.description}</p>}
        <Field label={t('Members ({count})', { count: members.length })} help={t('Owners manage every collection without being listed.')}>
          <ul className="vault-members">
            {members.map(m => (
              <li key={m.kind + m.name}>
                <Icon name={m.kind === 'group' ? 'group' : 'user'} size="xs" />
                <span>{m.name}</span>
                {manage
                  ? (
                    <select value={m.permission} aria-label={t('Permission of {name}', { name: m.name })}
                      onChange={e => setMembers(ms => ms.map(x => (x === m ? { ...x, permission: e.target.value as Permission } : x)))}>
                      {permissions.map(p => <option key={p} value={p}>{t(permissionLabels[p])}</option>)}
                    </select>
                  )
                  : <Tag name={t(permissionLabels[m.permission])} />}
                {manage && (
                  <button type="button" className="icon-button" aria-label={t('Remove {name}', { name: m.name })} onClick={() => setMembers(ms => ms.filter(x => x !== m))}>
                    <Icon name="x" size="xs" />
                  </button>
                )}
              </li>
            ))}
            {members.length === 0 && <li className="muted-text">{t('Nobody yet: only owners see it.')}</li>}
          </ul>
        </Field>
        {manage && (
          <div className="vault-member-add">
            <input list="vault-member-choices" value={who} placeholder={t('Person, or @group')} aria-label={t('Person, or @group')}
              onChange={e => setWho(e.target.value)} onKeyDown={e => { if (e.key === 'Enter') { e.preventDefault(); addMember() } }} />
            <datalist id="vault-member-choices">
              {(people.data?.users ?? []).filter(p => !p.disabled).map(p => <option key={p.username} value={p.username}>{p.display_name}</option>)}
              {(groups.data?.groups ?? []).map(g => <option key={'@' + g.name} value={'@' + g.name}>{t('Group')}</option>)}
            </datalist>
            <select value={perm} aria-label={t('Permission')} onChange={e => setPerm(e.target.value as Permission)}>
              {permissions.map(p => <option key={p} value={p}>{t(permissionLabels[p])}</option>)}
            </select>
            <button type="button" className="button" onClick={addMember} disabled={who.trim() === ''}>{t('Add')}</button>
          </div>
        )}
        <dl className="vault-permission-help">
          <dt>{t(permissionLabels.view_without_secrets)}</dt><dd>{t('Sees the items without their secrets, and may send an API credential\'s request.')}</dd>
          <dt>{t(permissionLabels.view)}</dt><dd>{t('Also reveals and copies secrets and sees TOTP codes.')}</dd>
          <dt>{t(permissionLabels.edit)}</dt><dd>{t('Reveals and copies secrets, and adds, changes, trashes and restores items.')}</dd>
          <dt>{t(permissionLabels.manage)}</dt><dd>{t('Also changes the members, deletes items for good and gives agents access.')}</dd>
        </dl>
        {problem && <p className="operation-error" role="alert">{problem}</p>}
      </form>
      {collection && (
        <section className="vault-notes">
          <h3>{t('Agents')}</h3>
          <p className="muted-text">{t('An agent given the collection reaches every item in it, never more than its owner can.')}</p>
          <GrantsPanel target={{ collection_id: collection.id }} manage={manage} />
        </section>
      )}
      {collection && (
        <p className="muted-text">
          <a href={href('/vault?collection=' + encodeURIComponent(collection.id))}>{t('Open its items')}</a>
        </p>
      )}
      {confirmDialog}
    </Drawer>
  )
}
