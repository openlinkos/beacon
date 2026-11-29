import { useEffect, useState } from 'react'
import type { FormEvent, ReactNode } from 'react'
import type { Label, OptionItem } from './api'
import { APIError, mutate } from './api'
import { CopyBlock, DurationInput, Empty, Loading, Modal, PageHeading, Signal, actorName, useConfirm } from './components'
import { Icon } from './icons'
import { Link, navigate, useLocation } from './navigation'
import { useResource } from './resources'

// The access pages: people (and one person), agents (and one agent), tokens, one's own account with
// one's own SSH keys, and credentials. Each manages one kind of thing; the server says values in
// people's words and keeps the codes beside them. Whatever cannot be undone asks first (useConfirm).

type Secret = { title: string; code: string; label?: string }

function useActions(t: Label) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  async function run(action: () => Promise<void>): Promise<boolean> {
    setBusy(true)
    setError('')
    try {
      await action()
      return true
    } catch (err) {
      setError(err instanceof APIError ? err.message : t('failed'))
      return false
    } finally {
      setBusy(false)
    }
  }
  return { busy, error, setError, run }
}

// fill puts values into a label's {placeholders}.
function fill(text: string, values: Record<string, string>): string {
  return text.replace(/\{(\w+)\}/g, (whole, key: string) => values[key] ?? whole)
}

function SecretModal({ secret, onClose, t }: { secret: Secret | null; onClose: () => void; t: Label }) {
  return (
    <Modal open={!!secret} title={secret?.title || ''} wide onClose={onClose}>
      {secret && (
        <div className="ws-form">
          <p className="field-help">{t('shownOnce')}</p>
          <CopyBlock label={secret.label} code={secret.code} copyLabel={t('copy')} copiedLabel={t('copied')} />
          <div className="modal-actions">
            <button type="button" className="button primary" onClick={onClose}>{t('close')}</button>
          </div>
        </div>
      )}
    </Modal>
  )
}

function ErrorLine({ text }: { text: string }) {
  return text ? <div className="operation-error" role="alert">{text}</div> : null
}

function Section({ id, title, actions, children }: { id?: string; title: string; actions?: ReactNode; children: ReactNode }) {
  return (
    <section className="access-section" id={id}>
      <div className="section-heading">
        <h2>{title}</h2>
        {actions && <div className="row-btns">{actions}</div>}
      </div>
      {children}
    </section>
  )
}

function ScopeCodes({ scopes }: { scopes: string[] }) {
  if (!scopes.length) return null
  return <span className="row-sub scope-codes">{scopes.join(' · ')}</span>
}

// CommandHint is something done at the host's command line instead of here: what it is, and the command,
// copied with one click.
function CommandHint({ label, code, t }: { label: string; code: string; t: Label }) {
  const [copied, setCopied] = useState(false)
  return (
    <span className="cli-hint">
      <span className="cli-hint-label">{label}</span>
      <button
        type="button"
        className="cli-hint-code"
        title={copied ? t('copied') : t('copy')}
        onClick={() => {
          navigator.clipboard.writeText(code).then(() => {
            setCopied(true)
            window.setTimeout(() => setCopied(false), 1800)
          }, () => undefined)
        }}
      >
        <code>{code}</code>
        <Icon name={copied ? 'check' : 'copy'} size="xs" />
      </button>
    </span>
  )
}

// ---- People

type PersonRow = {
  username: string
  displayName: string
  role: string
  roleLabel: string
  roleHelp: string
  feishuOpenId?: string
  disabled: boolean
  lastSignIn: string
  created?: string
  createdBy?: string
  agents: number
  self: boolean
}

type LinkRow = {
  id: string
  kind: string
  kindLabel: string
  for: string
  note?: string
  createdBy?: string
  expires: string
}

type PeopleData = {
  isOwner: boolean
  people: PersonRow[]
  links: LinkRow[]
  roles: OptionItem[]
}

type PersonEdit = { username: string; title: string; role: string; feishuOpenId: string; disabled: boolean; self: boolean }

function personEdit(p: PersonRow): PersonEdit {
  return { username: p.username, title: p.displayName || p.username, role: p.role, feishuOpenId: p.feishuOpenId || '', disabled: p.disabled, self: p.self }
}

function personHref(username: string): string {
  return `/workspace/members/${encodeURIComponent(username)}`
}

function PersonEditModal({ edit, setEdit, roles, csrf, onSaved, t }: {
  edit: PersonEdit | null
  setEdit: (e: PersonEdit | null) => void
  roles: OptionItem[]
  csrf: string
  onSaved: () => void
  t: Label
}) {
  const { busy, error, run } = useActions(t)
  const roleHelp = (role: string) => roles.find(r => r.Value === role)?.Help || ''
  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    if (!edit) return
    await run(async () => {
      await mutate('PATCH', `/users/${encodeURIComponent(edit.username)}`, csrf, {
        role: edit.role,
        feishu_open_id: edit.feishuOpenId.trim(),
        disabled: edit.disabled,
      })
      setEdit(null)
      onSaved()
    })
  }
  return (
    <Modal open={!!edit} title={edit?.title || ''} onClose={() => setEdit(null)}>
      {edit && (
        <form className="ws-form" onSubmit={e => void submit(e)}>
          <ErrorLine text={error} />
          <label className="field">
            <span>{t('role')}</span>
            <select value={edit.role} onChange={e => setEdit({ ...edit, role: e.target.value })}>
              {roles.map(r => <option key={r.Value} value={r.Value}>{r.Label}</option>)}
            </select>
            {roleHelp(edit.role) && <small className="field-help">{roleHelp(edit.role)}</small>}
          </label>
          <label className="field">
            <span>{t('feishuOpenId')}</span>
            <input value={edit.feishuOpenId} onChange={e => setEdit({ ...edit, feishuOpenId: e.target.value })} placeholder="ou_..." />
          </label>
          {!edit.self && (
            <label className="choice">
              <input type="checkbox" checked={edit.disabled} onChange={e => setEdit({ ...edit, disabled: e.target.checked })} />
              <span>{t('disableThisAccount')}</span>
            </label>
          )}
          <div className="modal-actions">
            <button type="button" className="button" onClick={() => setEdit(null)}>{t('cancel')}</button>
            <button type="submit" className="button primary" disabled={busy}>{t('save')}</button>
          </div>
        </form>
      )}
    </Modal>
  )
}

