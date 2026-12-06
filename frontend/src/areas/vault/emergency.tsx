// Emergency access, as in Bitwarden: the people you trust to reach your personal vault when you
// cannot, and the people who trust you. A contact accepts, may later ask for access, and gets it when
// you approve or when the wait you chose runs out without you rejecting it. View lets them read your
// personal items; take over also lets them move all of them into their own vault or a collection.
// REST under /api/v1/vault/emergency-access; owners also see everyone's.
import { useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { api, errorText, useResource } from '../../lib/api'
import { msg, useI18n } from '../../lib/i18n'
import { href, Link, navigate } from '../../lib/router'
import { useMe } from '../../lib/session'
import { DataTable, EmptyState, Field, Menu, Modal, PageHeader, SkeletonRows, toast, useConfirm } from '../../ui'
import type { Column } from '../../ui'
import { ItemDetail, ItemRow } from './items'
import { canEdit, usePassword } from './shared'
import type { Collection, EmergencyAccess, EmergencyLevel, EmergencyLists, Item } from './shared'

const path = '/vault/emergency-access'

export const levelLabels: Record<EmergencyLevel, string> = {
  view: msg('Can view'),
  takeover: msg('Can take over'),
}

const levelHelp: Record<EmergencyLevel, string> = {
  view: msg('Reads your personal items, without changing them.'),
  takeover: msg('Reads your personal items, and can move all of them into their own vault or a collection, which takes them out of yours.'),
}

const waits = [1, 2, 3, 7, 14, 30, 60, 90]

function useEmergency(interval?: number) {
  const me = useMe()
  return useResource<EmergencyLists>(me.features.vault && me.kind === 'person' ? path : null, { interval })
}

function Days({ days }: { days: number }) {
  const { t } = useI18n()
  return <>{days === 1 ? t('1 day') : t('{count} days', { count: days })}</>
}

// Status is a relationship's state as a pill with words, from one side's point of view.
function Status({ r, side }: { r: EmergencyAccess; side: 'grantor' | 'grantee' | 'owner' }) {
  const { t, format } = useI18n()
  const pill = (tone: string, label: string) => (
    <span className="signal" data-tone={tone}><span className="signal-dot" aria-hidden="true" />{label}</span>
  )
  if (!r.valid) {
    return (
      <span className="vault-emergency-status">
        {pill('danger', t('No longer valid'))}
        <small className="muted-text">{t('An account it names was removed or made again; it gives nothing.')}</small>
      </span>
    )
  }
  let main
  let note = ''
  switch (r.status) {
    case 'invited':
      main = pill('', t('Invited'))
      note = side === 'grantee' ? t('Waiting for you to accept') : t('Waiting for {name} to accept', { name: r.grantee })
      break
    case 'accepted':
      main = pill('info', t('Ready'))
      note = side === 'grantee' ? t('You can ask for access when it is needed') : t('{name} can ask for access', { name: r.grantee })
      break
    case 'requested':
      main = pill('warning', t('Access requested'))
      note = side === 'grantor'
        ? t('Granted {when} unless you reject it', { when: format.dateTime(r.grants_at) })
        : t('Granted {when} unless {name} rejects it', { when: format.dateTime(r.grants_at), name: r.grantor })
      break
    default:
      main = pill('success', t('Access granted'))
      note = r.automatic ? t('Granted {when}, when the wait ran out', { when: format.dateTime(r.approved_at) })
        : t('Granted {when} by {who}', { when: format.dateTime(r.approved_at), who: r.approved_by ?? '' })
  }
  return (
    <span className="vault-emergency-status">
      {main}
      <small className="muted-text">{note}</small>
      {r.taken_over_at && (
        <small className="muted-text">{r.taken_over_items === 1 ? t('1 item taken over {when}', { when: format.dateTime(r.taken_over_at) }) : t('{count} items taken over {when}', { count: r.taken_over_items ?? 0, when: format.dateTime(r.taken_over_at) })}</small>
      )}
    </span>
  )
}

// EmergencyCount is the navigation's count of what waits for the person: requests to answer and
// invitations to accept.
export function EmergencyCount() {
  const lists = useEmergency(60_000)
  const n = pending(lists.data).length
  return n ? <span className="nav-count" data-tone="danger">{n}</span> : null
}

function pending(lists?: EmergencyLists): EmergencyAccess[] {
  if (!lists) return []
  return [...lists.trusted.filter(r => r.valid && r.status === 'requested'), ...lists.designated.filter(r => r.valid && r.status === 'invited')]
}

// EmergencyBanner tells the person, above their vault, that a contact asked for access to it (with
// approve and reject at hand) or that someone named them as a contact.
export function EmergencyBanner() {
  const { t, format } = useI18n()
  const me = useMe()
  const lists = useEmergency(60_000)
  const [unlock, passwordDialog] = usePassword()
  const [busy, setBusy] = useState('')
  const waiting = pending(lists.data)
  if (!waiting.length) return null

  async function act(r: EmergencyAccess, action: 'approve' | 'reject') {
    setBusy(r.id)
    try {
      await unlock(() => api.post(`${path}/${encodeURIComponent(r.id)}/${action}`))
      toast(action === 'approve' ? t('Access granted to {name}', { name: r.grantee }) : t('Request from {name} rejected', { name: r.grantee }))
      await lists.reload()
    } catch (err) {
      toast(errorText(err), 'danger')
    } finally {
      setBusy('')
    }
  }

  return (
    <div className="vault-emergency-banners">
      {waiting.map(r => r.grantor === me.username
        ? (
          <div key={r.id} className="notice vault-emergency-banner" role="status" data-tone="warning">
            <span className="vault-emergency-banner-text">
              <Icon name="life-buoy" size="sm" />
              <span>
                <strong>{t('{name} asked for emergency access to your vault.', { name: r.grantee })}</strong>{' '}
                {t('It is granted {when} unless you reject it.', { when: format.dateTime(r.grants_at) })}
              </span>
            </span>
            <span className="vault-emergency-banner-actions">
              <button type="button" className="button" disabled={busy === r.id} onClick={() => void act(r, 'reject')}>{t('Reject')}</button>
              <button type="button" className="button primary" disabled={busy === r.id} onClick={() => void act(r, 'approve')}>{t('Approve')}</button>
            </span>
          </div>
        )
        : (
          <div key={r.id} className="notice vault-emergency-banner" role="status">
            <span className="vault-emergency-banner-text">
              <Icon name="life-buoy" size="sm" />
              <span>{t('{name} named you as an emergency contact for their vault.', { name: r.grantor })}</span>
            </span>
            <span className="vault-emergency-banner-actions">
              <Link href={href(path)} className="button">{t('Review')}</Link>
            </span>
          </div>
        ))}
      {passwordDialog}
    </div>
  )
}

// ---- the page

export function EmergencyAccessPage() {
  const { t } = useI18n()
  const me = useMe()
  const lists = useEmergency(60_000)
  const collections = useResource<{ collections: Collection[] }>('/vault/collections')
  const people = useResource<{ users: { username: string; display_name: string; disabled?: boolean }[] }>(me.role === 'owner' ? '/users' : null)
  const [unlock, passwordDialog] = usePassword()
  const [confirm, confirmDialog] = useConfirm()
  const [editing, setEditing] = useState<EmergencyAccess | 'new' | null>(null)
  const [takeover, setTakeover] = useState<EmergencyAccess | null>(null)
  const [busy, setBusy] = useState('')

  async function act(r: EmergencyAccess, action: string, done: string) {
    setBusy(r.id)
    try {
      await unlock(() => api.post(`${path}/${encodeURIComponent(r.id)}/${action}`))
      toast(done)
      await lists.reload()
    } catch (err) {
      toast(errorText(err), 'danger')
    } finally {
      setBusy('')
    }
  }

  const remove = (r: EmergencyAccess, mine: boolean) => confirm({
    title: mine ? t('Remove {name} as your emergency contact?', { name: r.grantee }) : t('Stop being the emergency contact of {name}?', { name: r.grantor }),
    consequence: mine ? t('{name} loses any access to your vault at once, and can no longer ask for it.', { name: r.grantee })
      : t('You lose any access to the vault of {name} at once, and can no longer ask for it.', { name: r.grantor }),
    confirmLabel: t('Remove'),
    run: async () => {
      await api.del(`${path}/${encodeURIComponent(r.id)}`)
      toast(t('Removed'))
      await lists.reload()
    },
  })

  const common: Column<EmergencyAccess>[] = [
    { key: 'level', header: t('Access'), render: r => t(levelLabels[r.level]), value: r => r.level, width: '130px' },
    { key: 'wait_days', header: t('Wait time'), render: r => <Days days={r.wait_days} />, value: r => r.wait_days, width: '110px' },
  ]
  const trustedColumns: Column<EmergencyAccess>[] = [
    { key: 'grantee', header: t('Contact'), primary: true, render: r => <strong>{r.grantee}</strong> },
    ...common,
    { key: 'status', header: t('State'), render: r => <Status r={r} side="grantor" />, value: r => r.status },
    {
      key: 'actions', header: '', sortable: false, searchable: false, align: 'end', render: r => (
        <span className="vault-emergency-actions">
          {r.valid && r.status === 'requested' && (
            <>
              <button type="button" className="button btn-sm" disabled={busy === r.id} onClick={() => void act(r, 'reject', t('Request from {name} rejected', { name: r.grantee }))}>{t('Reject')}</button>
              <button type="button" className="button primary btn-sm" disabled={busy === r.id} onClick={() => void act(r, 'approve', t('Access granted to {name}', { name: r.grantee }))}>{t('Approve')}</button>
            </>
          )}
          {r.status === 'approved' && (
            <button type="button" className="button btn-sm" disabled={busy === r.id} onClick={() => void act(r, 'reject', t('Access revoked'))}>{t('Revoke access')}</button>
          )}
          <Menu label={t('Actions for {name}', { name: r.grantee })} items={[
            ...(r.valid && (r.status === 'invited' || r.status === 'accepted') ? [{ label: t('Edit'), icon: 'edit', onSelect: () => setEditing(r) }] : []),
            { label: t('Remove'), icon: 'trash', danger: true, onSelect: () => remove(r, true) },
          ]} />
        </span>
      ),
    },
  ]
  const designatedColumns: Column<EmergencyAccess>[] = [
    { key: 'grantor', header: t('Vault of'), primary: true, render: r => <strong>{r.grantor}</strong> },
    ...common,
    { key: 'status', header: t('State'), render: r => <Status r={r} side="grantee" />, value: r => r.status },
    {
      key: 'actions', header: '', sortable: false, searchable: false, align: 'end', render: r => (
        <span className="vault-emergency-actions">
          {r.valid && r.status === 'invited' && (
            <button type="button" className="button primary btn-sm" disabled={busy === r.id} onClick={() => void act(r, 'accept', t('You are now an emergency contact of {name}', { name: r.grantor }))}>{t('Accept')}</button>
          )}
          {r.valid && r.status === 'accepted' && (
            <button type="button" className="button btn-sm" disabled={busy === r.id} onClick={() => void act(r, 'request', t('Access requested'))}>{t('Ask for access')}</button>
          )}
          {r.valid && r.status === 'approved' && (
            <>
              <Link href={href(`${path}/${encodeURIComponent(r.id)}`)} className="button btn-sm">{t('Open vault')}</Link>
              {r.level === 'takeover' && <button type="button" className="button danger btn-sm" onClick={() => setTakeover(r)}>{t('Take over')}</button>}
            </>
          )}
          <Menu label={t('Actions for {name}', { name: r.grantor })} items={[
            { label: r.status === 'invited' ? t('Decline') : t('Remove'), icon: 'trash', danger: true, onSelect: () => remove(r, false) },
          ]} />
        </span>
      ),
    },
  ]
  const allColumns: Column<EmergencyAccess>[] = [
    { key: 'grantor', header: t('Vault of'), primary: true },
    { key: 'grantee', header: t('Contact') },
    ...common,
    { key: 'status', header: t('State'), render: r => <Status r={r} side="owner" />, value: r => r.status },
  ]

  const data = lists.data
  return (
    <div className="page-stack">
      <PageHeader title={t('Emergency access')}
        subtitle={t('People you trust to reach your personal vault when you cannot, after a wait you choose. Shared collections are never reached this way.')}
        actions={(
          <button type="button" className="button primary" onClick={() => setEditing('new')}>
            <Icon name="user-plus" size="xs" />
            <span>{t('Add emergency contact')}</span>
          </button>
        )} />
      {lists.error && <p className="operation-error">{errorText(lists.error)}</p>}
      {lists.loading && <SkeletonRows rows={4} />}
      {data && (
        <>
          <section className="vault-emergency-section">
            <h2>{t('Trusted emergency contacts')}</h2>
            <p className="muted-text">{t('You are told when one asks for access, here and in the alert chat, and can approve or reject it. If you do neither, access is granted when the wait runs out.')}</p>
            <DataTable label={t('Trusted emergency contacts')} rows={data.trusted} columns={trustedColumns} rowKey={r => r.id} search={false} pageSize={0}
              empty={<EmptyState icon="life-buoy" title={t('No emergency contacts yet')}>{t('Name someone of the team who should reach your personal vault if you cannot.')}</EmptyState>} />
          </section>
          <section className="vault-emergency-section">
            <h2>{t('Designated as emergency contact')}</h2>
            <p className="muted-text">{t('People who trust you with their vault. Asking for access tells them; every look and every takeover is recorded.')}</p>
            <DataTable label={t('Designated as emergency contact')} rows={data.designated} columns={designatedColumns} rowKey={r => r.id} search={false} pageSize={0}
              empty={<EmptyState icon="users" title={t('Nobody has named you yet')}>{t('When someone names you as their emergency contact, it shows here to accept.')}</EmptyState>} />
          </section>
          {data.all && (
            <section className="vault-emergency-section">
              <h2>{t('Everyone in the team')}</h2>
              <p className="muted-text">{t('For owners: every emergency access in the team. Seeing them gives you no access.')}</p>
              <DataTable label={t('Everyone in the team')} rows={data.all} columns={allColumns} rowKey={r => r.id} pageSize={0}
                searchPlaceholder={t('Search people')}
                empty={<EmptyState icon="life-buoy" title={t('No emergency access in the team')} />} />
            </section>
          )}
        </>
      )}
      {editing && (
        <ContactDialog current={editing === 'new' ? undefined : editing} people={(people.data?.users ?? []).filter(p => !p.disabled && p.username !== me.username)}
          unlock={unlock} onClose={() => setEditing(null)} onSaved={async () => { setEditing(null); await lists.reload() }} />
      )}
      {takeover && (
        <TakeoverDialog r={takeover} collections={(collections.data?.collections ?? []).filter(c => canEdit(c.permission))}
          onClose={() => setTakeover(null)} onDone={async () => { setTakeover(null); await lists.reload() }} />
      )}
      {passwordDialog}
      {confirmDialog}
    </div>
  )
}

function ContactDialog({ current, people, unlock, onClose, onSaved }: {
  current?: EmergencyAccess
  people: { username: string; display_name: string }[]
  unlock: <T>(call: (password?: string) => Promise<T>, reprompt?: boolean) => Promise<T | null>
  onClose: () => void
  onSaved: () => Promise<void>
}) {
  const { t } = useI18n()
  const [grantee, setGrantee] = useState(current?.grantee ?? '')
  const [level, setLevel] = useState<EmergencyLevel>(current?.level ?? 'view')
  const [wait, setWait] = useState(current?.wait_days ?? 7)
  const [problem, setProblem] = useState('')
  const [busy, setBusy] = useState(false)

  async function submit(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setProblem('')
    try {
      const out = await unlock(() => current
        ? api.patch(`${path}/${encodeURIComponent(current.id)}`, { level, wait_days: wait, revision: current.revision })
        : api.post(path, { grantee: grantee.trim(), level, wait_days: wait }))
      if (out === null) return
      toast(current ? t('{name} saved', { name: current.grantee }) : t('{name} is invited as your emergency contact', { name: grantee.trim() }))
      await onSaved()
    } catch (err) {
      setProblem(errorText(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Modal open title={current ? t('Change {name}', { name: current.grantee }) : t('Add emergency contact')} onClose={onClose}
      footer={(
        <>
          <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
          <button type="submit" form="vault-emergency-form" className="button primary" disabled={busy || (!current && grantee.trim() === '')}>
            {current ? t('Save') : t('Invite')}
          </button>
        </>
      )}>
      <form id="vault-emergency-form" className="ws-form" onSubmit={submit}>
        {!current && (
          <Field label={t('Person')} htmlFor="vault-emergency-person" help={t('Their user name in Beacon. They accept the invitation in their own console.')}>
            <input id="vault-emergency-person" list="vault-emergency-people" value={grantee} autoFocus autoComplete="off" spellCheck={false}
              onChange={e => setGrantee(e.target.value)} />
            <datalist id="vault-emergency-people">
              {people.map(p => <option key={p.username} value={p.username}>{p.display_name}</option>)}
            </datalist>
          </Field>
        )}
        <fieldset className="vault-section">
          <legend>{t('Access')}</legend>
          {(['view', 'takeover'] as EmergencyLevel[]).map(l => (
            <label key={l} className="vault-emergency-level">
              <input type="radio" name="vault-emergency-level" checked={level === l} onChange={() => setLevel(l)} />
              <span>
                <strong>{t(levelLabels[l])}</strong>
                <small className="muted-text">{t(levelHelp[l])}</small>
              </span>
            </label>
          ))}
        </fieldset>
        <Field label={t('Wait time')} htmlFor="vault-emergency-wait" help={t('How long a request waits for your answer before access is granted by itself.')}>
          <select id="vault-emergency-wait" value={wait} onChange={e => setWait(Number(e.target.value))}>
            {waits.map(d => <option key={d} value={d}>{d === 1 ? t('1 day') : t('{count} days', { count: d })}</option>)}
          </select>
        </Field>
        {problem && <p className="operation-error" role="alert">{problem}</p>}
      </form>
    </Modal>
  )
}

function TakeoverDialog({ r, collections, onClose, onDone }: {
  r: EmergencyAccess
  collections: Collection[]
  onClose: () => void
  onDone: () => Promise<void>
}) {
  const { t } = useI18n()
  const [destination, setDestination] = useState('')
  const [password, setPassword] = useState('')
  const [problem, setProblem] = useState('')
  const [busy, setBusy] = useState(false)
  const where = destination ? collections.find(c => c.id === destination)?.name ?? '' : t('My vault')

  async function submit(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setProblem('')
    try {
      const out = await api.post<{ items: number }>(`${path}/${encodeURIComponent(r.id)}/takeover`, { collection_id: destination || undefined, password })
      toast(out.items === 1 ? t('1 item moved to {where}', { where }) : t('{count} items moved to {where}', { count: out.items, where }))
      await onDone()
    } catch (err) {
      setProblem(errorText(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Modal open title={t('Take over the vault of {name}', { name: r.grantor })} onClose={onClose}
      footer={(
        <>
          <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
          <button type="submit" form="vault-takeover-form" className="button danger" disabled={busy || password === ''}>{t('Take over')}</button>
        </>
      )}>
      <form id="vault-takeover-form" className="ws-form" onSubmit={submit}>
        <p className="callout callout-warning">
          {t('Every personal item of {name}, those in the trash too, moves to {where}, with its files and history. {name} no longer has them, and their agents lose their grants on them. Beacon cannot undo this.', { name: r.grantor, where })}
        </p>
        <Field label={t('Move the items to')} htmlFor="vault-takeover-to">
          <select id="vault-takeover-to" value={destination} onChange={e => setDestination(e.target.value)}>
            <option value="">{t('My vault')}</option>
            {collections.map(c => <option key={c.id} value={c.id}>{c.name}</option>)}
          </select>
        </Field>
        <Field label={t('Your password')} htmlFor="vault-takeover-password" error={problem || undefined}>
          <input id="vault-takeover-password" type="password" autoComplete="current-password" value={password} onChange={e => setPassword(e.target.value)} />
        </Field>
      </form>
    </Modal>
  )
}

// ---- a vault opened through emergency access

export function EmergencyVaultPage({ id, selected }: { id: string; selected?: string }) {
  const { t } = useI18n()
  const lists = useEmergency()
  const r = lists.data?.designated.find(x => x.id === id)
  const open = r?.valid && r.status === 'approved'
  const items = useResource<{ items: Item[] }>(open ? `${path}/${encodeURIComponent(id)}/items` : null)
  const collections = useResource<{ collections: Collection[] }>(r?.level === 'takeover' ? '/vault/collections' : null)
  const [search, setSearch] = useState('')
  const [takeover, setTakeover] = useState(false)
  const base = `${path}/${encodeURIComponent(id)}`

  if (lists.loading) return <SkeletonRows rows={6} />
  if (!r || !open) {
    return (
      <div className="page-stack">
        <PageHeader title={t('Emergency access')} />
        <EmptyState icon="lock" title={t('This vault is not open to you')}
          action={<Link href={href(path)} className="button">{t('Back to emergency access')}</Link>}>
          {r ? t('Access to it has not been granted, or it was revoked.') : t('You are not an emergency contact for it, or it was removed.')}
        </EmptyState>
      </div>
    )
  }
  const q = search.trim().toLowerCase()
  const list = (items.data?.items ?? []).filter(i => !q || i.name.toLowerCase().includes(q) || (i.summary.username ?? '').toLowerCase().includes(q))
  return (
    <div className="vault-page" data-open={selected ? 'true' : undefined}>
      <PageHeader title={t('The vault of {name}', { name: r.grantor })}
        subtitle={t('Read only, through emergency access. Every item you reveal and every file you download is recorded.')}
        actions={(
          <span className="vault-new">
            <Link href={href(path)} className="button">{t('Emergency access')}</Link>
            {r.level === 'takeover' && <button type="button" className="button danger" onClick={() => setTakeover(true)}>{t('Take over')}</button>}
          </span>
        )} />
      <div className="vault-layout vault-layout-two">
        <section className="vault-list" aria-label={t('Items')}>
          <div className="vault-list-head">
            <label className="search-input-wrap">
              <Icon name="search" size="xs" />
              <input type="search" value={search} placeholder={t('Search the vault')} aria-label={t('Search the vault')} onChange={e => setSearch(e.target.value)} />
            </label>
            <small className="muted-text">{t('Items')} · {list.length}</small>
          </div>
          {items.loading && <SkeletonRows rows={6} />}
          {items.error && <p className="operation-error">{errorText(items.error)}</p>}
          {!items.loading && list.length === 0 && !items.error && <EmptyState icon="lock" title={t('No items here')} />}
          <ul className="vault-rows">
            {list.map(item => (
              <ItemRow key={item.id} item={item} active={item.id === selected} onOpen={() => navigate(href(`${base}/items/${encodeURIComponent(item.id)}`))} />
            ))}
          </ul>
        </section>
        <section className="vault-detail">
          {selected
            ? <ItemDetail key={selected} id={selected} folders={[]} collections={[]} borrowed onBack={() => navigate(href(base))} onEdit={() => undefined} onChanged={() => undefined} />
            : <EmptyState icon="lock" title={t('No item open')}>{t('Choose an item to see it.')}</EmptyState>}
        </section>
      </div>
      {takeover && (
        <TakeoverDialog r={r} collections={(collections.data?.collections ?? []).filter(c => canEdit(c.permission))}
          onClose={() => setTakeover(false)} onDone={async () => { setTakeover(false); navigate(href('/vault')) }} />
      )}
    </div>
  )
}
