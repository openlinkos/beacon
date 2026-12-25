// A collection: one of the vault's shared sets of items, chosen and managed among the filters of the items
// (items.tsx), as in Bitwarden's web vault. Its dialog has the name, the members and their permissions, and the
// agents given the collection. Owners add collections; whoever manages one changes its members and grants.
import { useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { api, errorText, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { leave } from '../../lib/panels'
import { usernameOf } from '../../lib/people'
import { useMe } from '../../lib/session'
import { Dialog, Field, FormProblem, Who, toast, useConfirm, useDraft } from '../../ui'
import { GrantsPanel } from './grants'
import { GroupName } from './item'
import { FirstClick, canManage, permissionHelp, permissionLabels, permissions } from './shared'
import type { Collection, Member, Permission } from './shared'

function MemberName({ member }: { member: Member }) {
  return member.kind === 'group' ? <GroupName name={member.name} /> : <Who name={member.name} />
}

type Person = { username: string; display_name: string; disabled: boolean }
type Group = { name: string }

// PersonalVaultDialog has the agents a person let into their own vault. Only they let one in, and it has no
// members.
export function PersonalVaultDialog({ onClose }: { onClose: () => void }) {
  const { t } = useI18n()
  return (
    <Dialog title={t('My vault')} onClose={onClose}>
      <FirstClick />
      <section className="vault-part">
        <header><h3>{t('Agents')}</h3></header>
        <GrantsPanel target={{ personal: true }} manage />
      </section>
    </Dialog>
  )
}

export function CollectionDialog({ collection, all = [], onClose, onSaved }: {
  collection?: Collection
  all?: Collection[] // every collection the person sees, for those nested under this one
  onClose: () => void
  onSaved: () => void | Promise<void> // or deleted
}) {
  const { t } = useI18n()
  const me = useMe()
  const manage = !collection || canManage(collection.permission)
  const people = useResource<{ users: Person[] }>(manage && me.role === 'owner' ? '/users' : null)
  const groups = useResource<{ groups: Group[] }>(manage ? '/groups' : null)
  const draft = useDraft({ name: collection?.name ?? '', description: collection?.description ?? '', members: collection?.members ?? [] }, collection?.revision)
  const { value: { name, description, members }, set } = draft
  const [who, setWho] = useState('')
  const [perm, setPerm] = useState<Permission>('view')
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState('')
  const [unknown, setUnknown] = useState('') // why who was typed is nobody to add
  const [confirm, confirmDialog] = useConfirm()
  // Renaming offers to rename the collections nested under it (Ops/Databases under Ops) that the person
  // manages; each keeps its own members.
  const nested = collection ? all.filter(c => c.id !== collection.id && c.name.startsWith(collection.name + '/') && canManage(c.permission)) : []
  const [renameNested, setRenameNested] = useState(true)
  const renaming = !!collection && name.trim() !== '' && name.trim() !== collection.name && nested.length > 0

  const changed = !collection || draft.changed || who.trim() !== ''

  // withTyped is the members with the person or @group typed in the field, not yet added, at perm: a person by
  // their username, also when it is their display name that was typed. null, and why, when it is nobody.
  function withTyped(): Member[] | null {
    const raw = who.trim()
    if (!raw) return members
    const group = raw.startsWith('@')
    let name: string | undefined = group ? raw.slice(1) : raw
    if (group && groups.data && !groups.data.groups.some(g => g.name === name)) {
      setUnknown(t('There is no group called {name}.', { name }))
      return null
    }
    if (!group && people.data) { // whoever has no list of people types usernames, and the server checks them
      name = usernameOf(people.data.users, raw)
      if (!name) {
        setUnknown(name === '' ? t('Several people are called {name}. Enter the username.', { name: raw }) : t('There is no user called {name}.', { name: raw }))
        return null
      }
    }
    const m: Member = { kind: group ? 'group' : 'person', name, permission: perm }
    return [...members.filter(x => !(x.kind === m.kind && x.name === m.name)), m]
  }
  function addMember() {
    const next = withTyped()
    if (!next) return
    set({ members: next })
    setWho('')
  }

  async function save(e: FormEvent) {
    e.preventDefault()
    // one typed and left without Add is meant to be a member too, as a picker that keeps what was typed
    const members = withTyped()
    if (!members) return
    const more = who.trim() !== ''
    set({ members })
    setWho('')
    setBusy(true)
    setProblem('')
    try {
      const saved = await draft.save((own, revision) => collection
        ? api.patch<Collection>(`/vault/collections/${collection.id}`, { ...own, ...(more && { members }), rename_nested: (renaming && renameNested) || undefined, revision })
        : api.post<Collection>('/vault/collections', { name, description, members }))
      toast(collection ? t('{name} saved', { name: saved.name }) : t('{name} added', { name: saved.name }))
      await onSaved()
    } catch (err) {
      setBusy(false) // not after a success: the form stays shut until it is gone
      setProblem(errorText(err))
    }
  }

  const remove = () => collection && confirm({
    title: t('Delete the collection {name}?', { name: collection.name }),
    consequence: t('Agents given the collection lose access. Its items stay in their other collections.'),
    confirmLabel: t('Delete collection'),
    run: async () => {
      await api.del(`/vault/collections/${collection.id}`)
      toast(t('Collection deleted'))
      await onSaved()
    },
  })

  return (
    <Dialog title={collection ? collection.name : t('Add collection')} onClose={onClose}
      footer={manage && (
        <>
          {collection && (
            <button type="button" className="button danger dialog-foot-start" onClick={remove} disabled={busy}>
              <Icon name="trash" size="xs" /><span>{t('Delete collection')}</span>
            </button>
          )}
          <button type="button" className="button" onClick={() => leave(onClose)} disabled={busy}>{t('Cancel')}</button>
          <button type="submit" form="collection-form" className="button primary" disabled={busy || !changed || name.trim() === ''}>
            {collection ? t('Save') : t('Add collection')}
          </button>
        </>
      )}>
      <FirstClick />
      <form id="collection-form" className="ws-form" onSubmit={save}>
        {manage && (
          <>
            <Field label={t('Name')} htmlFor="coll-name" help={t('Such as Ops/Databases, to nest it under Ops')}>
              <input id="coll-name" value={name} autoFocus={!collection} onChange={e => set({ name: e.target.value })} />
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
              <input id="coll-description" value={description} onChange={e => set({ description: e.target.value })} />
            </Field>
          </>
        )}
        {!manage && collection?.description && <p>{collection.description}</p>}
        <section className="vault-part">
          <header><h3>{t('Members')}</h3></header>
          <ul className="vault-fields vault-members">
            {members.map(m => (
              <li key={m.kind + m.name}>
                <MemberName member={m} />
                {manage
                  ? (
                    <select value={m.permission} aria-label={t('Permission of {name}', { name: m.name })}
                      onChange={e => set({ members: members.map(x => (x === m ? { ...x, permission: e.target.value as Permission } : x)) })}>
                      {permissions.map(p => <option key={p} value={p}>{t(permissionLabels[p])}</option>)}
                    </select>
                  )
                  : <span className="muted-text">{t(permissionLabels[m.permission])}</span>}
                {manage && (
                  <button type="button" className="icon-button" aria-label={t('Remove {name}', { name: m.name })} onClick={() => set({ members: members.filter(x => x !== m) })}>
                    <Icon name="x" size="xs" />
                  </button>
                )}
              </li>
            ))}
            {members.length === 0 && <li className="muted-text">{t('No members')}</li>}
          </ul>
          {manage && (
            <>
              <div className="vault-member-add">
                <input list="vault-member-choices" value={who} placeholder={t('Username or @group')} aria-label={t('Member')}
                  aria-invalid={unknown !== '' || undefined}
                  onChange={e => { setWho(e.target.value); setUnknown('') }} onKeyDown={e => { if (e.key === 'Enter') { e.preventDefault(); addMember() } }} />
                <datalist id="vault-member-choices">
                  {(people.data?.users ?? []).filter(p => !p.disabled).map(p => <option key={p.username} value={p.username}>{p.display_name}</option>)}
                  {(groups.data?.groups ?? []).map(g => <option key={'@' + g.name} value={'@' + g.name}>{t('Group')}</option>)}
                </datalist>
                <select value={perm} aria-label={t('Permission')} onChange={e => setPerm(e.target.value as Permission)}>
                  {permissions.map(p => <option key={p} value={p}>{t(permissionLabels[p])}</option>)}
                </select>
                <button type="button" className="button" onClick={addMember} disabled={who.trim() === ''}>{t('Add')}</button>
              </div>
              {unknown ? <small className="form-field-error" role="alert">{unknown}</small> : <small className="field-help">{t(permissionHelp[perm])}</small>}
            </>
          )}
        </section>
        <FormProblem draft={draft} error={problem} labels={{
          name: t('Name'), description: t('Description'),
          members: [t('Members'), list => list.map(m => (m.kind === 'group' ? '@' : '') + m.name + ' ' + t(permissionLabels[m.permission])).join(t(', '))],
        }} />
      </form>
      {collection && (
        <section className="vault-part">
          <header><h3>{t('Agents')}</h3></header>
          <GrantsPanel target={{ collection_id: collection.id }} manage={manage} />
        </section>
      )}
      {confirmDialog}
    </Dialog>
  )
}
