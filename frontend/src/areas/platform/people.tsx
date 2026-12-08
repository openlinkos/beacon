// People: a table page of everyone who signs in (GET /users), with the invitations and reset links not
// yet used; a row opens a drawer (/people/:name) to change the role or the email address, disable, make a
// reset link (or send it to their confirmed address), reset two-factor sign-in, sign them out everywhere
// or remove them. Invitations: POST /invitations, the link shown once, or sent to an address when a mail
// server is set. Everything is REST, and the API's error codes say what is wrong.
import { machineAccessText } from '../../lib/words'
import { useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { api, ApiError, errorText, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { fullURL, href, navigate } from '../../lib/router'
import { roleName, useMe } from '../../lib/session'
import { copyText, DataTable, Drawer, EmptyState, Field, Menu, Modal, Mono, PageHeader, toast, useConfirm } from '../../ui'
import type { Column } from '../../ui'
import { SessionsTable } from './account'
import { EmailState } from './email'
import type { SessionRow } from './account'

type User = {
  username: string; display_name: string; role: string; created: string; created_by?: string; last_sign_in?: string
  disabled: boolean; two_factor: boolean; agents?: string[]; machine_summary?: string; machine_access?: string; machines?: string[]
  email?: string; email_verified?: boolean
}
type Link = { id: string; kind: string; role?: string; note?: string; user?: string; url?: string; created: string; created_by?: string; expires: string; email?: string }
type Users = { users: User[]; invitations: Link[]; reset_links: Link[] }

const roles = ['viewer', 'oncall', 'operator', 'owner']

function problem(err: unknown, t: (s: string, v?: Record<string, string>) => string): string {
  if (err instanceof ApiError) {
    if (err.code === 'user.last_owner') return t('That would leave Beacon without an owner; make someone else owner first.')
    if (err.code === 'auth.scope') return err.message
    if (err.code === 'mail.off') return t('No mail server is set: an owner sets one in Settings › Email.')
    if (err.code === 'mail.no_address') return t('They have no confirmed email address to send it to.')
    if (err.code === 'mail.too_soon') return t('A link was sent less than a minute ago; wait for it.')
    if (err.code === 'bad_input' && err.message.includes('email')) return t('Give one email address, such as alice@example.com.')
  }
  return errorText(err)
}

export function PeoplePage({ selected }: { selected?: string }) {
  const { t, format } = useI18n()
  const me = useMe()
  const data = useResource<Users>('/users', { interval: 30_000 })
  const [confirm, confirmDialog] = useConfirm()
  const [inviting, setInviting] = useState<{ role: string; note: string; email: string } | null>(null)
  const [shown, setShown] = useState<{ title: string; link: Link } | null>(null)
  const [error, setError] = useState('')
  const open = selected ? data.data?.users.find(u => u.username === selected) : undefined
  const close = () => navigate(href('/people') + location.search)

  async function invite(e: FormEvent) {
    e.preventDefault()
    if (!inviting) return
    setError('')
    try {
      const l = await api.post<Link>('/invitations', { role: inviting.role, note: inviting.note, email: inviting.email.trim() || undefined })
      setInviting(null)
      if (l.email) toast(t('Invitation sent to {address}', { address: l.email }))
      else setShown({ title: t('Invitation'), link: l })
      await data.reload()
    } catch (err) {
      setError(problem(err, t))
    }
  }

  function withdraw(l: Link) {
    confirm({
      title: l.kind === 'reset' ? t('Withdraw the reset link for {user}?', { user: l.user ?? '' }) : t('Withdraw this invitation?'),
      consequence: t('The link stops working at once.'),
      confirmLabel: t('Withdraw'),
      run: async () => { await api.del('/invitations/' + l.id); await data.reload() },
    })
  }

  const statusOf = (u: User) => u.disabled
    ? <span className="state-pill" data-tone="neutral">{t('Disabled')}</span>
    : <span className="state-pill" data-tone="success">{t('Active')}</span>
  const columns: Column<User>[] = [
    {
      key: 'username', header: t('Name'), primary: true, value: u => u.username + ' ' + u.display_name,
      render: u => <span className="group-name"><strong>{u.display_name || u.username}</strong><small>{u.username}</small></span>,
    },
    { key: 'role', header: t('Role'), value: u => roleName(t, u.role), width: '120px' },
    { key: 'status', header: t('Status'), value: u => (u.disabled ? 1 : 0), render: statusOf, width: '110px' },
    {
      key: 'two_factor', header: t('Two-factor'), value: u => (u.two_factor ? 1 : 0), width: '120px', phone: false,
      render: u => u.two_factor ? <span className="state-pill" data-tone="success"><Icon name="shield-check" size="xs" />{t('On')}</span> : <span className="muted-text">{t('Off')}</span>,
    },
    {
      key: 'email', header: t('Email address'), value: u => u.email ?? '', phone: false,
      render: u => u.email ? <EmailState email={u.email} confirmed={u.email_verified} /> : <span className="muted-text">—</span>,
    },
    { key: 'agents', header: t('Agents'), value: u => u.agents?.length ?? 0, width: '90px', phone: false },
    { key: 'last_sign_in', header: t('Last sign-in'), value: u => u.last_sign_in ?? '', render: u => u.last_sign_in ? <time dateTime={u.last_sign_in} title={format.dateTime(u.last_sign_in)}>{format.relative(u.last_sign_in)}</time> : <span className="muted-text">{t('Never')}</span> },
  ]
  const pending = [...(data.data?.invitations ?? []), ...(data.data?.reset_links ?? [])]
  const inviteButton = (
    <button type="button" className="button primary" onClick={() => { setError(''); setInviting({ role: 'viewer', note: '', email: '' }) }}>
      <Icon name="plus" size="xs" /><span>{t('Invite someone')}</span>
    </button>
  )

  return (
    <div className="page-stack">
      <PageHeader title={t('People')} subtitle={t('Everyone who signs in to Beacon, with the role that says what they and their agents may do.')} actions={inviteButton} />
      <DataTable
        label={t('People')}
        rows={data.data?.users}
        loading={data.loading}
        error={data.error && errorText(data.error)}
        columns={columns}
        rowKey={u => u.username}
        urlState
        defaultSort={{ key: 'username', dir: 'asc' }}
        searchPlaceholder={t('Search people')}
        onRowClick={u => navigate(href('/people/' + encodeURIComponent(u.username)) + location.search)}
        activeKey={selected}
        empty={<EmptyState icon="users" title={t('Nobody yet')} action={inviteButton}>{t('Invite each person with the role they need.')}</EmptyState>}
      />
      {pending.length > 0 && (
        <section className="page-section">
          <div className="section-heading"><h2>{t('Links not yet used')}</h2></div>
          <DataTable
            label={t('Links not yet used')}
            rows={pending}
            search={false}
            pageSize={0}
            rowKey={l => l.id}
            columns={[
              { key: 'kind', header: t('Link'), primary: true, value: l => l.kind === 'reset' ? t('Password reset for {user}', { user: l.user ?? '' }) : t('Invitation as {role}', { role: roleName(t, l.role) }) },
              { key: 'note', header: t('Note'), render: l => [l.email ? t('Sent to {address}', { address: l.email }) : '', l.note ?? ''].filter(Boolean).join(' · ') || '—' },
              { key: 'created_by', header: t('Made by'), render: l => l.created_by || '—', phone: false },
              { key: 'expires', header: t('Expires'), render: l => <time dateTime={l.expires}>{format.relative(l.expires)}</time> },
              { key: 'actions', header: '', sortable: false, searchable: false, align: 'end', width: '120px', render: l => <button type="button" className="button btn-sm" onClick={() => withdraw(l)}>{t('Withdraw')}</button> },
            ]}
          />
        </section>
      )}
      {open && <PersonDrawer user={open} self={open.username === me.username} onClose={close} onChanged={() => void data.reload()} onLink={(title, link) => setShown({ title, link })} />}
      <Modal
        open={inviting !== null}
        title={t('Invite someone')}
        onClose={() => setInviting(null)}
        footer={(
          <>
            <button type="button" className="button" onClick={() => setInviting(null)}>{t('Cancel')}</button>
            <button type="submit" form="invite-form" className="button primary">{inviting?.email.trim() ? t('Send the invitation') : t('Make the link')}</button>
          </>
        )}
      >
        {inviting && (
          <form id="invite-form" className="admin-form" onSubmit={e => void invite(e)}>
            {error && <p className="operation-error" role="alert">{error}</p>}
            <Field label={t('Role')} htmlFor="invite-role">
              <select id="invite-role" value={inviting.role} onChange={e => setInviting({ ...inviting, role: e.target.value })}>
                {roles.map(r => <option key={r} value={r}>{roleName(t, r)}</option>)}
              </select>
            </Field>
            <Field label={t('Note')} help={t('Who it is for; the link itself works for whoever has it, once, for 24 hours.')} htmlFor="invite-note">
              <input id="invite-note" value={inviting.note} onChange={e => setInviting({ ...inviting, note: e.target.value })} maxLength={200} />
            </Field>
            {me.features.mail && (
              <Field label={t('Email address')} help={t('Optional. The link goes to this address only, and nobody sees it here; whoever joins with it has this address, confirmed.')} htmlFor="invite-email">
                <input id="invite-email" type="email" value={inviting.email} onChange={e => setInviting({ ...inviting, email: e.target.value })} maxLength={254} autoComplete="off" />
              </Field>
            )}
          </form>
        )}
      </Modal>
      <Modal open={shown !== null} title={shown?.title ?? ''} onClose={() => setShown(null)} footer={<button type="button" className="button primary" onClick={() => setShown(null)}>{t('Done')}</button>}>
        {shown?.link.url && (
          <div className="admin-form">
            <p>{t('Send this link to that person only. It is shown only now, and works once, until {time}.', { time: format.dateTime(shown.link.expires) })}</p>
            <Mono>{fullURL(shown.link.url)}</Mono>
            <button type="button" className="button btn-sm" onClick={() => void copyText(fullURL(shown.link.url ?? ''), t('Copied'), true)}><Icon name="copy" size="xs" /><span>{t('Copy')}</span></button>
          </div>
        )}
      </Modal>
      {confirmDialog}
    </div>
  )
}

function PersonDrawer({ user, self, onClose, onChanged, onLink }: {
  user: User; self: boolean; onClose: () => void; onChanged: () => void; onLink: (title: string, l: Link) => void
}) {
  const { t, format } = useI18n()
  const me = useMe()
  const [confirm, confirmDialog] = useConfirm()
  const [email, setEmail] = useState<string | null>(null) // the address being edited
  const sessions = useResource<{ sessions: SessionRow[] }>('/users/' + encodeURIComponent(user.username) + '/sessions')
  const path = '/users/' + encodeURIComponent(user.username)

  async function patch(change: Record<string, unknown>, done: string) {
    try {
      await api.patch(path, change)
      toast(done)
      onChanged()
    } catch (err) {
      toast(problem(err, t), 'danger')
    }
  }

  async function saveEmail(e: FormEvent) {
    e.preventDefault()
    if (email === null) return
    const saved = me.features.mail ? t('Email address saved; the link that confirms it is on its way.') : t('Email address saved')
    await patch({ email: email.trim() }, email.trim() ? saved : t('Email address removed'))
    setEmail(null)
  }

  const actions = [
    {
      label: t('Make a password reset link'), icon: 'key-round', onSelect: () => void api.post<Link>(path + '/reset')
        .then(l => { onLink(t('Password reset link'), l); onChanged() }).catch(err => toast(problem(err, t), 'danger')),
    },
    ...(me.features.mail && user.email_verified ? [{
      label: t('Email a password reset link'), icon: 'send', onSelect: () => void api.post<Link>(path + '/reset', { send: true })
        .then(l => { toast(t('Password reset link sent to {address}', { address: l.email ?? '' })); onChanged() }).catch(err => toast(problem(err, t), 'danger')),
    }] : []),
    { label: t('Change the email address'), icon: 'mail', onSelect: () => setEmail(user.email ?? '') },
    ...(me.features.mail && user.email && !user.email_verified ? [{
      label: t('Send the link again'), icon: 'refresh-cw', onSelect: () => void api.post(path + '/email/verify')
        .then(() => toast(t('The link that confirms {address} is on its way.', { address: user.email ?? '' }))).catch(err => toast(problem(err, t), 'danger')),
    }] : []),
    ...(user.two_factor ? [{
      label: t('Reset two-factor sign-in'), icon: 'shield-check', onSelect: () => confirm({
        title: t('Reset two-factor sign-in for {name}?', { name: user.username }),
        consequence: t('They sign in with their password alone next, and set it up again if the owner requires it. Their sessions end. Do this only for someone who lost their authenticator and recovery codes.'),
        confirmLabel: t('Reset two-factor sign-in'),
        run: async () => { await api.del(path + '/two-factor'); toast(t('Two-factor sign-in reset')); onChanged(); await sessions.reload() },
      }),
    }] : []),
    {
      label: t('Sign out everywhere'), icon: 'log-out', onSelect: () => confirm({
        title: t('Sign {name} out everywhere?', { name: user.username }),
        consequence: t('Every console session of theirs ends. They can sign in again.'),
        confirmLabel: t('Sign out everywhere'),
        run: async () => { const out = await api.del<{ ended: number }>(path + '/sessions'); toast(t('{count} sessions ended', { count: out.ended })); await sessions.reload() },
      }),
    },
    ...(!self ? [{
      label: user.disabled ? t('Enable') : t('Disable'), icon: user.disabled ? 'check' : 'log-out', onSelect: () => user.disabled
        ? void patch({ disabled: false }, t('{name} enabled', { name: user.username }))
        : confirm({
          title: t('Disable {name}?', { name: user.username }),
          consequence: t('Their sessions end, their agents stop, and what those have open on machines closes. Enable them to undo it.'),
          confirmLabel: t('Disable'),
          run: () => patch({ disabled: true }, t('{name} disabled', { name: user.username })),
        }),
    }, {
      label: t('Remove'), icon: 'trash', danger: true, onSelect: () => confirm({
        title: t('Remove {name}?', { name: user.username }),
        consequence: t('Their account goes, with their agents and every token, sign-in and key those have. What they did stays on record. This cannot be undone.'),
        confirmLabel: t('Remove person'),
        run: async () => { await api.del(path); toast(t('{name} removed', { name: user.username })); onClose(); onChanged() },
      }),
    }] : []),
  ]

  return (
    <Drawer open title={user.display_name || user.username} subtitle={user.username} onClose={onClose} wide>
      <div className="page-stack">
        <div className="page-actions"><Menu label={t('Actions for {name}', { name: user.username })} items={actions} /></div>
        <dl className="facts">
          <div><dt>{t('Role')}</dt>
          <dd>
            <select aria-label={t('Role')} value={user.role} disabled={self} onChange={e => void patch({ role: e.target.value }, t('Role changed'))}>
              {roles.map(r => <option key={r} value={r}>{roleName(t, r)}</option>)}
            </select>
          </dd></div>
          <div><dt>{t('Status')}</dt><dd>{user.disabled ? t('Disabled') : t('Active')}</dd></div>
          <div><dt>{t('Two-factor sign-in')}</dt><dd>{user.two_factor ? t('On') : t('Off')}</dd></div>
          <div><dt>{t('Email address')}</dt><dd>{user.email ? <EmailState email={user.email} confirmed={user.email_verified} /> : t('None')}</dd></div>
          <div><dt>{t('Last sign-in')}</dt><dd>{user.last_sign_in ? format.dateTime(user.last_sign_in) : t('Never')}</dd></div>
          <div><dt>{t('Joined')}</dt><dd>{format.date(user.created)}{user.created_by && user.created_by !== 'setup' ? ' · ' + t('invited by {name}', { name: user.created_by }) : ''}</dd></div>
          <div><dt>{t('Machines')}</dt><dd>{user.machine_access ? machineAccessText(t, user.machine_access, user.machines) : '—'}</dd></div>
          <div><dt>{t('Agents')}</dt><dd>{user.agents?.length ? user.agents.join(', ') : t('None')}</dd></div>
        </dl>
        <section>
          <div className="section-heading"><h2>{t('Sessions')}</h2></div>
          <SessionsTable label={t('Sessions')} rows={sessions.data?.sessions} loading={sessions.loading} />
        </section>
        <p className="field-help"><a href={href('/sign-ins') + '?username=' + encodeURIComponent(user.username)}>{t('Their sign-ins')}</a></p>
      </div>
      <Modal
        open={email !== null}
        title={t('Email address of {name}', { name: user.username })}
        onClose={() => setEmail(null)}
        footer={(
          <>
            <button type="button" className="button" onClick={() => setEmail(null)}>{t('Cancel')}</button>
            <button type="submit" form="person-email-form" className="button primary" disabled={(email ?? '').trim() === (user.email ?? '')}>{t('Save')}</button>
          </>
        )}
      >
        <form id="person-email-form" className="admin-form" onSubmit={e => void saveEmail(e)}>
          <Field label={t('Email address')} help={me.features.mail ? t('Unconfirmed until they open the link Beacon sends there; security notices go only to a confirmed address. Empty removes it.') : t('No mail server is set yet, so Beacon sends nothing there for now. Empty removes it.')} htmlFor="person-email">
            <input id="person-email" type="email" value={email ?? ''} onChange={e => setEmail(e.target.value)} maxLength={254} autoComplete="off" />
          </Field>
        </form>
      </Modal>
      {confirmDialog}
    </Drawer>
  )
}
