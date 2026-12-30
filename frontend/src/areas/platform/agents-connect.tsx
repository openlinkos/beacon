// Connect agent, one dialog for every kind of client: it asks which client, what the agent may do, which machines
// it uses, what it gets of the vault and until when, makes the agent, and ends on what to paste into the client.
// Claude Code and Codex sign in as the agent in the browser; a client that cannot gets a token, shown only then.
// An agent that is there already is connected in the same way, and only the client is asked for.
import { useState } from 'react'
import type { FormEvent, ReactNode } from 'react'
import { Icon } from '../../icons'
import { api, ApiError, errorText } from '../../lib/api'
import { msg, useI18n } from '../../lib/i18n'
import { bothAgentNames, bothNames } from '../../lib/people'
import { useMe } from '../../lib/session'
import { Dialog, Field, Modal, toast } from '../../ui'
import { grantHelp, grantLabel, modes, usePassword } from '../vault/shared'
import type { GrantMode } from '../vault/shared'
import { accessBody, AgentRoleField, DaysSelect, lasting, lifetime, MachinesPicker, noneChosen, openPlace, presetFor, usePlaces, within } from './agents-parts'
import type { Agent, AgentToken, Person, Place, Reach } from './agents-parts'
import { CopyLine } from './parts'
import { useSignInAgain } from './twofactor'

type Connection = { address: string; private_address?: boolean; snippets?: { key: string; title: string; text: string }[] }
type Created = Connection & { agent: Agent; token?: AgentToken; secret?: string }

// The clients, each with the name its agent starts with. One that signs in does so in the browser, as the agent;
// the others get a token.
const clients: { key: string; name: string; agent: string; signsIn?: boolean }[] = [
  { key: 'claude-code', name: 'Claude Code', agent: 'claude-code', signsIn: true },
  { key: 'codex', name: 'Codex', agent: 'codex', signsIn: true },
  { key: 'cursor', name: 'Cursor', agent: 'cursor' },
  { key: 'mcp', name: msg('Another MCP client'), agent: '' },
  { key: 'shell', name: msg('Command line'), agent: '' },
]
const clientOf = (key: string) => clients.find(c => c.key === key) ?? clients[0]

const fits = (name: string) => /^[a-z0-9][a-z0-9._-]{1,39}$/.test(name)

// free is name, or name-2 and so on where an agent has it.
const free = (name: string, taken: string[]) => {
  let out = name
  for (let n = 2; name && taken.includes(out); n++) out = `${name}-${n}`
  return out
}

function ClientField({ value, onChange }: { value: string; onChange: (key: string) => void }) {
  const { t } = useI18n()
  return (
    <Field label={t('Client')} htmlFor="agent-client">
      <select id="agent-client" value={value} onChange={e => onChange(e.target.value)}>
        {clients.map(c => <option key={c.key} value={c.key}>{t(c.name)}</option>)}
      </select>
    </Field>
  )
}

// VaultField opens places of the vault to the agent, each with a permission of its own; none at first.
function VaultField({ places, value, onChange }: { places: Place[]; value: Record<string, GrantMode | ''>; onChange: (v: Record<string, GrantMode | ''>) => void }) {
  const { t } = useI18n()
  return (
    <Field label={t('Vault')} help={Object.values(value).includes('use') ? t(grantHelp('use')) : undefined}>
      <ul className="member-list place-list">
        {places.map(p => (
          <li key={p.key}>
            <span>{p.name}</span>
            <select aria-label={p.name} value={value[p.key] ?? ''} onChange={e => onChange({ ...value, [p.key]: e.target.value as GrantMode | '' })}>
              <option value="">{t('None')}</option>
              {modes.map(m => <option key={m} value={m}>{t(grantLabel(m))}</option>)}
            </select>
          </li>
        ))}
      </ul>
    </Field>
  )
}

