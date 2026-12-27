// Which access rules let somebody use something, as the server judges it (internal/store: access_rules.go,
// clusters.go, databases.go). The access rules page filters its list with it: by who, by what, or by both, which
// asks whether the one may use the other, and as which accounts.
import type { AccessRule, MachineGroup, MachineSelector, Subject } from './types'

export type TargetKind = 'machine' | 'cluster' | 'database'

// Target is something a rule selects. groups are the machine groups it is in and those above them.
export type Target = { kind: TargetKind; name: string; groups: string[]; labels: Record<string, string>; accounts: string[] }

// Grant is a rule that lets somebody use a target now, and the accounts it gives there.
export type Grant = { rule: AccessRule; accounts: string[] }

const keyOf = (s: Subject) => (s.kind === 'everyone' ? 'everyone' : (s.kind === 'person' ? 'user' : s.kind) + ':' + (s.name ?? ''))

// subjectKeys are the names a rule may let somebody in by: a person's own, everyone's and their user groups'; a
// user group's as each member has it; an agent's or a token's own alone.
export function subjectKeys(who: string, userGroups: { name: string; members?: string[] }[]): string[] {
  if (who.startsWith('group:')) return [who, 'everyone']
  if (!who.startsWith('user:')) return [who]
  const name = who.slice('user:'.length)
  return [who, 'everyone', ...userGroups.filter(g => g.members?.includes(name)).map(g => 'group:' + g.name)]
}

export function names(rule: AccessRule, keys: string[]): boolean {
  return rule.subjects.some(s => keys.includes(keyOf(s)))
}

// withParents are the groups and those they are under: a rule for a group reaches what is under it.
export function withParents(ids: string[] | undefined, groups: MachineGroup[]): string[] {
  const parents = new Map(groups.map(g => [g.id, g.parent]))
  const out = new Set<string>()
  for (let id of ids ?? []) for (; id && !out.has(id); id = parents.get(id) ?? '') out.add(id)
  return [...out]
}

// selects reports whether the rule selects the target. A machine it names until a time is out after that time,
// whatever else would select it.
export function selects(rule: AccessRule, x: Target, now = Date.now()): boolean {
  const sel: MachineSelector = { machine: rule.machines, cluster: rule.clusters, database: rule.databases }[x.kind] ?? {}
  const until = x.kind === 'machine' && !sel.all && sel.names?.includes(x.name) ? rule.machine_until?.[x.name] : undefined
  if (until && now >= Date.parse(until)) return false
  return !!sel.all || !!sel.names?.includes(x.name) || !!sel.groups?.some(g => x.groups.includes(g)) ||
    !!sel.labels?.some(l => x.labels[l.key] !== undefined && (!l.value || x.labels[l.key] === l.value))
}

// accountsOn are the accounts of the target the rule gives: every one of them when it names none.
export function accountsOn(rule: AccessRule, x: Target): string[] {
  const only = x.kind === 'database' ? rule.database_accounts : rule.accounts
  return only?.length ? x.accounts.filter(a => only.includes(a)) : x.accounts
}

// grants are the rules in force that let the holder of keys use the target. A cluster has no accounts; a rule that
// gives none of a machine's or a database's accounts gives nothing there.
export function grants(rules: AccessRule[], keys: string[], x: Target, now = Date.now()): Grant[] {
  return rules.filter(r => r.state === 'active' && names(r, keys) && selects(r, x, now))
    .map(rule => ({ rule, accounts: accountsOn(rule, x) }))
    .filter(g => x.kind === 'cluster' || g.accounts.length > 0)
}

// within are the grants that stay inside another's reach: an agent has what its own rules give and its owner's
// give too.
export function within(own: Grant[], owner: Grant[], x: Target): Grant[] {
  if (owner.length === 0) return []
  if (x.kind === 'cluster') return own
  const may = new Set(owner.flatMap(g => g.accounts))
  return own.map(g => ({ ...g, accounts: g.accounts.filter(a => may.has(a)) })).filter(g => g.accounts.length > 0)
}

// holds reports whether somebody has the permission that using a target takes, without which no rule helps: a
// person by their role (a viewer and an auditor have neither), an agent or a token by its scopes. One not known is taken to have it.
export function holds(who: { role?: string; disabled?: boolean; scopes?: string[] } | undefined, kind: TargetKind): boolean {
  if (!who) return true
  if (who.disabled || who.role === 'viewer' || who.role === 'auditor') return false
  return !who.scopes || who.scopes.includes(kind === 'cluster' ? 'kubernetes:access' : 'machines:ssh')
}

// barredBy says why a person can connect to no machine at all: their role, or that no rule gives them one, which takes
// machines:ssh from them too.
export function barredBy(me: { kind?: string; role?: string; scopes?: string[]; machine_scope?: string }): 'role' | 'rule' | undefined {
  if (me.kind !== 'person') return undefined
  if (!holds({ role: me.role }, 'machine')) return 'role'
  return !holds(me, 'machine') || me.machine_scope === 'none' ? 'rule' : undefined
}

// RuleReach is what of a rule says whom it gives what, saved or as a form has it so far.
export type RuleReach = Pick<AccessRule, 'subjects' | 'machines'> & Partial<Pick<AccessRule, 'id' | 'clusters' | 'databases' | 'accounts' | 'database_accounts' | 'machine_until'>>

const chosen = (rule: RuleReach, kind: TargetKind) => ({ machine: rule.machines, cluster: rule.clusters, database: rule.databases })[kind]

// exceeds reports whether other gives all that rule gives of a kind and more: another machine, another account, or
// those added later too.
function exceeds(other: AccessRule, rule: RuleReach, kind: TargetKind, targets: Target[], now: number): boolean {
  const own = rule as AccessRule // a form's has all that selecting reads
  let given = false
  let more = !!chosen(other, kind)?.all && !chosen(rule, kind)?.all
  for (const x of targets) {
    if (x.kind !== kind) continue
    const here = selects(own, x, now)
    const there = selects(other, x, now)
    if (here && !there) return false
    const [a, b] = [here ? accountsOn(own, x) : [], there ? accountsOn(other, x) : []]
    if (!a.every(n => b.includes(n))) return false
    given ||= here
    more ||= there && (!here || b.length > a.length)
  }
  return given && more
}

// Wider is another rule in force that gives some of a rule's subjects more than that rule does.
export type Wider = { rule: AccessRule; subjects: Subject[] }

// wider finds, for each of a rule's subjects, the other rule that gives them all it gives of a kind and more: access
// is the sum of the rules, so this one does not confine them. Of several it is the one that gives the most.
export function wider(rule: RuleReach, rules: AccessRule[], userGroups: { name: string; members?: string[] }[], targets: Target[], now = Date.now()): Wider[] {
  const out = new Map<string, Wider>()
  const size = (r: AccessRule) => targets.filter(x => selects(r, x, now)).length
  for (const s of rule.subjects) {
    const keys = subjectKeys(keyOf(s), userGroups)
    const found = rules
      .filter(r => r.id !== rule.id && r.state === 'active' && names(r, keys) && (['machine', 'cluster', 'database'] as const).some(kind => exceeds(r, rule, kind, targets, now)))
      .sort((a, b) => size(b) - size(a))[0]
    if (!found) continue
    const one = out.get(found.id)
    if (one) one.subjects.push(s)
    else out.set(found.id, { rule: found, subjects: [s] })
  }
  return [...out.values()]
}
