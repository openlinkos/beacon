// What the pages and dialogs of agents share: an agent as the API answers it, the names of the roles, and the
// fields that choose what an agent may do: its role, its machines and what it gets of the vault.
import { useEffect, useRef } from 'react'
import { api, useResource } from '../../lib/api'
import { msg, useI18n } from '../../lib/i18n'
import { Field, Mono } from '../../ui'
import { canManage } from '../vault/shared'
import type { Collection, Grant, GrantMode } from '../vault/shared'
import type { Callback } from './activity-callback'

export type Key = { key: string; fingerprint: string; comment?: string; added?: string; via?: string }
export type AgentToken = { name: string; created: string; expires?: string; lifetime: string; renewed?: string }
// SignIn is a client signed in as the agent through the browser. One that is limited keeps to less than the agent.
export type SignIn = { id: string; client: string; preset: string; limited?: boolean; machine_access: string; everything?: boolean; machines?: string[]; created: string; last_used?: string; expires?: string }
export type Agent = {
  name: string; display_name?: string; owner: string; actor: string; preset: string; wanted: string[]; scopes: string[]
  machine_access: string; everything?: boolean; machines?: string[]; machine_summary: string
  ssh_keys?: Key[]; tokens?: AgentToken[]; grants?: SignIn[]; client?: string; created: string; created_by?: string
  until?: string // when it ends, with every credential of it
  version: number; disabled?: boolean; callback?: Callback
  directory?: boolean // it is shown the names of what its owner has and it was not given
}
export type Person = { username: string; display_name: string; role: string }
type Machine = { name: string; critical?: boolean }

// presetsOf are the roles an agent may have, by its owner's. An auditor's reads what only an owner reads besides, so
// a user or an operator gives it to none.
const presetsOf: Record<string, string[]> = {
  viewer: ['readonly'], auditor: ['readonly', 'auditor'], oncall: ['readonly', 'oncall'], operator: ['readonly', 'oncall', 'operator'],
  owner: ['readonly', 'auditor', 'oncall', 'operator', 'owner'],
}
const given = (role?: string) => presetsOf[role ?? ''] ?? presetsOf.viewer

// presetFor is the role a new agent of a person with role starts with: the strongest but the owner's, which is chosen on purpose.
export const presetFor = (role?: string) => given(role).filter(p => p !== 'owner').at(-1) ?? 'readonly'

// within is preset, or the one a new agent of a person with role starts with where they do not give preset.
export const within = (preset: string, role?: string) => given(role).includes(preset) ? preset : presetFor(role)

export function useAgentRole() {
  const { t } = useI18n()
  return (p: string) => ({ readonly: t('Read only'), auditor: t('Auditor'), oncall: t('User'), operator: t('Operator'), owner: t('Owner'), custom: t('Custom') } as Record<string, string>)[p] ?? p
}

// what each role may do; each may do what the one before it may, but an auditor, who only reads
const roleHelp: Record<string, string> = {
  readonly: msg('Sees alerts, machines, sessions and replays'),
  auditor: msg('Reads all records, raises alerts and changes nothing'),
  oncall: msg('Handles alerts and uses authorised machines and clusters'),
  operator: msg('Also manages machines and schedules maintenance'),
  owner: msg('Everything, with people, agents and settings'),
}

// AgentRoleField chooses an agent's role, no more than its owner's; a custom one stays where it is.
export function AgentRoleField({ role, value, custom, onChange }: { role?: string; value: string; custom?: boolean; onChange: (v: string) => void }) {
  const { t } = useI18n()
  const name = useAgentRole()
  const offered = presetsOf.owner.filter(p => p === value || given(role ?? 'operator').includes(p))
  return (
    <Field label={t('Role')}>
      <div className="choice-list" role="radiogroup" aria-label={t('Role')}>
        {[...offered, ...(custom ? ['custom'] : [])].map(p => (
          <label key={p} className="choice">
            <input type="radio" name="agent-role" value={p} checked={value === p} onChange={() => onChange(p)} />
            <span className="choice-text"><span>{name(p)}</span>{roleHelp[p] && <small className="field-help">{t(roleHelp[p])}</small>}</span>
          </label>
        ))}
      </div>
    </Field>
  )
}

// visibilities are what an agent is shown the names of: what it was given, or, with the directory, all its owner sees.
export const visibilities = [
  { directory: false, name: msg('Only what it was given') },
  { directory: true, name: msg('Names of everything its owner sees'), help: msg('Vault items, clusters and databases, for it to request. No secrets.') },
]
export const visibility = (directory?: boolean) => visibilities[directory ? 1 : 0].name

