// Agents: programs that act for a person. A table page (GET /agents) with a drawer per agent
// (/agents/:name, GET /agents/{name}): its preset and what it may do now, its machines, its tokens,
// OAuth sign-ins and SSH keys. Making one asks how it connects: an MCP client that signs in through the
// browser gets no token; a script gets a token, its secret shown once with the commands that use it.
import { useMemo, useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { api, ApiError, errorText, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { href, navigate } from '../../lib/router'
import { useCan, useMe } from '../../lib/session'
import { machineAccessText, scopesText } from '../../lib/words'
import { copyText, DataTable, Drawer, EmptyState, Field, Menu, Modal, Mono, PageHeader, toast, useConfirm } from '../../ui'
import type { Column } from '../../ui'

type Key = { key: string; fingerprint: string; comment?: string; added?: string; via?: string }
type AgentToken = { name: string; created: string; expires: string; lifetime: string; renewed?: string }
type Grant = { id: string; client: string; preset: string; machine_summary?: string; created: string; last_used?: string; expires: string }
type Agent = {
  name: string; owner: string; actor: string; preset: string; wanted: string[]; scopes: string[]
  machine_access: string; machines?: string[]; machine_summary: string
  ssh_keys?: Key[]; tokens?: AgentToken[]; grants?: Grant[]; client?: string; created: string; created_by?: string
}
type Created = { agent: Agent; token?: AgentToken; secret?: string; snippets?: { key: string; title: string; text: string }[] }
type Person = { username: string; display_name: string; role: string }
type Machine = { name: string; critical?: boolean }

const rank: Record<string, number> = { viewer: 0, oncall: 1, operator: 2, owner: 3 }
const presetFloor: Record<string, number> = { readonly: 0, oncall: 1, operator: 2 }

function usePresetName() {
  const { t } = useI18n()
  return (p: string) => ({ readonly: t('Read only'), oncall: t('On call'), operator: t('Operator'), custom: t('Custom') } as Record<string, string>)[p] ?? p
}

function MachinesPicker({ access, machines, onChange }: { access: string; machines: string[]; onChange: (access: string, machines: string[]) => void }) {
  const { t } = useI18n()
  const list = useResource<{ machines: Machine[] }>('/machines')
  return (
    <div className="admin-form">
      <div className="choice-list">
        <label className="choice"><input type="radio" checked={access === 'none'} onChange={() => onChange('none', [])} /><span>{t('No machines')}</span></label>
        <label className="choice"><input type="radio" checked={access === 'all'} onChange={() => onChange('all', machines.filter(m => list.data?.machines.find(x => x.name === m)?.critical))} /><span>{t('All machines except core ones, including ones added later')}</span></label>
        <label className="choice"><input type="radio" checked={access === 'named'} onChange={() => onChange('named', machines)} /><span>{t('Selected machines')}</span></label>
      </div>
      {access === 'none' && <p className="field-help">{t('An agent reaches no machine until you choose some here or an access rule names it.')}</p>}
      {access !== 'none' && (
        <div className="member-list">
          {(list.data?.machines ?? []).filter(m => access === 'named' || m.critical).map(m => (
            <label key={m.name} className="choice">
              <input type="checkbox" checked={machines.includes(m.name)} onChange={e => onChange(access, e.target.checked ? [...machines, m.name] : machines.filter(x => x !== m.name))} />
              <span><Mono>{m.name}</Mono>{m.critical && <span className="state-pill" data-tone="warning">{t('Core')}</span>}</span>
            </label>
          ))}
          {list.data && list.data.machines.length === 0 && <p className="field-help">{t('There are no machines available to select.')}</p>}
        </div>
      )}
    </div>
  )
}

function accessBody(access: string, machines: string[]) {
  return access === 'none' ? { machine_access: 'named', machines: [] } : { machine_access: access, machines }
}

function SecretModal({ created, onClose }: { created: Created | null; onClose: () => void }) {
  const { t } = useI18n()
  return (
    <Modal open={created !== null} title={t('Token for {name}', { name: created?.agent.name ?? '' })} onClose={onClose} wide footer={<button type="button" className="button primary" onClick={onClose}>{t('Done')}</button>}>
      {created?.secret && (
        <div className="admin-form">
          <p>{t('The token is shown only now; Beacon keeps only its hash. Put it where the agent reads it.')}</p>
          <Mono>{created.secret}</Mono>
          <button type="button" className="button btn-sm" onClick={() => void copyText(created.secret ?? '', t('Copied'), true)}><Icon name="copy" size="xs" /><span>{t('Copy')}</span></button>
          {created.snippets?.map(s => (
            <div key={s.key} className="field">
              <span>{s.title}</span>
              <pre className="code-card-body"><code>{s.text}</code></pre>
            </div>
          ))}
        </div>
      )}
    </Modal>
  )
}

export function AgentsPage({ selected }: { selected?: string }) {
  const { t, format } = useI18n()
  const me = useMe()
  const admin = useCan('accounts:write') && me.kind !== 'agent'
  const presetName = usePresetName()
  const agents = useResource<{ agents: Agent[] }>('/agents', { interval: 60_000 })
  const people = useResource<{ users: Person[] }>(admin ? '/users' : null)
  const [creating, setCreating] = useState<{ name: string; owner: string; preset: string; connects: string; expires: string; access: string; machines: string[] } | null>(null)
  const [created, setCreated] = useState<Created | null>(null)
  const [error, setError] = useState('')
  const open = selected ? agents.data?.agents.find(a => a.name === selected) : undefined
  const ownerRole = (owner: string) => (owner === me.username ? me.role : people.data?.users.find(p => p.username === owner)?.role) ?? 'viewer'

  async function create(e: FormEvent) {
    e.preventDefault()
    if (!creating) return
    setError('')
    try {
      const out = await api.post<Created>('/agents', {
        name: creating.name.trim(), owner: creating.owner, preset: creating.preset,
        expires: creating.connects === 'token' ? creating.expires : undefined, ...accessBody(creating.access, creating.machines),
      })
      setCreating(null)
      await agents.reload()
      if (out.secret) setCreated(out)
      else navigate(href('/agents/' + encodeURIComponent(out.agent.name)))
    } catch (err) {
      setError(err instanceof ApiError && err.code === 'agent.exists' ? t('An agent with this name exists.') : errorText(err))
    }
  }

  const columns: Column<Agent>[] = [
    { key: 'name', header: t('Agent'), primary: true, render: a => <span className="group-name"><strong>{a.name}</strong>{a.client && <small>{a.client}</small>}</span> },
    { key: 'owner', header: t('Owner'), width: '140px' },
    { key: 'preset', header: t('Preset'), width: '120px', value: a => presetName(a.preset) },
    { key: 'machines', header: t('Machines'), phone: false, value: a => machineAccessText(t, a.machine_access, a.machines) },
    { key: 'credentials', header: t('Credentials'), phone: false, value: a => (a.tokens?.length ?? 0) + (a.grants?.length ?? 0), render: a => t('{tokens} tokens, {grants} sign-ins', { tokens: a.tokens?.length ?? 0, grants: a.grants?.length ?? 0 }) },
    { key: 'created', header: t('Created'), width: '130px', render: a => format.date(a.created), phone: false },
  ]
  const newButton = me.kind === 'person' && (
    <button type="button" className="button primary" onClick={() => { setError(''); setCreating({ name: '', owner: me.username ?? '', preset: me.role === 'viewer' ? 'readonly' : me.role === 'oncall' ? 'oncall' : 'operator', connects: 'browser', expires: '90d', access: 'none', machines: [] }) }}>
      <Icon name="plus" size="xs" /><span>{t('New agent')}</span>
    </button>
  )
  const role = creating ? ownerRole(creating.owner) : 'viewer'

  return (
    <div className="page-stack">
      <PageHeader title={t('Agents')} subtitle={t('Programs that act for a person, never beyond that person\'s role: Claude Code, Codex, the on-call harness, a CI job.')} actions={newButton} />
      <DataTable
        label={t('Agents')}
        rows={agents.data?.agents}
        loading={agents.loading}
        error={agents.error && errorText(agents.error)}
        columns={columns}
        rowKey={a => a.name}
        urlState
        defaultSort={{ key: 'name', dir: 'asc' }}
        searchPlaceholder={t('Search agents')}
        onRowClick={a => navigate(href('/agents/' + encodeURIComponent(a.name)) + location.search)}
        activeKey={selected}
        empty={<EmptyState icon="bot" title={t('No agents yet.')} action={newButton}>{t('Connect Claude Code or Codex from the MCP page, or make an agent with a token for a script.')}</EmptyState>}
      />
      {open && <AgentDrawer agent={open} onClose={() => navigate(href('/agents') + location.search)} onChanged={() => void agents.reload()} onSecret={setCreated} />}
      <Modal
        open={creating !== null}
        title={t('New agent')}
        onClose={() => setCreating(null)}
        wide
        footer={(
          <>
            <button type="button" className="button" onClick={() => setCreating(null)}>{t('Cancel')}</button>
            <button type="submit" form="agent-form" className="button primary" disabled={!creating?.name.trim()}>{t('Make the agent')}</button>
          </>
        )}
      >
        {creating && (
          <form id="agent-form" className="admin-form" onSubmit={e => void create(e)}>
            {error && <p className="operation-error" role="alert">{error}</p>}
            <div className="form-grid">
              <Field label={t('Name')} help={t('2 to 40 lower-case letters, digits, dots, dashes and underscores; the audit log names it with its owner.')} htmlFor="agent-name">
                <input id="agent-name" value={creating.name} onChange={e => setCreating({ ...creating, name: e.target.value.toLowerCase() })} required maxLength={40} autoFocus />
              </Field>
              {admin && (
                <Field label={t('Owner')} htmlFor="agent-owner">
                  <select id="agent-owner" value={creating.owner} onChange={e => setCreating({ ...creating, owner: e.target.value })}>
                    {(people.data?.users ?? []).map(p => <option key={p.username} value={p.username}>{p.display_name || p.username}</option>)}
                  </select>
                </Field>
              )}
            </div>
            <Field label={t('How it connects')} htmlFor="agent-connects">
              <div className="choice-list" id="agent-connects">
                <label className="choice"><input type="radio" checked={creating.connects === 'browser'} onChange={() => setCreating({ ...creating, connects: 'browser' })} /><span>{t('An MCP client that signs in through the browser (Claude Code, Codex): no token')}</span></label>
                <label className="choice"><input type="radio" checked={creating.connects === 'token'} onChange={() => setCreating({ ...creating, connects: 'token' })} /><span>{t('A script or CI job: a token, shown once')}</span></label>
              </div>
            </Field>
            {creating.connects === 'token' && (
              <Field label={t('Token expires after')} htmlFor="agent-expires">
                <select id="agent-expires" value={creating.expires} onChange={e => setCreating({ ...creating, expires: e.target.value })}>
                  {['30d', '90d', '365d'].map(d => <option key={d} value={d}>{t('{count} days', { count: parseInt(d, 10) })}</option>)}
                </select>
              </Field>
            )}
            <Field label={t('Preset')} htmlFor="agent-preset">
              <select id="agent-preset" value={creating.preset} onChange={e => setCreating({ ...creating, preset: e.target.value })}>
                {Object.keys(presetFloor).filter(p => presetFloor[p] <= Math.min(rank[role] ?? 0, 2)).map(p => <option key={p} value={p}>{presetName(p)}</option>)}
              </select>
            </Field>
            <Field label={t('Machines')} htmlFor="agent-machines">
              <MachinesPicker access={creating.access} machines={creating.machines} onChange={(access, machines) => setCreating({ ...creating, access, machines })} />
            </Field>
          </form>
        )}
      </Modal>
      <SecretModal created={created} onClose={() => setCreated(null)} />
    </div>
  )
}

function AgentDrawer({ agent, onClose, onChanged, onSecret }: { agent: Agent; onClose: () => void; onChanged: () => void; onSecret: (c: Created) => void }) {
  const { t, format } = useI18n()
  const presetName = usePresetName()
  const [confirm, confirmDialog] = useConfirm()
  const path = '/agents/' + encodeURIComponent(agent.name)
  const [access, setAccess] = useState<{ access: string; machines: string[] } | null>(null)
  const [keyForm, setKeyForm] = useState<{ key: string; comment: string } | null>(null)
  const [error, setError] = useState('')
  const currentAccess = useMemo(() => agent.machine_access === 'all' ? 'all' : (agent.machines?.length ? 'named' : 'none'), [agent])

  async function run(fn: () => Promise<unknown>, done: string) {
    try { await fn(); toast(done); onChanged() } catch (err) { toast(errorText(err), 'danger') }
  }

  const menu = [
    { label: t('New token'), icon: 'key-round', onSelect: () => void api.post<Created>(path + '/tokens', { expires: '90d' }).then(c => { onSecret(c); onChanged() }).catch(err => toast(errorText(err), 'danger')) },
    { label: t('Add SSH key'), icon: 'plus', onSelect: () => { setError(''); setKeyForm({ key: '', comment: '' }) } },
    {
      label: t('Delete the agent'), icon: 'trash', danger: true, onSelect: () => confirm({
        title: t('Delete {name}?', { name: agent.name }),
        consequence: t('Deleting ends every token, OAuth sign-in and key of the agent at once; what it did stays on record.'),
        confirmLabel: t('Delete the agent'),
        run: async () => { await api.del(path); toast(t('{name} deleted', { name: agent.name })); onClose(); onChanged() },
      }),
    },
  ]

  return (
    <Drawer open title={agent.name} subtitle={agent.actor} onClose={onClose} wide
      actions={<Menu label={t('Actions for {name}', { name: agent.name })} items={menu} />}>
      <div className="page-stack">
        <dl className="facts">
          <div><dt>{t('Owner')}</dt><dd>{agent.owner}</dd></div>
          <div>
            <dt>{t('Preset')}</dt>
            <dd>
              <select aria-label={t('Preset')} value={agent.preset} onChange={e => void run(() => api.patch(path, { preset: e.target.value }), t('Saved'))}>
                {['readonly', 'oncall', 'operator', ...(agent.preset === 'custom' ? ['custom'] : [])].map(p => <option key={p} value={p}>{presetName(p)}</option>)}
              </select>
            </dd>
          </div>
          <div><dt>{t('May do now')}</dt><dd>{agent.scopes.length
            ? <ul className="fact-list">{scopesText(t, agent.scopes).map(w => <li key={w}>{w}</li>)}</ul>
            : t('Nothing: its owner\'s role allows none of it')}</dd></div>
          <div><dt>{t('Created')}</dt><dd>{format.date(agent.created)}{agent.created_by ? ' · ' + agent.created_by : ''}</dd></div>
        </dl>

        <section>
          <div className="section-heading">
            <h2>{t('Machines')}</h2>
            {!access && <button type="button" className="button btn-sm" onClick={() => setAccess({ access: currentAccess, machines: agent.machines ?? [] })}>{t('Change')}</button>}
          </div>
          {!access ? <p>{machineAccessText(t, agent.machine_access, agent.machines)}</p> : (
            <>
              <MachinesPicker access={access.access} machines={access.machines} onChange={(a, m) => setAccess({ access: a, machines: m })} />
              <div className="form-actions">
                <button type="button" className="button" onClick={() => setAccess(null)}>{t('Cancel')}</button>
                <button type="button" className="button primary" onClick={() => void run(() => api.patch(path, accessBody(access.access, access.machines)), t('Saved')).then(() => setAccess(null))}>{t('Save')}</button>
              </div>
            </>
          )}
        </section>

        <section>
          <div className="section-heading"><h2>{t('Tokens')}</h2></div>
          <DataTable label={t('Tokens')} rows={agent.tokens ?? []} search={false} pageSize={0} rowKey={tk => tk.name}
            columns={[
              { key: 'name', header: t('Token'), primary: true, render: tk => <Mono>{tk.name}</Mono> },
              { key: 'expires', header: t('Expires'), render: tk => format.relative(tk.expires) },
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
            empty={<p className="field-help">{t('No tokens.')}</p>}
          />
        </section>

        <section>
          <div className="section-heading"><h2>{t('OAuth sign-ins')}</h2></div>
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
            empty={<p className="field-help">{t('No OAuth sign-ins.')}</p>}
          />
        </section>

        <section>
          <div className="section-heading"><h2>{t('SSH keys')}</h2></div>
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
            empty={<p className="field-help">{t('No SSH keys.')}</p>}
          />
        </section>
      </div>
      <Modal open={keyForm !== null} title={t('Add SSH key')} onClose={() => setKeyForm(null)} footer={(
        <>
          <button type="button" className="button" onClick={() => setKeyForm(null)}>{t('Cancel')}</button>
          <button type="submit" form="agent-key-form" className="button primary" disabled={!keyForm?.key.trim()}>{t('Add SSH key')}</button>
        </>
      )}>
        {keyForm && (
          <form id="agent-key-form" className="admin-form" onSubmit={e => {
            e.preventDefault()
            void api.post(path + '/ssh-keys', { key: keyForm.key.trim(), comment: keyForm.comment.trim() })
              .then(() => { setKeyForm(null); toast(t('SSH key added')); onChanged() })
              .catch(err => setError(errorText(err)))
          }}>
            {error && <p className="operation-error" role="alert">{error}</p>}
            <Field label={t('Public key')} help={t('An authorized_keys line, such as the content of ~/.ssh/id_ed25519.pub; never a private key.')} htmlFor="agent-key">
              <textarea id="agent-key" className="mono-textarea" rows={4} value={keyForm.key} onChange={e => setKeyForm({ ...keyForm, key: e.target.value })} required />
            </Field>
            <Field label={t('Comment')} htmlFor="agent-key-comment">
              <input id="agent-key-comment" value={keyForm.comment} onChange={e => setKeyForm({ ...keyForm, comment: e.target.value })} maxLength={100} />
            </Field>
          </form>
        )}
      </Modal>
      {confirmDialog}
    </Drawer>
  )
}
