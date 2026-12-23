// Emergency access, as in Bitwarden: the people you trust to reach your personal vault when you
// cannot, and the people who trust you. A contact accepts, may later ask for access, and gets it when
// you approve or when the wait you chose runs out without you rejecting it. View lets them read your
// personal items; take over also lets them move all of them into their own vault or a collection. A row of one's
// own contacts opens the contact (contacts/{id}), whose access and wait are changed there; a vault open to the
// person has a page of its own. REST under /api/v1/vault/emergency-access; owners also see everyone's.
import { useState } from 'react'
import type { FormEvent, ReactNode } from 'react'
import { Icon } from '../../icons'
import { api, errorText, useResource } from '../../lib/api'
import { msg, useI18n } from '../../lib/i18n'
import { leave, shut } from '../../lib/panels'
import { usernameOf } from '../../lib/people'
import { href, Link, navigate } from '../../lib/router'
import { useMe } from '../../lib/session'
import { DataTable, Dialog, EmptyState, Field, FormProblem, Mark, Menu, ObjectPage, PageHeader, Who, toast, useConfirm, useDraft } from '../../ui'
import type { Column } from '../../ui'
import { ItemDialog } from './item'
import { useItemColumns } from './items'
import { FirstClick, canEdit, usePassword } from './shared'
import type { Collection, EmergencyAccess, EmergencyLevel, EmergencyLists, Item } from './shared'

const path = '/vault/emergency-access'

const levelLabels: Record<EmergencyLevel, string> = {
  view: msg('Can view'),
  takeover: msg('Can take over'),
}

