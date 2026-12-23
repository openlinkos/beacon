// What stands at the left of the machines' page: beside the list its groups alone, as JumpServer's list of assets
// has its nodes, for the machines are in the list; beside a terminal the machines too, as in Luna. And which notes
// are worth a line of a list.
import type { TreeNode } from '../../ui'
import type { Machine, MachineGroup } from './types'

type T = (s: string, v?: Record<string, string | number>) => string

export const ALL = '*'
export const NONE = '-'
export const FAV = '+favourites'

// descendants are a group's ID and those under it.
export function descendants(groups: MachineGroup[], id: string): Set<string> {
  const out = new Set([id])
  let grew = true
  while (grew) {
    grew = false
    for (const g of groups) if (g.parent && out.has(g.parent) && !out.has(g.id)) { out.add(g.id); grew = true }
  }
  return out
}

// treeOf is the favourites, then all machines by group, those in no group under a name of their own. empty keeps
// the groups that have no machine, for whoever looks after them. leaf, where the machines are to be in it, is one
// under a group or under the favourites.
function treeOf(t: T, groups: MachineGroup[], machines: Machine[], o: { person: boolean; empty: boolean; leaf?: (m: Machine, under: string) => TreeNode }): { nodes: TreeNode[]; grouped: boolean } {
  const byParent = new Map<string, MachineGroup[]>()
  for (const g of groups) byParent.set(g.parent ?? '', [...(byParent.get(g.parent ?? '') ?? []), g])
  const sorted = [...machines].sort((a, b) => a.name.localeCompare(b.name, undefined, { numeric: true }))
  const folder = (id: string, label: string, icon: string, own: Machine[], groups: TreeNode[] = [], count = own.length): TreeNode =>
    ({ id, label, icon, count, children: [...groups, ...(o.leaf ? own.map(m => o.leaf!(m, id)) : [])] })
  const node = (g: MachineGroup): TreeNode => {
    const ids = descendants(groups, g.id)
    return folder(g.id, g.name, 'folder', sorted.filter(m => m.groups.includes(g.id)), below(g.id), machines.filter(m => m.groups.some(x => ids.has(x))).length)
  }
  const below = (parent: string) => (byParent.get(parent) ?? []).sort((a, b) => a.name.localeCompare(b.name)).map(node).filter(n => o.empty || n.count)
  const top = below('')
  const loose = top.length ? sorted.filter(m => m.groups.length === 0) : []
  return {
    grouped: top.length > 0,
    nodes: [
      ...(o.person ? [folder(FAV, t('Favourites'), 'star', sorted.filter(m => m.favourite))] : []),
      top.length
        ? folder(ALL, t('All machines'), 'server', [], [...top, ...(loose.length ? [folder(NONE, t('Not in a group'), 'inbox', loose)] : [])], machines.length)
        : folder(ALL, t('All machines'), 'server', sorted),
    ],
  }
}

// groupTree is the tree beside the list; none where there is neither a group nor a favourite, when it would only say
// the list again.
export function groupTree(t: T, groups: MachineGroup[], machines: Machine[], o: { person: boolean; empty: boolean }): TreeNode[] {
  const { nodes, grouped } = treeOf(t, groups, machines, o)
  return grouped || o.person && machines.some(m => m.favourite) ? nodes : []
}

// machineTree is the tree beside a terminal: the machines as its leaves, each with its star and marked while a
// terminal is open on it (live). A leaf's ID names its machine and where it stands (leafOf).
export function machineTree(t: T, groups: MachineGroup[], machines: Machine[], o: { person: boolean; live: Set<string>; onStar: (m: Machine) => void }): TreeNode[] {
  const leaf = (m: Machine, under: string): TreeNode => ({
    id: 'm:' + m.name + ':' + under, label: m.name, icon: o.live.has(m.name) ? 'server-live' : m.access.length ? 'server' : 'lock',
    hint: m.protocol === 'telnet' ? 'Telnet' : undefined,
    action: o.person ? { icon: 'star', pressed: !!m.favourite, label: m.favourite ? t('Remove from favourites') : t('Add to favourites'), onClick: () => o.onStar(m) } : undefined,
  })
  return treeOf(t, groups, machines, { person: o.person, empty: false, leaf }).nodes
}

// leafOf is the machine a leaf of the tree stands for; none for a group.
export const leafOf = (id: string) => (id.startsWith('m:') ? id.split(':')[1] : undefined)

// tellingNotes gives a machine's note where it tells the machine from the others. A note that at least half of the
// machines carry, as a script leaves it on each, says nothing of any one of them: it is on the machine's own page.
export function tellingNotes(machines: { note?: string }[]): (m: { note?: string }) => string | undefined {
  const count = new Map<string, number>()
  for (const { note } of machines) if (note) count.set(note, (count.get(note) ?? 0) + 1)
  return ({ note }) => (note && !(count.get(note)! > 2 && count.get(note)! * 2 >= machines.length) ? note : undefined)
}
