// What the bastion's lists name in the same way: a machine, a cluster or a database, with its mark, and the marks of
// the kinds of session.
import { useMemo } from 'react'
import { useResource } from '../../lib/api'
import { href } from '../../lib/router'
import { Mark } from '../../ui'
import { typeMarks } from '../monitoring/shared'
import { enc } from './types'
import type { Database, DatabaseEngine, Session } from './types'

// kindIcons are the icons of a session's kinds. One on a database has its engine's.
const kindIcons: Record<string, string> = {
  shell: 'terminal', exec: 'zap', sftp: 'folder', file: 'file-text', forward: 'network', subsystem: 'plug', database: 'database',
  kube_exec: 'container', kube_attach: 'container', kube_port_forward: 'network',
}

export function sessionIcon(s: Session): string {
  return typeMarks[s.database?.kind as DatabaseEngine]?.icon ?? kindIcons[s.kind] ?? kindIcons.shell
}

// targetOf reads a record's machine, which is cluster:NAME for a pod's cluster and database:NAME for a database.
export function targetOf(machine: string): { kind: 'machine' | 'cluster' | 'database'; name: string } {
  const at = /^(cluster|database):(.+)$/.exec(machine)
  return at ? { kind: at[1] as 'cluster' | 'database', name: at[2] } : { kind: 'machine', name: machine }
}

export function targetIcon(kind: 'machine' | 'cluster' | 'database', engine?: DatabaseEngine): string {
  if (kind === 'cluster') return 'container'
  if (kind === 'database') return engine ? typeMarks[engine].icon : 'database'
  return 'server'
}

// useEngines are the kinds of the databases by name, read when some of the rows are on one.
export function useEngines(rows: { machine: string }[] | undefined): Map<string, DatabaseEngine> {
  const any = !!rows?.some(r => r.machine.startsWith('database:'))
  const list = useResource<{ databases: Database[] }>(any ? '/databases' : null)
  return useMemo(() => new Map((list.data?.databases ?? []).map(d => [d.name, d.engine])), [list.data])
}

// targetHref is where it is looked after.
export function targetHref(machine: string): string {
  const { kind, name } = targetOf(machine)
  return href({ machine: '/machines/', cluster: '/clusters/', database: '/databases/' }[kind] + enc(name))
}

// Target is a machine, a cluster or a database with the account used there; icon is another than its own.
export function Target({ machine, account, engines, icon }: { machine: string; account?: string; engines?: Map<string, DatabaseEngine>; icon?: string }) {
  const { kind, name } = targetOf(machine)
  return (
    <span className="target">
      <Mark icon={icon ?? targetIcon(kind, engines?.get(name))} size="sm" quiet />
      <span><strong>{name}</strong>{account && <small>{account}</small>}</span>
    </span>
  )
}
