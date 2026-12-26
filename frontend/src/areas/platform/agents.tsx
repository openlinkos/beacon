// Agents: people can authorise an agent to take over their work. Everyone's, or one's own (GET /agents); a row
// opens the agent's page (/agents/:name): what it may do, the machines it may use, what it signs in with (tokens,
// OAuth sign-ins and SSH keys) and its recent runs, from its entries in the operation log. What it may do is
// changed in a dialog. A new agent is made in one, which asks how it connects: an MCP client signs in through the
// browser and gets no token; a script gets one, its secret shown once in the same dialog.
import { useMemo, useState } from 'react'
import type { FormEvent, ReactNode } from 'react'
import { Icon } from '../../icons'
import { api, ApiError, errorText, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { useOpen } from '../../lib/panels'
import { bothNames } from '../../lib/people'
import { href, Link, navigate } from '../../lib/router'
import { useCan, useMe } from '../../lib/session'
import { machineAccessText, scopesText } from '../../lib/words'
import { Card, DataTable, Dialog, EmptyState, Field, FormProblem, Mark, Moment, Mono, ObjectPage, PageHeader, toast, useConfirm, useDraft, Who } from '../../ui'
import type { Column } from '../../ui'
import { KeyDialog } from './account'
import { CallbackFact } from './activity-callback'
import type { Callback } from './activity-callback'
import type { AuditEntry } from './entries'
import { InputTable, useInputs } from './inputs'
import { useEntryWords } from './logs'
import { auditText, timelineOf } from './timeline'
import { useSignInAgain } from './twofactor'
import { AuthorisedMachines, MachinesCell, NamedMark, Once, useAccess, SettingsGroup, SettingsPage } from './parts'

type Key = { key: string; fingerprint: string; comment?: string; added?: string; via?: string }
type AgentToken = { name: string; created: string; expires: string; lifetime: string; renewed?: string }
type Grant = { id: string; client: string; preset: string; machine_summary?: string; created: string; last_used?: string; expires: string }
export type Agent = {
  name: string; owner: string; actor: string; preset: string; wanted: string[]; scopes: string[]
  machine_access: string; machines?: string[]; machine_summary: string
  ssh_keys?: Key[]; tokens?: AgentToken[]; grants?: Grant[]; client?: string; created: string; created_by?: string
  version: number; disabled?: boolean; callback?: Callback
}
type Created = { agent: Agent; token?: AgentToken; secret?: string; snippets?: { key: string; title: string; text: string }[] }
type Person = { username: string; display_name: string; role: string }
type Machine = { name: string; critical?: boolean }

// presetsOf are the presets an agent may have, by its owner's role, the weakest first.
const presetsOf: Record<string, string[]> = {
  viewer: ['readonly'], auditor: ['readonly', 'auditor'], oncall: ['readonly', 'oncall'], operator: ['readonly', 'oncall', 'operator'],
  owner: ['readonly', 'auditor', 'oncall', 'operator', 'owner'],
}

// presetFor is the preset a new agent of a person with role starts with: the strongest but the owner's, which is chosen on purpose.
const presetFor = (role?: string) => role === 'viewer' ? 'readonly' : role === 'auditor' || role === 'oncall' ? role : 'operator'

function usePresetName() {
  const { t } = useI18n()
  return (p: string) => ({ readonly: t('Read only'), auditor: t('Auditor'), oncall: t('User'), operator: t('Operator'), owner: t('Owner'), custom: t('Custom') } as Record<string, string>)[p] ?? p
}

function MachinesPicker({ access, machines, onChange }: { access: string; machines: string[]; onChange: (access: string, machines: string[]) => void }) {
  const { t } = useI18n()
  const list = useResource<{ machines: Machine[] }>('/machines')
  return (
    <div className="admin-form">
      <div className="choice-list">
        <label className="choice"><input type="radio" checked={access === 'none'} onChange={() => onChange('none', [])} /><span>{t('No machines')}</span></label>
        <label className="choice"><input type="radio" checked={access === 'all'} onChange={() => onChange('all', [])} /><span>{t('All machines, including machines added later')}</span></label>
        <label className="choice"><input type="radio" checked={access === 'named'} onChange={() => onChange('named', machines)} /><span>{t('Selected machines')}</span></label>
      </div>
      {access === 'named' && (
        <div className="member-list">
          {(list.data?.machines ?? []).map(m => (
            <label key={m.name} className="choice">
              <input type="checkbox" checked={machines.includes(m.name)} onChange={e => onChange(access, e.target.checked ? [...machines, m.name] : machines.filter(x => x !== m.name))} />
              <span><Mono>{m.name}</Mono>{m.critical && <span className="state-pill" data-tone="warning">{t('Core')}</span>}</span>
            </label>
          ))}
          {list.data && list.data.machines.length === 0 && <p className="field-help">{t('No machines')}</p>}
        </div>
      )}
    </div>
  )
}

function accessBody(access: string, machines: string[]) {
  return access === 'none' ? { machine_access: 'named', machines: [] } : { machine_access: access, machines }
}

// SecretDialog shows a token's secret, once, with the commands that use it.
function SecretDialog({ created, onClose }: { created: Created; onClose: () => void }) {
  const { t } = useI18n()
  return (
    <Dialog wide title={t('Token for {name}', { name: created.agent.name })} onClose={onClose} footer={<button type="button" className="button primary" onClick={onClose}>{t('Done')}</button>}>
      <Once note={t('Shown only now. Put it where the agent reads it.')} value={created.secret ?? ''}>
        {created.snippets?.map(s => (
          <div key={s.key} className="field">
            <span>{s.title}</span>
            <pre className="mono-block">{s.text}</pre>
          </div>
        ))}
      </Once>
    </Dialog>
  )
}

function ExpirySelect({ id, value, onChange }: { id: string; value: string; onChange: (v: string) => void }) {
  const { t } = useI18n()
  return (
    <select id={id} value={value} onChange={e => onChange(e.target.value)}>
      {['30d', '90d', '365d'].map(d => <option key={d} value={d}>{t('{count} days', { count: parseInt(d, 10) })}</option>)}
    </select>
  )
}

// NewToken makes another token of an agent, one of agents when none is given, and then shows its secret.
export function NewToken({ agent, agents = [], onClose, onMade }: { agent?: string; agents?: string[]; onClose: () => void; onMade: () => void }) {
  const { t } = useI18n()
  const [whose, setWhose] = useState(agent ?? agents[0] ?? '')
  const [expires, setExpires] = useState('90d')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [created, setCreated] = useState<Created | null>(null)
  const again = useSignInAgain('token')

  async function make(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      setCreated(await again.run(() => api.post<Created>('/agents/' + encodeURIComponent(whose) + '/tokens', { expires })))
      onMade()
    } catch (err) {
      setError(again.problem(err))
    } finally {
      setBusy(false)
    }
  }

  if (created) return <SecretDialog created={created} onClose={onClose} />
  return (
    <Dialog title={t('New token')} onClose={onClose}
      footer={(
        <>
          <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
          <button type="submit" form="token-form" className="button primary" disabled={busy || !whose}>{t('Make the token')}</button>
        </>
      )}>
      <form id="token-form" className="admin-form" onSubmit={e => void make(e)}>
        {error && <p className="operation-error" role="alert">{error}</p>}
        {!agent && (
          <Field label={t('Agent')} htmlFor="token-agent" help={t('A machine or script gets its token from beacon enroll or beacon token create on the host.')}>
            <select id="token-agent" value={whose} onChange={e => setWhose(e.target.value)} required>
              {agents.map(a => <option key={a} value={a}>{a}</option>)}
            </select>
          </Field>
        )}
        <Field label={t('Token expires after')} htmlFor="token-expires"><ExpirySelect id="token-expires" value={expires} onChange={setExpires} /></Field>
        {again.fields}
      </form>
    </Dialog>
  )
}

