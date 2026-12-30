// People: everyone who signs in (GET /users), with the invitations and reset links not yet used. A row opens the
// person's page (/people/:name): the account, the machines they may use and through which rules, their agents,
// the browsers they are signed in with and their sign-ins. Their role and address are changed in a dialog; a reset
// link, the second factors, signing them out everywhere, disabling and removing are in its menu. An invitation is
// a dialog too, which then shows its link once, or has it sent when a mail server is set.
import { useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { api, ApiError, errorText, useResource } from '../../lib/api'
import { msg, useI18n } from '../../lib/i18n'
import { useOpen } from '../../lib/panels'
import { fullURL, href, Link, navigate } from '../../lib/router'
import { roleName, useCalled, useMe } from '../../lib/session'
import { Card, DataTable, Dialog, EmptyState, Field, FormProblem, ObjectPage, PageHeader, toast, useConfirm, useDraft } from '../../ui'
import type { Column, MenuItem } from '../../ui'
import { SessionsTable } from './account'
import type { SessionRow } from './account'
import { AgentTable } from './agents'
import type { Agent } from './agents'
import { EmailState } from './email'
import { SignInTable } from './logs'
import { AuthorisedMachines, Avatar, Once, PersonName, RolePill, TwoFactorPill, useAccess } from './parts'

type User = {
  username: string; display_name: string; role: string; created: string; created_by?: string; last_sign_in?: string
  disabled: boolean; two_factor: boolean; agents?: string[]; email?: string; email_verified?: boolean
  version: number
  vault_items?: number // of one person (GET /users/NAME): how many items their personal vault holds
}
type OneTimeLink = { id: string; kind: string; role?: string; note?: string; user?: string; url?: string; created: string; created_by?: string; expires: string; email?: string }
type Users = { users: User[]; invitations: OneTimeLink[]; reset_links: OneTimeLink[] }

const roles = ['viewer', 'auditor', 'oncall', 'operator', 'owner']

// what each role may do; each may do what the one before it may, but an auditor, who only reads
const roleHelp: Record<string, string> = {
  viewer: msg('Sees alerts, machines, sessions and replays'),
  auditor: msg('Reads all records, raises alerts and changes nothing'),
  oncall: msg('Handles alerts and uses authorised machines and clusters'),
  operator: msg('Also manages machines and schedules maintenance'),
  owner: msg('Everything, with people, agents and settings'),
}

function RoleField({ id, value, disabled, help, onChange }: { id: string; value: string; disabled?: boolean; help?: string; onChange: (role: string) => void }) {
  const { t } = useI18n()
  return (
    <Field label={t('Role')} help={help}>
      <div className="choice-list" role="radiogroup" aria-label={t('Role')}>
        {roles.map(r => (
          <label key={r} className="choice">
            <input type="radio" name={id} checked={value === r} disabled={disabled} onChange={() => onChange(r)} />
            <span className="choice-text"><span>{roleName(t, r)}</span><small className="field-help">{t(roleHelp[r])}</small></span>
          </label>
        ))}
      </div>
    </Field>
  )
}

function problem(err: unknown, t: (s: string, v?: Record<string, string>) => string): string {
  if (err instanceof ApiError) {
    if (err.code === 'user.last_owner') return t('Beacon needs an owner. Make someone else owner first.')
    if (err.code === 'mail.off') return t('No mail server is set: an owner sets one in System settings › Email.')
    if (err.code === 'mail.no_address') return t('They have no confirmed email address to send it to.')
    if (err.code === 'mail.too_soon') return t('A link was sent less than a minute ago. Wait for it.')
    if (err.code === 'bad_input' && err.message.includes('email')) return t('Give one email address, such as alice@example.com.')
  }
  return errorText(err)
}

export function PeoplePage({ selected }: { selected?: string }) {
  const { t, format } = useI18n()
  const me = useMe()
  const data = useResource<Users>('/users', { interval: 30_000 })
  const [confirm, confirmDialog] = useConfirm()
  const [inviting, toggleInviting, closeInviting] = useOpen()
  const open = selected ? data.data?.users.find(u => u.username === selected) : undefined
  const close = () => navigate(href('/people') + location.search)

  function withdraw(l: OneTimeLink) {
    confirm({
      title: l.kind === 'reset' ? t('Withdraw the reset link for {user}?', { user: l.user ?? '' }) : t('Withdraw this invitation?'),
      consequence: t('The link stops working at once.'),
      confirmLabel: t('Withdraw'),
      run: async () => { await api.del('/invitations/' + l.id); await data.reload() },
    })
  }

  const users = data.data?.users
  const columns: Column<User>[] = [
    {
      key: 'username', header: t('Name'), primary: true, width: '30%', value: u => u.display_name + ' ' + u.username,
      render: u => <PersonName username={u.username} name={u.display_name}>{u.disabled && <span className="pill-status neutral">{t('Disabled')}</span>}</PersonName>,
    },
    { key: 'role', header: t('Role'), value: u => roleName(t, u.role), render: u => <RolePill role={u.role} />, width: '130px', keep: true },
    { key: 'two_factor', header: t('Two-factor'), value: u => (u.two_factor ? 1 : 0), width: '130px', render: u => <TwoFactorPill on={u.two_factor} /> },
    // the addresses, once somebody has one
    ...(users?.some(u => u.email) ? [{
      key: 'email', header: t('Email address'), value: u => u.email ?? '', phone: false,
      render: u => u.email ? <EmailState email={u.email} confirmed={u.email_verified} /> : <span className="muted-text">—</span>,
    } as Column<User>] : []),
    { key: 'agents', header: t('Agents'), value: u => u.agents?.length ?? 0, render: u => u.agents?.length || <span className="muted-text">—</span>, width: '100px', phone: false },
    {
      key: 'last_sign_in', header: t('Last sign-in'), width: '150px', value: u => u.last_sign_in ?? '',
      render: u => u.last_sign_in ? <time dateTime={u.last_sign_in} title={format.dateTime(u.last_sign_in)}>{format.relative(u.last_sign_in)}</time> : <span className="pill-status warning">{t('Never')}</span>,
    },
  ]
  const pending = [...(data.data?.invitations ?? []), ...(data.data?.reset_links ?? [])]
  const inviteButton = (
    <button type="button" className="button primary" aria-expanded={!!inviting} onClick={() => toggleInviting()}>
      <Icon name="user-plus" size="xs" /><span>{t('Invite someone')}</span>
    </button>
  )

  return (
    <div className="page-stack">
      <PageHeader title={t('People')} actions={inviteButton} />
      <DataTable
        label={t('People')}
        rows={users}
        loading={data.loading}
        error={data.error && errorText(data.error)}
        columns={columns}
        rowKey={u => u.username}
        urlState
        defaultSort={{ key: 'username', dir: 'asc' }}
        searchPlaceholder={t('Search people')}
        onRowClick={u => navigate(href('/people/' + encodeURIComponent(u.username)) + location.search)}
        activeKey={selected}
        empty={<EmptyState icon="users" title={t('Nobody yet')} action={inviteButton} />}
      />
      {pending.length > 0 && (
        <section className="plain list-part">
          <h2>{t('Unused links')}</h2>
          <DataTable
            label={t('Unused links')}
            rows={pending}
            search={false}
            pageSize={0}
            rowKey={l => l.id}
            columns={[
              { key: 'kind', header: t('Link'), primary: true, value: l => l.kind === 'reset' ? t('Password reset for {user}', { user: l.user ?? '' }) : t('Invitation as {role}', { role: roleName(t, l.role) }) },
              { key: 'note', header: t('Note'), render: l => [l.email ? t('Sent to {address}', { address: l.email }) : '', l.note ?? ''].filter(Boolean).join(' · ') || '—' },
              { key: 'created_by', header: t('Made by'), render: l => l.created_by || '—', phone: false },
              { key: 'expires', header: t('Expires'), render: l => <time dateTime={l.expires} title={format.dateTime(l.expires)}>{format.relative(l.expires)}</time> },
              { key: 'actions', header: '', sortable: false, searchable: false, align: 'end', width: '120px', render: l => <button type="button" className="button btn-sm" onClick={() => withdraw(l)}>{t('Withdraw')}</button> },
            ]}
          />
        </section>
      )}
      {open && <PersonPage key={open.username} user={open} self={open.username === me.username} onClose={close} onChanged={() => void data.reload()} />}
      {selected && data.data && !open && (
        <ObjectPage title={selected} onClose={close}>
          <EmptyState icon="search" title={t('No person called {name}', { name: selected })} />
        </ObjectPage>
      )}
      {inviting && <InviteDialog onClose={closeInviting} onMade={() => void data.reload()} />}
      {confirmDialog}
    </div>
  )
}

// InviteDialog makes an invitation, and then shows its link, once.
function InviteDialog({ onClose, onMade }: { onClose: () => void; onMade: () => void }) {
  const { t } = useI18n()
  const me = useMe()
  const [role, setRole] = useState('viewer')
  const [note, setNote] = useState('')
  const [email, setEmail] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [made, setMade] = useState<OneTimeLink | null>(null)

  async function invite(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      const link = await api.post<OneTimeLink>('/invitations', { role, note, email: email.trim() || undefined })
      onMade()
      if (link.email) {
        toast(t('Invitation sent to {address}', { address: link.email }))
        onClose()
      } else setMade(link)
    } catch (err) {
      setError(problem(err, t))
    } finally {
      setBusy(false)
    }
  }

  if (made) return <LinkDialog title={t('Invitation')} link={made} onClose={onClose} />
  return (
    <Dialog title={t('Invite someone')} onClose={onClose}
      footer={(
        <>
          <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
          <button type="submit" form="invite-form" className="button primary" disabled={busy}>{email.trim() ? t('Send the invitation') : t('Make the link')}</button>
        </>
      )}>
      <form id="invite-form" className="admin-form" onSubmit={e => void invite(e)}>
        {error && <p className="operation-error" role="alert">{error}</p>}
        <RoleField id="invite-role" value={role} onChange={setRole} />
        <Field label={t('Note')} htmlFor="invite-note">
          <input id="invite-note" value={note} onChange={e => setNote(e.target.value)} maxLength={200} />
        </Field>
        {me.features.mail && (
          <Field label={t('Email address')} help={t('Optional. The link goes only to this address.')} htmlFor="invite-email">
            <input id="invite-email" type="email" value={email} onChange={e => setEmail(e.target.value)} maxLength={254} autoComplete="off" />
          </Field>
        )}
      </form>
    </Dialog>
  )
}