// ConnectAgent makes an agent: one's own or, for an administrator, that of any of people. taken are the names agents
// have; onDone comes after what there is to paste.
export function ConnectAgent({ people, taken, onClose, onMade, onDone }: {
  people?: Person[]; taken: string[]; onClose: () => void; onMade: () => Promise<void> | void; onDone: (name: string) => void
}) {
  const { t } = useI18n()
  const me = useMe()
  const [form, setForm] = useState({
    client: clients[0].key, name: null as string | null, display: '', owner: me.username ?? '', preset: presetFor(me.role),
    reach: { access: 'all', machines: [] } as Reach, vault: {} as Record<string, GrantMode | ''>, days: null as number | null, key: '',
  })
  const [error, setError] = useState('')
  const [unchosen, setUnchosen] = useState(false) // sent with machines to choose and none chosen
  const [busy, setBusy] = useState(false)
  const [others, setOthers] = useState<string[]>([]) // names of agents this person does not see
  const [made, setMade] = useState<{ created: Created; closed: [string, string][] } | null>(null)
  const again = useSignInAgain('agent')
  const [unlock, passwordDialog] = usePassword()
  const own = form.owner === me.username
  const places = usePlaces(own, !!me.features.vault)
  const client = clientOf(form.client)
  const name = form.name ?? free(client.agent, [...taken, ...others])
  // a sign-in asks in the browser how long it lasts, so its agent has no end unless one is chosen; a token has one
  // unless no end is
  const days = form.days ?? (client.signsIn ? 0 : 90)
  const roleOf = (owner: string) => (owner === me.username ? me.role : people?.find(p => p.username === owner)?.role) ?? 'viewer'

  // open gives the agent what was chosen of the vault, and says of each place it could not open why.
  async function open(agent: string, until: string) {
    const closed: [string, string][] = []
    let cancelled = false
    for (const p of places) {
      const mode = form.vault[p.key]
      if (!mode) continue
      try {
        if (cancelled || !await unlock(() => openPlace(agent, p, mode, until))) {
          cancelled = true
          closed.push([p.name, t('Your password was not entered.')])
        }
      } catch (err) {
        closed.push([p.name, errorText(err)])
      }
    }
    return closed
  }

  async function connect(e: FormEvent) {
    e.preventDefault()
    if (form.preset !== 'auditor' && noneChosen(form.reach)) return setUnchosen(true)
    setBusy(true)
    setError('')
    const until = days ? lasting(days) : undefined
    const key = client.key === 'shell' ? form.key.trim() : ''
    try {
      const created = await again.run(() => api.post<Created>('/agents', {
        name, display_name: form.display.trim() || undefined, owner: form.owner, preset: form.preset, until, ...accessBody(form.preset === 'auditor' && noneChosen(form.reach) ? { access: 'none', machines: [] } : form.reach),
        expires: client.signsIn ? undefined : lifetime(days), ssh_keys: key ? [key] : undefined,
      }))
      const closed = await open(created.agent.name, until ?? lasting(365))
      await onMade()
      setMade({ created, closed })
    } catch (err) {
      const exists = err instanceof ApiError && err.code === 'agent.exists'
      if (exists) setOthers([...others, name])
      setError(exists ? t('An agent with this name exists.') : again.problem(err))
    } finally {
      setBusy(false)
    }
  }

  if (made) {
    return (
      <Paste client={client.key} name={made.created.agent.name} connection={made.created} secret={made.created.secret} onClose={() => onDone(made.created.agent.name)}>
        {made.closed.length > 0 && (
          <div className="operation-error" role="alert">
            <p>{t('Some vault access was not given. Give it on the agent’s page.')}</p>
            <ul>{made.closed.map(([place, why]) => <li key={place}><strong>{place}</strong> {why}</li>)}</ul>
          </div>
        )}
      </Paste>
    )
  }
  return (
    <>
      <Dialog title={t('Connect agent')} onClose={onClose}
        footer={(
          <>
            <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
            <button type="submit" form="agent-form" className="button primary" disabled={busy || !fits(name)}>{t('Connect agent')}</button>
          </>
        )}>
        <form id="agent-form" className="admin-form" onSubmit={e => void connect(e)}>
          {error && <p className="operation-error" role="alert">{error}</p>}
          <div className="field-pair">
            <ClientField value={form.client} onChange={key => setForm({ ...form, client: key, days: form.days || null })} />
            <Field label={t('Name')} htmlFor="agent-name" error={name.length > 1 && !fits(name) ? t('2 to 40 lower-case letters, digits, dots, dashes or underscores') : undefined}>
              <input id="agent-name" value={name} onChange={e => setForm({ ...form, name: e.target.value.toLowerCase() })} required maxLength={40} autoFocus autoComplete="off" spellCheck={false} />
            </Field>
          </div>
          <Field label={t('Display name')} htmlFor="agent-display">
            <input id="agent-display" value={form.display} onChange={e => setForm({ ...form, display: e.target.value })} maxLength={64} autoComplete="off" />
          </Field>
          {people && (
            <Field label={t('Owner')} htmlFor="agent-owner">
              <select id="agent-owner" value={form.owner} onChange={e => setForm({ ...form, owner: e.target.value, preset: within(form.preset, roleOf(e.target.value)), vault: { ...form.vault, personal: '' } })}>
                {people.map(p => <option key={p.username} value={p.username}>{bothNames(p)}</option>)}
              </select>
            </Field>
          )}
          <AgentRoleField role={roleOf(form.owner)} value={form.preset} onChange={preset => setForm({ ...form, preset })} />
          {form.preset !== 'auditor' && (
            <Field label={t('Machines')}>
              <MachinesPicker value={form.reach} unchosen={unchosen} onChange={reach => { setUnchosen(false); setForm({ ...form, reach }) }} />
            </Field>
          )}
          {places.length > 0 && <VaultField places={places} value={form.vault} onChange={vault => setForm({ ...form, vault })} />}
          <Field label={t('Valid for')} htmlFor="agent-days" help={!days && Object.values(form.vault).some(Boolean) ? t('Vault access ends after 365 days.') : undefined}>
            <DaysSelect id="agent-days" value={days} endless onChange={d => setForm({ ...form, days: d })} />
          </Field>
          {client.key === 'shell' && (
            <Field label={t('SSH public key')} htmlFor="agent-key" help={t('Optional, for ssh, scp and rsync. Such as the content of ~/.ssh/id_ed25519.pub.')}>
              <textarea id="agent-key" className="mono-textarea" rows={2} value={form.key} onChange={e => setForm({ ...form, key: e.target.value })} spellCheck={false} />
            </Field>
          )}
          {again.fields}
        </form>
      </Dialog>
      {passwordDialog}
    </>
  )
}