// AgentTable is the list of agents: everyone's, or one person's, on that person's page.
export function AgentTable({ agents, loading, error, all, action, active }: { agents?: Agent[]; loading?: boolean; error?: string; all?: boolean; action?: ReactNode; active?: string }) {
  const { t, format } = useI18n()
  const presetName = usePresetName()
  const columns: Column<Agent>[] = [
    { key: 'name', header: t('Agent'), primary: true, width: '26%', render: a => <NamedMark icon="bot" name={a.name} sub={a.client}>{a.disabled && <span className="pill-status neutral">{t('Disabled')}</span>}</NamedMark> },
    ...(all ? [{ key: 'owner', header: t('Owner'), render: a => <Who name={a.owner} /> } as Column<Agent>] : []),
    { key: 'preset', header: t('Preset'), width: '120px', value: a => presetName(a.preset) },
    { key: 'machines', header: t('Machines'), width: '24%', phone: false, value: a => machineAccessText(t, a.machine_access, a.machines), render: a => <MachinesCell access={a.machine_access} machines={a.machines} /> },
    { key: 'credentials', header: t('Credentials'), phone: false, value: a => (a.tokens?.length ?? 0) + (a.grants?.length ?? 0), render: a => t('{tokens} tokens, {grants} sign-ins', { tokens: a.tokens?.length ?? 0, grants: a.grants?.length ?? 0 }) },
    { key: 'created', header: t('Created'), width: '150px', render: a => <span className="nowrap">{format.date(a.created)}</span>, phone: false },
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

export function AgentsPage({ selected }: { selected?: string }) {
  const { t } = useI18n()
  const me = useMe()
  const admin = useCan('accounts:write') && me.kind !== 'agent'
  const agents = useResource<{ agents: Agent[] }>('/agents', { interval: 60_000 })
  const people = useResource<{ users: Person[] }>(admin ? '/users' : null)
  const [creating, toggleCreating, closeCreating] = useOpen()
  const open = selected ? agents.data?.agents.find(a => a.name === selected) : undefined
  const close = () => navigate(href('/agents') + location.search)
  const newButton = me.kind === 'person' && (
    <button type="button" className="button primary" aria-expanded={!!creating} onClick={() => toggleCreating()}>
      <Icon name="plus" size="xs" /><span>{t('New agent')}</span>
    </button>
  )

  return (
    <div className="page-stack">
      <PageHeader title={t('Agents')} actions={newButton} />
      <AgentTable all agents={agents.data?.agents} loading={agents.loading} error={agents.error && errorText(agents.error)} action={newButton} active={selected} />
      {open && <AgentPage key={open.name} agent={open} onClose={close} onChanged={() => void agents.reload()} />}
      {selected && agents.data && !open && (
        <ObjectPage title={selected} onClose={close}>
          <EmptyState icon="search" title={t('No agent called {name}', { name: selected })} />
        </ObjectPage>
      )}
      {creating && (
        <NewAgent people={admin ? people.data?.users ?? [] : undefined} onClose={closeCreating} onMade={() => agents.reload()}
          onDone={name => { closeCreating(); navigate(href('/agents/' + encodeURIComponent(name))) }} />
      )}
    </div>
  )
}

// NewAgent makes an agent: one's own or, for an administrator, that of any of people. The secret of one that
// connects with a token is shown in its place, and the agent's page comes after.
function NewAgent({ people, onClose, onMade, onDone }: { people?: Person[]; onClose: () => void; onMade: () => Promise<void> | void; onDone: (name: string) => void }) {
  const { t } = useI18n()
  const me = useMe()
  const [form, setForm] = useState({
    name: '', owner: me.username ?? '', preset: presetFor(me.role),
    connects: 'browser', expires: '90d', access: 'none', machines: [] as string[],
  })
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [created, setCreated] = useState<Created | null>(null)
  const again = useSignInAgain('agent')
  const roleOf = (owner: string) => (owner === me.username ? me.role : people?.find(p => p.username === owner)?.role) ?? 'viewer'
  const role = roleOf(form.owner)

  async function create(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      const out = await again.run(() => api.post<Created>('/agents', {
        name: form.name.trim(), owner: form.owner, preset: form.preset,
        expires: form.connects === 'token' ? form.expires : undefined, ...accessBody(form.access, form.machines),
      }))
      await onMade()
      if (out.secret) setCreated(out)
      else onDone(out.agent.name)
    } catch (err) {
      setError(err instanceof ApiError && err.code === 'agent.exists' ? t('An agent with this name exists.') : again.problem(err))
    } finally {
      setBusy(false)
    }
  }

  if (created) return <SecretDialog created={created} onClose={() => onDone(created.agent.name)} />
  return (
    <Dialog title={t('New agent')} onClose={onClose}
      footer={(
        <>
          <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
          <button type="submit" form="agent-form" className="button primary" disabled={busy || !form.name.trim()}>{t('Make the agent')}</button>
        </>
      )}>
      <form id="agent-form" className="admin-form" onSubmit={e => void create(e)}>
        {error && <p className="operation-error" role="alert">{error}</p>}
        <Field label={t('Name')} help={t('2 to 40 lower-case letters, digits, dots, dashes or underscores')} htmlFor="agent-name">
          <input id="agent-name" value={form.name} onChange={e => setForm({ ...form, name: e.target.value.toLowerCase() })} required maxLength={40} autoFocus autoComplete="off" spellCheck={false} />
        </Field>
        {people && (
          <Field label={t('Owner')} htmlFor="agent-owner">
            <select id="agent-owner" value={form.owner} onChange={e => {
              const next = roleOf(e.target.value)
              setForm({ ...form, owner: e.target.value, preset: presetsOf[next]?.includes(form.preset) ? form.preset : presetFor(next) })
            }}>
              {people.map(p => <option key={p.username} value={p.username}>{bothNames(p)}</option>)}
            </select>
          </Field>
        )}
        <Field label={t('How it connects')} htmlFor="agent-connects">
          <div className="choice-list" id="agent-connects">
            <label className="choice"><input type="radio" checked={form.connects === 'browser'} onChange={() => setForm({ ...form, connects: 'browser' })} /><span>{t('MCP client')}</span></label>
            <label className="choice"><input type="radio" checked={form.connects === 'token'} onChange={() => setForm({ ...form, connects: 'token' })} /><span>{t('Token')}</span></label>
          </div>
        </Field>
        {form.connects === 'token' && (
          <Field label={t('Token expires after')} htmlFor="agent-expires"><ExpirySelect id="agent-expires" value={form.expires} onChange={expires => setForm({ ...form, expires })} /></Field>
        )}
        <PresetField role={role} value={form.preset} onChange={preset => setForm({ ...form, preset })} />
        <Field label={t('Machines')} htmlFor="agent-machines">
          <MachinesPicker access={form.access} machines={form.machines} onChange={(access, machines) => setForm({ ...form, access, machines })} />
        </Field>
        {again.fields}
      </form>
    </Dialog>
  )
}

// PresetField chooses what an agent may do, no more than its owner's role; custom stays where it is.
function PresetField({ role, value, custom, onChange }: { role?: string; value: string; custom?: boolean; onChange: (v: string) => void }) {
  const { t } = useI18n()
  const presetName = usePresetName()
  const offered = presetsOf.owner.filter(p => p === value || (presetsOf[role ?? 'operator'] ?? presetsOf.viewer).includes(p))
  return (
    <Field label={t('Preset')} htmlFor="agent-preset">
      <select id="agent-preset" value={value} onChange={e => onChange(e.target.value)}>
        {[...offered, ...(custom ? ['custom'] : [])].map(p => <option key={p} value={p}>{presetName(p)}</option>)}
      </select>
    </Field>
  )
}

// EditAgent changes what an agent may do, within its owner's role, and the machines it may use.
function EditAgent({ agent, onClose, onSaved }: { agent: Agent; onClose: () => void; onSaved: () => void }) {
  const { t } = useI18n()
  const me = useMe()
  const owner = useResource<Person>(agent.owner === me.username ? null : '/users/' + encodeURIComponent(agent.owner))
  const role = agent.owner === me.username ? me.role : owner.data?.role
  const presetName = usePresetName()
  const draft = useDraft({
    preset: agent.preset, reach: { access: agent.machine_access === 'all' ? 'all' : agent.machines?.length ? 'named' : 'none', machines: agent.machines ?? [] },
  }, agent.version)
  const { value: { preset, reach }, own, set } = draft
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const again = useSignInAgain('agent-edit')

  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      await again.run(() => draft.save((_, version) => api.patch('/agents/' + encodeURIComponent(agent.name), {
        if_version: version, preset: own.preset, ...(own.reach && accessBody(own.reach.access, own.reach.machines)),
      })))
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
          preset: [t('Preset'), presetName],
          reach: [t('Machines'), r => (r.access === 'all' ? t('All machines') : r.access === 'none' ? t('No machines') : r.machines.join(t(', ')))],
        }} />
        <PresetField role={role} value={preset} custom={agent.preset === 'custom'} onChange={p => set({ preset: p })} />
        <Field label={t('Machines')} htmlFor="agent-machines">
          <MachinesPicker access={reach.access} machines={reach.machines} onChange={(access, machines) => set({ reach: { access, machines } })} />
        </Field>
        {again.fields}
      </form>
    </Dialog>
  )
}

