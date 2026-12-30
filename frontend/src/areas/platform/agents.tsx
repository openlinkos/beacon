// Agents: people can authorise an agent to take over their work. Everyone's, or one's own (GET /agents); a row
// opens the agent's page (/agents/:name). Its first tab is what it may do: its role, its machines, what it gets of
// the vault and until when, each changed there. The others are the machines it reaches, with the access rules that
// add to them, what it signs in with (tokens, OAuth sign-ins and SSH keys) and its recent runs, from its entries in
// the operation log. A new agent is made by connecting it (agents-connect.tsx), at /agents?connect=1 too.
import { useMemo, useState } from 'react'
import type { FormEvent, ReactNode } from 'react'
import { Icon } from '../../icons'
import { api, errorText, refresh, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { useOpen } from '../../lib/panels'
import { href, Link, navigate, useFormLink } from '../../lib/router'
import { useCan, useMe } from '../../lib/session'
import { accessOf, machineAccessText, scopesText } from '../../lib/words'
import { localInput } from '../../lib/zone'
import { DataTable, Dialog, EmptyState, Field, FormProblem, Mark, Menu, Modal, Moment, Mono, ObjectPage, PageHeader, toast, useConfirm, useDraft, Who } from '../../ui'
import type { Column } from '../../ui'
import { grantHelp, grantLabel, modes, usePassword } from '../vault/shared'
import type { Grant, GrantMode } from '../vault/shared'
import { AccessRequestTable, useAccessRequests } from './access-requests'
import { KeyDialog } from './account'
import { CallbackFact } from './activity-callback'
import { ConnectAgent, ConnectClient, EditToken, NewToken } from './agents-connect'
import { accessBody, AgentRoleField, DaysSelect, lasting, MachinesPicker, noneChosen, openPlace, useAgentRole, usePlaces, visibility, VisibilityField } from './agents-parts'
import type { Agent, Person, Reach, SignIn } from './agents-parts'
import { auditText } from './audit-words'
import type { AuditEntry } from './entries'
import { InputTable, useInputs } from './inputs'
import { useEntryWords } from './entry-words'
import { useSignInAgain } from './twofactor'
import { AuthorisedMachines, MachinesCell, NamedMark, useAccess, SettingsGroup, SettingsPage } from './parts'

export type { Agent } from './agents-parts'

// reachOf is the machine access as the texts here take it, of an agent or a sign-in: an auditor signs in to none.
const reachOf = (a: { preset?: string; machine_access?: string; everything?: boolean }) => a.preset === 'auditor' ? 'none' : accessOf(a)

// signedIn names the clients signed in as an agent, each once.
const signedIn = (a: Agent) => [...new Set((a.grants ?? []).map(g => g.client))].join(', ')

// AgentTable is the list of agents: everyone's, or one person's, on that person's page.
export function AgentTable({ agents, loading, error, all, action, active }: { agents?: Agent[]; loading?: boolean; error?: string; all?: boolean; action?: ReactNode; active?: string }) {
  const { t } = useI18n()
  const roleOf = useAgentRole()
  const columns: Column<Agent>[] = [
    { key: 'name', header: t('Agent'), primary: true, width: '26%', value: a => (a.display_name ?? a.name) + ' ' + a.name, render: a => <NamedMark icon="bot" name={a.display_name ?? a.name} sub={[a.display_name && a.name, signedIn(a)].filter(Boolean).join(' · ')}>{a.disabled && <span className="pill-status neutral">{t('Disabled')}</span>}</NamedMark> },
    ...(all ? [{ key: 'owner', header: t('Owner'), render: a => <Who name={a.owner} /> } as Column<Agent>] : []),
    { key: 'preset', header: t('Role'), width: '120px', value: a => roleOf(a.preset) },
    { key: 'machines', header: t('Machines'), width: '24%', phone: false, value: a => machineAccessText(t, reachOf(a), a.machines), render: a => <MachinesCell access={reachOf(a)} machines={a.preset === 'auditor' ? [] : a.machines} /> },
    { key: 'credentials', header: t('Credentials'), phone: false, value: a => (a.tokens?.length ?? 0) + (a.grants?.length ?? 0), render: a => t('{tokens} tokens, {grants} sign-ins', { tokens: a.tokens?.length ?? 0, grants: a.grants?.length ?? 0 }) },
    { key: 'until', header: t('Valid until'), width: '150px', phone: false, value: a => a.until ?? '', render: a => a.until ? <Ends at={a.until} /> : <span className="muted-text">{t('No end')}</span> },
  ]
  return (
    <DataTable
      label={t('Agents')}
      rows={agents}
      loading={loading}
      error={error}
      columns={columns}
      rowKey={a => a.name}
      urlState={all}
      search={!!all}
      defaultSort={{ key: 'name', dir: 'asc' }}
      searchPlaceholder={t('Search agents')}
      onRowClick={a => navigate(href('/agents/' + encodeURIComponent(a.name)) + (all ? location.search : ''))}
      activeKey={active}
      empty={<EmptyState icon="bot" title={t('No agents')} action={action} />}
    />
  )
}

// Ends is when an agent, or what it was given, ends or ended.
function Ends({ at }: { at: string }) {
  const { t, format } = useI18n()
  return Date.parse(at) <= Date.now() ? <span className="pill-status danger">{t('Expired')}</span> : <time className="nowrap" dateTime={at} title={format.dateTime(at)}>{format.date(at)}</time>
}

export function AgentsPage({ selected }: { selected?: string }) {
  const { t } = useI18n()
  const me = useMe()
  const admin = useCan('accounts:write') && me.kind !== 'agent'
  const agents = useResource<{ agents: Agent[] }>('/agents', { interval: 60_000 })
  const people = useResource<{ users: Person[] }>(admin ? '/users' : null)
  const [opened, toggle, shut] = useOpen()
  useFormLink('connect', () => { if (!opened) toggle() })
  const connecting = me.kind === 'person' && opened && agents.data
  const open = selected ? agents.data?.agents.find(a => a.name === selected) : undefined
  const close = () => navigate(href('/agents') + location.search)
  const connect = me.kind === 'person' && (
    <button type="button" className="button primary" aria-expanded={!!connecting} onClick={() => toggle()}>
      <Icon name="plus" size="xs" /><span>{t('Connect agent')}</span>
    </button>
  )

  return (
    <div className="page-stack">
      <PageHeader title={t('Agents')} actions={connect} />
      <AgentTable all agents={agents.data?.agents} loading={agents.loading} error={agents.error && errorText(agents.error)} action={connect} active={selected} />
      {open && <AgentPage key={open.name} agent={open} onClose={close} onChanged={() => void agents.reload()} />}
      {selected && agents.data && !open && (
        <ObjectPage title={selected} onClose={close}>
          <EmptyState icon="search" title={t('No agent called {name}', { name: selected })} />
        </ObjectPage>
      )}
      {connecting && (
        <ConnectAgent people={admin ? people.data?.users ?? [] : undefined} taken={connecting.agents.map(a => a.name)} onClose={shut} onMade={() => { void refresh('/me'); return agents.reload() }}
          onDone={name => { shut(); navigate(href('/agents/' + encodeURIComponent(name))) }} />
      )}
    </div>
  )
}

const parts = ['name', 'role', 'machines', 'visibility', 'until'] as const
type Part = typeof parts[number]

// EditAgent changes one of an agent's display name, its role, within its owner's, the machines it uses, what it sees and when it
// ends. It holds from the agent's next request, whatever it signed in with.
function EditAgent({ agent, part, onClose, onSaved }: { agent: Agent; part: Part; onClose: () => void; onSaved: () => void }) {
  const { t } = useI18n()
  const me = useMe()
  const owner = useResource<Person>(part !== 'role' || agent.owner === me.username ? null : '/users/' + encodeURIComponent(agent.owner))
  const role = agent.owner === me.username ? me.role : owner.data?.role
  const roleOf = useAgentRole()
  const draft = useDraft({
    name: agent.display_name ?? '', preset: agent.preset, until: localInput(agent.until), directory: !!agent.directory,
    reach: { access: agent.everything ? 'all' : agent.machine_access === 'all' ? 'machines' : agent.machines?.length ? 'named' : 'none', machines: agent.machines ?? [] } as Reach,
  }, agent.version)
  const { value: { name, preset, reach, until, directory }, own, set } = draft
  // an auditor signs in to no machine: one that becomes something else is given its machines with its role
  const reaches = part === 'machines' || (part === 'role' && agent.preset === 'auditor' && preset !== 'auditor')
  const [unchosen, setUnchosen] = useState(false) // saved with machines to choose and none chosen
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const again = useSignInAgain('agent-edit')

  async function save(e: FormEvent) {
    e.preventDefault()
    if (reaches && noneChosen(reach)) return setUnchosen(true)
    setBusy(true)
    setError('')
    try {
      await again.run(() => draft.save((_, version) => api.patch('/agents/' + encodeURIComponent(agent.name), {
        if_version: version, display_name: own.name, preset: own.preset, directory: own.directory, ...(own.reach && accessBody(own.reach)),
        ...(own.until !== undefined && { until: own.until && new Date(own.until).toISOString() }),
      })))
      if (part === 'name') void refresh('/me') // every page shows it
      toast(t('Saved'))
      onSaved()
    } catch (err) {
      setError(again.problem(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog title={t('Edit {name}', { name: agent.name })} onClose={onClose}
      footer={(
        <>
          <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
          <button type="submit" form="agent-edit-form" className="button primary" disabled={busy || !draft.changed}>{t('Save')}</button>
        </>
      )}>
      <form id="agent-edit-form" className="admin-form" onSubmit={e => void save(e)}>
        <FormProblem draft={draft} error={error} labels={{
          name: [t('Display name'), v => v || t('None')],
          preset: [t('Role'), roleOf],
          reach: [t('Machines'), r => (r.access === 'all' ? t('All machines, clusters and databases') : r.access === 'machines' ? t('All machines') : r.access === 'none' ? t('No machines') : r.machines.join(t(', ')))],
          until: [t('Valid until'), v => v.replace('T', ' ') || t('No end')],
          directory: [t('Visibility'), v => t(visibility(v))],
        }} />
        {part === 'name' && (
          <Field label={t('Display name')} htmlFor="agent-display-name">
            <input id="agent-display-name" value={name} onChange={e => set({ name: e.target.value })} maxLength={64} autoFocus autoComplete="off" />
          </Field>
        )}
        {part === 'role' && <AgentRoleField role={role} value={preset} custom={agent.preset === 'custom'} onChange={p => set({ preset: p })} />}
        {reaches && (
          <Field label={t('Machines')}>
            <MachinesPicker value={reach} unchosen={unchosen} machinesOnly={agent.machine_access === 'all' && !agent.everything} onChange={r => { setUnchosen(false); set({ reach: r }) }} />
          </Field>
        )}
        {part === 'visibility' && <VisibilityField value={directory} onChange={v => set({ directory: v })} />}
        {part === 'until' && (
          <Field label={t('Valid until')} htmlFor="agent-until" help={t('Leave empty for no end')}>
            <input id="agent-until" type="datetime-local" value={until} onChange={e => set({ until: e.target.value })} />
          </Field>
        )}
        {again.fields}
      </form>
    </Dialog>
  )
}

// EnableAgent enables an agent, which gives it back what it signs in with: that takes a recent sign-in, as a new
// token does.
function EnableAgent({ agent, onClose, onEnabled }: { agent: string; onClose: () => void; onEnabled: () => void }) {
  const { t } = useI18n()
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const again = useSignInAgain('agent-enable')

  async function enable(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      await again.run(() => api.patch('/agents/' + encodeURIComponent(agent), { disabled: false }))
      toast(t('{name} enabled', { name: agent }))
      onEnabled()
    } catch (err) {
      setError(again.problem(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Modal open title={t('Enable {name}?', { name: agent })} onClose={onClose}
      footer={(
        <>
          <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
          <button type="submit" form="agent-enable-form" className="button primary" disabled={busy}>{t('Enable')}</button>
        </>
      )}>
      <form id="agent-enable-form" className="admin-form" onSubmit={e => void enable(e)}>
        <p>{t('Its tokens, sign-ins and SSH keys work again.')}</p>
        {error && <p className="operation-error" role="alert">{error}</p>}
        {again.fields}
      </form>
    </Modal>
  )
}

// OpenVault opens a collection, or the person's own vault, to an agent.
function OpenVault({ agent, onClose, onOpened }: { agent: Agent; onClose: () => void; onOpened: () => void }) {
  const { t } = useI18n()
  const me = useMe()
  const places = usePlaces(agent.owner === me.username)
  const [key, setKey] = useState('')
  const [mode, setMode] = useState<GrantMode>('use')
  const [days, setDays] = useState(90)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [unlock, passwordDialog] = usePassword()
  const place = places.find(p => p.key === key) ?? places[0]

  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      if (await unlock(() => openPlace(agent.name, place, mode, lasting(days)))) {
        toast(t('Saved'))
        onOpened()
      }
    } catch (err) {
      setError(errorText(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <>
      <Dialog title={t('Give access')} onClose={onClose}
        footer={(
          <>
            <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
            <button type="submit" form="agent-vault-form" className="button primary" disabled={busy || !place}>{t('Give access')}</button>
          </>
        )}>
        <form id="agent-vault-form" className="admin-form" onSubmit={e => void save(e)}>
          {error && <p className="operation-error" role="alert">{error}</p>}
          <Field label={t('Collection')} htmlFor="agent-place">
            <select id="agent-place" value={place?.key ?? ''} onChange={e => setKey(e.target.value)}>
              {places.map(p => <option key={p.key} value={p.key}>{p.name}</option>)}
            </select>
          </Field>
          <Field label={t('Permission')} htmlFor="agent-mode" help={t(grantHelp(mode, place?.key === 'personal' ? undefined : 'collection'))}>
            <select id="agent-mode" value={mode} onChange={e => setMode(e.target.value as GrantMode)}>
              {modes.map(m => <option key={m} value={m}>{t(grantLabel(m))}</option>)}
            </select>
          </Field>
          <Field label={t('Valid for')} htmlFor="agent-vault-days"><DaysSelect id="agent-vault-days" value={days} onChange={setDays} /></Field>
        </form>
      </Dialog>
      {passwordDialog}
    </>
  )
}

type Held = Grant & { last_used?: string }

function VaultGrants({ grants, onEnd }: { grants: Held[]; onEnd: (g: Held) => void }) {
  const { t, format } = useI18n()
  const name = (g: Held) => g.personal ? t('My vault') : g.collection_name || g.item_name || ''
  const path = (g: Held) => g.collection_id ? '/vault/collections/' + encodeURIComponent(g.collection_id) : g.item_id ? '/vault/items/' + encodeURIComponent(g.item_id) : '/vault'
  return (
    <DataTable label={t('Vault')} rows={grants} search={false} pageSize={0} rowKey={g => g.id}
      columns={[
        { key: 'name', header: t('Name'), primary: true, value: name, render: g => <Link href={href(path(g))}><strong>{name(g)}</strong></Link> },
        { key: 'mode', header: t('Permission'), value: g => t(grantLabel(g.mode)) },
        { key: 'last_used', header: t('Last used'), phone: false, render: g => g.last_used ? format.relative(g.last_used) : '–' },
        { key: 'until', header: t('Valid until'), render: g => <Ends at={g.until} /> },
        {
          key: 'actions', header: '', sortable: false, searchable: false, align: 'end', width: '110px', render: g => (
            <button type="button" className="button btn-sm danger" onClick={() => onEnd(g)}>{t('End access')}</button>
          ),
        },
      ]}
      empty={<p className="data-none">{t('No grants')}</p>}
    />
  )
}

function AgentPage({ agent, onClose, onChanged }: { agent: Agent; onClose: () => void; onChanged: () => void }) {
  const { t, format } = useI18n()
  const me = useMe()
  const roleOf = useAgentRole()
  const [confirm, confirmDialog] = useConfirm()
  const [form, toggleForm, closeForm] = useOpen<Part | 'vault' | 'connect' | 'token' | 'key' | 'enable'>()
  const [tokenOpen, toggleToken, closeToken] = useOpen<string>() // the name of the token whose expiry is edited
  const edited = parts.find(p => p === form)
  const token = agent.tokens?.find(tk => tk.name === tokenOpen)
  const path = '/agents/' + encodeURIComponent(agent.name)
  const others = useCan('machines:write') && me.kind === 'person' // who may ask what somebody else's access comes to
  const people = useCan('accounts:write') && me.kind !== 'agent'
  const calls = useCan('config:write') && me.kind !== 'agent' // who may have Beacon call an address
  const records = useCan(readsCommands)
  const access = useAccess(others ? 'agent:' + agent.name : null)
  const vault = useResource<{ grants: Held[] }>(me.features.vault && me.kind === 'person' ? '/vault/grants' : null, { query: { agent: agent.name } })
  const runs = useRuns(agent.actor)
  const inputs = useInputs(agent.name)
  const requests = useAccessRequests(agent.name)

  async function run(fn: () => Promise<unknown>, done: string) {
    try { await fn(); toast(done); onChanged() } catch (err) { toast(errorText(err), 'danger') }
  }
  const change = (part: Part) => (
    <button type="button" className="button btn-sm" aria-expanded={form === part} onClick={() => toggleForm(part)}><Icon name="edit" size="xs" /><span>{t('Edit')}</span></button>
  )

  const able = () => (agent.disabled ? toggleForm('enable') : confirm({
    title: t('Disable {name}?', { name: agent.name }),
    consequence: t('What it has open closes, and its jobs and healing rules stop. Enable it to undo this.'),
    confirmLabel: t('Disable'),
    run: async () => { await api.patch(path, { disabled: true }); toast(t('{name} disabled', { name: agent.name })); onChanged() },
  }))

  const audits = agent.preset === 'auditor'
  const may = (
    <SettingsPage>
      <SettingsGroup title={t('Display name')} actions={change('name')}>
        <p className="agent-fact">{agent.display_name ?? <span className="muted-text">{t('None')}</span>}</p>
      </SettingsGroup>
      <SettingsGroup title={t('Role')} actions={change('role')}>
        <p className="agent-fact">{roleOf(agent.preset)}</p>
        {agent.scopes.length
          ? <ul className="fact-list">{scopesText(t, agent.scopes).map(w => <li key={w}>{w}</li>)}</ul>
          : <p className="muted-text">{t('Nothing: its owner\'s role allows none of it')}</p>}
      </SettingsGroup>
      <SettingsGroup title={t('Machines')} actions={!audits && change('machines')}>
        {audits ? <p className="agent-fact">{t('Reads every record, and signs in to no machine')}</p> : agent.machine_access === 'named' && agent.machines?.length
          ? <p className="agent-fact tag-list">{agent.machines.map(m => <Link key={m} href={href('/machines/' + encodeURIComponent(m))}>{m}</Link>)}</p>
          : <p className="agent-fact">{machineAccessText(t, accessOf(agent), agent.machines)}</p>}
      </SettingsGroup>
      {(vault.data || vault.error) && (
        <SettingsGroup title={t('Vault')} actions={<button type="button" className="button btn-sm" aria-expanded={form === 'vault'} onClick={() => toggleForm('vault')}><Icon name="plus" size="xs" /><span>{t('Give access')}</span></button>}>
          {vault.error ? <p className="operation-error">{errorText(vault.error)}</p> : (
            <VaultGrants grants={vault.data?.grants ?? []} onEnd={g => confirm({
              title: t('End {agent}\'s access?', { agent: agent.name }), consequence: t('The agent loses it at its next request.'), confirmLabel: t('End access'),
              run: async () => { await api.del('/vault/grants/' + encodeURIComponent(g.id)); toast(t('Access ended')); await vault.reload() },
            })} />
          )}
        </SettingsGroup>
      )}
      {/* the names in somebody's own vault are theirs to show; whoever manages the agent only ends it */}
      <SettingsGroup title={t('Visibility')} actions={((me.kind === 'person' && agent.owner === me.username) || agent.directory) && change('visibility')}>
        <p className="agent-fact">{t(visibility(agent.directory))}</p>
      </SettingsGroup>
      <SettingsGroup title={t('Valid until')} actions={change('until')}>
        <p className="agent-fact">{agent.until ? <>{format.dateTime(agent.until)}{Date.parse(agent.until) <= Date.now() && <> <Ends at={agent.until} /></>}</> : t('No end')}</p>
      </SettingsGroup>
      <CallbackFact agent={agent.name} callback={agent.callback} may={calls} onChanged={onChanged} />
      <SettingsGroup title={t('Owner')}>
        <p className="agent-fact">{people ? <Link href={href('/people/' + encodeURIComponent(agent.owner))}><Who name={agent.owner} /></Link> : <Who name={agent.owner} />}</p>
      </SettingsGroup>
    </SettingsPage>
  )
  const limits = (g: SignIn) => [roleOf(g.preset), machineAccessText(t, reachOf(g), g.preset === 'auditor' ? [] : g.machines)].join(' · ')
  const credentials = (
    <SettingsPage>
      <SettingsGroup title={t('Tokens')} actions={<button type="button" className="button btn-sm" aria-expanded={form === 'token'} onClick={() => toggleForm('token')}><Icon name="plus" size="xs" /><span>{t('New token')}</span></button>}>
        <DataTable label={t('Tokens')} rows={agent.tokens ?? []} search={false} pageSize={0} rowKey={tk => tk.name}
          columns={[
            { key: 'name', header: t('Token'), primary: true, render: tk => <Mono>{tk.name}</Mono> },
            { key: 'created', header: t('Created'), render: tk => format.date(tk.created), phone: false },
            { key: 'expires', header: t('Expires'), render: tk => tk.expires ? <time title={format.dateTime(tk.expires)}>{format.relative(tk.expires)}</time> : t('No end') },
            { key: 'renewed', header: t('Renewed'), render: tk => tk.renewed ? format.relative(tk.renewed) : '—', phone: false },
            {
              key: 'actions', header: '', sortable: false, searchable: false, align: 'end', width: '56px', render: tk => (
                <Menu label={t('Actions for {name}', { name: tk.name })} items={[
                  ...(tk.expires && Date.parse(tk.expires) <= Date.now() ? [] : [{ label: t('Edit'), icon: 'edit', onSelect: () => toggleToken(tk.name) }]),
                  {
                    label: t('Revoke'), icon: 'trash', danger: true, onSelect: () => confirm({
                      title: t('Revoke {name}?', { name: tk.name }), consequence: t('Requests with it are refused from now on and what it has open on machines closes.'), confirmLabel: t('Revoke token'),
                      run: () => run(() => api.del('/tokens/' + encodeURIComponent(tk.name)), t('{name} revoked', { name: tk.name })),
                    }),
                  },
                ]} />
              ),
            },
          ]}
          empty={<p className="data-none">{t('No tokens')}</p>}
        />
      </SettingsGroup>
      <SettingsGroup title={t('OAuth sign-ins')}>
        <DataTable label={t('OAuth sign-ins')} rows={agent.grants ?? []} search={false} pageSize={0} rowKey={g => g.id}
          columns={[
            { key: 'client', header: t('Client'), primary: true },
            ...(agent.grants?.some(g => g.limited) ? [{ key: 'limited', header: t('Allowed'), value: g => g.limited ? limits(g) : roleOf(agent.preset) } as Column<SignIn>] : []),
            { key: 'last_used', header: t('Last used'), render: g => g.last_used ? format.relative(g.last_used) : '—' },
            { key: 'expires', header: t('Expires'), phone: false, render: g => g.expires ? <time title={format.dateTime(g.expires)}>{format.relative(g.expires)}</time> : t('No end') },
            {
              key: 'actions', header: '', sortable: false, searchable: false, align: 'end', width: '110px', render: g => (
                <button type="button" className="button btn-sm danger" onClick={() => confirm({
                  title: t('End the sign-in of {client}?', { client: g.client }), consequence: t('The client has to sign in through the browser again.'), confirmLabel: t('Revoke'),
                  run: () => run(() => api.del(path + '/grants/' + encodeURIComponent(g.id)), t('Sign-in ended')),
                })}>{t('Revoke')}</button>
              ),
            },
          ]}
          empty={<p className="data-none">{t('No OAuth sign-ins')}</p>}
        />
      </SettingsGroup>
      <SettingsGroup title={t('SSH keys')} actions={<button type="button" className="button btn-sm" aria-expanded={form === 'key'} onClick={() => toggleForm('key')}><Icon name="plus" size="xs" /><span>{t('Add SSH key')}</span></button>}>
        <DataTable label={t('SSH keys')} rows={agent.ssh_keys ?? []} search={false} pageSize={0} rowKey={k => k.fingerprint}
          columns={[
            { key: 'fingerprint', header: t('Fingerprint'), primary: true, render: k => <Mono>{k.fingerprint}</Mono> },
            { key: 'comment', header: t('Comment'), render: k => k.comment || '—' },
            {
              key: 'actions', header: '', sortable: false, searchable: false, align: 'end', width: '110px', render: k => (
                <button type="button" className="button btn-sm danger" onClick={() => confirm({
                  title: t('Remove the key {fingerprint}?', { fingerprint: k.fingerprint }), consequence: t('Connections signed in with it close, and it no longer signs you in.'), confirmLabel: t('Remove key'),
                  run: () => run(() => api.del(path + '/ssh-keys', { query: { fingerprint: k.fingerprint } }), t('SSH key removed')),
                })}>{t('Remove')}</button>
              ),
            },
          ]}
          empty={<p className="data-none">{t('No SSH keys')}</p>}
        />
      </SettingsGroup>
    </SettingsPage>
  )

  return (
    <>
      <ObjectPage
        title={agent.display_name ?? agent.name}
        mark={<Mark icon="bot" size="lg" />}
        status={agent.disabled && <span className="pill-status neutral">{t('Disabled')}</span>}
        meta={<>{agent.display_name && <span>{agent.name}</span>}<span>{roleOf(agent.preset)}</span>{signedIn(agent) && <span>{signedIn(agent)}</span>}</>}
        actions={<>
          <button type="button" className="button" aria-expanded={form === 'enable'} onClick={able}><Icon name={agent.disabled ? 'check' : 'lock'} size="xs" /><span>{agent.disabled ? t('Enable') : t('Disable')}</span></button>
          <button type="button" className="button primary" aria-expanded={form === 'connect'} onClick={() => toggleForm('connect')}><Icon name="plug" size="xs" /><span>{t('Connect')}</span></button>
        </>}
        menu={[
          ...(records ? [{ label: t('Command records'), icon: 'scroll-text', onSelect: () => navigate(commandsOf({ actor: agent.actor })) }] : []),
          {
            label: t('Delete agent'), icon: 'trash', danger: true, onSelect: () => confirm({
              title: t('Delete {name}?', { name: agent.name }),
              consequence: t('Its tokens, sign-ins and keys stop working at once. What it did stays on record.'),
              confirmLabel: t('Delete agent'),
              run: async () => { await api.del(path); toast(t('{name} deleted', { name: agent.name })); onClose(); onChanged() },
            }),
          },
        ]}
        onClose={onClose}
        tabs={[
          { key: 'basic', label: t('Basic'), render: () => may },
          { key: 'machines', label: t('Authorised machines'), count: access.data?.machines.length, hidden: !others || audits, render: () => <AuthorisedMachines access={access.data} loading={access.loading} error={access.problem} /> },
          { key: 'credentials', label: t('Credentials'), count: (agent.tokens?.length ?? 0) + (agent.grants?.length ?? 0) + (agent.ssh_keys?.length ?? 0), render: () => credentials },
          { key: 'inputs', label: t('Input requests'), count: inputs.length, hidden: inputs.length === 0, render: () => <InputTable inputs={inputs} /> },
          { key: 'access-requests', label: t('Access requests'), count: requests.length, hidden: requests.length === 0, render: () => <AccessRequestTable requests={requests} /> },
          { key: 'runs', label: t('Agent runs'), count: runs.length, hidden: runs.length === 0, render: () => <RunTable runs={runs} /> },
        ]}
      />
      {edited && <EditAgent agent={agent} part={edited} onClose={closeForm} onSaved={() => { closeForm(); onChanged(); void access.reload() }} />}
      {form === 'vault' && <OpenVault agent={agent} onClose={closeForm} onOpened={() => { closeForm(); void vault.reload() }} />}
      {form === 'enable' && <EnableAgent agent={agent.name} onClose={closeForm} onEnabled={() => { closeForm(); onChanged() }} />}
      {form === 'connect' && <ConnectClient agent={agent.name} onClose={closeForm} onMade={onChanged} />}
      {form === 'token' && <NewToken agent={agent.name} onClose={closeForm} onMade={onChanged} />}
      {token && <EditToken token={token} onClose={closeToken} onSaved={() => { closeToken(); onChanged() }} />}
      {form === 'key' && <KeyDialog path={path + '/ssh-keys'} onClose={closeForm} onAdded={() => { closeForm(); onChanged() }} />}
      {confirmDialog}
    </>
  )
}

// commandsOf is the list of command records narrowed to what q names, for whoever may read it.
const commandsOf = (q: Record<string, string>) => href('/commands?' + new URLSearchParams(q).toString())
const readsCommands = 'sessions:read|machines:ssh'

type Run = { run: string; reason: string; first: string; last: string; entries: AuditEntry[] }

// useRuns are an agent's recent runs, the newest first, from the entries of the operation log that say which run
// they belong to.
function useRuns(actor: string): Run[] {
  const reads = useCan('status:read')
  const log = useResource<{ entries: AuditEntry[] }>(reads ? '/audit' : null, { query: { actor, limit: 1000 } })
  return useMemo(() => {
    const runs = new Map<string, Run>()
    for (const e of log.data?.entries ?? []) {
      if (!e.run) continue
      const r = runs.get(e.run)
      if (r) { r.first = e.time; r.reason ||= e.reason ?? ''; r.entries.push(e) } else runs.set(e.run, { run: e.run, reason: e.reason ?? '', first: e.time, last: e.time, entries: [e] })
    }
    return [...runs.values()]
  }, [log.data])
}

function RunTable({ runs }: { runs: Run[] }) {
  const { t, format } = useI18n()
  const words = useEntryWords()
  const records = useCan(readsCommands)
  return (
    <DataTable label={t('Agent runs')} rows={runs} search={false} pageSize={20} rowKey={r => r.run}
      columns={[
        { key: 'run', header: t('Agent run'), primary: true, render: r => <span className="nowrap"><Mono>{r.run}</Mono></span> },
        { key: 'reason', header: t('Reason'), className: 'cell-line', value: r => r.reason },
        { key: 'entries', header: t('Actions'), align: 'end', value: r => r.entries.length },
        { key: 'first', header: t('Started'), render: r => <Moment at={r.first} /> },
      ]}
      expand={r => (
        <>
          <table className="mini-table"><tbody>
            {[...r.entries].reverse().slice(0, 50).map(e => (
              <tr key={e.seq}><td className="nowrap muted-text">{format.time(e.time)}</td><td>{auditText(t, e.action) || <code>{e.action}</code>}</td><td>{words(e).name}</td></tr>
            ))}
          </tbody></table>
          {records && <p><Link className="button btn-sm" href={commandsOf({ run: r.run, from: new Date(Date.parse(r.first) - 3600_000).toISOString() })}><Icon name="scroll-text" size="xs" /><span>{t('Command records')}</span></Link></p>}
        </>
      )}
    />
  )
}
