// The machines a job runs on, ticked in the tree of groups: a group ticked is every machine in it and under
// it, those added later too; unticking a machine in it leaves the others ticked one by one. Only machines
// the person may use are listed. One chosen before that they may use no more stays, so that it can be
// unticked.
import { useMemo, useState } from 'react'
import type { ReactNode } from 'react'
import { Icon } from '../../icons'
import { useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { tellingNotes } from './tree'
import { isTelnet } from './types'
import type { Machine, MachineGroup, MachineList } from './types'

export type Picked = { machines: string[]; groups: string[] }

type Node = { id: string; name: string; group?: MachineGroup; children: Node[]; machines: Machine[] }

const NONE = '~'

// useJobMachines is what the picker lists: the machines the person may use (with files, those that take
// files) and the groups.
export function useJobMachines(files = false) {
  const machines = useResource<MachineList>('/machines', { interval: 60_000 })
  const groups = useResource<{ groups: MachineGroup[] }>('/machine-groups')
  const usable = useMemo(() => machines.data?.machines.filter(m => m.access.length > 0 && !(files && isTelnet(m))), [machines.data, files])
  return { machines: usable, groups: groups.data?.groups ?? [], error: machines.error }
}

// under is every machine in a node and the nodes under it.
const under = (n: Node): string[] => [...new Set([...n.machines.map(m => m.name), ...n.children.flatMap(under)])]

function treeOf(machines: Machine[], groups: MachineGroup[], noneLabel: string): Node[] {
  const byName = (a: { name: string }, b: { name: string }) => a.name.localeCompare(b.name, undefined, { numeric: true })
  const node = (g: MachineGroup): Node => ({
    id: g.id, name: g.name, group: g, children: groups.filter(c => c.parent === g.id).sort(byName).map(node).filter(c => under(c).length > 0),
    machines: machines.filter(m => m.groups.includes(g.id)).sort(byName),
  })
  const top = groups.filter(g => !g.parent).sort(byName).map(node).filter(n => under(n).length > 0)
  const loose = machines.filter(m => m.groups.length === 0).sort(byName)
  return loose.length ? [...top, { id: NONE, name: noneLabel, children: [], machines: loose }] : top
}

function walk(nodes: Node[]): Node[] {
  return nodes.flatMap(n => [n, ...walk(n.children)])
}

// machinesOf names the machines what is ticked comes to, a group's among them.
export function machinesOf(picked: Picked, machines: Machine[], groups: MachineGroup[]): string[] {
  const chosen = walk(treeOf(machines, groups, '')).filter(n => picked.groups.includes(n.id))
  return [...new Set([...picked.machines, ...chosen.flatMap(under)])].sort()
}

export function MachinePicker({ machines, groups, value, onChange }: {
  machines: Machine[]
  groups: MachineGroup[]
  value: Picked
  onChange: (v: Picked) => void
}) {
  const { t } = useI18n()
  const [query, setQuery] = useState('')
  const [folded, setFolded] = useState<string[]>([])
  const q = query.trim().toLowerCase()
  const tree = useMemo(() => treeOf(machines, groups, t('Not in a group')), [machines, groups, t])
  const nodes = useMemo(() => walk(tree), [tree])
  const known = useMemo(() => new Map(machines.map(m => [m.name, m])), [machines])
  const noteOf = useMemo(() => tellingNotes(machines), [machines])
  const ticked = new Set(machinesOf(value, machines, groups))
  const lost = [
    ...value.groups.filter(id => !nodes.some(n => n.id === id)).map(id => ({ name: groups.find(g => g.id === id)?.path ?? id, untick: () => onChange(drop([], [id])) })),
    ...value.machines.filter(n => !known.has(n)).map(name => ({ name, untick: () => onChange(drop([name])) })),
  ]
  const seen = (m: Machine) => !q || [m.name, m.note ?? '', ...Object.entries(m.labels).map(([k, v]) => k + '=' + v)].some(x => x.toLowerCase().includes(q))

  // drop takes machines out, and the groups that would bring them back: their other machines stay ticked
  const drop = (names: string[], ids: string[] = []): Picked => {
    const out = new Set(names)
    const broken = nodes.filter(n => value.groups.includes(n.id) && !ids.includes(n.id) && under(n).some(x => out.has(x)))
    const kept = new Set([...value.machines, ...broken.flatMap(under)])
    return { machines: [...kept].filter(n => !out.has(n)), groups: value.groups.filter(g => !ids.includes(g) && !broken.some(b => b.id === g)) }
  }
  const tickMachine = (name: string, on: boolean) => onChange(on ? { ...value, machines: [...value.machines, name] } : drop([name]))
  const tickNode = (n: Node, on: boolean) => {
    const shown = q ? under(n).filter(name => seen(known.get(name)!)) : under(n)
    const ids = walk([n]).map(x => x.id)
    if (!on) return onChange(drop(shown, q ? [] : ids))
    // a group found by a search, or that is none, ticks the machines shown
    if (q || !n.group) return onChange({ ...value, machines: [...new Set([...value.machines, ...shown])] })
    onChange({ machines: value.machines.filter(x => !shown.includes(x)), groups: [...value.groups.filter(g => !ids.includes(g)), n.id] })
  }

  const machine = (m: Machine, depth: number, key: string) => (
    <li key={key}>
      <label className="job-pick" style={{ paddingInlineStart: 8 + depth * 16 }} title={m.note || undefined}>
        <input type="checkbox" checked={ticked.has(m.name)} onChange={e => tickMachine(m.name, e.target.checked)} />
        <span>{m.name}</span>
        {noteOf(m) && <small>{m.note}</small>}
      </label>
    </li>
  )
  const node = (n: Node, depth: number): ReactNode => {
    const shown = under(n).filter(name => seen(known.get(name)!))
    if (q && shown.length === 0) return null
    const open = q !== '' || !folded.includes(n.id)
    const count = shown.filter(x => ticked.has(x)).length
    return (
      <li key={n.id}>
        <div className="job-pick job-pick-group" style={{ paddingInlineStart: 8 + depth * 16 }}>
          <button type="button" className="tree-toggle" aria-expanded={open} aria-label={open ? t('Collapse {name}', { name: n.name }) : t('Expand {name}', { name: n.name })}
            onClick={() => setFolded(open ? [...folded, n.id] : folded.filter(x => x !== n.id))}>
            <Icon name={open ? 'chevron-down' : 'chevron-right'} size="xs" />
          </button>
          <label>
            <input type="checkbox" checked={count === shown.length} ref={el => { if (el) el.indeterminate = count > 0 && count < shown.length }}
              onChange={() => tickNode(n, count < shown.length)} />
            <span>{n.name}</span>
            <small>{shown.length}</small>
          </label>
        </div>
        {open && <ul>{n.children.map(c => node(c, depth + 1))}{n.machines.filter(seen).map(m => machine(m, depth + 2, n.id + '/' + m.name))}</ul>}
      </li>
    )
  }
  const none = q !== '' && !machines.some(seen)
  return (
    <div className="job-picker">
      <label className="search-input-wrap">
        <Icon name="search" size="xs" />
        <input type="search" value={query} placeholder={t('Search machines')} aria-label={t('Search machines')} onChange={e => setQuery(e.target.value)} />
      </label>
      <p className="job-picked">
        <span>{ticked.size ? t('{count} machines chosen', { count: ticked.size }) : t('No machine chosen')}</span>
        {ticked.size + lost.length > 0 && <button type="button" className="button btn-sm" onClick={() => onChange({ machines: [], groups: [] })}>{t('Clear')}</button>}
      </p>
      <ul className="job-tree" aria-label={t('Machines')}>
        {lost.map(({ name, untick }) => (
          <li key={name}>
            <label className="job-pick"><input type="checkbox" checked onChange={untick} /><span>{name}</span><small className="exit bad">{t('Not usable')}</small></label>
          </li>
        ))}
        {tree.length === 1 && tree[0].id === NONE ? tree[0].machines.filter(seen).map(m => machine(m, 0, m.name)) : tree.map(n => node(n, 0))}
        {none && <li className="muted-text">{t('No matches')}</li>}
      </ul>
    </div>
  )
}