const levelHelp: Record<EmergencyLevel, string> = {
  view: msg('Reads your personal items, without changing them.'),
  takeover: msg('Can also move all your personal items out of your vault.'),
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

// Side is who looks at a relationship: whose vault it is, their contact, or an owner of the team.
type Side = 'grantor' | 'grantee' | 'owner'

// Status is a relationship's state as a pill with words, from one side's point of view.
function Status({ r, side }: { r: EmergencyAccess; side: Side }) {
  const { t, format } = useI18n()
  const pill = (tone: string, label: string) => (
    <span className={'pill-status ' + tone}>{label}</span>
  )
  if (!r.valid) {
    return (
      <span className="vault-emergency-status">
        {pill('danger', t('No longer valid'))}
        <small className="muted-text">{t('An account in it was removed or made again.')}</small>
      </span>
    )
  }
  let main
  let note = ''
  switch (r.status) {
    case 'invited':
      main = pill('neutral', t('Invited'))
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
              <button type="button" className="button" disabled={busy === r.id} onClick={() => void act(r, 'approve')}>{t('Approve')}</button>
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

export function EmergencyAccessPage({ contact, vault, item }: { contact?: string; vault?: string; item?: string }) {
  const { t } = useI18n()
  const me = useMe()
  const lists = useEmergency(60_000)
  const collections = useResource<{ collections: Collection[] }>('/vault/collections')
  const people = useResource<{ users: { username: string; display_name: string; disabled?: boolean }[] }>(me.role === 'owner' ? '/users' : null)
  const [unlock, passwordDialog] = usePassword()
  const [confirm, confirmDialog] = useConfirm()
  const [adding, setAdding] = useState(false) // not toggles: a double click leaves them open
  const [takeover, setTakeover] = useState('') // whose vault, by the relationship's id
  const [busy, setBusy] = useState('')
  const closeContact = () => navigate(href(path))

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
      if (contact === r.id) closeContact()
      await lists.reload()
    },
  })

  // answers are what the person may do about a relationship now, in its row and in its dialog. In the row they show
  // without the pointer, unlike the small buttons of other lists.
  const answers = (r: EmergencyAccess, side: Side): ReactNode => side === 'grantor'
    ? (
      <>
        {r.valid && r.status === 'requested' && (
          <>
            <button type="button" className="button" disabled={busy === r.id} onClick={() => void act(r, 'reject', t('Request from {name} rejected', { name: r.grantee }))}>{t('Reject')}</button>
            <button type="button" className="button" disabled={busy === r.id} onClick={() => void act(r, 'approve', t('Access granted to {name}', { name: r.grantee }))}>{t('Approve')}</button>
          </>
        )}
        {r.status === 'approved' && (
          <button type="button" className="button" disabled={busy === r.id} onClick={() => void act(r, 'reject', t('Access revoked'))}>{t('Revoke access')}</button>
        )}
      </>
    )
    : side === 'grantee' && r.valid && (
      <>
        {r.status === 'invited' && (
          <button type="button" className="button" disabled={busy === r.id} onClick={() => void act(r, 'accept', t('You are now an emergency contact of {name}', { name: r.grantor }))}>{t('Accept')}</button>
        )}
        {r.status === 'accepted' && (
          <button type="button" className="button" disabled={busy === r.id} onClick={() => void act(r, 'request', t('Access requested'))}>{t('Ask for access')}</button>
        )}
        {r.status === 'approved' && (
          <>
            <Link href={href(`${path}/${encodeURIComponent(r.id)}`)} className="button">{t('Open vault')}</Link>
            {r.level === 'takeover' && <button type="button" className="button danger" onClick={() => setTakeover(r.id)}>{t('Take over')}</button>}
          </>
        )}
      </>
    )
  const menu = (r: EmergencyAccess, side: Side) => side !== 'owner' && (
    <Menu label={t('Actions for {name}', { name: side === 'grantor' ? r.grantee : r.grantor })} items={[
      { label: side === 'grantee' && r.status === 'invited' ? t('Decline') : t('Remove'), icon: 'trash', danger: true, onSelect: () => remove(r, side === 'grantor') },
    ]} />
  )

  const common: Column<EmergencyAccess>[] = [
    { key: 'level', header: t('Access'), render: r => t(levelLabels[r.level]), value: r => r.level, width: '130px' },
    { key: 'wait_days', header: t('Wait time'), render: r => <Days days={r.wait_days} />, value: r => r.wait_days, width: '110px' },
  ]
  const trustedColumns: Column<EmergencyAccess>[] = [
    { key: 'grantee', header: t('Contact'), primary: true, render: r => <Who name={r.grantee} /> },
    ...common,
    { key: 'status', header: t('State'), render: r => <Status r={r} side="grantor" />, value: r => r.status },
    { key: 'actions', header: '', sortable: false, searchable: false, align: 'end', render: r => <span className="vault-emergency-actions">{answers(r, 'grantor')}{menu(r, 'grantor')}</span> },
  ]
  const designatedColumns: Column<EmergencyAccess>[] = [
    { key: 'grantor', header: t('Vault of'), primary: true, render: r => <Who name={r.grantor} /> },
    ...common,
    { key: 'status', header: t('State'), render: r => <Status r={r} side="grantee" />, value: r => r.status },
    { key: 'actions', header: '', sortable: false, searchable: false, align: 'end', render: r => <span className="vault-emergency-actions">{answers(r, 'grantee')}{menu(r, 'grantee')}</span> },
  ]
  const allColumns: Column<EmergencyAccess>[] = [
    { key: 'grantor', header: t('Vault of'), primary: true, render: r => <Who name={r.grantor} /> },
    { key: 'grantee', header: t('Contact'), render: r => <Who name={r.grantee} /> },
    ...common,
    { key: 'status', header: t('State'), render: r => <Status r={r} side="owner" />, value: r => r.status },
  ]

  const data = lists.data
  // the team's, without the person's own, which stand in the two lists above
  const others = (data?.all ?? []).filter(r => r.grantor !== me.username && r.grantee !== me.username)
  const shown = data?.trusted.find(r => r.id === contact)
  const taken = data?.designated.find(r => r.id === takeover)
  return (
    <div className="page-stack vault-lists">
      <PageHeader title={t('Emergency access')}
        actions={(
          <button type="button" className="button primary" onClick={() => setAdding(true)}>
            <Icon name="user-plus" size="xs" />
            <span>{t('Add emergency contact')}</span>
          </button>
        )} />
      {lists.error && <p className="operation-error">{errorText(lists.error)}</p>}
      <h2>{t('Trusted emergency contacts')}</h2>
      <DataTable label={t('Trusted emergency contacts')} rows={data?.trusted} loading={lists.loading} columns={trustedColumns} rowKey={r => r.id} search={false} pageSize={0}
        onRowClick={r => navigate(href(`${path}/contacts/${encodeURIComponent(r.id)}`))} activeKey={contact}
        empty={<EmptyState icon="life-buoy" title={t('No emergency contacts')} />} />
      <h2>{t('Designated as emergency contact')}</h2>
      <DataTable label={t('Designated as emergency contact')} rows={data?.designated} loading={lists.loading} columns={designatedColumns} rowKey={r => r.id} search={false} pageSize={0}
        empty={<EmptyState icon="users" title={t('Nobody has named you')} />} />
      {others.length > 0 && (
        <>
          <h2>{t('Everyone in the team')}</h2>
          <DataTable label={t('Everyone in the team')} rows={others} columns={allColumns} rowKey={r => r.id} search={false} />
        </>
      )}
      {shown && (
        <ContactDialog key={shown.id} current={shown} unlock={unlock} menu={menu(shown, 'grantor')} answers={answers(shown, 'grantor')}
          onClose={closeContact} onSaved={async () => { closeContact(); await lists.reload() }} />
      )}
      {contact && data && !shown && (
        <Dialog title={t('Emergency access')} onClose={closeContact}><EmptyState icon="life-buoy" title={t('This contact is not here')} /></Dialog>
      )}
      {adding && (
        <ContactDialog people={(people.data?.users ?? []).filter(p => !p.disabled && p.username !== me.username)}
          unlock={unlock} onClose={() => setAdding(false)} onSaved={async () => { setAdding(false); await lists.reload() }} />
      )}
      {taken && (
        <TakeoverForm r={taken} collections={(collections.data?.collections ?? []).filter(c => canEdit(c.permission))}
          onClose={() => setTakeover('')} onDone={async () => { setTakeover(''); await lists.reload(); if (vault) navigate(href('/vault')) }} />
      )}
      {vault && data && (
        <OpenVault r={data.designated.find(r => r.id === vault)} id={vault} selected={item} onTakeover={() => setTakeover(vault)} />
      )}
      {passwordDialog}
      {confirmDialog}
    </div>
  )
}