// LinkDialog shows a link that works once and is shown only now.
function LinkDialog({ title, link, onClose }: { title: string; link: OneTimeLink; onClose: () => void }) {
  const { t, format } = useI18n()
  return (
    <Dialog title={title} onClose={onClose} footer={<button type="button" className="button primary" onClick={onClose}>{t('Done')}</button>}>
      <Once note={t('Send this link to that person only. It is shown only now, and works once, until {time}.', { time: format.dateTime(link.expires) })} value={fullURL(link.url ?? '')} />
    </Dialog>
  )
}

function PersonPage({ user, self, onClose, onChanged }: { user: User; self: boolean; onClose: () => void; onChanged: () => void }) {
  const { t, format } = useI18n()
  const called = useCalled()
  const me = useMe()
  const [confirm, confirmDialog] = useConfirm()
  const [editing, toggleEditing, closeEditing] = useOpen()
  const [reset, setReset] = useState<OneTimeLink | null>(null)
  const path = '/users/' + encodeURIComponent(user.username)
  const sessions = useResource<{ sessions: SessionRow[] }>(path + '/sessions')
  const access = useAccess('user:' + user.username)
  const agents = useResource<{ agents: Agent[] }>('/agents')
  const groups = useResource<{ groups: { name: string; members: string[] }[] }>('/groups')
  const own = agents.data?.agents.filter(a => a.owner === user.username)
  const memberOf = groups.data?.groups.filter(g => g.members.includes(user.username)) ?? []

  // changed reads again what a role, or being disabled, changes: the person, what they may use, where they are signed in
  function changed() {
    onChanged()
    void access.reload()
    void sessions.reload()
  }

  // act does something to the person and says it was done, or what is wrong
  async function act(does: () => Promise<unknown>, done: string) {
    try {
      await does()
      toast(done)
      changed()
    } catch (err) {
      toast(problem(err, t), 'danger')
    }
  }

  function endSessions() {
    confirm({
      title: t('Sign {name} out everywhere?', { name: user.username }),
      consequence: t('Every console session of theirs ends. They can sign in again.'),
      confirmLabel: t('Sign out everywhere'),
      run: async () => { const out = await api.del<{ ended: number }>(path + '/sessions'); toast(t('{count} sessions ended', { count: out.ended })); await sessions.reload() },
    })
  }

  // remove asks with how many items their vault holds: those go for good with the account
  async function remove() {
    let items: number | undefined
    try {
      items = (await api.get<User>(path)).vault_items
    } catch (err) {
      return toast(problem(err, t), 'danger')
    }
    confirm({
      title: t('Remove {name}?', { name: user.username }),
      consequence: !items ? t('Deletes their account, agents and personal vault for good.')
        : items === 1 ? t('Deletes their account, their agents and the one item in their personal vault for good.')
          : t('Deletes their account, their agents and the {count} items in their personal vault for good.', { count: items }),
      confirmLabel: t('Remove person'),
      run: async () => { await api.del(path); toast(t('{name} removed', { name: user.username })); onClose(); onChanged() },
    })
  }

  const menu: MenuItem[] = [
    {
      label: t('Make reset link'), icon: 'key-round', onSelect: () => void api.post<OneTimeLink>(path + '/reset')
        .then(l => { setReset(l); onChanged() }).catch(err => toast(problem(err, t), 'danger')),
    },
    ...(me.features.mail && user.email_verified ? [{
      label: t('Email reset link'), icon: 'send', onSelect: () => void act(() => api.post(path + '/reset', { send: true }), t('Password reset link sent to {address}', { address: user.email ?? '' })),
    }] : []),
    ...(me.features.mail && user.email && !user.email_verified ? [{
      label: t('Resend link'), icon: 'mail', onSelect: () => void act(() => api.post(path + '/email/verify'), t('Confirmation link sent to {address}', { address: user.email ?? '' })),
    }] : []),
    ...(user.two_factor ? [{
      label: t('Reset two-factor sign-in'), icon: 'shield-check', onSelect: () => confirm({
        title: t('Reset two-factor sign-in for {name}?', { name: user.username }),
        consequence: t('Removes their authenticator, passkeys and email codes, and ends their sessions.'),
        confirmLabel: t('Reset two-factor sign-in'),
        run: async () => { await api.del(path + '/two-factor'); toast(t('Two-factor sign-in reset')); onChanged(); await sessions.reload() },
      }),
    }] : []),
    { label: t('Sessions'), icon: 'history', onSelect: () => navigate(href('/sessions?' + new URLSearchParams({ state: 'ended', person: user.username }).toString())) },
    ...(!self ? [{
      label: user.disabled ? t('Enable') : t('Disable'), icon: user.disabled ? 'check' : 'lock', onSelect: () => user.disabled
        ? void act(() => api.patch(path, { disabled: false }), t('{name} enabled', { name: user.username }))
        : confirm({
          title: t('Disable {name}?', { name: user.username }),
          consequence: t('Their sessions end and their agents stop. Enable them to undo it.'),
          confirmLabel: t('Disable'),
          run: () => act(() => api.patch(path, { disabled: true }), t('{name} disabled', { name: user.username })),
        }),
    }, {
      label: t('Remove'), icon: 'trash', danger: true, onSelect: () => void remove(),
    }] : []),
  ]

  const basic = (
    <Card>
      <dl className="facts">
        {user.role === 'auditor' && <div><dt>{t('Machines')}</dt><dd>{t('Reads every record, and signs in to no machine')}</dd></div>}
        <div><dt>{t('Two-factor')}</dt><dd><TwoFactorPill on={user.two_factor} /></dd></div>
        <div><dt>{t('Email address')}</dt><dd>{user.email ? <EmailState email={user.email} confirmed={user.email_verified} /> : <span className="muted-text">{t('None')}</span>}</dd></div>
        <div><dt>{t('Groups')}</dt><dd className="tag-list">{memberOf.length ? memberOf.map(g => <Link key={g.name} href={href('/groups/' + encodeURIComponent(g.name))}>{g.name}</Link>) : <span className="muted-text">{t('None')}</span>}</dd></div>
        <div><dt>{t('Last sign-in')}</dt><dd>{user.last_sign_in ? <time dateTime={user.last_sign_in}>{format.dateTime(user.last_sign_in)}</time> : t('Never')}</dd></div>
        <div><dt>{t('Joined')}</dt><dd>{format.date(user.created)}{user.created_by && user.created_by !== 'setup' ? ' · ' + t('invited by {name}', { name: called(user.created_by) }) : ''}</dd></div>
      </dl>
    </Card>
  )

  return (
    <>
      <ObjectPage
        title={user.display_name || user.username}
        mark={<Avatar username={user.username} name={user.display_name} large />}
        status={<><RolePill role={user.role} />{user.disabled && <span className="pill-status neutral">{t('Disabled')}</span>}</>}
        meta={user.username}
        menu={menu}
        actions={<button type="button" className="button primary" aria-expanded={!!editing} onClick={() => toggleEditing()}><Icon name="edit" size="xs" /><span>{t('Edit')}</span></button>}
        onClose={onClose}
        tabs={[
          { key: 'basic', label: t('Basic'), render: () => basic },
          { key: 'machines', label: t('Authorised machines'), count: access.data?.machines.length, hidden: user.role === 'auditor', render: () => <AuthorisedMachines access={access.data} loading={access.loading} error={access.problem} /> },
          {
            key: 'agents', label: t('Agents'), count: own?.length,
            render: () => <AgentTable agents={own} loading={agents.loading} error={agents.error && errorText(agents.error)} />,
          },
          {
            key: 'devices', label: t('Signed-in devices'), count: sessions.data?.sessions.length,
            render: () => (
              sessions.data?.sessions.length === 0 ? <EmptyState icon="monitor" title={t('Not signed in')} /> : (
                <>
                  <div className="tab-actions"><button type="button" className="button" disabled={!sessions.data} onClick={endSessions}>{t('Sign out everywhere')}</button></div>
                  <SessionsTable label={t('Signed-in devices')} rows={sessions.data?.sessions} loading={sessions.loading} />
                </>
              )
            ),
          },
          { key: 'sign-ins', label: t('Sign-ins'), render: () => <SignInTable username={user.username} /> },
        ]}
      />
      {editing && <EditPerson user={user} self={self} onClose={closeEditing} onSaved={() => { closeEditing(); changed() }} />}
      {reset && <LinkDialog title={t('Password reset link')} link={reset} onClose={() => setReset(null)} />}
      {confirmDialog}
    </>
  )
}

