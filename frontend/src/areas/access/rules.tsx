// Access rules: who may use which machines, clusters and databases, as which accounts. Two choices over the list ask
// what JumpServer's permission list asks with its trees: the rules that name somebody, those that select something,
// and with both the rules by which the one may use the other now, with the accounts that come of it. A row opens the
// rule's form; the open rule (?rule=ID) and the two choices (?who=user:NAME, ?to=machine:NAME) are in the address.
import { useId, useMemo, useState } from 'react'
import type { FormEvent, ReactNode } from 'react'
import { Icon } from '../../icons'
import { api, errorText, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { shut } from '../../lib/panels'
import { href, Link, setQuery, useQueryParam } from '../../lib/router'
import { useCan, useMe } from '../../lib/session'
import { DataTable, Dialog, EmptyState, Few, Field, FormProblem, Mark, PageHeader, Who, toast, useConfirm, useDraft, useOpen } from '../../ui'
import type { Column, Labels } from '../../ui'
import { targetIcon } from './marks'
import { accountsOn, grants, holds, names, selects, subjectKeys, wider, within, withParents } from './reach'
import type { Grant, RuleReach, Target, TargetKind } from './reach'
import { enc, ruleTitle, subjectKey } from './types'
import type { AccessRule, Cluster, Database, MachineGroup, MachineList, MachineSelector, Subject } from './types'

type Person = { username: string; display_name: string; role?: string; disabled?: boolean }
type Agent = { name: string; owner: string; scopes?: string[] }
type Group = { name: string; members?: string[] }

// useSubjects is who a rule may name: people, user groups, agents, as far as the reader may list them. Whoever may
// not list people still finds themselves.
function useSubjects() {
  const me = useMe()
  const admin = useCan('accounts:write')
  const people = useResource<{ users: Person[] }>(admin ? '/users' : null)
  const groups = useResource<{ groups: Group[] }>('/groups')
  const agents = useResource<{ agents: Agent[] }>('/agents')
  return useMemo(() => ({
    people: people.data?.users ?? (me.username ? [{ username: me.username, display_name: me.display_name ?? '', role: me.role }] : []),
    listed: !!people.data,
    groups: groups.data?.groups ?? [],
    agents: agents.data?.agents ?? [],
  }), [people.data, groups.data, agents.data, me])
}

// useTargets is what a rule may select, with what selecting looks at.
function useTargets(groups: MachineGroup[]): Target[] {
  const machines = useResource<MachineList>('/machines')
  const clusters = useResource<{ clusters: Cluster[] }>(useCan('status:read|kubernetes:access|machines:write') ? '/kubernetes/clusters' : null)
  const databases = useResource<{ databases: Database[] }>('/databases')
  return useMemo(() => {
    const target = (kind: TargetKind, x: { name: string; groups?: string[]; labels?: Record<string, string> }, accounts: { name: string }[]): Target =>
      ({ kind, name: x.name, groups: withParents(x.groups, groups), labels: x.labels ?? {}, accounts: accounts.map(a => a.name) })
    return [
      ...(machines.data?.machines ?? []).map(m => target('machine', m, m.accounts)),
      ...(clusters.data?.clusters ?? []).map(c => target('cluster', c, [])),
      ...(databases.data?.databases ?? []).map(d => target('database', d, d.accounts)),
    ]
  }, [machines.data, clusters.data, databases.data, groups])
}

const subjectIcon: Record<string, string> = { group: 'group', everyone: 'users' }

// SubjectName is one a rule lets in: a person, an agent or a token by its avatar, a user group or everyone by a mark.
function SubjectName({ s, people }: { s: Subject; people: Map<string, string> }) {
  const { t } = useI18n()
  const icon = subjectIcon[s.kind]
  if (!icon) return <Who name={(s.kind === 'person' && people.get(s.name ?? '')) || (s.name ?? '')} kind={s.kind} />
  return <span className="who"><Mark icon={icon} size="sm" quiet /><span className="who-name">{s.kind === 'everyone' ? t('Everyone') : s.name}</span></span>
}

// RuleNotes says for whom a rule does not do what it seems to: somebody another rule gives more, whom this one does
// not confine, a viewer, who cannot connect whatever a rule gives, and an owner, whom none limits. aside opens the other
// rule beside what is being typed.
function RuleNotes({ rule, rules, subjects, targets, aside }: { rule: RuleReach; rules: AccessRule[]; subjects: ReturnType<typeof useSubjects>; targets: Target[]; aside?: boolean }) {
  const { t } = useI18n()
  const roleOf = (s: Subject) => (s.kind === 'person' ? subjects.people.find(p => p.username === s.name)?.role : undefined)
  const named = (list: Subject[]) => list.map(s => (s.kind === 'everyone' ? t('Everyone') : (s.kind === 'person' && subjects.people.find(p => p.username === s.name)?.display_name) || s.name || '')).join(t(', '))
  const viewers = rule.subjects.filter(s => roleOf(s) === 'viewer')
  const owners = rule.subjects.filter(s => roleOf(s) === 'owner')
  const others = wider({ ...rule, subjects: rule.subjects.filter(s => !viewers.includes(s) && !owners.includes(s)) }, rules, subjects.groups, targets)
  if (viewers.length + owners.length + others.length === 0) return null
  return (
    <span className="rule-notes">
      {others.map(o => {
        const [before, after] = t('“{rule}” already gives {name} more.', { name: named(o.subjects) }).split('{rule}')
        return <small key={o.rule.id}>{before}<Link href={href('/access-rules?rule=' + enc(o.rule.id))} target={aside ? '_blank' : undefined}>{ruleTitle(t, o.rule)}</Link>{after}</small>
      })}
      {viewers.length > 0 && <small>{t('{name} has the Viewer role and cannot connect.', { name: named(viewers) })}</small>}
      {owners.length > 0 && <small>{t('{name} is an owner, whom no access rule limits.', { name: named(owners) })}</small>}
    </span>
  )
}

type Pick = { key: string; icon?: string; text: string }

// picks are what a rule's selector selects, in words: everything, machine groups, names and labels.
function picks(kind: TargetKind, sel: MachineSelector | undefined, paths: Map<string, string>, t: (s: string) => string): Pick[] {
  if (!sel) return []
  if (sel.all) return [{ key: kind, icon: targetIcon(kind), text: { machine: t('All machines'), cluster: t('All clusters'), database: t('All databases') }[kind] }]
  return [
    ...(sel.groups ?? []).map(g => ({ key: kind + '/group/' + g, icon: 'folder', text: paths.get(g) ?? g })),
    ...(sel.names ?? []).map(n => ({ key: kind + '/' + n, icon: targetIcon(kind), text: n })),
    ...(sel.labels ?? []).map(l => ({ key: kind + '/label/' + l.key + '=' + l.value, text: l.key + (l.value ? '=' + l.value : '') })),
  ]
}

const rulePicks = (r: AccessRule, paths: Map<string, string>, t: (s: string) => string) =>
  [...picks('machine', r.machines, paths, t), ...picks('cluster', r.clusters, paths, t), ...picks('database', r.databases, paths, t)]

// accountPicks are the accounts a rule gives, a database's with its mark; what is the same for machines and databases is
// said once. With a target they are those of it the rule gives (here).
function accountPicks({ rule: r, accounts: here }: Grant, target: Target | undefined, t: (s: string) => string): Pick[] {
  if (target) return here.map(a => ({ key: a, text: a }))
  const has = (sel?: MachineSelector) => !!(sel?.all || sel?.groups?.length || sel?.names?.length || sel?.labels?.length)
  const list = (icon: string | undefined, only?: string[]): Pick[] => (only?.length ? only : ['']).map(a => ({ key: (icon ?? '') + '/' + a, icon, text: a || t('Every account') }))
  const same = has(r.machines) && String(r.accounts ?? '') === String(r.database_accounts ?? '')
  return [...(has(r.machines) ? list(undefined, r.accounts) : []), ...(has(r.databases) && !same ? list(targetIcon('database'), r.database_accounts) : [])]
}

// PickName is one thing a rule selects, or an account it gives; with onRemove, one that the form takes out again.
function PickName({ p, onRemove }: { p: Pick; onRemove?: () => void }) {
  const { t } = useI18n()
  return (
    <span className="tag rule-pick">
      {p.icon && <Icon name={p.icon} size="xs" />}<span>{p.text}</span>
      {onRemove && <button type="button" onClick={onRemove} aria-label={t('Remove {name}', { name: p.text })}><Icon name="x" size="xs" /></button>}
    </span>
  )
}

const stateTone: Record<string, string> = { active: 'success', scheduled: 'info', expired: 'neutral', disabled: 'neutral' }

type Reach = { every?: boolean; machines: { machine: string; access: { account: string }[]; rules?: string[] }[] }

// useAnswer is the list as the two choices narrow it. With both it is the rules by which who may use the target now,
// and the accounts each gives: for a machine as the server answers it (GET /access), whoever may ask it, and
// otherwise from the rules as this page has them.
function useAnswer(rules: AccessRule[] | undefined, who: string, to: Target | undefined, subjects: ReturnType<typeof useSubjects>) {
  const me = useMe()
  const writer = useCan('machines:write') && me.kind === 'person'
  const self = who === 'user:' + me.username
  const admin = useCan('accounts:write')
  const tokens = useResource<{ tokens: { name: string; scopes: string[] }[] }>(admin && who.startsWith('token:') ? '/tokens' : null)
  const asked = !!who && !who.startsWith('group:') && to?.kind === 'machine' && (writer || self)
  const reach = useResource<Reach>(asked ? '/access' : null, { query: self ? {} : { subject: who } })
  return useMemo(() => {
    const person = (name: string) => subjects.people.find(p => p.username === name)
    const agent = who.startsWith('agent:') ? subjects.agents.find(a => 'agent:' + a.name === who) : undefined
    const unlimited = !!reach.data?.every || (who.startsWith('user:') && person(who.slice('user:'.length))?.role === 'owner')
    const keys = subjectKeys(who, subjects.groups)
    const barred = !!to && !unlimited && !holds(who.startsWith('user:') ? person(who.slice('user:'.length)) : agent ?? tokens.data?.tokens.find(x => 'token:' + x.name === who), to.kind)
    if (!rules) return { rows: undefined, unlimited, loading: false }
    if (!who || !to) return { rows: rules.filter(r => (!who || names(r, keys)) && (!to || selects(r, to))).map((rule): Grant => ({ rule, accounts: to ? accountsOn(rule, to) : [] })), unlimited, loading: false }
    if (unlimited) return { rows: [], unlimited, loading: false }
    if (barred) return { rows: [], unlimited, loading: false, role: who.startsWith('user:') && !person(who.slice('user:'.length))?.disabled && grants(rules, keys, to).length > 0 }
    if (asked) {
      const m = reach.data?.machines.find(x => x.machine === to.name)
      const may = new Set(m?.access.map(a => a.account))
      const rows = rules.filter(r => m?.rules?.includes(r.id)).map((rule): Grant => ({ rule, accounts: accountsOn(rule, to).filter(a => may.has(a)) }))
      return { rows: reach.data ? rows : undefined, unlimited, loading: reach.loading, error: reach.error }
    }
    const own = grants(rules, keys, to)
    if (!agent || person(agent.owner)?.role === 'owner') return { rows: own, unlimited, loading: false }
    return { rows: within(own, grants(rules, subjectKeys('user:' + agent.owner, subjects.groups), to), to), unlimited, loading: false }
  }, [rules, who, to, subjects, asked, reach.data, reach.loading, reach.error, tokens.data])
}

export function AccessRulesPage() {
  const { t, format } = useI18n()
  const me = useMe()
  const writer = useCan('machines:write') && me.kind === 'person'
  const rules = useResource<{ rules: AccessRule[] }>('/access-rules', { interval: 60_000 })
  const groupList = useResource<{ groups: MachineGroup[] }>('/machine-groups')
  const machineGroups = useMemo(() => groupList.data?.groups ?? [], [groupList.data])
  const paths = useMemo(() => new Map(machineGroups.map(g => [g.id, g.path])), [machineGroups])
  const subjects = useSubjects()
  const targets = useTargets(machineGroups)
  const people = useMemo(() => new Map(subjects.people.map(p => [p.username, p.display_name])), [subjects])
  const open = useQueryParam('rule')
  const who = useQueryParam('who')
  const to = useQueryParam('to')
  const target = targets.find(x => x.kind + ':' + x.name === to)
  const [adding, add, closeAdd] = useOpen()
  const answer = useAnswer(rules.data?.rules, who, target, subjects)
  const all = rules.data?.rules ?? []
  const selected = all.find(r => r.id === open)
  const close = () => setQuery({ rule: null })
  const whoName = who.startsWith('user:') ? people.get(who.slice(5)) || who.slice(5) : who.slice(who.indexOf(':') + 1)

  const stateLabel = (s: string) => ({ active: t('Active'), scheduled: t('Scheduled'), expired: t('Expired'), disabled: t('Off') } as Record<string, string>)[s] ?? s
  const columns: Column<Grant>[] = [
    {
      key: 'name', header: t('Rule'), primary: true, width: '26%',
      render: ({ rule: r }) => <span className="rule-name">
        <strong title={r.description || undefined}>{ruleTitle(t, r)}</strong>
        {r.enabled && r.state !== 'expired' && <RuleNotes rule={r} rules={all} subjects={subjects} targets={targets} />}
      </span>,
      value: ({ rule: r }) => ruleTitle(t, r) + ' ' + (r.description ?? ''),
    },
    {
      key: 'subjects', header: t('Granted to'), keep: true, value: ({ rule: r }) => r.subjects.map(s => (s.name ?? t('Everyone')) + ' ' + (people.get(s.name ?? '') ?? '')).join(' '),
      render: ({ rule: r }) => <Few items={r.subjects} max={2} text={s => people.get(s.name ?? '') || (s.name ?? t('Everyone'))} render={s => <SubjectName key={subjectKey(s)} s={s} people={people} />} />,
    },
    {
      key: 'targets', header: t('May use'), value: ({ rule: r }) => rulePicks(r, paths, t).map(p => p.text).join(' '),
      render: ({ rule: r }) => <Few items={rulePicks(r, paths, t)} max={3} text={p => p.text} render={p => <PickName key={p.key} p={p} />} />,
    },
    {
      key: 'accounts', header: t('Accounts'), phone: false, className: 'rule-accounts', value: ({ rule: r }) => [...(r.accounts ?? []), ...(r.database_accounts ?? [])].join(' '),
      render: g => { const list = accountPicks(g, target, t); return list.length ? <Few items={list} max={3} text={p => p.text} render={p => <PickName key={p.key} p={p} />} /> : '–' },
    },
    {
      key: 'state', header: t('State'), width: '210px', value: ({ rule: r }) => r.state,
      render: ({ rule: r }) => <span className="rule-state">
        <span className={'pill-status ' + stateTone[r.state]}>{stateLabel(r.state)}</span>
        {r.state === 'scheduled' && r.valid_from ? <small>{t('From {when}', { when: format.date(r.valid_from) })}</small>
          : r.state === 'active' && r.valid_until ? <small title={format.dateTime(r.valid_until)}>{t('Until {when}', { when: format.date(r.valid_until) })}</small> : null}
      </span>,
    },
  ]
  const unlimited = answer.unlimited && t('{name} is an owner, whom no access rule limits.', { name: whoName })
  const group = (label: string, kind: TargetKind) => {
    const list = targets.filter(x => x.kind === kind)
    return list.length > 0 && <optgroup label={label}>{list.map(x => <option key={x.name} value={kind + ':' + x.name}>{x.name}</option>)}</optgroup>
  }
  const tokens = [...new Set(all.flatMap(r => r.subjects.filter(s => s.kind === 'token').map(s => s.name ?? '')))]
  return (
    <div className="page-stack">
      <PageHeader title={t('Access rules')}
        actions={writer && <button type="button" className="button primary" aria-expanded={adding !== null} onClick={() => add()}><Icon name="plus" size="xs" /><span>{t('Add rule')}</span></button>} />
      <div className="rule-query" role="search" aria-label={t('Access rules')}>
        <label data-on={who ? 'true' : undefined}>
          <Icon name="user" size="xs" />
          <select value={who} aria-label={t('Granted to')} onChange={e => setQuery({ who: e.target.value })}>
            <option value="">{t('Granted to')}</option>
            <optgroup label={t('People')}>{subjects.people.map(p => <option key={p.username} value={'user:' + p.username}>{p.display_name || p.username}</option>)}</optgroup>
            {subjects.groups.length > 0 && <optgroup label={t('User group')}>{subjects.groups.map(g => <option key={g.name} value={'group:' + g.name}>{g.name}</option>)}</optgroup>}
            {subjects.agents.length > 0 && <optgroup label={t('Agent')}>{subjects.agents.map(a => <option key={a.name} value={'agent:' + a.name}>{a.name}</option>)}</optgroup>}
            {tokens.length > 0 && <optgroup label={t('Token')}>{tokens.map(n => <option key={n} value={'token:' + n}>{n}</option>)}</optgroup>}
          </select>
        </label>
        <label data-on={to ? 'true' : undefined}>
          <Icon name={target ? targetIcon(target.kind) : 'server'} size="xs" />
          <select value={to} aria-label={t('May use')} onChange={e => setQuery({ to: e.target.value })}>
            <option value="">{t('May use')}</option>
            {group(t('Machines'), 'machine')}
            {group(t('Kubernetes clusters'), 'cluster')}
            {group(t('Databases'), 'database')}
          </select>
        </label>
        {unlimited && !target && <p>{unlimited}</p>}
      </div>
      <DataTable label={t('Access rules')} rows={answer.rows} loading={rules.loading || answer.loading} error={(rules.error || answer.error) && errorText((rules.error ?? answer.error)!)} columns={columns}
        rowKey={g => g.rule.id} urlState searchPlaceholder={t('Search rules')} onRowClick={g => setQuery({ rule: g.rule.id })} activeKey={selected?.id}
        empty={who && target
          ? <EmptyState icon="shield" title={unlimited || (answer.role ? t("{name}'s role may not use {target}", { name: whoName, target: target.name }) : t('{name} has no access to {target}', { name: whoName, target: target.name }))} />
          : <EmptyState icon="shield" title={t('No access rules')} />} />
      {selected && (writer && !selected.direct
        ? <RuleDialog key={selected.id} rule={selected} rules={all} machineGroups={machineGroups} subjects={subjects} people={people} targets={targets} onClose={close} onSaved={async () => { shut(close); await rules.reload() }} />
        : <RuleFacts rule={selected} paths={paths} people={people} accounts={accountPicks({ rule: selected, accounts: target ? accountsOn(selected, target) : [] }, target, t)} notes={<RuleNotes rule={selected} rules={all} subjects={subjects} targets={targets} />} onClose={close} />)}
      {adding && <RuleDialog rules={all} machineGroups={machineGroups} subjects={subjects} people={people} targets={targets} onClose={closeAdd} onSaved={async () => { shut(closeAdd); await rules.reload() }} />}
    </div>
  )
}

// RuleFacts is a rule as it stands, for whoever does not change it here: someone's own access, which stands on their
// page, and every rule for a reader.
function RuleFacts({ rule: r, paths, people, accounts, notes, onClose }: { rule: AccessRule; paths: Map<string, string>; people: Map<string, string>; accounts: Pick[]; notes: ReactNode; onClose: () => void }) {
  const { t, format } = useI18n()
  const s = r.subjects[0]
  const page = r.direct && s && ({ agent: '/agents/', person: '/people/' } as Record<string, string>)[s.kind]
  return (
    <Dialog title={ruleTitle(t, r)} onClose={onClose}
      footer={page ? <Link className="button primary" href={href(page + enc(s.name ?? ''))}><span>{t('Open {name}', { name: s.name ?? '' })}</span></Link> : undefined}>
      <dl className="facts">
        <div><dt>{t('Granted to')}</dt><dd className="rule-all">{r.subjects.map(x => <SubjectName key={subjectKey(x)} s={x} people={people} />)}</dd></div>
        <div><dt>{t('May use')}</dt><dd className="rule-all">{rulePicks(r, paths, t).map(p => <PickName key={p.key} p={p} />)}</dd></div>
        <div><dt>{t('Accounts')}</dt><dd className="rule-all">{accounts.length ? accounts.map(p => <PickName key={p.key} p={p} />) : '–'}</dd></div>
        {r.valid_from && <div><dt>{t('Valid from')}</dt><dd>{format.dateTime(r.valid_from)}</dd></div>}
        {r.valid_until && <div><dt>{t('Valid until')}</dt><dd>{format.dateTime(r.valid_until)}</dd></div>}
        {r.description && <div><dt>{t('Description')}</dt><dd>{r.description}</dd></div>}
      </dl>
      {notes}
    </Dialog>
  )
}

// SubjectsPicker names who a rule is for. A person, a user group or an agent chosen from its list is added at
// once; a name typed (a token's, or anyone's when the list cannot be read) is added with Add or Enter.
function SubjectsPicker({ value, subjects, people, onChange }: { value: Subject[]; subjects: ReturnType<typeof useSubjects>; people: Map<string, string>; onChange: (v: Subject[]) => void }) {
  const { t } = useI18n()
  const [kind, setKind] = useState<Subject['kind']>('person')
  const [name, setName] = useState('')
  const options: { value: string; label: string }[] = kind === 'person' && subjects.listed ? subjects.people.map(p => ({ value: p.username, label: p.display_name || p.username }))
    : kind === 'group' ? subjects.groups.map(g => ({ value: g.name, label: g.name }))
      : kind === 'agent' ? subjects.agents.map(a => ({ value: a.name, label: a.name + ' (' + a.owner + ')' })) : []
  const add = (who = name) => {
    const s: Subject = kind === 'everyone' ? { kind } : { kind, name: who.trim() }
    if (kind !== 'everyone' && !s.name) return
    if (!value.some(x => subjectKey(x) === subjectKey(s))) onChange([...value, s])
    setName('')
  }
  return (
    <div className="row-editor">
      {value.length > 0 && (
        <span className="rule-all">
          {value.map(s => (
            <span key={subjectKey(s)} className="rule-subject"><SubjectName s={s} people={people} />
              <button type="button" className="icon-btn" aria-label={t('Remove {name}', { name: s.name ?? t('Everyone') })} onClick={() => onChange(value.filter(x => subjectKey(x) !== subjectKey(s)))}><Icon name="x" size="xs" /></button>
            </span>
          ))}
        </span>
      )}
      <div className="row-editor-row">
        <select aria-label={t('Kind')} value={kind} onChange={e => { setKind(e.target.value as Subject['kind']); setName('') }}>
          <option value="person">{t('Member')}</option>
          <option value="group">{t('User group')}</option>
          <option value="agent">{t('Agent')}</option>
          <option value="token">{t('Token')}</option>
          <option value="everyone">{t('Everyone')}</option>
        </select>
        {kind !== 'everyone' && options.length > 0 && (
          <select aria-label={t('Name')} value="" onChange={e => add(e.target.value)}>
            <option value="">{t('Choose…')}</option>
            {options.filter(o => !value.some(x => x.kind === kind && x.name === o.value)).map(o => <option key={o.value} value={o.value}>{o.label}</option>)}
          </select>
        )}
        {kind !== 'everyone' && options.length === 0 && (
          <input aria-label={t('Name')} value={name} spellCheck={false} onChange={e => setName(e.target.value)}
            onKeyDown={e => { if (e.key === 'Enter') { e.preventDefault(); add() } }} />
        )}
        {(kind === 'everyone' || options.length === 0) && <button type="button" className="button" onClick={() => add()}><Icon name="plus" size="xs" /><span>{t('Add')}</span></button>}
      </div>
    </div>
  )
}

// SelectorPicker picks what a rule selects of one kind: everything, or machine groups and names from one list, and
// labels typed.
function SelectorPicker({ kind, value, onChange, all, targets, machineGroups }: {
  kind: TargetKind; value: MachineSelector; onChange: (v: MachineSelector) => void; all: string; targets: Target[]; machineGroups: MachineGroup[]
}) {
  const { t } = useI18n()
  const [label, setLabel] = useState('')
  const paths = useMemo(() => new Map(machineGroups.map(g => [g.id, g.path])), [machineGroups])
  const own = targets.filter(x => x.kind === kind && !value.names?.includes(x.name))
  const groups = machineGroups.filter(g => !value.groups?.includes(g.id))
  function add(x: string) {
    if (x.startsWith('group:')) onChange({ ...value, groups: [...(value.groups ?? []), x.slice('group:'.length)] })
    else if (x) onChange({ ...value, names: [...(value.names ?? []), x.slice('name:'.length)] })
  }
  function addLabel() {
    const [key, val] = label.split('=')
    if (key.trim()) onChange({ ...value, labels: [...(value.labels ?? []), { key: key.trim(), value: val?.trim() || undefined }] })
    setLabel('')
  }
  const drop = (key: string) => onChange({
    ...value, groups: value.groups?.filter(g => kind + '/group/' + g !== key), names: value.names?.filter(n => kind + '/' + n !== key),
    labels: value.labels?.filter(l => kind + '/label/' + l.key + '=' + l.value !== key),
  })
  const chosen = value.all ? [] : picks(kind, value, paths, t)
  return (
    <div className="row-editor">
      <label className="check-line"><input type="checkbox" checked={!!value.all} onChange={e => onChange({ ...value, all: e.target.checked })} /> {all}</label>
      {!value.all && <>
        {chosen.length > 0 && <span className="rule-all">{chosen.map(p => <PickName key={p.key} p={p} onRemove={() => drop(p.key)} />)}</span>}
        <div className="row-editor-row">
          <select aria-label={t('Name')} value="" onChange={e => add(e.target.value)}>
            <option value="">{t('Choose…')}</option>
            {groups.length > 0 && <optgroup label={t('Machine groups')}>{groups.map(g => <option key={g.id} value={'group:' + g.id}>{g.path}</option>)}</optgroup>}
            {own.length > 0 && <optgroup label={{ machine: t('Machines'), cluster: t('Clusters'), database: t('Databases') }[kind]}>{own.map(x => <option key={x.name} value={'name:' + x.name}>{x.name}</option>)}</optgroup>}
          </select>
          <input aria-label={t('Label')} value={label} placeholder="env=prod" spellCheck={false} onChange={e => setLabel(e.target.value)}
            onKeyDown={e => { if (e.key === 'Enter') { e.preventDefault(); addLabel() } }} />
          <button type="button" className="button" disabled={!label.trim()} onClick={addLabel}><Icon name="plus" size="xs" /><span>{t('Add label')}</span></button>
        </div>
      </>}
    </div>
  )
}

function localInput(iso?: string): string {
  if (!iso) return ''
  const d = new Date(iso)
  return new Date(d.getTime() - d.getTimezoneOffset() * 60000).toISOString().slice(0, 16)
}

const list = (s: string) => s.split(',').map(a => a.trim()).filter(Boolean)
const instant = (local?: string) => local === undefined ? undefined : local ? new Date(local).toISOString() : ''

// fieldsOf are a rule's fields as its form has them; a new one is on, for nobody and nothing yet.
const fieldsOf = (r?: AccessRule) => ({
  name: r?.name ?? '', description: r?.description ?? '', subjects: r?.subjects ?? [], machines: r?.machines ?? {}, accounts: (r?.accounts ?? []).join(', '),
  clusters: r?.clusters ?? {}, databases: r?.databases ?? {}, database_accounts: (r?.database_accounts ?? []).join(', '),
  valid_from: localInput(r?.valid_from), valid_until: localInput(r?.valid_until), enabled: r?.enabled ?? true,
})

// RuleDialog adds a rule, or changes one.
function RuleDialog({ rule, rules, machineGroups, subjects: known, people, targets, onClose, onSaved }: {
  rule?: AccessRule; rules: AccessRule[]; machineGroups: MachineGroup[]; subjects: ReturnType<typeof useSubjects>; people: Map<string, string>; targets: Target[]
  onClose: () => void; onSaved: () => void | Promise<void>
}) {
  const { t } = useI18n()
  const id = useId()
  const draft = useDraft(fieldsOf(rule), rule?.version)
  const { value: v, set } = draft
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [confirm, confirmDialog] = useConfirm()
  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    const body = (f: Partial<typeof v>) => ({
      ...f, accounts: f.accounts === undefined ? undefined : list(f.accounts), database_accounts: f.database_accounts === undefined ? undefined : list(f.database_accounts),
      valid_from: instant(f.valid_from), valid_until: instant(f.valid_until),
    })
    try {
      const saved = await draft.save((own, version) => rule
        ? api.patch<AccessRule>('/access-rules/' + enc(rule.id), { ...body(own), if_version: version })
        : api.post<AccessRule>('/access-rules', body(v)))
      toast(rule ? t('Rule {name} saved', { name: saved.name }) : t('Rule {name} added', { name: saved.name }))
      await onSaved()
    } catch (err) {
      setError(errorText(err))
    } finally {
      setBusy(false)
    }
  }
  function remove() {
    if (!rule) return
    confirm({
      title: t('Delete the rule {name}?', { name: rule.name }),
      consequence: t('Whoever reached machines only through it loses them, and their open sessions close.'),
      confirmLabel: t('Delete rule'),
      run: async () => { await api.del('/access-rules/' + enc(rule.id)); toast(t('Rule {name} deleted', { name: rule.name })); await onSaved() },
    })
  }
  const picker = { targets, machineGroups }
  const paths = new Map(machineGroups.map(g => [g.id, g.path]))
  const picked = (kind: TargetKind) => (s: MachineSelector) => picks(kind, s, paths, t).map(p => p.text).join(t(', '))
  const labels: Labels<typeof v> = {
    name: t('Name'), description: t('Description'), accounts: t('Accounts'), database_accounts: t('Database accounts'), enabled: t('State'),
    subjects: [t('Granted to'), list => list.map(s => s.kind === 'everyone' ? t('Everyone') : people.get(s.name ?? '') || (s.name ?? '')).join(t(', '))],
    machines: [t('Machines'), picked('machine')], clusters: [t('Kubernetes clusters'), picked('cluster')], databases: [t('Databases'), picked('database')],
    valid_from: [t('Valid from'), s => s.replace('T', ' ')], valid_until: [t('Valid until'), s => s.replace('T', ' ')],
  }
  return (
    <Dialog wide title={rule ? ruleTitle(t, rule) : t('Add rule')} onClose={onClose}
      footer={<>
        {rule && <button type="button" className="button danger dialog-foot-start" onClick={remove} disabled={busy}><Icon name="trash" size="xs" /><span>{t('Delete rule')}</span></button>}
        <button type="button" className="button" onClick={() => shut(onClose)} disabled={busy}>{t('Cancel')}</button>
        <button type="submit" form={id} className="button primary" disabled={busy || !v.name.trim() || v.subjects.length === 0}>{rule ? t('Save') : t('Add rule')}</button>
      </>}>
      <form id={id} className="ws-form" onSubmit={save}>
        <div className="field-pair">
          <Field label={t('Name')} htmlFor={id + '-name'}><input id={id + '-name'} value={v.name} autoFocus maxLength={100} onChange={e => set({ name: e.target.value })} /></Field>
          <Field label={t('Description')} htmlFor={id + '-desc'}><input id={id + '-desc'} value={v.description} onChange={e => set({ description: e.target.value })} /></Field>
        </div>
        <Field label={t('Granted to')} help={t('A person\'s agents are not included: add them too.')}>
          <SubjectsPicker value={v.subjects} subjects={known} people={people} onChange={subjects => set({ subjects })} />
          {v.enabled && <RuleNotes aside rule={{ ...v, id: rule?.id, machine_until: rule?.machine_until, accounts: list(v.accounts), database_accounts: list(v.database_accounts) }} rules={rules} subjects={known} targets={targets} />}
        </Field>
        <Field label={t('Machines')}><SelectorPicker kind="machine" value={v.machines} onChange={machines => set({ machines })} all={t('All machines, machines added later included')} {...picker} /></Field>
        <Field label={t('Accounts')} htmlFor={id + '-accounts'} help={t('Comma-separated, empty for every account')}><input id={id + '-accounts'} value={v.accounts} spellCheck={false} placeholder="deploy, beacon" onChange={e => set({ accounts: e.target.value })} /></Field>
        <Field label={t('Kubernetes clusters')} help={t('What they may do in a cluster is its own RBAC.')}>
          <SelectorPicker kind="cluster" value={v.clusters} onChange={clusters => set({ clusters })} all={t('All clusters, clusters added later included')} {...picker} />
        </Field>
        <Field label={t('Databases')}><SelectorPicker kind="database" value={v.databases} onChange={databases => set({ databases })} all={t('All databases, databases added later included')} {...picker} /></Field>
        <Field label={t('Database accounts')} htmlFor={id + '-db-accounts'} help={t('Comma-separated, empty for every account')}><input id={id + '-db-accounts'} value={v.database_accounts} spellCheck={false} placeholder="app, readonly" onChange={e => set({ database_accounts: e.target.value })} /></Field>
        <div className="field-pair">
          <Field label={t('Valid from')} htmlFor={id + '-from'}><input id={id + '-from'} type="datetime-local" value={v.valid_from} onChange={e => set({ valid_from: e.target.value })} /></Field>
          <Field label={t('Valid until')} htmlFor={id + '-until'}><input id={id + '-until'} type="datetime-local" value={v.valid_until} onChange={e => set({ valid_until: e.target.value })} /></Field>
        </div>
        <label className="check-line"><input type="checkbox" checked={v.enabled} onChange={e => set({ enabled: e.target.checked })} /> {t('On')}</label>
        <FormProblem draft={draft} labels={labels} error={error} />
      </form>
      {confirmDialog}
    </Dialog>
  )
}