// LinksTable lists invitation and reset links not used yet; withdrawing one asks first.
function LinksTable({ links, csrf, onChange, t }: { links: LinkRow[]; csrf: string; onChange: () => void; t: Label }) {
  const [confirm, confirmDialog] = useConfirm(t)
  return (
    <div className="panel table-panel">
      <div className="table-scroll">
        <table className="resource-table">
          <thead>
            <tr>
              <th scope="col">{t('kind')}</th>
              <th scope="col">{t('linkFor')}</th>
              <th scope="col">{t('createdBy')}</th>
              <th scope="col">{t('expires')}</th>
              <th scope="col" className="cell-actions">{t('actions')}</th>
            </tr>
          </thead>
          <tbody>
            {links.map(l => (
              <tr key={l.id}>
                <td data-label={t('kind')}>{l.kindLabel}</td>
                <td data-label={t('linkFor')}>
                  {l.for || <span className="muted-dash">—</span>}
                  {l.note && <span className="row-sub">{l.note}</span>}
                </td>
                <td data-label={t('createdBy')}>{actorName(l.createdBy, t) || <span className="muted-dash">—</span>}</td>
                <td data-label={t('expires')} className="cell-when">{l.expires}</td>
                <td className="cell-actions">
                  <button
                    type="button"
                    className="button btn-sm danger"
                    onClick={() => confirm({
                      title: l.kind === 'reset' ? t('withdrawResetTitle') : t('withdrawInviteTitle'),
                      consequence: l.kind === 'reset' ? t('withdrawResetConsequence') : t('withdrawInviteConsequence'),
                      confirmLabel: t('withdraw'),
                      run: async () => {
                        await mutate('DELETE', `/users/links/${encodeURIComponent(l.id)}`, csrf)
                        onChange()
                      },
                    })}
                  >
                    {t('withdraw')}
                  </button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      {confirmDialog}
    </div>
  )
}

export function PeopleView({ csrf, t }: { csrf: string; t: Label }) {
  const [rev, setRev] = useState(0)
  const resource = useResource<PeopleData>('/members', rev)
  const { busy, error, setError, run } = useActions(t)
  const [secret, setSecret] = useState<Secret | null>(null)
  const [invite, setInvite] = useState<{ role: string; note: string } | null>(null)
  const [edit, setEdit] = useState<PersonEdit | null>(null)

  if (resource.error) return <Empty icon="triangle-alert">{t('loadError')}</Empty>
  const data = resource.data
  if (!data) return <Loading t={t} />
  const roleHelp = (role: string) => data.roles.find(r => r.Value === role)?.Help || ''
  const reload = () => setRev(n => n + 1)

  async function submitInvite(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    if (!invite) return
    await run(async () => {
      const res = await mutate<{ url: string }>('POST', '/users/invitations', csrf, { role: invite.role, note: invite.note.trim() })
      setInvite(null)
      setSecret({ title: t('inviteLink'), code: res.url })
      reload()
    })
  }

  return (
    <div className="page-stack">
      <PageHeading
        title={t('members')}
        actions={data.isOwner && (
          <button type="button" className="button primary" onClick={() => { setError(''); setInvite({ role: 'oncall', note: '' }) }}>
            <Icon name="plus" size="xs" />
            <span>{t('inviteMember')}</span>
          </button>
        )}
      />
      {!invite && <ErrorLine text={error} />}

      <div className="panel table-panel">
        <div className="table-scroll">
          <table className="resource-table">
            <thead>
              <tr>
                <th scope="col">{t('name')}</th>
                <th scope="col">{t('role')}</th>
                <th scope="col">{t('agents')}</th>
                <th scope="col">{t('lastSignIn')}</th>
                {data.isOwner && <th scope="col" className="cell-actions">{t('actions')}</th>}
              </tr>
            </thead>
            <tbody>
              {data.people.map(p => (
                <tr key={p.username}>
                  <td>
                    <Link className="row-title" href={personHref(p.username)}>{p.displayName || p.username}</Link>
                    {p.displayName && p.displayName !== p.username && <span className="row-sub">{p.username}</span>}
                  </td>
                  <td data-label={t('role')}>
                    <div className="cell-signals">
                      <span title={roleHelp(p.role)}>{p.roleLabel}</span>
                      {p.disabled && <Signal tone="danger">{t('disabled')}</Signal>}
                    </div>
                  </td>
                  <td data-label={t('agents')}>
                    {p.agents > 0
                      ? <Link href={`/workspace/agents?owner=${encodeURIComponent(p.username)}`}>{p.agents}</Link>
                      : <span className="muted-dash">—</span>}
                  </td>
                  <td data-label={t('lastSignIn')} className="cell-when">{p.lastSignIn}</td>
                  {data.isOwner && (
                    <td className="cell-actions">
                      <div className="row-btns">
                        <button type="button" className="button btn-sm" onClick={() => setEdit(personEdit(p))}>{t('edit')}</button>
                        {!p.self && (
                          <button
                            type="button"
                            className="button btn-sm"
                            disabled={busy}
                            onClick={() => void run(async () => {
                              const res = await mutate<{ url: string }>('POST', `/users/${encodeURIComponent(p.username)}/reset`, csrf)
                              setSecret({ title: t('resetLink'), label: p.displayName || p.username, code: res.url })
                              reload()
                            })}
                          >
                            {t('resetPassword')}
                          </button>
                        )}
                      </div>
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </div>

      {data.links.length > 0 && (
        <Section title={t('pendingLinks')}>
          <LinksTable links={data.links} csrf={csrf} onChange={reload} t={t} />
        </Section>
      )}

      <Modal open={!!invite} title={t('inviteMember')} onClose={() => setInvite(null)}>
        {invite && (
          <form className="ws-form" onSubmit={e => void submitInvite(e)}>
            <ErrorLine text={error} />
            <label className="field">
              <span>{t('role')}</span>
              <select value={invite.role} onChange={e => setInvite({ ...invite, role: e.target.value })}>
                {data.roles.map(r => <option key={r.Value} value={r.Value}>{r.Label}</option>)}
              </select>
              {roleHelp(invite.role) && <small className="field-help">{roleHelp(invite.role)}</small>}
            </label>
            <label className="field">
              <span>{t('note')}</span>
              <input value={invite.note} onChange={e => setInvite({ ...invite, note: e.target.value })} />
            </label>
            <p className="field-help">{t('inviteHelp')}</p>
            <div className="modal-actions">
              <button type="button" className="button" onClick={() => setInvite(null)}>{t('cancel')}</button>
              <button type="submit" className="button primary" disabled={busy}>{t('inviteMember')}</button>
            </div>
          </form>
        )}
      </Modal>

      <PersonEditModal edit={edit} setEdit={setEdit} roles={data.roles} csrf={csrf} onSaved={reload} t={t} />
      <SecretModal secret={secret} onClose={() => setSecret(null)} t={t} />
    </div>
  )
}

type PersonData = {
  isOwner: boolean
  person: PersonRow
  agents: AgentRow[]
  links: LinkRow[]
  roles: OptionItem[]
}

export function PersonView({ username, csrf, t }: { username: string; csrf: string; t: Label }) {
  const [rev, setRev] = useState(0)
  const resource = useResource<PersonData>(`/members/${encodeURIComponent(username)}`, rev)
  const { busy, error, run } = useActions(t)
  const [secret, setSecret] = useState<Secret | null>(null)
  const [edit, setEdit] = useState<PersonEdit | null>(null)

  if (resource.error) {
    return (
      <div className="page-stack">
        <PageHeading title={username} backHref="/workspace/members" backLabel={t('members')} />
        <Empty icon="triangle-alert">{resource.error.status === 404 ? t('noMatches') : t('loadError')}</Empty>
      </div>
    )
  }
  const data = resource.data
  if (!data) return <Loading t={t} />
  const p = data.person
  const reload = () => setRev(n => n + 1)
  const title = p.displayName || p.username

  return (
    <div className="page-stack">
      <PageHeading
        title={title}
        backHref="/workspace/members"
        backLabel={t('members')}
        badge={p.disabled ? <Signal tone="danger">{t('disabled')}</Signal> : undefined}
        actions={
          <>
            {p.self && <Link className="button" href="/workspace/account">{t('myAccount')}</Link>}
            {data.isOwner && <button type="button" className="button" onClick={() => setEdit(personEdit(p))}>{t('edit')}</button>}
            {data.isOwner && !p.self && (
              <button
                type="button"
                className="button"
                disabled={busy}
                onClick={() => void run(async () => {
                  const res = await mutate<{ url: string }>('POST', `/users/${encodeURIComponent(p.username)}/reset`, csrf)
                  setSecret({ title: t('resetLink'), label: title, code: res.url })
                  reload()
                })}
              >
                {t('resetPassword')}
              </button>
            )}
          </>
        }
      />
      <ErrorLine text={error} />

      <dl className="facts facts-3">
        <div><dt>{t('username')}</dt><dd><code>{p.username}</code></dd></div>
        <div className="fact-wide"><dt>{t('role')}</dt><dd>{p.roleLabel}{p.roleHelp && <span className="row-sub">{p.roleHelp}</span>}</dd></div>
        <div><dt>{t('lastSignIn')}</dt><dd>{p.lastSignIn}</dd></div>
        <div>
          <dt>{t('created')}</dt>
          <dd>
            {p.created || '—'}
            {p.createdBy && (
              <span className="row-sub">
                {p.createdBy === 'setup' ? t('createdBySetup') : fill(t('invitedBy'), { name: actorName(p.createdBy, t) })}
              </span>
            )}
          </dd>
        </div>
        {p.feishuOpenId && <div><dt>{t('feishuOpenId')}</dt><dd><code>{p.feishuOpenId}</code></dd></div>}
      </dl>

      <Section
        title={t('agents')}
        actions={(data.isOwner || p.self) && (
          <Link className="button btn-sm" href={`/workspace/agents?owner=${encodeURIComponent(p.username)}&new=1`}>
            <Icon name="plus" size="xs" />
            <span>{t('createAgent')}</span>
          </Link>
        )}
      >
        {data.agents.length ? <AgentTable agents={data.agents} showOwner={false} t={t} /> : <Empty icon="bot">{t('personNoAgents')}</Empty>}
      </Section>

      {data.links.length > 0 && (
        <Section title={t('pendingLinks')}>
          <LinksTable links={data.links} csrf={csrf} onChange={reload} t={t} />
        </Section>
      )}

      <PersonEditModal edit={edit} setEdit={setEdit} roles={data.roles} csrf={csrf} onSaved={reload} t={t} />
      <SecretModal secret={secret} onClose={() => setSecret(null)} t={t} />
    </div>
  )
}

// ---- Agents

type AgentRow = {
  name: string
  owner: string
  ownerName: string
  actor: string
  preset: string
  presetLabel: string
  does: string
  scopes: string[]
  wanted: string[]
  machineAccess: 'all' | 'named'
  machines: string[]
  machinesText: string
  connects: string
  lastActive: string
  created: string
  createdBy?: string
}

type AgentOptions = {
  canCreate: boolean
  canCustom: boolean
  presets: OptionItem[]
  scopes: OptionItem[]
  expiries: OptionItem[]
  machines: OptionItem[]
  owners: OptionItem[]
}

type AgentsData = AgentOptions & {
  agents: AgentRow[]
  owner: string
  showOwner: boolean
}

type AgentForm = {
  edit: boolean
  name: string
  owner: string
  connect: 'browser' | 'token'
  preset: string
  scopes: string[]
  machineAccess: 'all' | 'named'
  machines: string[]
  expires: string
}

function toggle(list: string[], value: string, on: boolean): string[] {
  return on ? [...list, value] : list.filter(x => x !== value)
}

// AgentTable lists agents: the name opens one; permissions in words, with what they let it do beneath.
function AgentTable({ agents, showOwner, t }: { agents: AgentRow[]; showOwner: boolean; t: Label }) {
  return (
    <div className="panel table-panel">
      <div className="table-scroll">
        <table className="resource-table">
          <thead>
            <tr>
              <th scope="col">{t('name')}</th>
              {showOwner && <th scope="col">{t('owner')}</th>}
              <th scope="col">{t('preset')}</th>
              <th scope="col">{t('machineAccess')}</th>
              <th scope="col">{t('signsInWith')}</th>
              <th scope="col">{t('lastActive')}</th>
            </tr>
          </thead>
          <tbody>
            {agents.map(a => (
              <tr key={a.name}>
                <td>
                  <Link className="row-title" href={`/workspace/agents/${encodeURIComponent(a.name)}`}>{a.name}</Link>
                </td>
                {showOwner && <td data-label={t('owner')}><Link href={personHref(a.owner)}>{a.ownerName}</Link></td>}
                <td data-label={t('preset')}>
                  <span title={a.scopes.join(', ')}>{a.presetLabel}</span>
                  <span className="row-sub">{a.does}</span>
                </td>
                <td data-label={t('machineAccess')} className="cell-wrap">{a.machinesText}</td>
                <td data-label={t('signsInWith')}>{a.connects}</td>
                <td data-label={t('lastActive')} className="cell-when">{a.lastActive || <span className="muted-dash">—</span>}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  )
}

function AgentFormModal({ form, setForm, options, busy, error, onSubmit, t }: {
  form: AgentForm | null
  setForm: (f: AgentForm | null) => void
  options: AgentOptions
  busy: boolean
  error: string
  onSubmit: (f: AgentForm) => void
  t: Label
}) {
  const presetHelp = form ? options.presets.find(p => p.Value === form.preset)?.Help : ''
  return (
    <Modal open={!!form} title={form?.edit ? `${t('edit')}: ${form.name}` : t('createAgent')} wide onClose={() => setForm(null)}>
      {form && (
        <form className="ws-form" onSubmit={e => { e.preventDefault(); onSubmit(form) }}>
          <ErrorLine text={error} />
          {!form.edit && (
            <>
              <fieldset className="choice-cards">
                <legend>{t('howConnects')}</legend>
                <label className="choice-card">
                  <input type="radio" name="connect" checked={form.connect === 'browser'} onChange={() => setForm({ ...form, connect: 'browser' })} />
                  <span>
                    <strong>{t('connectBrowser')}</strong>
                    <small>{t('connectBrowserHelp')}</small>
                  </span>
                </label>
                <label className="choice-card">
                  <input type="radio" name="connect" checked={form.connect === 'token'} onChange={() => setForm({ ...form, connect: 'token' })} />
                  <span>
                    <strong>{t('connectToken')}</strong>
                    <small>{t('connectTokenHelp')}</small>
                  </span>
                </label>
              </fieldset>
              <div className="form-grid">
                <label className="field">
                  <span>{t('name')}</span>
                  <input value={form.name} onChange={e => setForm({ ...form, name: e.target.value })} placeholder="claude-oncall" required />
                  <small className="field-help">{t('agentNameHint')}</small>
                </label>
                {options.owners.length > 0 && (
                  <label className="field">
                    <span>{t('owner')}</span>
                    <select value={form.owner} onChange={e => setForm({ ...form, owner: e.target.value })}>
                      {options.owners.map(o => <option key={o.Value} value={o.Value}>{o.Label}</option>)}
                    </select>
                  </label>
                )}
              </div>
            </>
          )}
          <div className="form-grid">
            <label className="field">
              <span>{t('preset')}</span>
              <select value={form.preset} onChange={e => setForm({ ...form, preset: e.target.value })}>
                {options.presets.map(p => <option key={p.Value} value={p.Value}>{p.Label}</option>)}
              </select>
              {presetHelp && <small className="field-help scope-codes">{presetHelp}</small>}
            </label>
            {!form.edit && form.connect === 'token' && (
              <label className="field">
                <span>{t('tokenExpiresAfter')}</span>
                <select value={form.expires} onChange={e => setForm({ ...form, expires: e.target.value })}>
                  {options.expiries.map(x => <option key={x.Value} value={x.Value}>{x.Label}</option>)}
                </select>
              </label>
            )}
          </div>
          {form.preset === 'custom' && options.canCustom && (
            <fieldset>
              <legend>{t('customScopes')}</legend>
              {options.scopes.map(sc => (
                <label key={sc.Value} className="choice">
                  <input
                    type="checkbox"
                    checked={form.scopes.includes(sc.Value)}
                    onChange={e => setForm({ ...form, scopes: toggle(form.scopes, sc.Value, e.target.checked) })}
                  />
                  <code>{sc.Value}</code>
                </label>
              ))}
            </fieldset>
          )}
          <label className="field">
            <span>{t('machineAccess')}</span>
            <select value={form.machineAccess} onChange={e => setForm({ ...form, machineAccess: e.target.value as 'all' | 'named' })}>
              <option value="all">{t('allMachines')}</option>
              <option value="named">{t('namedMachines')}</option>
            </select>
          </label>
          {form.machineAccess === 'named' && (
            options.machines.length ? (
              <fieldset>
                <legend>{t('machines')}</legend>
                {options.machines.map(m => (
                  <label key={m.Value} className="choice">
                    <input
                      type="checkbox"
                      checked={form.machines.includes(m.Value)}
                      onChange={e => setForm({ ...form, machines: toggle(form.machines, m.Value, e.target.checked) })}
                    />
                    <span>{m.Label}</span>
                  </label>
                ))}
              </fieldset>
            ) : <p className="field-help">{t('noMachineOptions')}</p>
          )}
          <div className="modal-actions">
            <button type="button" className="button" onClick={() => setForm(null)}>{t('cancel')}</button>
            <button type="submit" className="button primary" disabled={busy}>{form.edit ? t('save') : t('createAgent')}</button>
          </div>
        </form>
      )}
    </Modal>
  )
}

function agentBody(form: AgentForm) {
  return {
    preset: form.preset,
    scopes: form.preset === 'custom' ? form.scopes : undefined,
    machine_access: form.machineAccess,
    machines: form.machineAccess === 'named' ? form.machines : undefined,
  }
}

export function AgentsView({ query, csrf, t }: { query: string; csrf: string; t: Label }) {
  const params = new URLSearchParams(query)
  const owner = params.get('owner') || ''
  const [rev, setRev] = useState(0)
  const resource = useResource<AgentsData>('/agents' + (owner ? `?owner=${encodeURIComponent(owner)}` : ''), rev)
  const { busy, error, setError, run } = useActions(t)
  const [form, setForm] = useState<AgentForm | null>(null)
  const [secret, setSecret] = useState<Secret | null>(null)
  const data = resource.data

  function openCreate() {
    if (!data) return
    setError('')
    setForm({
      edit: false,
      name: '',
      owner: data.owners.find(o => o.Value === owner)?.Value || data.owners.find(o => o.Selected)?.Value || data.owners[0]?.Value || '',
      connect: 'browser',
      preset: data.presets.find(p => p.Selected)?.Value || data.presets[0]?.Value || 'readonly',
      scopes: [],
      machineAccess: 'named',
      machines: [],
      expires: data.expiries.find(x => x.Selected)?.Value || '365d',
    })
  }

  // a person's page sends here with ?new=1 to make an agent for them
  const wantsNew = params.get('new') === '1'
  useEffect(() => {
    if (!wantsNew || !data?.canCreate) return
    openCreate()
    params.delete('new')
    navigate('/workspace/agents' + (params.toString() ? '?' + params.toString() : ''), true)
  }, [wantsNew, data?.canCreate])

  if (resource.error) return <Empty icon="triangle-alert">{t('loadError')}</Empty>
  if (!data) return <Loading t={t} />

  async function submit(f: AgentForm) {
    const name = f.name.trim()
    await run(async () => {
      const res = await mutate<{ token?: string; token_expires?: string }>('POST', '/agents', csrf, {
        name,
        owner: f.owner || undefined,
        expires: f.connect === 'token' ? f.expires : undefined,
        ...agentBody(f),
      })
      setForm(null)
      if (f.connect === 'browser') {
        // no token: the agent's page says how to add Beacon to the client and sign in as this agent
        navigate(`/workspace/agents/${encodeURIComponent(name)}`)
        return
      }
      if (res.token) setSecret({ title: `${t('newToken')}: ${name}`, label: res.token_expires, code: res.token })
      setRev(n => n + 1)
    })
  }

  const ownerName = owner && (data.owners.find(o => o.Value === owner)?.Label || owner)

  return (
    <div className="page-stack">
      <PageHeading
        title={t('agents')}
        actions={data.canCreate && (
          <button type="button" className="button primary" onClick={openCreate}>
            <Icon name="plus" size="xs" />
            <span>{t('createAgent')}</span>
          </button>
        )}
      />
      {!form && <ErrorLine text={error} />}
      {owner && (
        <div className="filter-tags">
          <Link className="facet-chip" href="/workspace/agents">
            <span>{`${t('owner')}: ${ownerName}`}</span>
            <Icon name="x" size="xs" />
          </Link>
        </div>
      )}

      {data.agents.length ? (
        <AgentTable agents={data.agents} showOwner={data.showOwner} t={t} />
      ) : (
        <div className="empty-action">
          <Empty icon="bot">{t('noAgents')}</Empty>
          {data.canCreate && <button type="button" className="text-action" onClick={openCreate}>{t('createAgent')}</button>}
        </div>
      )}

      <AgentFormModal form={form} setForm={setForm} options={data} busy={busy} error={error} onSubmit={f => void submit(f)} t={t} />
      <SecretModal secret={secret} onClose={() => setSecret(null)} t={t} />
    </div>
  )
}

type AgentDetailData = AgentOptions & {
  agent: AgentRow
  tokens: { name: string; created: string; expires: string; renewed?: string; expired: boolean }[]
  grants: { id: string; client: string; allowed: string; created: string; lastUsed?: string; expires: string }[]
  keys: { fingerprint: string; comment?: string; added?: string }[]
  sshConfig: string
  claudeCmd: string
  codexCmd: string
}

export function AgentDetailView({ name, csrf, t }: { name: string; csrf: string; t: Label }) {
  const [rev, setRev] = useState(0)
  const resource = useResource<AgentDetailData>(`/agents/${encodeURIComponent(name)}`, rev)
  const { busy, error, setError, run } = useActions(t)
  const [confirm, confirmDialog] = useConfirm(t)
  const [form, setForm] = useState<AgentForm | null>(null)
  const [secret, setSecret] = useState<Secret | null>(null)
  const [tokenModal, setTokenModal] = useState<string | null>(null)
  const [keyModal, setKeyModal] = useState<{ key: string; comment: string } | null>(null)

  if (resource.error) {
    return (
      <div className="page-stack">
        <PageHeading title={name} backHref="/workspace/agents" backLabel={t('agents')} />
        <Empty icon="triangle-alert">{resource.error.status === 404 ? t('noMatches') : t('loadError')}</Empty>
      </div>
    )
  }
  const data = resource.data
  if (!data) return <Loading t={t} />
  const a = data.agent
  const path = `/agents/${encodeURIComponent(a.name)}`
  const reload = () => setRev(n => n + 1)

  return (
    <div className="page-stack">
      <PageHeading
        title={a.name}
        backHref="/workspace/agents"
        backLabel={t('agents')}
        actions={
          <>
            <button
              type="button"
              className="button"
              onClick={() => {
                setError('')
                setForm({ edit: true, name: a.name, owner: a.owner, connect: 'browser', preset: a.preset, scopes: a.wanted, machineAccess: a.machineAccess, machines: a.machines, expires: '' })
              }}
            >
              {t('edit')}
            </button>
            <button
              type="button"
              className="button danger"
              onClick={() => confirm({
                title: fill(t('deleteAgentTitle'), { name: a.name }),
                consequence: t('deleteAgentHint'),
                confirmLabel: t('delete'),
                run: async () => {
                  await mutate('DELETE', path, csrf)
                  navigate('/workspace/agents', true)
                },
              })}
            >
              {t('delete')}
            </button>
          </>
        }
      />
      {!form && !tokenModal && !keyModal && <ErrorLine text={error} />}

      <dl className="facts facts-3">
        <div><dt>{t('owner')}</dt><dd><Link href={personHref(a.owner)}>{a.ownerName}</Link></dd></div>
        <div>
          <dt>{t('preset')}</dt>
          <dd>
            {a.presetLabel}
            <span className="row-sub">{a.does}</span>
            <ScopeCodes scopes={a.scopes} />
          </dd>
        </div>
        <div><dt>{t('machineAccess')}</dt><dd>{a.machinesText}</dd></div>
        <div><dt>{t('inAuditLog')}</dt><dd><code>{a.actor}</code></dd></div>
        <div><dt>{t('created')}</dt><dd>{a.created}{a.createdBy && <span className="row-sub">{actorName(a.createdBy, t)}</span>}</dd></div>
        <div><dt>{t('lastActive')}</dt><dd>{a.lastActive || '—'}</dd></div>
      </dl>

      <Section
        title={t('tokens')}
        actions={
          <button type="button" className="button btn-sm" onClick={() => { setError(''); setTokenModal(data.expiries.find(x => x.Selected)?.Value || '365d') }}>
            <Icon name="plus" size="xs" />
            <span>{t('issueToken')}</span>
          </button>
        }
      >
        {data.tokens.length ? (
          <div className="panel table-panel">
            <div className="table-scroll">
              <table className="resource-table">
                <thead>
                  <tr>
                    <th scope="col">{t('name')}</th>
                    <th scope="col">{t('created')}</th>
                    <th scope="col">{t('expires')}</th>
                    <th scope="col" className="cell-actions">{t('actions')}</th>
                  </tr>
                </thead>
                <tbody>
                  {data.tokens.map(tok => (
                    <tr key={tok.name}>
                      <td>
                        <code>{tok.name}</code>
                        {tok.renewed && <span className="row-sub">{`${t('renewed')} ${tok.renewed}`}</span>}
                      </td>
                      <td data-label={t('created')} className="cell-when">{tok.created}</td>
                      <td data-label={t('expires')} className="cell-when">
                        {tok.expired ? <Signal tone="danger">{t('expired')}</Signal> : tok.expires}
                      </td>
                      <td className="cell-actions">
                        <button
                          type="button"
                          className="button btn-sm danger"
                          onClick={() => confirm({
                            title: fill(t('revokeTokenTitle'), { name: tok.name }),
                            consequence: t('revokeTokenConsequence'),
                            confirmLabel: t('revoke'),
                            run: async () => {
                              await mutate('DELETE', `${path}/tokens/${encodeURIComponent(tok.name)}`, csrf)
                              reload()
                            },
                          })}
                        >
                          {t('revoke')}
                        </button>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
        ) : <Empty icon="key-round">{t('agentNoTokens')}</Empty>}
      </Section>

      <Section title={t('oauthSignIns')}>
        {data.grants.length > 0 && (
          <div className="panel table-panel">
            <div className="table-scroll">
              <table className="resource-table">
                <thead>
                  <tr>
                    <th scope="col">{t('client')}</th>
                    <th scope="col">{t('allowed')}</th>
                    <th scope="col">{t('lastUsed')}</th>
                    <th scope="col">{t('expires')}</th>
                    <th scope="col" className="cell-actions">{t('actions')}</th>
                  </tr>
                </thead>
                <tbody>
                  {data.grants.map(g => (
                    <tr key={g.id}>
                      <td>
                        <strong>{g.client}</strong>
                        <span className="row-sub">{`${t('created')} ${g.created}`}</span>
                      </td>
                      <td data-label={t('allowed')} className="cell-wrap">{g.allowed}</td>
                      <td data-label={t('lastUsed')} className="cell-when">{g.lastUsed || '—'}</td>
                      <td data-label={t('expires')} className="cell-when">{g.expires}</td>
                      <td className="cell-actions">
                        <button
                          type="button"
                          className="button btn-sm danger"
                          onClick={() => confirm({
                            title: fill(t('revokeGrantTitle'), { name: g.client }),
                            consequence: t('revokeGrantConsequence'),
                            confirmLabel: t('revoke'),
                            run: async () => {
                              await mutate('DELETE', `${path}/grants/${encodeURIComponent(g.id)}`, csrf)
                              reload()
                            },
                          })}
                        >
                          {t('revoke')}
                        </button>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
        )}
        <div className="access-connect">
          <p className="field-help">{fill(t('agentOauthHelp'), { name: a.name })}</p>
          <div className="hub-snippets">
            <CopyBlock title="Claude Code" code={data.claudeCmd} copyLabel={t('copy')} copiedLabel={t('copied')} />
            <CopyBlock title="Codex" code={data.codexCmd} copyLabel={t('copy')} copiedLabel={t('copied')} />
          </div>
        </div>
      </Section>

      <Section
        title={t('sshKeys')}
        actions={
          <button type="button" className="button btn-sm" onClick={() => { setError(''); setKeyModal({ key: '', comment: '' }) }}>
            <Icon name="plus" size="xs" />
            <span>{t('addSshKey')}</span>
          </button>
        }
      >
        {data.keys.length ? (
          <KeysTable
            keys={data.keys}
            onRemove={k => confirm({
              title: fill(t('removeKeyTitle'), { name: k.comment || k.fingerprint }),
              consequence: t('removeAgentKeyConsequence'),
              confirmLabel: t('remove'),
              run: async () => {
                const q = new URLSearchParams({ agent: a.name, fingerprint: k.fingerprint })
                await mutate('DELETE', `/ssh-keys?${q.toString()}`, csrf)
                reload()
              },
            })}
            t={t}
          />
        ) : <Empty icon="key-square">{t('agentNoKeys')}</Empty>}
        {data.keys.length > 0 && data.sshConfig && (
          <CopyBlock title={t('sshConfigFor')} code={data.sshConfig} copyLabel={t('copy')} copiedLabel={t('copied')} />
        )}
      </Section>

      <AgentFormModal
        form={form}
        setForm={setForm}
        options={data}
        busy={busy}
        error={error}
        onSubmit={f => void run(async () => {
          await mutate('PATCH', path, csrf, agentBody(f))
          setForm(null)
          reload()
        })}
        t={t}
      />

      <Modal open={tokenModal !== null} title={t('issueToken')} onClose={() => setTokenModal(null)}>
        {tokenModal !== null && (
          <form
            className="ws-form"
            onSubmit={e => {
              e.preventDefault()
              void run(async () => {
                const res = await mutate<{ name: string; token: string; expires: string }>('POST', `${path}/tokens`, csrf, { expires: tokenModal })
                setTokenModal(null)
                setSecret({ title: `${t('newToken')}: ${res.name}`, label: res.expires, code: res.token })
                reload()
              })
            }}
          >
            <ErrorLine text={error} />
            <label className="field">
              <span>{t('tokenExpiresAfter')}</span>
              <select value={tokenModal} onChange={e => setTokenModal(e.target.value)}>
                {data.expiries.map(x => <option key={x.Value} value={x.Value}>{x.Label}</option>)}
              </select>
            </label>
            <div className="modal-actions">
              <button type="button" className="button" onClick={() => setTokenModal(null)}>{t('cancel')}</button>
              <button type="submit" className="button primary" disabled={busy}>{t('issueToken')}</button>
            </div>
          </form>
        )}
      </Modal>

      <KeyModal
        open={!!keyModal}
        value={keyModal}
        setValue={setKeyModal}
        busy={busy}
        error={error}
        onSubmit={k => void run(async () => {
          await mutate('POST', '/ssh-keys', csrf, { agent: a.name, key: k.key.trim(), comment: k.comment.trim() })
          setKeyModal(null)
          reload()
        })}
        t={t}
      />

      {confirmDialog}
      <SecretModal secret={secret} onClose={() => setSecret(null)} t={t} />
    </div>
  )
}

// ---- SSH keys (an agent's on its page, one's own on My account)

type KeyRow = { fingerprint: string; comment?: string; added?: string }

function KeysTable({ keys, onRemove, t }: { keys: KeyRow[]; onRemove: (k: KeyRow) => void; t: Label }) {
  return (
    <div className="panel table-panel">
      <div className="table-scroll">
        <table className="resource-table">
          <thead>
            <tr>
              <th scope="col">{t('note')}</th>
              <th scope="col">{t('fingerprint')}</th>
              <th scope="col">{t('added')}</th>
              <th scope="col" className="cell-actions">{t('actions')}</th>
            </tr>
          </thead>
          <tbody>
            {keys.map(k => (
              <tr key={k.fingerprint}>
                <td>{k.comment ? <strong>{k.comment}</strong> : <span className="muted-dash">—</span>}</td>
                <td data-label={t('fingerprint')} className="cell-wrap"><code className="fingerprint">{k.fingerprint}</code></td>
                <td data-label={t('added')} className="cell-when">{k.added || '—'}</td>
                <td className="cell-actions">
                  <button type="button" className="button btn-sm danger" onClick={() => onRemove(k)}>{t('remove')}</button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  )
}

function KeyModal({ open, value, setValue, busy, error, onSubmit, t }: {
  open: boolean
  value: { key: string; comment: string } | null
  setValue: (v: { key: string; comment: string } | null) => void
  busy: boolean
  error: string
  onSubmit: (v: { key: string; comment: string }) => void
  t: Label
}) {
  return (
    <Modal open={open} title={t('addSshKey')} wide onClose={() => setValue(null)}>
      {value && (
        <form className="ws-form" onSubmit={e => { e.preventDefault(); onSubmit(value) }}>
          <ErrorLine text={error} />
          <label className="field">
            <span>{t('publicKey')}</span>
            <textarea className="mono-textarea" rows={3} value={value.key} onChange={e => setValue({ ...value, key: e.target.value })} spellCheck={false} required />
            <small className="field-help">{t('publicKeyHint')}</small>
          </label>
          <label className="field">
            <span>{t('note')}</span>
            <input value={value.comment} onChange={e => setValue({ ...value, comment: e.target.value })} />
          </label>
          <div className="modal-actions">
            <button type="button" className="button" onClick={() => setValue(null)}>{t('cancel')}</button>
            <button type="submit" className="button primary" disabled={busy}>{t('addSshKey')}</button>
          </div>
        </form>
      )}
    </Modal>
  )
}

// ---- Tokens

type TokenRow = {
  name: string
  purpose: string
  scopes: string[]
  machines?: string
  createdBy?: string
  created: string
  expires: string
  expired: boolean
  self: boolean
  service: boolean
  canRevoke: boolean
  canConvert: boolean
  revokeCmd: string
  presets?: OptionItem[]
}

type TokensData = {
  tokens: TokenRow[]
  owners: OptionItem[]
}

const serviceTokenCmd = 'beacon token create ci-deploys -scopes changes:write -expires 365d'

export function TokensView({ csrf, t }: { csrf: string; t: Label }) {
  const [rev, setRev] = useState(0)
  const resource = useResource<TokensData>('/tokens', rev)
  const { busy, error, setError, run } = useActions(t)
  const [confirm, confirmDialog] = useConfirm(t)
  const [convert, setConvert] = useState<{ token: TokenRow; owner: string; agent: string; preset: string } | null>(null)

  if (resource.error) return <Empty icon="triangle-alert">{t('loadError')}</Empty>
  const data = resource.data
  if (!data) return <Loading t={t} />
  const reload = () => setRev(n => n + 1)
  const service = data.tokens.filter(tok => tok.service)
  const loose = data.tokens.filter(tok => !tok.service)

  const expiresCell = (tok: TokenRow) => (
    <td data-label={t('expires')} className="cell-when">{tok.expired ? <Signal tone="danger">{t('expired')}</Signal> : tok.expires}</td>
  )
  const nameCell = (tok: TokenRow) => (
    <td className="cell-name">
      <code className="row-title">{tok.name}</code>
      <span className="row-sub">{tok.createdBy ? `${tok.created} · ${actorName(tok.createdBy, t)}` : tok.created}</span>
    </td>
  )
  const revokeButton = (tok: TokenRow) => (
    <button
      type="button"
      className="button btn-sm danger"
      onClick={() => confirm({
        title: fill(t('revokeTokenTitle'), { name: tok.name }),
        consequence: t('revokeTokenConsequence'),
        confirmLabel: t('revoke'),
        run: async () => {
          await mutate('DELETE', `/tokens/${encodeURIComponent(tok.name)}`, csrf)
          reload()
        },
      })}
    >
      {t('revoke')}
    </button>
  )

  return (
    <div className="page-stack">
      <PageHeading title={t('tokens')} />
      {!convert && <ErrorLine text={error} />}

      <Section title={t('serviceTokens')}>
        <p className="field-help">{t('serviceTokensHelp')}</p>
        <CommandHint label={t('makeServiceToken')} code={serviceTokenCmd} t={t} />
        {service.length > 0 ? (
          <div className="panel table-panel">
            <div className="table-scroll">
              <table className="resource-table">
                <thead>
                  <tr>
                    <th scope="col">{t('name')}</th>
                    <th scope="col">{t('purpose')}</th>
                    <th scope="col">{t('expires')}</th>
                    <th scope="col" className="cell-actions">{t('actions')}</th>
                  </tr>
                </thead>
                <tbody>
                  {service.map(tok => (
                    <tr key={tok.name}>
                      {nameCell(tok)}
                      <td data-label={t('purpose')}>
                        {tok.purpose}
                        <ScopeCodes scopes={tok.scopes} />
                      </td>
                      {expiresCell(tok)}
                      <td className="cell-actions">
                        {tok.canRevoke && !tok.self ? revokeButton(tok) : <CommandHint label={t('revokeFromCli')} code={tok.revokeCmd} t={t} />}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
        ) : <Empty icon="key-round">{t('noServiceTokens')}</Empty>}
      </Section>

      {loose.length > 0 && (
        <Section title={t('tokensWithoutAgent')}>
          <div className="access-banner" role="note">
            <Icon name="triangle-alert" size="xs" />
            <span>{t('tokensWithoutAgentBanner')}</span>
          </div>
          <div className="panel table-panel">
            <div className="table-scroll">
              <table className="resource-table">
                <thead>
                  <tr>
                    <th scope="col">{t('name')}</th>
                    <th scope="col">{t('purpose')}</th>
                    <th scope="col">{t('machineAccess')}</th>
                    <th scope="col">{t('expires')}</th>
                    <th scope="col" className="cell-actions">{t('actions')}</th>
                  </tr>
                </thead>
                <tbody>
                  {loose.map(tok => (
                    <tr key={tok.name}>
                      {nameCell(tok)}
                      <td data-label={t('purpose')}>
                        {tok.purpose}
                        <ScopeCodes scopes={tok.scopes} />
                      </td>
                      <td data-label={t('machineAccess')} className="cell-wrap">{tok.machines || <span className="muted-dash">—</span>}</td>
                      {expiresCell(tok)}
                      <td className="cell-actions">
                        <div className="row-btns">
                          {tok.canConvert && (
                            <button
                              type="button"
                              className="button btn-sm"
                              onClick={() => {
                                setError('')
                                setConvert({
                                  token: tok,
                                  owner: data.owners.find(o => o.Selected)?.Value || data.owners[0]?.Value || '',
                                  agent: tok.name,
                                  preset: tok.presets?.find(p => p.Selected)?.Value || 'custom',
                                })
                              }}
                            >
                              {t('convertToAgent')}
                            </button>
                          )}
                          {tok.canRevoke && !tok.self && revokeButton(tok)}
                          {!tok.canRevoke && <CommandHint label={t('revokeFromCli')} code={tok.revokeCmd} t={t} />}
                        </div>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
        </Section>
      )}

      <p className="page-note">
        <span>{t('enrolmentNote')}</span>
        <Link href="/workspace/locations">{t('locations')}</Link>
        <span aria-hidden="true">·</span>
        <Link href="/workspace/monitors">{t('monitors')}</Link>
        <span aria-hidden="true">·</span>
        <span>{t('agentTokensNote')}</span>
        <Link href="/workspace/agents">{t('agents')}</Link>
      </p>

      <Modal open={!!convert} title={`${t('convertToAgent')}: ${convert?.token.name || ''}`} onClose={() => setConvert(null)}>
        {convert && (
          <form
            className="ws-form"
            onSubmit={e => {
              e.preventDefault()
              void run(async () => {
                await mutate('POST', `/tokens/${encodeURIComponent(convert.token.name)}/claim`, csrf, {
                  owner: convert.owner,
                  agent: convert.agent.trim(),
                  preset: convert.preset,
                })
                const agent = convert.agent.trim()
                setConvert(null)
                navigate(`/workspace/agents/${encodeURIComponent(agent)}`)
              })
            }}
          >
            <p className="field-help">{t('convertHelp')}</p>
            <ErrorLine text={error} />
            <label className="field">
              <span>{t('owner')}</span>
              <select value={convert.owner} onChange={e => setConvert({ ...convert, owner: e.target.value })}>
                {data.owners.map(o => <option key={o.Value} value={o.Value}>{o.Label}</option>)}
              </select>
            </label>
            <label className="field">
              <span>{t('agentName')}</span>
              <input value={convert.agent} onChange={e => setConvert({ ...convert, agent: e.target.value })} required />
            </label>
            <label className="field">
              <span>{t('preset')}</span>
              <select value={convert.preset} onChange={e => setConvert({ ...convert, preset: e.target.value })}>
                {(convert.token.presets || []).map(p => <option key={p.Value} value={p.Value}>{p.Label}</option>)}
              </select>
            </label>
            <div className="modal-actions">
              <button type="button" className="button" onClick={() => setConvert(null)}>{t('cancel')}</button>
              <button type="submit" className="button primary" disabled={busy}>{t('convertToAgent')}</button>
            </div>
          </form>
        )}
      </Modal>
      {confirmDialog}
    </div>
  )
}

// ---- My account

type AccountData = {
  person: boolean
  username?: string
  displayName?: string
  role?: string
  roleLabel?: string
  roleHelp?: string
  created?: string
  lastSignIn?: string
  keys?: KeyRow[]
  canAddKey?: boolean
  agents?: number
  token?: string
  does?: string
  expires?: string
}

export function AccountView({ csrf, onSessionChange, t }: { csrf: string; onSessionChange: () => void; t: Label }) {
  const [rev, setRev] = useState(0)
  const resource = useResource<AccountData>('/account', rev)
  const profile = useActions(t)
  const password = useActions(t)
  const keys = useActions(t)
  const [confirm, confirmDialog] = useConfirm(t)
  const [displayName, setDisplayName] = useState<string | null>(null)
  const [savedProfile, setSavedProfile] = useState(false)
  const [savedPassword, setSavedPassword] = useState(false)
  const [pw, setPw] = useState({ current: '', next: '', again: '' })
  const [keyModal, setKeyModal] = useState<{ key: string; comment: string } | null>(null)
  const hash = new URL(useLocation()).hash
  const loaded = !!resource.data

  // /workspace/account#ssh-keys (where the old SSH keys page now sends) opens at the keys
  useEffect(() => {
    if (loaded && hash) document.getElementById(hash.slice(1))?.scrollIntoView({ block: 'start' })
  }, [loaded, hash])

  if (resource.error) return <Empty icon="triangle-alert">{t('loadError')}</Empty>
  const data = resource.data
  if (!data) return <Loading t={t} />
  const reload = () => setRev(n => n + 1)

  if (!data.person) {
    return (
      <div className="page-stack">
        <PageHeading title={t('myAccount')} />
        <dl className="facts">
          <div><dt>{t('name')}</dt><dd><code>{data.token}</code></dd></div>
          <div><dt>{t('preset')}</dt><dd>{data.does}</dd></div>
          {data.expires && <div><dt>{t('expires')}</dt><dd>{data.expires}</dd></div>}
        </dl>
      </div>
    )
  }

  return (
    <div className="page-stack">
      <PageHeading title={t('myAccount')} />
      <dl className="facts">
        <div><dt>{t('username')}</dt><dd><code>{data.username}</code></dd></div>
        <div className="fact-wide"><dt>{t('role')}</dt><dd>{data.roleLabel}{data.roleHelp && <span className="row-sub">{data.roleHelp}</span>}</dd></div>
        <div><dt>{t('lastSignIn')}</dt><dd>{data.lastSignIn}</dd></div>
        <div><dt>{t('created')}</dt><dd>{data.created}</dd></div>
      </dl>

      <div className="account-grid">
        <section className="panel">
          <div className="panel-head"><h2>{t('profile')}</h2></div>
          <form
            className="ws-form"
            onSubmit={e => {
              e.preventDefault()
              setSavedProfile(false)
              void profile.run(async () => {
                await mutate('POST', '/account/profile', csrf, { displayName: (displayName ?? data.displayName ?? '').trim() })
                setSavedProfile(true)
                reload()
                onSessionChange()
              })
            }}
          >
            <ErrorLine text={profile.error} />
            {savedProfile && <div className="operation-result" role="status">{t('saved')}</div>}
            <label className="field">
              <span>{t('displayName')}</span>
              <input value={displayName ?? data.displayName ?? ''} onChange={e => setDisplayName(e.target.value)} maxLength={64} />
            </label>
            <div className="form-actions">
              <button type="submit" className="button primary" disabled={profile.busy}>{t('save')}</button>
            </div>
          </form>
        </section>

        <section className="panel">
          <div className="panel-head"><h2>{t('changePassword')}</h2></div>
          <form
            className="ws-form"
            onSubmit={e => {
              e.preventDefault()
              setSavedPassword(false)
              if (pw.next !== pw.again) {
                password.setError(t('passwordMismatch'))
                return
              }
              void password.run(async () => {
                await mutate('POST', '/account/password', csrf, { current: pw.current, new: pw.next })
                setPw({ current: '', next: '', again: '' })
                setSavedPassword(true)
              })
            }}
          >
            <ErrorLine text={password.error} />
            {savedPassword && <div className="operation-result" role="status">{t('saved')}</div>}
            <label className="field">
              <span>{t('currentPassword')}</span>
              <input type="password" value={pw.current} onChange={e => setPw({ ...pw, current: e.target.value })} autoComplete="current-password" required />
            </label>
            <div className="form-grid">
              <label className="field">
                <span>{t('newPassword')}</span>
                <input type="password" value={pw.next} onChange={e => setPw({ ...pw, next: e.target.value })} autoComplete="new-password" minLength={10} required />
              </label>
              <label className="field">
                <span>{t('confirmPassword')}</span>
                <input type="password" value={pw.again} onChange={e => setPw({ ...pw, again: e.target.value })} autoComplete="new-password" minLength={10} required />
              </label>
            </div>
            <div className="form-actions">
              <button type="submit" className="button primary" disabled={password.busy}>{t('changePassword')}</button>
            </div>
          </form>
        </section>
      </div>

      <Section
        id="ssh-keys"
        title={t('sshKeys')}
        actions={data.canAddKey && (
          <button type="button" className="button btn-sm" onClick={() => { keys.setError(''); setKeyModal({ key: '', comment: '' }) }}>
            <Icon name="plus" size="xs" />
            <span>{t('addSshKey')}</span>
          </button>
        )}
      >
        {!data.canAddKey ? <p className="field-help">{t('accountSshKeysOff')}</p> : data.keys?.length ? <p className="field-help">{t('accountSshKeysHelp')}</p> : null}
        {!keyModal && <ErrorLine text={keys.error} />}
        {data.keys?.length ? (
          <KeysTable
            keys={data.keys}
            onRemove={k => confirm({
              title: fill(t('removeKeyTitle'), { name: k.comment || k.fingerprint }),
              consequence: t('removeOwnKeyConsequence'),
              confirmLabel: t('remove'),
              run: async () => {
                await mutate('DELETE', `/ssh-keys?${new URLSearchParams({ fingerprint: k.fingerprint }).toString()}`, csrf)
                reload()
              },
            })}
            t={t}
          />
        ) : <Empty icon="key-square">{t('personalKeysEmpty')}</Empty>}
        <LocalSshConfig t={t} />
      </Section>

      <section className="panel account-links">
        <div className="inline-between">
          <span>
            <strong>{t('agents')}</strong>
            <span className="row-sub">{t('accountAgentsHelp')}</span>
          </span>
          <Link className="button" href={`/workspace/agents?owner=${encodeURIComponent(data.username || '')}`}>
            <span>{`${t('agents')} (${data.agents ?? 0})`}</span>
            <Icon name="chevron-right" size="xs" />
          </Link>
        </div>
      </section>

      <KeyModal
        open={!!keyModal}
        value={keyModal}
        setValue={setKeyModal}
        busy={keys.busy}
        error={keys.error}
        onSubmit={k => void keys.run(async () => {
          await mutate('POST', '/ssh-keys', csrf, { agent: '', key: k.key.trim(), comment: k.comment.trim() })
          setKeyModal(null)
          reload()
        })}
        t={t}
      />
      {confirmDialog}
    </div>
  )
}

// LocalSshConfig is the ssh configuration that lets your own ssh, scp and rsync reach machines through Beacon.
function LocalSshConfig({ t }: { t: Label }) {
  const resource = useResource<{ jumpConfig?: string; jumpConfigPath?: string }>('/ssh-keys', 0)
  const data = resource.data
  if (!data?.jumpConfig) return null
  const path = data.jumpConfigPath || ''
  return (
    <>
      <p className="field-help">{t('localSshConfigHelp').replaceAll('{path}', path)}</p>
      <CopyBlock title={path} code={data.jumpConfig} copyLabel={t('copy')} copiedLabel={t('copied')} />
    </>
  )
}

// ---- Credentials

type CredentialAccess = {
  agent: string
  mode: string
  modeLabel: string
  until: string
}

type CredentialItem = {
  id: string
  name: string
  kind?: string
  vault?: string
  username?: string
  url?: string
  endpoint?: string
  method?: string
  header_name?: string
  note?: string
  policy?: string
  version: number
  updatedText: string
  access: CredentialAccess[]
}

type CredentialHistoryRow = {
  time: string
  actor: string
  onBehalf?: string
  via: string
  action: string
  objectId: string
  objectName?: string
  detail?: string
}

type CredentialsData = {
  credentials: CredentialItem[]
  agentChoices: string[]
  history: CredentialHistoryRow[]
}

type CredentialForm = {
  editId?: string
  version?: number
  name: string
  kind: string
  vault: string
  username: string
  url: string
  endpoint: string
  method: string
  headerName: string
  policy: string
  note: string
  value: string
}

// hoursOf reads the duration DurationInput gives ("24h", "90m") as whole hours, at least one.
function hoursOf(duration: string): number {
  const m = /^(\d+)(h|m|s)$/.exec(duration)
  if (!m) return 24
  const seconds = Number(m[1]) * (m[2] === 'h' ? 3600 : m[2] === 'm' ? 60 : 1)
  return Math.max(1, Math.round(seconds / 3600))
}

export function CredentialsView({ csrf, t }: { csrf: string; t: Label }) {
  const [rev, setRev] = useState(0)
  const resource = useResource<CredentialsData>('/credentials', rev)
  const { busy, error, setError, run } = useActions(t)
  const [confirm, confirmDialog] = useConfirm(t)
  const [result, setResult] = useState('')
  const [secret, setSecret] = useState<Secret | null>(null)
  const [form, setForm] = useState<CredentialForm | null>(null)
  const [grant, setGrant] = useState<{ cred: CredentialItem; agent: string; mode: string; duration: string } | null>(null)

  if (resource.error) return <Empty icon="triangle-alert">{t('loadError')}</Empty>
  const data = resource.data
  if (!data) return <Loading t={t} />
  const reload = () => setRev(n => n + 1)

  function kindLabel(kind?: string): string {
    switch (kind) {
      case 'api': return t('kindApi')
      case 'token': return t('kindToken')
      case 'ssh': return t('kindSsh')
      case 'database': return t('kindDatabase')
      case 'note': return t('kindNote')
      default: return t('kindPassword')
    }
  }

  function policyLabel(policy: string): string {
    if (policy === 'read') return t('policyRead')
    if (policy === 'use') return t('policyUse')
    return t('policyNever')
  }

  const kindOf = (c: CredentialItem) => c.kind || (c.endpoint ? 'api' : 'password')
  const policyOf = (c: CredentialItem) => c.policy || (kindOf(c) === 'api' ? 'use' : 'never')

  function openNew() {
    setError('')
    setForm({ name: '', kind: 'password', vault: 'default', username: '', url: '', endpoint: '', method: 'GET', headerName: 'Authorization', policy: 'never', note: '', value: '' })
  }

  function openEdit(c: CredentialItem) {
    setError('')
    setForm({
      editId: c.id,
      version: c.version,
      name: c.name,
      kind: kindOf(c),
      vault: c.vault || 'default',
      username: c.username || '',
      url: c.url || '',
      endpoint: c.endpoint || '',
      method: c.method || 'GET',
      headerName: c.header_name || 'Authorization',
      policy: policyOf(c),
      note: c.note || '',
      value: '',
    })
  }

  async function save(f: CredentialForm) {
    const api = f.kind === 'api'
    const body: Record<string, unknown> = {
      name: f.name.trim(),
      vault: f.vault.trim() || 'default',
      username: f.username.trim(),
      url: f.url.trim(),
      endpoint: api ? f.endpoint.trim() : '',
      method: api ? f.method : '',
      header_name: api ? f.headerName.trim() : '',
      policy: f.policy,
      note: f.note.trim(),
    }
    await run(async () => {
      if (f.editId) {
        if (f.value !== '') body.value = f.value
        await mutate('PATCH', `/credentials/${encodeURIComponent(f.editId)}`, csrf, { version: f.version, ...body })
      } else {
        await mutate('POST', '/credentials', csrf, { ...body, kind: f.kind, value: f.value })
      }
      setForm(null)
      reload()
    })
  }

  const editing = form?.editId ? data.credentials.find(c => c.id === form.editId) : undefined

  return (
    <div className="page-stack">
      <PageHeading
        title={t('credentials')}
        actions={
          <button type="button" className="button primary" onClick={openNew}>
            <Icon name="plus" size="xs" />
            <span>{t('addCredential')}</span>
          </button>
        }
      />
      {!form && !grant && <ErrorLine text={error} />}
      {result && <div className="operation-result" role="status">{result}</div>}

      {data.credentials.length ? (
        <div className="panel table-panel">
          <div className="table-scroll">
            <table className="resource-table">
              <thead>
                <tr>
                  <th scope="col">{t('name')}</th>
                  <th scope="col">{t('kind')}</th>
                  <th scope="col">{t('agentPolicy')}</th>
                  <th scope="col">{t('agentsWithAccess')}</th>
                  <th scope="col" className="cell-actions">{t('actions')}</th>
                </tr>
              </thead>
              <tbody>
                {data.credentials.map(c => {
                  const policy = policyOf(c)
                  const meta = [c.username, c.endpoint || c.url, c.vault && c.vault !== 'default' ? c.vault : ''].filter(Boolean).join(' · ')
                  return (
                    <tr key={c.id}>
                      <td>
                        <button type="button" className="text-action row-title" onClick={() => openEdit(c)}>{c.name}</button>
                        {meta && <span className="row-sub">{meta}</span>}
                      </td>
                      <td data-label={t('kind')}>{kindLabel(kindOf(c))}</td>
                      <td data-label={t('agentPolicy')}>
                        <Signal tone={policy === 'never' ? '' : policy === 'read' ? 'warning' : 'info'}>{policyLabel(policy)}</Signal>
                      </td>
                      <td data-label={t('agentsWithAccess')}>
                        <div className="pill-row">
                          {c.access.map(g => (
                            <span key={g.agent} className="mono-chip grant-chip" title={`${g.modeLabel} · ${g.until}`}>
                              <span>{g.agent}</span>
                              <button
                                type="button"
                                aria-label={`${t('revoke')} ${g.agent}`}
                                title={t('revoke')}
                                onClick={() => confirm({
                                  title: fill(t('revokeCredentialGrantTitle'), { name: g.agent, credential: c.name }),
                                  consequence: t('revokeCredentialGrantConsequence'),
                                  confirmLabel: t('revoke'),
                                  run: async () => {
                                    await mutate('DELETE', `/credentials/${encodeURIComponent(c.id)}/grants/${encodeURIComponent(g.agent)}`, csrf, { version: c.version })
                                    reload()
                                  },
                                })}
                              >
                                <Icon name="x" size="xs" />
                              </button>
                            </span>
                          ))}
                          {policy !== 'never' && data.agentChoices.length > 0 && (
                            <button
                              type="button"
                              className="text-action grant-add"
                              onClick={() => {
                                setError('')
                                setGrant({ cred: c, agent: data.agentChoices[0], mode: policy === 'read' ? 'read' : 'use', duration: '24h' })
                              }}
                            >
                              {t('grantAgent')}
                            </button>
                          )}
                          {policy === 'never' && !c.access.length && <span className="muted-dash">—</span>}
                        </div>
                      </td>
                      <td className="cell-actions">
                        <button
                          type="button"
                          className="button btn-sm"
                          disabled={busy}
                          onClick={() => void run(async () => {
                            const res = await mutate<{ value: string }>('POST', `/credentials/${encodeURIComponent(c.id)}/reveal`, csrf)
                            setSecret({ title: c.name, label: [c.username, c.endpoint || c.url].filter(Boolean).join(' · ') || undefined, code: res.value })
                            reload()
                          })}
                        >
                          {t('revealSecret')}
                        </button>
                      </td>
                    </tr>
                  )
                })}
              </tbody>
            </table>
          </div>
        </div>
      ) : (
        <div className="empty-action">
          <Empty icon="shield">{t('noCredentials')}</Empty>
          <button type="button" className="text-action" onClick={openNew}>{t('addCredential')}</button>
        </div>
      )}

      <Section title={t('accessHistory')}>
        {data.history.length ? (
          <div className="panel table-panel">
            <div className="table-scroll">
              <table className="resource-table">
                <thead>
                  <tr>
                    <th scope="col">{t('time')}</th>
                    <th scope="col">{t('actor')}</th>
                    <th scope="col">{t('action')}</th>
                    <th scope="col">{t('credential')}</th>
                    <th scope="col">{t('via')}</th>
                    <th scope="col">{t('detail')}</th>
                  </tr>
                </thead>
                <tbody>
                  {data.history.map((h, i) => (
                    <tr key={`${h.objectId}-${i}`}>
                      <td className="cell-when">{h.time}</td>
                      <td data-label={t('actor')}>
                        <strong>{actorName(h.actor, t)}</strong>
                        {h.onBehalf && <span className="row-sub">{actorName(h.onBehalf, t)}</span>}
                      </td>
                      <td data-label={t('action')}>{h.action}</td>
                      <td data-label={t('credential')}>{h.objectName || <code>{h.objectId.slice(0, 8)}</code>}</td>
                      <td data-label={t('via')}>{h.via}</td>
                      <td data-label={t('detail')}>{h.detail || <span className="muted-dash">—</span>}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
        ) : <Empty icon="history">{t('noCredentialHistory')}</Empty>}
      </Section>

      <Modal open={!!form} title={form?.editId ? t('editCredential') : t('addCredential')} wide onClose={() => setForm(null)}>
        {form && (
          <form className="ws-form" onSubmit={e => { e.preventDefault(); void save(form) }}>
            <ErrorLine text={error} />
            <div className="form-grid">
              <label className="field">
                <span>{t('name')}</span>
                <input value={form.name} onChange={e => setForm({ ...form, name: e.target.value })} required />
              </label>
              <label className="field">
                <span>{t('kind')}</span>
                <select
                  value={form.kind}
                  disabled={!!form.editId}
                  onChange={e => {
                    const kind = e.target.value
                    setForm({ ...form, kind, policy: kind === 'api' ? 'use' : form.policy === 'use' ? 'never' : form.policy })
                  }}
                >
                  <option value="password">{t('kindPassword')}</option>
                  <option value="api">{t('kindApi')}</option>
                  <option value="token">{t('kindToken')}</option>
                  <option value="ssh">{t('kindSsh')}</option>
                  <option value="database">{t('kindDatabase')}</option>
                  <option value="note">{t('kindNote')}</option>
                </select>
              </label>
            </div>
            <div className="form-grid">
              <label className="field">
                <span>{t('vault')}</span>
                <input value={form.vault} onChange={e => setForm({ ...form, vault: e.target.value })} placeholder="default" />
              </label>
              <label className="field">
                <span>{t('agentPolicy')}</span>
                <select value={form.policy} onChange={e => setForm({ ...form, policy: e.target.value })}>
                  <option value="never">{t('policyNever')}</option>
                  {(form.kind === 'api' || form.endpoint !== '') && <option value="use">{t('policyUse')}</option>}
                  <option value="read">{t('policyRead')}</option>
                </select>
              </label>
            </div>
            {form.kind === 'api' ? (
              <div className="form-grid">
                <label className="field">
                  <span>{t('httpsEndpoint')}</span>
                  <input type="url" value={form.endpoint} onChange={e => setForm({ ...form, endpoint: e.target.value })} placeholder="https://api.example.com/v1/status" required />
                </label>
                <label className="field">
                  <span>{t('httpMethod')}</span>
                  <select value={form.method} onChange={e => setForm({ ...form, method: e.target.value })}>
                    <option value="GET">GET</option>
                    <option value="POST">POST</option>
                    <option value="HEAD">HEAD</option>
                  </select>
                </label>
                <label className="field">
                  <span>{t('headerName')}</span>
                  <input value={form.headerName} onChange={e => setForm({ ...form, headerName: e.target.value })} placeholder="Authorization" />
                </label>
              </div>
            ) : (
              <div className="form-grid">
                <label className="field">
                  <span>{t('username')}</span>
                  <input value={form.username} onChange={e => setForm({ ...form, username: e.target.value })} />
                </label>
                <label className="field">
                  <span>{t('url')}</span>
                  <input value={form.url} onChange={e => setForm({ ...form, url: e.target.value })} placeholder="https://example.com" />
                </label>
              </div>
            )}
            <label className="field">
              <span>{form.editId ? t('newSecretValue') : t('secretValue')}</span>
              {form.kind === 'ssh' || form.kind === 'note' ? (
                <textarea className="mono-textarea" rows={4} value={form.value} onChange={e => setForm({ ...form, value: e.target.value })} spellCheck={false} required={!form.editId} />
              ) : (
                <input type="password" value={form.value} onChange={e => setForm({ ...form, value: e.target.value })} autoComplete="new-password" required={!form.editId} />
              )}
            </label>
            <label className="field">
              <span>{t('note')}</span>
              <input value={form.note} onChange={e => setForm({ ...form, note: e.target.value })} />
            </label>
            <div className={editing ? 'modal-actions modal-actions-split' : 'modal-actions'}>
              {editing && (
                <div className="row-btns">
                  <button
                    type="button"
                    className="button danger"
                    onClick={() => confirm({
                      title: fill(t('deleteCredentialTitle'), { name: editing.name }),
                      consequence: t('deleteCredentialConsequence'),
                      confirmLabel: t('delete'),
                      run: async () => {
                        await mutate('DELETE', `/credentials/${encodeURIComponent(editing.id)}`, csrf, { version: editing.version })
                        setForm(null)
                        reload()
                      },
                    })}
                  >
                    {t('delete')}
                  </button>
                  {editing.endpoint && (
                    <button
                      type="button"
                      className="button"
                      disabled={busy}
                      onClick={() => void run(async () => {
                        const res = await mutate<{ status_code: number }>('POST', `/credentials/${encodeURIComponent(editing.id)}/test`, csrf)
                        setForm(null)
                        setResult(`${editing.name}: HTTP ${res.status_code}`)
                        reload()
                      })}
                    >
                      {t('testEndpoint')}
                    </button>
                  )}
                </div>
              )}
              <div className="row-btns">
                <button type="button" className="button" onClick={() => setForm(null)}>{t('cancel')}</button>
                <button type="submit" className="button primary" disabled={busy}>{t('save')}</button>
              </div>
            </div>
          </form>
        )}
      </Modal>

      <Modal open={!!grant} title={grant ? `${t('grantAgent')}: ${grant.cred.name}` : ''} onClose={() => setGrant(null)}>
        {grant && (
          <form
            className="ws-form"
            onSubmit={e => {
              e.preventDefault()
              void run(async () => {
                await mutate('POST', `/credentials/${encodeURIComponent(grant.cred.id)}/grants`, csrf, {
                  version: grant.cred.version,
                  agent: grant.agent,
                  mode: grant.mode,
                  hours: hoursOf(grant.duration),
                })
                setGrant(null)
                reload()
              })
            }}
          >
            <ErrorLine text={error} />
            <label className="field">
              <span>{t('agents')}</span>
              <select value={grant.agent} onChange={e => setGrant({ ...grant, agent: e.target.value })}>
                {data.agentChoices.map(ag => <option key={ag} value={ag}>{ag}</option>)}
              </select>
            </label>
            <div className="form-grid">
              <label className="field">
                <span>{t('grantMode')}</span>
                <select value={grant.mode} onChange={e => setGrant({ ...grant, mode: e.target.value })}>
                  {Boolean(grant.cred.endpoint) && <option value="use">{t('modeUse')}</option>}
                  {policyOf(grant.cred) === 'read' && <option value="read">{t('modeRead')}</option>}
                </select>
              </label>
              <div className="field">
                <span>{t('grantFor')}</span>
                <DurationInput value={grant.duration} onChange={v => setGrant({ ...grant, duration: v })} t={t} allowZero={false} />
              </div>
            </div>
            <div className="modal-actions">
              <button type="button" className="button" onClick={() => setGrant(null)}>{t('cancel')}</button>
              <button type="submit" className="button primary" disabled={busy}>{t('grantAgent')}</button>
            </div>
          </form>
        )}
      </Modal>

      {confirmDialog}
      <SecretModal secret={secret} onClose={() => setSecret(null)} t={t} />
    </div>
  )
}
