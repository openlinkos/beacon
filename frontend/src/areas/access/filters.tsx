// Who and where a list of records is narrowed to, chosen from those there are, and the agent run or the alert it is
// for: for the bastion's records and the logs.
import { useMemo } from 'react'
import { useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { bothNames } from '../../lib/people'
import { useQueryParam } from '../../lib/router'
import { useCalled, useCan, useMe } from '../../lib/session'
import { Choose, Only, setFilter } from '../../ui'
import type { Choices } from '../../ui'
import type { Agent } from '../platform/agents'
import type { Cluster, Database, MachineList } from './types'

const byName = (a: [string, string], b: [string, string]) => a[1].localeCompare(b[1])

// WhoFilter is a person, with their agents (?person=), or one agent (?actor=OWNER / AGENT); for sign-ins a person alone
// (username: ?username=). Whoever may not read the accounts chooses among those whose sessions they may see.
export function WhoFilter({ username }: { username?: boolean }) {
  const { t } = useI18n()
  const me = useMe()
  const called = useCalled()
  const admin = useCan('accounts:write') && me.kind === 'person'
  const people = useResource<{ users: { username: string; display_name: string }[] }>(admin ? '/users' : null)
  const seen = useResource<{ sessions: { agent: string; principal?: string }[] }>(admin ? null : '/sessions', { query: { limit: 200 } })
  const agents = useResource<{ agents: Agent[] }>(username ? null : '/agents')
  const name = username ? 'username' : 'person'
  const person = useQueryParam(name)
  const actor = useQueryParam('actor')
  const choices = useMemo((): Choices => {
    const names = new Map((people.data?.users ?? []).map(u => [u.username, bothNames(u)]))
    const others = new Set((agents.data?.agents ?? []).map(a => a.actor))
    if (!admin && me.username) names.set(me.username, me.username)
    for (const s of seen.data?.sessions ?? []) {
      const owner = s.agent.split(' / ')[0]
      if (s.agent.includes(' / ')) others.add(s.agent)
      if (s.principal?.startsWith('user:') || s.agent.includes(' / ')) names.set(owner, names.get(owner) ?? owner)
    }
    return [
      { label: t('People'), options: [...names].map(([v, text]): [string, string] => ['person:' + v, text]).sort(byName) },
      { label: 'Agent', options: [...others].map((v): [string, string] => ['actor:' + v, called(v, true)]).sort(byName) },
    ]
  }, [people.data, seen.data, agents.data, admin, me.username, called, t])
  return (
    <Choose label={t('Done by')} choices={choices} value={actor ? 'actor:' + actor : person && 'person:' + person}
      onChange={v => setFilter({ [name]: v.startsWith('person:') ? v.slice(7) : null, actor: v.startsWith('actor:') ? v.slice(6) : null })} />
  )
}

// useTargets are the machines, databases and clusters there are, with the accounts of each.
export function useTargets() {
  const { t } = useI18n()
  const machines = useResource<MachineList>('/machines')
  const databases = useResource<{ databases: Database[] }>('/databases')
  const clusters = useResource<{ clusters: Cluster[] }>(useCan('status:read|kubernetes:access|machines:write') ? '/kubernetes/clusters' : null)
  return useMemo(() => {
    const accounts = new Map<string, string[]>()
    for (const m of machines.data?.machines ?? []) accounts.set(m.name, m.accounts.map(a => a.name))
    for (const d of databases.data?.databases ?? []) accounts.set('database:' + d.name, d.accounts.map(a => a.name))
    const of = (list: { name: string }[] | undefined, before = '') => (list ?? []).map((x): [string, string] => [before + x.name, x.name]).sort(byName)
    const targets: Choices = [
      { label: t('Machines'), options: of(machines.data?.machines) },
      { label: t('Databases'), options: of(databases.data?.databases, 'database:') },
      { label: t('Clusters'), options: of(clusters.data?.clusters, 'cluster:') },
    ]
    return { targets, accounts }
  }, [machines.data, databases.data, clusters.data, t])
}

export function TargetFilter({ targets }: { targets: Choices }) {
  const { t } = useI18n()
  const machine = useQueryParam('machine')
  return <Choose label={t('Machine')} choices={targets} value={machine} onChange={v => setFilter({ machine: v, account: null })} />
}

// RunFilter is the agent run a list is narrowed to (?run=), or the alert whose agent runs it is (?alert=). There is no
// list to choose one from: a press on a record's run, or a link, asks for it, and a press here stops.
export function RunFilter() {
  const { t } = useI18n()
  const run = useQueryParam('run')
  const alert = useQueryParam('alert')
  const known = useResource<{ alert: { title: string } }>(useCan('status:read') && alert ? '/alerts/' + encodeURIComponent(alert) : null)
  const said = (what: string, name: string) => what + ' · ' + (name.length > 40 ? name.slice(0, 40) + '…' : name)
  return (
    <>
      {run && <Only on onChange={() => setFilter({ run: null })}>{said(t('Agent run'), run)}</Only>}
      {alert && <Only on onChange={() => setFilter({ alert: null })}>{said(t('Alert'), known.data?.alert.title || alert)}</Only>}
    </>
  )
}