// ContactDialog adds a contact (no current), or shows one: how it stands, what may be done about it and, for who
// has asked for nothing yet, the access and the wait, to change.
function ContactDialog({ current, people = [], unlock, menu, answers, onClose, onSaved }: {
  current?: EmergencyAccess
  people?: { username: string; display_name: string }[]
  unlock: <T>(call: (password?: string) => Promise<T>, reprompt?: boolean) => Promise<T | null>
  menu?: ReactNode
  answers?: ReactNode
  onClose: () => void
  onSaved: () => Promise<void>
}) {
  const { t } = useI18n()
  const [grantee, setGrantee] = useState(current?.grantee ?? '')
  const draft = useDraft({ level: current?.level ?? 'view', wait_days: current?.wait_days ?? 7 }, current?.revision)
  const { value: { level, wait_days: wait }, set } = draft
  const [problem, setProblem] = useState('')
  const [busy, setBusy] = useState(false)
  const editable = !current || (current.valid && (current.status === 'invited' || current.status === 'accepted'))
  const days = (n: number) => (n === 1 ? t('1 day') : t('{count} days', { count: n }))
  const changed = !current || draft.changed

  async function submit(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setProblem('')
    const contact = usernameOf(people, grantee) || grantee.trim() // also when it is their display name that was typed
    try {
      const out = await unlock(() => draft.save((own, revision) => current
        ? api.patch(`${path}/${encodeURIComponent(current.id)}`, { ...own, revision })
        : api.post(path, { grantee: contact, level, wait_days: wait })))
      if (out === null) return setBusy(false)
      toast(current ? t('{name} saved', { name: current.grantee }) : t('{name} is invited as your emergency contact', { name: contact }))
      await onSaved()
    } catch (err) {
      setBusy(false) // not after a success: the form stays shut until it is gone
      setProblem(errorText(err))
    }
  }

  return (
    <Dialog title={current ? current.grantee : t('Add emergency contact')} actions={menu} onClose={onClose}
      footer={editable && (
        <>
          <button type="button" className="button" onClick={() => leave(onClose)} disabled={busy}>{t('Cancel')}</button>
          <button type="submit" form="vault-emergency-form" className="button primary" disabled={busy || !changed || (!current && grantee.trim() === '')}>
            {current ? t('Save') : t('Invite')}
          </button>
        </>
      )}>
      <FirstClick />
      {current && (
        <dl className="facts">
          {!editable && <div><dt>{t('Access')}</dt><dd>{t(levelLabels[current.level])}</dd></div>}
          {!editable && <div><dt>{t('Wait time')}</dt><dd><Days days={current.wait_days} /></dd></div>}
          <div><dt>{t('State')}</dt><dd><Status r={current} side="grantor" /></dd></div>
        </dl>
      )}
      {answers && <div className="vault-emergency-answers">{answers}</div>}
      {editable && (
        <form id="vault-emergency-form" className="ws-form" onSubmit={submit}>
          {!current && (
            <Field label={t('Member')} htmlFor="vault-emergency-person">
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
              <label key={l} className="choice">
                <input type="radio" name="vault-emergency-level" checked={level === l} onChange={() => set({ level: l })} />
                <span className="choice-text"><span>{t(levelLabels[l])}</span><small className="field-help">{t(levelHelp[l])}</small></span>
              </label>
            ))}
          </fieldset>
          <Field label={t('Wait time')} htmlFor="vault-emergency-wait" help={t('Access is granted if you do not answer a request within this time.')}>
            <select id="vault-emergency-wait" value={wait} onChange={e => set({ wait_days: Number(e.target.value) })}>
              {waits.map(d => <option key={d} value={d}>{days(d)}</option>)}
            </select>
          </Field>
          <FormProblem draft={draft} labels={{ level: [t('Access'), l => t(levelLabels[l])], wait_days: [t('Wait time'), days] }} error={problem} />
        </form>
      )}
    </Dialog>
  )
}