function AgentPage({ agent, onClose, onChanged }: { agent: Agent; onClose: () => void; onChanged: () => void }) {
  const { t, format } = useI18n()
  const me = useMe()
  const presetName = usePresetName()
  const [confirm, confirmDialog] = useConfirm()
  const [form, toggleForm, closeForm] = useOpen<'edit' | 'token' | 'key'>()
  const path = '/agents/' + encodeURIComponent(agent.name)
  const others = useCan('machines:write') && me.kind === 'person' // who may ask what somebody else's access comes to
  const people = useCan('accounts:write') && me.kind !== 'agent'
  const calls = useCan('config:write') && me.kind !== 'agent' // who may have Beacon call an address
  const access = useAccess(others ? 'agent:' + agent.name : null)
  const runs = useRuns(agent.actor)
  const inputs = useInputs(agent.name)

  async function run(fn: () => Promise<unknown>, done: string) {
    try { await fn(); toast(done); onChanged() } catch (err) { toast(errorText(err), 'danger') }
  }

  const editButton = <button type="button" className="button primary" aria-expanded={form === 'edit'} onClick={() => toggleForm('edit')}><Icon name="edit" size="xs" /><span>{t('Edit')}</span></button>
  const basic = (
    <Card>
      <dl className="facts">
        <div><dt>{t('Owner')}</dt><dd>{people ? <Link href={href('/people/' + encodeURIComponent(agent.owner))}><Who name={agent.owner} /></Link> : <Who name={agent.owner} />}</dd></div>
        <div><dt>{t('Created')}</dt><dd>{format.date(agent.created)}{agent.created_by ? ' · ' + agent.created_by : ''}</dd></div>
        <div className="fact-wide"><dt>{t('May do now')}</dt><dd>{agent.scopes.length
          ? <ul className="fact-list">{scopesText(t, agent.scopes).map(w => <li key={w}>{w}</li>)}</ul>
          : t('Nothing: its owner\'s role allows none of it')}</dd></div>
        <CallbackFact agent={agent.name} callback={agent.callback} may={calls} onChanged={onChanged} />
      </dl>
    </Card>
  )
  const machines = others
    ? <AuthorisedMachines access={access.data} loading={access.loading} error={access.problem} />
    : (
      <Card>
        {agent.machine_access === 'named' && agent.machines?.length
          ? <p className="tag-list">{agent.machines.map(m => <Link key={m} href={href('/machines/' + encodeURIComponent(m))}>{m}</Link>)}</p>
          : <p>{machineAccessText(t, agent.machine_access, agent.machines)}</p>}
      </Card>
    )
  const credentials = (
    <SettingsPage>
      <SettingsGroup title={t('Tokens')} actions={<button type="button" className="button btn-sm" aria-expanded={form === 'token'} onClick={() => toggleForm('token')}><Icon name="plus" size="xs" /><span>{t('New token')}</span></button>}>
        <DataTable label={t('Tokens')} rows={agent.tokens ?? []} search={false} pageSize={0} rowKey={tk => tk.name}
          columns={[
            { key: 'name', header: t('Token'), primary: true, render: tk => <Mono>{tk.name}</Mono> },
            { key: 'created', header: t('Created'), render: tk => format.date(tk.created), phone: false },
            { key: 'expires', header: t('Expires'), render: tk => <time title={format.dateTime(tk.expires)}>{format.relative(tk.expires)}</time> },
            { key: 'renewed', header: t('Renewed'), render: tk => tk.renewed ? format.relative(tk.renewed) : '—', phone: false },
            {
              key: 'actions', header: '', sortable: false, searchable: false, align: 'end', width: '110px', render: tk => (
                <button type="button" className="button btn-sm danger" onClick={() => confirm({
                  title: t('Revoke {name}?', { name: tk.name }), consequence: t('Requests with it are refused from now on and what it has open on machines closes.'), confirmLabel: t('Revoke token'),
                  run: () => run(() => api.del('/tokens/' + encodeURIComponent(tk.name)), t('{name} revoked', { name: tk.name })),
                })}>{t('Revoke')}</button>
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
            { key: 'preset', header: t('Allowed'), value: g => presetName(g.preset) },
            { key: 'last_used', header: t('Last used'), render: g => g.last_used ? format.relative(g.last_used) : '—' },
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
        title={agent.name}
        mark={<Mark icon="bot" size="lg" />}
        status={agent.disabled && <span className="pill-status neutral">{t('Disabled')}</span>}
        meta={<><span>{presetName(agent.preset)}</span>{agent.client && <span>{agent.client}</span>}</>}
        actions={editButton}
        menu={[
          { label: t('Timeline'), icon: 'calendar-clock', onSelect: () => navigate(timelineOf({ actor: agent.actor })) },
          {
            label: agent.disabled ? t('Enable') : t('Disable'), icon: agent.disabled ? 'check' : 'lock', onSelect: () => agent.disabled
              ? void run(() => api.patch(path, { disabled: false }), t('{name} enabled', { name: agent.name }))
              : confirm({
                title: t('Disable {name}?', { name: agent.name }),
                consequence: t('What it has open closes and its jobs stop. Enable it to undo this.'),
                confirmLabel: t('Disable'),
                run: async () => { await api.patch(path, { disabled: true }); toast(t('{name} disabled', { name: agent.name })); onChanged() },
              }),
          },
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
          { key: 'basic', label: t('Basic'), render: () => basic },
          { key: 'machines', label: t('Authorised machines'), count: access.data?.machines.length ?? (others ? undefined : agent.machines?.length), render: () => machines },
          { key: 'credentials', label: t('Credentials'), count: (agent.tokens?.length ?? 0) + (agent.grants?.length ?? 0) + (agent.ssh_keys?.length ?? 0), render: () => credentials },
          { key: 'inputs', label: t('Input requests'), count: inputs.length, hidden: inputs.length === 0, render: () => <InputTable inputs={inputs} /> },
          { key: 'runs', label: t('Agent runs'), count: runs.length, hidden: runs.length === 0, render: () => <RunTable runs={runs} /> },
        ]}
      />
      {form === 'edit' && <EditAgent agent={agent} onClose={closeForm} onSaved={() => { closeForm(); onChanged(); void access.reload() }} />}
      {form === 'token' && <NewToken agent={agent.name} onClose={closeForm} onMade={onChanged} />}
      {form === 'key' && <KeyDialog path={path + '/ssh-keys'} onClose={closeForm} onAdded={() => { closeForm(); onChanged() }} />}
      {confirmDialog}
    </>
  )
}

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
  // the run's window, a second wider at each end
  const span = (r: Run) => ({ from: new Date(Date.parse(r.first) - 1000).toISOString(), to: new Date(Date.parse(r.last) + 1000).toISOString() })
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
          <p><Link className="button btn-sm" href={timelineOf({ run: r.run, ...span(r) })}><Icon name="calendar-clock" size="xs" /><span>{t('Timeline')}</span></Link></p>
        </>
      )}
    />
  )
}