export function VisibilityField({ value, onChange }: { value: boolean; onChange: (directory: boolean) => void }) {
  const { t } = useI18n()
  return (
    <Field label={t('Visibility')}>
      <div className="choice-list" role="radiogroup" aria-label={t('Visibility')}>
        {visibilities.map(v => (
          <label key={v.name} className="choice">
            <input type="radio" name="agent-visibility" checked={value === v.directory} onChange={() => onChange(v.directory)} />
            <span className="choice-text"><span>{t(v.name)}</span>{v.help && <small className="field-help">{t(v.help)}</small>}</span>
          </label>
        ))}
      </div>
    </Field>
  )
}

// Reach is what an agent is given: all (machines, clusters and databases), machines (all of them alone, which an agent
// may have from before all covered the rest), named or none.
export type Reach = { access: string; machines: string[] }

// noneChosen is whether a reach is of chosen machines, and none is: it is asked about before it is saved.
export const noneChosen = (r: Reach) => r.access === 'named' && r.machines.length === 0

export function MachinesPicker({ value: { access, machines }, onChange, machinesOnly, unchosen }: { value: Reach; onChange: (v: Reach) => void; machinesOnly?: boolean; unchosen?: boolean }) {
  const { t } = useI18n()
  const missing = unchosen && access === 'named' && !machines.length // it was to be saved so
  const problem = useRef<HTMLElement>(null)
  useEffect(() => { if (missing) problem.current?.scrollIntoView({ block: 'center' }) }, [missing])
  const list = useResource<{ machines: Machine[] }>('/machines')
  const pick = (access: string, machines: string[]) => onChange({ access, machines })
  return (
    <div className="admin-form">
      <div className="choice-list" role="radiogroup" aria-label={t('Machines')}>
        <label className="choice"><input type="radio" checked={access === 'all'} onChange={() => pick('all', [])} /><span>{t('All machines, clusters and databases, including those added later')}</span></label>
        {machinesOnly && <label className="choice"><input type="radio" checked={access === 'machines'} onChange={() => pick('machines', [])} /><span>{t('All machines, including machines added later')}</span></label>}
        <label className="choice"><input type="radio" checked={access === 'named'} onChange={() => pick('named', machines)} /><span>{t('Selected machines')}</span></label>
        <label className="choice"><input type="radio" checked={access === 'none'} onChange={() => pick('none', [])} /><span>{t('No machines')}</span></label>
      </div>
      {missing && <small ref={problem} className="form-field-error" role="alert">{t('Choose at least one, or No machines.')}</small>}
      {access === 'named' && (
        <div className="member-list">
          {(list.data?.machines ?? []).map(m => (
            <label key={m.name} className="choice">
              <input type="checkbox" checked={machines.includes(m.name)} onChange={e => pick(access, e.target.checked ? [...machines, m.name] : machines.filter(x => x !== m.name))} />
              <span><Mono>{m.name}</Mono>{m.critical && <span className="state-pill" data-tone="warning">{t('Core')}</span>}</span>
            </label>
          ))}
          {list.data && list.data.machines.length === 0 && <p className="field-help">{t('No machines')}</p>}
        </div>
      )}
    </div>
  )
}

// accessBody is a reach as the API takes it.
export const accessBody = ({ access, machines }: Reach) => access === 'none' ? { machine_access: 'named', machines: [] } : { machine_access: access, machines }

// Place is a part of the vault that is opened as a whole: a collection, or somebody's own vault.
export type Place = { key: string; name: string; body: { personal: true } | { collection_id: string } }

// usePlaces are the places this person may open to an agent of owner: the collections they manage and, to their own
// agents, their own vault. None are read unless on.
export function usePlaces(own: boolean, on = true): Place[] {
  const { t } = useI18n()
  const list = useResource<{ collections: Collection[] }>(on ? '/vault/collections' : null)
  if (!on) return []
  return [
    ...(own ? [{ key: 'personal', name: t('My vault'), body: { personal: true } } as Place] : []),
    ...(list.data?.collections ?? []).filter(c => canManage(c.permission)).map(c => ({ key: c.id, name: c.name, body: { collection_id: c.id } })),
  ]
}

export const openPlace = (agent: string, place: Place, mode: GrantMode, until: string) => api.post<Grant>('/vault/grants', { ...place.body, agent, mode, until })

export const lasting = (days: number) => new Date(Date.now() + days * 86400_000).toISOString()

// lifetime is how long a token lasts, as the API takes it, of what DaysSelect chose.
export const lifetime = (days: number) => days ? `${days}d` : 'never'

// DaysSelect is for how long: days, or 0 for no end where that is offered.
export function DaysSelect({ id, value, endless, onChange }: { id: string; value: number; endless?: boolean; onChange: (days: number) => void }) {
  const { t } = useI18n()
  return (
    <select id={id} value={value} onChange={e => onChange(Number(e.target.value))}>
      {[1, 7, 30, 90, 365].map(d => <option key={d} value={d}>{d === 1 ? t('1 day') : t('{count} days', { count: d })}</option>)}
      {endless && <option value={0}>{t('No end')}</option>}
    </select>
  )
}