// ConnectClient connects another client as an agent that is there.
export function ConnectClient({ agent, onClose, onMade }: { agent: string; onClose: () => void; onMade: () => void }) {
  const { t } = useI18n()
  const [key, setKey] = useState(clients[0].key)
  const [days, setDays] = useState(90)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [made, setMade] = useState<{ connection: Connection; secret?: string } | null>(null)
  const again = useSignInAgain('connect')
  const client = clientOf(key)
  const path = '/agents/' + encodeURIComponent(agent)

  async function connect(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      if (client.signsIn) {
        setMade({ connection: (await api.get<{ connection: Connection }>(path)).connection })
      } else {
        const out = await again.run(() => api.post<Created>(path + '/tokens', { expires: lifetime(days) }))
        setMade({ connection: out, secret: out.secret })
        onMade()
      }
    } catch (err) {
      setError(again.problem(err))
    } finally {
      setBusy(false)
    }
  }

  if (made) return <Paste client={client.key} name={agent} {...made} onClose={onClose} />
  return (
    <Dialog title={t('Connect {name}', { name: agent })} onClose={onClose}
      footer={(
        <>
          <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
          <button type="submit" form="connect-form" className="button primary" disabled={busy}>{t('Connect')}</button>
        </>
      )}>
      <form id="connect-form" className="admin-form" onSubmit={e => void connect(e)}>
        {error && <p className="operation-error" role="alert">{error}</p>}
        <ClientField value={key} onChange={setKey} />
        {!client.signsIn && <Field label={t('Valid for')} htmlFor="connect-days"><DaysSelect id="connect-days" value={days} endless onChange={setDays} /></Field>}
        {again.fields}
      </form>
    </Dialog>
  )
}

function CopyField({ name, text, secret }: { name: string; text: string; secret?: boolean }) {
  return <div className="form-field"><span className="form-field-name">{name}</span><CopyLine text={text} secret={secret} /></div>
}

function OnceNote() {
  const { t } = useI18n()
  return <p className="once-note"><Icon name="triangle-alert" size="sm" /><span>{t('The token is shown only now.')}</span></p>
}