function TakeoverForm({ r, collections, onClose, onDone }: {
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
      setBusy(false) // not after a success: the form stays shut until it is gone
      setProblem(errorText(err))
    }
  }

  return (
    <Dialog title={t('Take over the vault of {name}', { name: r.grantor })} onClose={onClose}
      footer={(
        <>
          <button type="button" className="button" onClick={() => leave(onClose)} disabled={busy}>{t('Cancel')}</button>
          <button type="submit" form="vault-takeover-form" className="button danger" disabled={busy || password === ''}>{t('Take over')}</button>
        </>
      )}>
      <form id="vault-takeover-form" className="ws-form" onSubmit={submit}>
        <p className="callout callout-warning">
          {t('Every personal item of {name} moves to {where} for good, and their agents lose their grants.', { name: r.grantor, where })}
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
    </Dialog>
  )
}

// ---- a vault opened through emergency access

function OpenVault({ r, id, selected, onTakeover }: { r?: EmergencyAccess; id: string; selected?: string; onTakeover: () => void }) {
  const { t } = useI18n()
  const open = !!r?.valid && r.status === 'approved'
  const base = `${path}/${encodeURIComponent(id)}`
  const items = useResource<{ items: Item[] }>(open ? base + '/items' : null)
  const [columns, passwordDialog] = useItemColumns()
  const close = () => navigate(href(path))
  if (!r || !open) {
    return <ObjectPage title={t('Emergency access')} onClose={close}><EmptyState icon="lock" title={t('This vault is not open to you')} /></ObjectPage>
  }
  return (
    <ObjectPage title={t('The vault of {name}', { name: r.grantor })} mark={<Mark icon="lock" size="lg" />} meta={<Status r={r} side="grantee" />} onClose={close}
      actions={r.level === 'takeover' && <button type="button" className="button danger" onClick={onTakeover}>{t('Take over')}</button>}>
      <DataTable
        label={t('Items')}
        rows={items.data?.items}
        loading={items.loading}
        error={items.error && errorText(items.error)}
        columns={columns}
        rowKey={i => i.id}
        defaultSort={{ key: 'name', dir: 'asc' }}
        searchPlaceholder={t('Search the vault')}
        onRowClick={i => navigate(href(`${base}/items/${encodeURIComponent(i.id)}`))}
        activeKey={selected}
        empty={<EmptyState icon="lock" title={t('No items')} />}
      />
      {selected && (
        <ItemDialog id={selected} listed={items.data?.items.find(i => i.id === selected)} folders={[]} collections={[]} borrowed
          onClose={() => shut(() => navigate(href(base)))} onChanged={() => undefined} />
      )}
      {passwordDialog}
    </ObjectPage>
  )
}