// EditPerson changes someone's role and email address; nobody changes their own role.
function EditPerson({ user, self, onClose, onSaved }: { user: User; self: boolean; onClose: () => void; onSaved: () => void }) {
  const { t } = useI18n()
  const me = useMe()
  const draft = useDraft({ role: user.role, email: user.email ?? '' }, user.version)
  const { value: { role, email }, set } = draft
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      const address = draft.own.email?.trim()
      await draft.save((own, version) => api.patch('/users/' + encodeURIComponent(user.username), { ...own, ...(address !== undefined && { email: address }), if_version: version }))
      toast(address && me.features.mail ? t('Email address saved. A confirmation link is on its way.') : t('Saved'))
      onSaved()
    } catch (err) {
      setError(problem(err, t))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog title={t('Edit {name}', { name: user.display_name || user.username })} onClose={onClose}
      footer={(
        <>
          <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
          <button type="submit" form="person-form" className="button primary" disabled={busy || !draft.changed}>{t('Save')}</button>
        </>
      )}>
      <form id="person-form" className="admin-form" onSubmit={e => void save(e)}>
        <FormProblem draft={draft} labels={{ role: [t('Role'), r => roleName(t, r)], email: t('Email address') }} error={error} />
        <RoleField id="person-role" value={role} disabled={self} help={self ? t('Another owner changes your role.') : undefined} onChange={r => set({ role: r })} />
        <Field label={t('Email address')} help={t('Empty removes it.')} htmlFor="person-email">
          <input id="person-email" type="email" value={email} onChange={e => set({ email: e.target.value })} maxLength={254} autoComplete="off" />
        </Field>
      </form>
    </Dialog>
  )
}