// Paste is what connects the client: the command, the file or the address to give it. What holds a token is closed
// only with Done, since it is not shown again.
function Paste({ client, name, connection, secret, onClose, children }: { client: string; name: string; connection: Connection; secret?: string; onClose: () => void; children?: ReactNode }) {
  const { t } = useI18n()
  const text = (key: string) => connection.snippets?.find(s => s.key === key)?.text ?? ''
  let body: ReactNode
  switch (client) {
    case 'cursor':
      body = <CopyField name={t('Put this in ~/.cursor/mcp.json')} text={text('cursor')} secret />
      break
    case 'mcp':
      body = (
        <>
          <CopyField name={t('MCP address')} text={connection.address} />
          <CopyField name={t('Header (no browser sign-in)')} text={`Authorization: Bearer ${secret}`} secret />
          <CopyField name={t('Token')} text={secret ?? ''} secret />
          {connection.private_address && <p className="field-help">{t('A client hosted elsewhere cannot reach this address.')}</p>}
        </>
      )
      break
    case 'shell':
      body = (
        <>
          <CopyField name={t('Token')} text={secret ?? ''} secret />
          <CopyField name="curl" text={text('curl')} secret />
          {text('ssh') && <CopyField name="~/.ssh/config" text={text('ssh')} />}
        </>
      )
      break
    default:
      body = <CopyField name={t('Run this, then sign in as {name} in the browser', { name })} text={text(client)} />
  }
  return (
    <Modal open once={!!secret} title={t('Connect {name}', { name })} onClose={onClose} footer={<button type="button" className="button primary" onClick={onClose}>{t('Done')}</button>}>
      <div className="paste">
        {children}
        {body}
        {secret && <OnceNote />}
      </div>
    </Modal>
  )
}

// NewToken makes another token of an agent, one of agents when none is given, and then shows its secret with the ways
// to use it.
export function NewToken({ agent, agents = [], onClose, onMade }: { agent?: string; agents?: { name: string; display_name?: string }[]; onClose: () => void; onMade: () => void }) {
  const { t } = useI18n()
  const [whose, setWhose] = useState(agent ?? agents[0]?.name ?? '')
  const [days, setDays] = useState(90)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [created, setCreated] = useState<Created | null>(null)
  const again = useSignInAgain('token')

  async function make(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      setCreated(await again.run(() => api.post<Created>('/agents/' + encodeURIComponent(whose) + '/tokens', { expires: lifetime(days) })))
      onMade()
    } catch (err) {
      setError(again.problem(err))
    } finally {
      setBusy(false)
    }
  }

  if (created) {
    return (
      <Modal open once title={t('Token for {name}', { name: created.agent.name })} onClose={onClose} footer={<button type="button" className="button primary" onClick={onClose}>{t('Done')}</button>}>
        <div className="paste">
          <OnceNote />
          <CopyField name={t('Token')} text={created.secret ?? ''} secret />
          {created.snippets?.map(s => <CopyField key={s.key} name={s.title} text={s.text} secret={s.key !== 'ssh'} />)}
        </div>
      </Modal>
    )
  }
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
              {agents.map(a => <option key={a.name} value={a.name}>{bothAgentNames(a)}</option>)}
            </select>
          </Field>
        )}
        <Field label={t('Valid for')} htmlFor="token-expires"><DaysSelect id="token-expires" value={days} endless onChange={setDays} /></Field>
        {again.fields}
      </form>
    </Dialog>
  )
}

// EditToken changes how long a token of an agent lasts, counted from now; its secret stays.
export function EditToken({ token, onClose, onSaved }: { token: { name: string; lifetime: string }; onClose: () => void; onSaved: () => void }) {
  const { t } = useI18n()
  const [days, setDays] = useState(token.lifetime === 'never' ? 0 : 90)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const again = useSignInAgain('token-edit')

  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      await again.run(() => api.patch('/tokens/' + encodeURIComponent(token.name), { expires: lifetime(days) }))
      toast(t('Saved'))
      onSaved()
    } catch (err) {
      setError(again.problem(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog title={t('Edit {name}', { name: token.name })} onClose={onClose}
      footer={(
        <>
          <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
          <button type="submit" form="token-edit-form" className="button primary" disabled={busy}>{t('Save')}</button>
        </>
      )}>
      <form id="token-edit-form" className="admin-form" onSubmit={e => void save(e)}>
        {error && <p className="operation-error" role="alert">{error}</p>}
        <Field label={t('Valid for')} htmlFor="token-edit-days" help={days ? t('Counted from now.') : undefined}><DaysSelect id="token-edit-days" value={days} endless onChange={setDays} /></Field>
        {again.fields}
      </form>
    </Dialog>
  )
}
