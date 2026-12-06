// Access rules: who may use which machines and clusters, as which accounts. A table page whose rows open
// a drawer with the rule's form; the open rule is in the address (?rule=ID), and what a subject reaches
// through its rules in a drawer of its own (?reach=user:NAME, agent:NAME, token:NAME, or me).
import { useEffect, useMemo, useRef, useState } from 'react'
import type { FormEvent, ReactNode } from 'react'
import { Icon } from '../../icons'
import { api, errorText, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { href, setQuery, useQueryParam } from '../../lib/router'
import { useCan, useMe } from '../../lib/session'
import { DataTable, Drawer, EmptyState, Field, PageHeader, Tag, toast, useConfirm } from '../../ui'
import type { Column } from '../../ui'
import { enc, ruleTitle, subjectKey } from './types'
import type { AccessRule, Cluster, Database, MachineGroup, MachineList, MachineSelector, Subject } from './types'

type Person = { username: string; display_name: string }
type Agent = { name: string; owner: string }
type Group = { name: string }

// useSubjects is who a rule may name: people, groups, agents (the lists the caller may read).
function useSubjects() {
  const admin = useCan('accounts:write')
  const people = useResource<{ users: Person[] }>(admin ? '/users' : null)
  const groups = useResource<{ groups: Group[] }>('/groups')
  const agents = useResource<{ agents: Agent[] }>('/agents')
  return {
    people: people.data?.users ?? [],
    groups: groups.data?.groups ?? [],
    agents: agents.data?.agents ?? [],
  }
}

function SubjectText({ s }: { s: Subject }) {
  const { t } = useI18n()
  const icon = s.kind === 'agent' ? 'bot' : s.kind === 'token' ? 'key-round' : s.kind === 'group' ? 'group' : 'user'
  return <span className="subject"><Icon name={icon} size="xs" />{s.kind === 'everyone' ? t('Everyone') : s.name}</span>
}

function selectorText(sel: MachineSelector, paths: Map<string, string>, t: (s: string) => string): string[] {
  const out: string[] = []
  if (sel.all) out.push(t('All machines'))
  for (const n of sel.names ?? []) out.push(n)
  for (const g of sel.groups ?? []) out.push('▸ ' + (paths.get(g) ?? g))
  for (const l of sel.labels ?? []) out.push(l.key + (l.value ? '=' + l.value : ''))
  return out
}

// clusterText says the clusters a rule selects, as selectorText says its machines.
function clusterText(r: AccessRule, paths: Map<string, string>, t: (s: string) => string): string[] {
  const sel = r.clusters ?? {}
  return [...(sel.all ? [t('All clusters')] : []), ...selectorText({ ...sel, all: false }, paths, t)]
}

// databasesText says the databases a rule selects, as clusterText says its clusters.
function databasesText(r: AccessRule, paths: Map<string, string>, t: (s: string) => string): string[] {
  const sel = r.databases ?? {}
  return [...(sel.all ? [t('All databases')] : []), ...selectorText({ ...sel, all: false }, paths, t)]
}

const stateTone: Record<string, string> ={ active: 'success', scheduled: 'info', expired: 'neutral', disabled: 'neutral' }

export function AccessRulesPage() {
  const { t, format } = useI18n()
  const me = useMe()
  const writer = useCan('machines:write') && me.kind === 'person'
  const rules = useResource<{ rules: AccessRule[] }>('/access-rules', { interval: 60_000 })
  const groups = useResource<{ groups: MachineGroup[] }>('/machine-groups')
  const paths = useMemo(() => new Map((groups.data?.groups ?? []).map(g => [g.id, g.path])), [groups.data])
  const open = useQueryParam('rule')
  const reach = useQueryParam('reach') // a subject whose reach is shown: user:NAME, agent:NAME, token:NAME, or me
  const [adding, setAdding] = useState(false)
  const selected = rules.data?.rules.find(r => r.id === open)

  const stateLabel = (s: string) => ({ active: t('Active'), scheduled: t('Scheduled'), expired: t('Expired'), disabled: t('Off') } as Record<string, string>)[s] ?? s
  const columns: Column<AccessRule>[] = [
    {
      key: 'name', header: t('Rule'), primary: true, width: '24%',
      render: r => (
        <span className="machine-name">
          <span className="machine-title"><strong title={ruleTitle(t, r)}>{ruleTitle(t, r)}</strong></span>
          {r.direct && <small>{t('A subject\'s own machine access')}</small>}
        </span>
      ),
      value: r => ruleTitle(t, r) + ' ' + (r.description ?? ''),
    },
    { key: 'subjects', header: t('Who'), value: r => r.subjects.map(subjectKey).join(' '), render: r => <span className="tag-list">{r.subjects.map(s => <SubjectText key={subjectKey(s)} s={s} />)}</span> },
    { key: 'machines', header: t('Machines'), value: r => selectorText(r.machines, paths, t).join(' '), render: r => <span className="tag-list">{selectorText(r.machines, paths, t).map(x => <Tag key={x} name={x} />)}</span> },
    {
      key: 'clusters', header: t('Clusters'), phone: false, value: r => clusterText(r, paths, t).join(' '),
      render: r => clusterText(r, paths, t).length ? <span className="tag-list">{clusterText(r, paths, t).map(x => <Tag key={x} name={x} />)}</span> : <span className="muted-text">—</span>,
    },
    {
      key: 'databases', header: t('Databases'), phone: false, value: r => databasesText(r, paths, t).join(' '),
      render: r => databasesText(r, paths, t).length ? <span className="tag-list">{databasesText(r, paths, t).map(x => <Tag key={x} name={x} />)}</span> : <span className="muted-text">—</span>,
    },
    { key: 'accounts', header: t('As'), phone: false, value: r => (r.accounts ?? []).join(' '), render: r => r.accounts?.length ? r.accounts.join(', ') : <span className="muted-text">{t('Every account')}</span> },
    {
      key: 'state', header: t('State'), width: '120px', value: r => r.state,
      render: r => <span className={'pill-status ' + stateTone[r.state]} title={r.valid_until ? t('Until {when}', { when: format.dateTime(r.valid_until) }) : undefined}>{stateLabel(r.state)}</span>,
    },
  ]

  return (
    <div className="page-stack">
      <PageHeader title={t('Access rules')} subtitle={t('Who may use which machines and clusters, as which accounts: a shell, commands, files, forwarded ports, the tools and kubectl. What a subject reaches is the union of its rules; an agent never more than its owner.')}
        actions={<>
          <button type="button" className="button" onClick={() => setQuery({ reach: writer ? (reach || 'user:') : 'me' })}><Icon name="search" size="xs" /><span>{writer ? t('What someone reaches') : t('What I reach')}</span></button>
          {writer && <button type="button" className="button primary" onClick={() => setAdding(true)}><Icon name="plus" size="xs" /><span>{t('Add rule')}</span></button>}
        </>} />
      <DataTable label={t('Access rules')} rows={rules.data?.rules} loading={rules.loading} error={rules.error && errorText(rules.error)} columns={columns}
        rowKey={r => r.id} urlState searchPlaceholder={t('Search rules')} onRowClick={r => setQuery({ rule: r.id })} activeKey={open}
        empty={<EmptyState icon="shield" title={t('No access rules')}>{t('Without a rule, only owners reach machines. Add one to let people, groups and agents reach machines.')}</EmptyState>} />
      {reach && !selected && !adding && <ReachDrawer subject={reach} any={writer} rules={rules.data?.rules ?? []} onClose={() => setQuery({ reach: null })} />}
      {(adding || selected) && (
        <AccessRuleDrawer key={selected?.id ?? 'new'} rule={adding ? undefined : selected} editable={writer && !selected?.direct}
          onClose={() => { setAdding(false); setQuery({ rule: null }) }}
          onSaved={async r => { setAdding(false); await rules.reload(); setQuery({ rule: r?.id ?? null }) }} />
      )}
    </div>
  )
}

type Reach = { subject: string; name: string; every?: boolean; all?: boolean; machines: { machine: string; critical?: boolean; access: { account: string }[]; rules?: string[] }[] }

// ReachDrawer says what a subject reaches now, machine by machine, as which accounts and through which of
// its own rules (GET /access?subject=), as JumpServer lists a user's authorised assets: anyone for a
// person who may change rules, or the person signed in ('me').
function ReachDrawer({ subject, any, rules, onClose }: { subject: string; any: boolean; rules: AccessRule[]; onClose: () => void }) {
  const { t } = useI18n()
  const { people, agents } = useSubjects()
  const [kind, name] = subject === 'me' ? ['me', ''] : [subject.slice(0, subject.indexOf(':')), subject.slice(subject.indexOf(':') + 1)]
  const [typed, setTyped] = useState(name)
  const reach = useResource<Reach>(subject === 'me' || name ? '/access' : null, { query: subject === 'me' ? {} : { subject } })
  const ruleNames = useMemo(() => new Map(rules.map(r => [r.id, ruleTitle(t, r)])), [rules, t])
  const choose = (k: string, n: string) => setQuery({ reach: k + ':' + n })
  const options = kind === 'user' ? people.map(p => ({ value: p.username, label: p.display_name || p.username })) : kind === 'agent' ? agents.map(a => ({ value: a.name, label: a.name + ' (' + a.owner + ')' })) : []
  const r = reach.data
  return (
    <Drawer open wide title={any ? t('What someone reaches') : t('What I reach')} subtitle={t('The machines a subject may use now, as which accounts and through which of its rules; an agent never beyond its owner.')} onClose={onClose}>
      {any && (
        <div className="row-editor-row">
          <select aria-label={t('Kind')} value={kind} onChange={e => { setTyped(''); setQuery({ reach: e.target.value + ':' }) }}>
            <option value="user">{t('Member')}</option>
            <option value="agent">{t('Agent')}</option>
            <option value="token">{t('Token')}</option>
          </select>
          {options.length > 0
            ? <select aria-label={t('Name')} value={name} onChange={e => choose(kind, e.target.value)}>
              <option value="">{t('Choose…')}</option>
              {options.map(o => <option key={o.value} value={o.value}>{o.label}</option>)}
            </select>
            : <form className="row-editor-row" onSubmit={e => { e.preventDefault(); if (typed.trim()) choose(kind, typed.trim()) }}>
              <input aria-label={t('Name')} value={typed} spellCheck={false} onChange={e => setTyped(e.target.value)} />
              <button type="submit" className="button btn-sm">{t('Show')}</button>
            </form>}
        </div>
      )}
      {reach.error && <p className="operation-error" role="alert">{errorText(reach.error)}</p>}
      {r && (r.every
        ? <p>{t('{name} is an owner: every machine, as every account.', { name: r.name })}</p>
        : <>
          {r.all && <p className="muted-text">{t('Every machine, machines added later included.')}</p>}
          {r.machines.length === 0
            ? <EmptyState icon="shield" title={t('{name} reaches no machine', { name: r.name })}>{t('An access rule that names them, or a group of theirs, gives them machines.')}</EmptyState>
            : <table className="mini-table">
              <thead><tr><th>{t('Machine')}</th><th>{t('As')}</th><th>{t('Through')}</th></tr></thead>
              <tbody>
                {r.machines.map(m => (
                  <tr key={m.machine}>
                    <td><a href={href('/machines/' + enc(m.machine))}>{m.machine}</a>{m.critical && <span className="pill-status warning">{t('Core')}</span>}</td>
                    <td><span className="account-names">{m.access.map(a => <code key={a.account}>{a.account}</code>)}</span></td>
                    <td>{(m.rules ?? []).map(id => <a key={id} href={href('/access-rules?rule=' + enc(id))}>{ruleNames.get(id) ?? id}</a>).reduce<ReactNode[]>((xs, x, i) => (i ? [...xs, ', ', x] : [x]), [])}</td>
                  </tr>
                ))}
              </tbody>
            </table>}
        </>)}
    </Drawer>
  )
}

// SubjectsPicker names who a rule is for. A person, a group or an agent chosen from its list is added at
// once; a name typed (a token's, or anyone's when the list cannot be read) is added with Add or Enter.
function SubjectsPicker({ value, onChange }: { value: Subject[]; onChange: (v: Subject[]) => void }) {
  const { t } = useI18n()
  const { people, groups, agents } = useSubjects()
  const [kind, setKind] = useState<Subject['kind']>('person')
  const [name, setName] = useState('')
  const options: { value: string; label: string }[] = kind === 'person' ? people.map(p => ({ value: p.username, label: p.display_name || p.username }))
    : kind === 'group' ? groups.map(g => ({ value: g.name, label: g.name }))
      : kind === 'agent' ? agents.map(a => ({ value: a.name, label: a.name + ' (' + a.owner + ')' })) : []
  const add = (who = name) => {
    const s: Subject = kind === 'everyone' ? { kind } : { kind, name: who.trim() }
    if (kind !== 'everyone' && !s.name) return
    if (!value.some(x => subjectKey(x) === subjectKey(s))) onChange([...value, s])
    setName('')
  }
  const kindText: Record<string, string> = { person: t('Member'), group: t('User group'), agent: t('Agent'), token: t('Token'), everyone: t('Everyone') }
  return (
    <div className="row-editor">
      <span className="tag-list">
        {value.map(s => <Tag key={subjectKey(s)} name={s.kind === 'everyone' ? t('Everyone') : kindText[s.kind] + ': ' + s.name} onRemove={() => onChange(value.filter(x => subjectKey(x) !== subjectKey(s)))} removeLabel={t('Remove')} />)}
        {value.length === 0 && <span className="muted-text">{t('Nobody yet')}</span>}
      </span>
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
        {(kind === 'everyone' || options.length === 0) && <button type="button" className="button btn-sm" onClick={() => add()}><Icon name="plus" size="xs" /><span>{t('Add')}</span></button>}
      </div>
    </div>
  )
}

// SelectorPicker picks machines, or with clusters Kubernetes clusters, or with databases databases, as
// rules select them.
function SelectorPicker({ value, onChange, allLabel, clusters, databases }: { value: MachineSelector; onChange: (v: MachineSelector) => void; allLabel: string; clusters?: boolean; databases?: boolean }) {
  const { t } = useI18n()
  const machineList = useResource<MachineList>(clusters || databases ? null : '/machines')
  const clusterList = useResource<{ clusters: Cluster[] }>(clusters ? '/kubernetes/clusters' : null)
  const databaseList = useResource<{ databases: Database[] }>(databases ? '/databases' : null)
  const targets: { name: string; critical?: boolean }[] = databases ? databaseList.data?.databases ?? [] : clusters ? clusterList.data?.clusters ?? [] : machineList.data?.machines ?? []
  const groups = useResource<{ groups: MachineGroup[] }>('/machine-groups')
  const [label, setLabel] = useState('')
  const toggle = (list: string[] | undefined, x: string, on: boolean) => on ? [...(list ?? []), x] : (list ?? []).filter(y => y !== x)
  return (
    <div className="row-editor">
      <label className="check-line"><input type="checkbox" checked={!!value.all} onChange={e => onChange({ ...value, all: e.target.checked })} /> {allLabel}</label>
      <details open={!value.all}>
        <summary>{databases ? t('Or choose machine groups, databases and labels') : clusters ? t('Or choose machine groups, clusters and labels') : t('Or choose machine groups, machines and labels')}</summary>
        <div className="picker-columns">
          <div>
            <h4>{t('Machine groups')}</h4>
            <ul className="member-list">
              {(groups.data?.groups ?? []).map(g => <li key={g.id}><label><input type="checkbox" checked={!!value.groups?.includes(g.id)} onChange={e => onChange({ ...value, groups: toggle(value.groups, g.id, e.target.checked) })} /> {g.path}</label></li>)}
              {groups.data?.groups.length === 0 && <li className="muted-text">{t('No machine groups')}</li>}
            </ul>
          </div>
          <div>
            <h4>{databases ? t('Databases') : clusters ? t('Clusters') : t('Machines')}</h4>
            <ul className="member-list">
              {targets.map(m => <li key={m.name}><label><input type="checkbox" checked={!!value.names?.includes(m.name)} onChange={e => onChange({ ...value, names: toggle(value.names, m.name, e.target.checked) })} /> {m.name}{m.critical && <span className="pill-status warning">{t('Core')}</span>}</label></li>)}
            </ul>
          </div>
        </div>
        <div className="row-editor-row">
          <input aria-label={t('Label')} value={label} placeholder="env=prod" onChange={e => setLabel(e.target.value)} />
          <button type="button" className="button btn-sm" onClick={() => {
            const [key, val] = label.split('=')
            if (key) onChange({ ...value, labels: [...(value.labels ?? []), { key: key.trim(), value: val?.trim() || undefined }] })
            setLabel('')
          }}><Icon name="plus" size="xs" /><span>{t('Add label')}</span></button>
        </div>
        <span className="tag-list">{(value.labels ?? []).map((l, i) => <Tag key={i} name={l.key} value={l.value} onRemove={() => onChange({ ...value, labels: value.labels!.filter((_, k) => k !== i) })} removeLabel={t('Remove')} />)}</span>
      </details>
    </div>
  )
}

function localInput(iso?: string): string {
  if (!iso) return ''
  const d = new Date(iso)
  return new Date(d.getTime() - d.getTimezoneOffset() * 60000).toISOString().slice(0, 16)
}

function AccessRuleDrawer({ rule, editable, onClose, onSaved }: { rule?: AccessRule; editable: boolean; onClose: () => void; onSaved: (r?: AccessRule) => void | Promise<void> }) {
  const { t, format } = useI18n()
  const [name, setName] = useState(rule?.name ?? '')
  const [description, setDescription] = useState(rule?.description ?? '')
  const [subjects, setSubjects] = useState<Subject[]>(rule?.subjects ?? [])
  const [machines, setMachines] = useState<MachineSelector>(rule?.machines ?? {})
  const [clusters, setClusters] = useState<MachineSelector>(rule?.clusters ?? {})
  const [databases, setDatabases] = useState<MachineSelector>(rule?.databases ?? {})
  const [databaseAccounts, setDatabaseAccounts] = useState((rule?.database_accounts ?? []).join(', '))
  const [accounts, setAccounts] = useState((rule?.accounts ?? []).join(', '))
  const [from, setFrom] = useState(localInput(rule?.valid_from))
  const [until, setUntil] = useState(localInput(rule?.valid_until))
  const [enabled, setEnabled] = useState(rule?.enabled ?? true)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const errorAt = useRef<HTMLParagraphElement>(null)
  useEffect(() => { if (error) errorAt.current?.scrollIntoView({ block: 'nearest', behavior: 'smooth' }) }, [error])
  const [confirm, confirmDialog] = useConfirm()
  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    const body = {
      name, description, subjects, machines, clusters, enabled,
      accounts: accounts.split(',').map(a => a.trim()).filter(Boolean),
      databases, database_accounts: databaseAccounts.split(',').map(a => a.trim()).filter(Boolean),
      valid_from: from ? new Date(from).toISOString() : '', valid_until: until ? new Date(until).toISOString() : '',
      if_version: rule?.version ?? 0,
    }
    try {
      const saved = rule ? await api.patch<AccessRule>('/access-rules/' + enc(rule.id), body) : await api.post<AccessRule>('/access-rules', body)
      toast(rule ? t('Rule {name} saved', { name: saved.name }) : t('Rule {name} added', { name: saved.name }))
      await onSaved(saved)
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
      consequence: t('Whoever reached machines through it alone no longer does, and what they have open there closes at once.'),
      confirmLabel: t('Delete rule'),
      run: async () => { await api.del('/access-rules/' + enc(rule.id)); toast(t('Rule {name} deleted', { name: rule.name })); await onSaved(undefined) },
    })
  }
  return (
    <Drawer open wide title={rule ? ruleTitle(t, rule) : t('Add rule')} subtitle={rule ? t('Version {version}, updated {when}', { version: rule.version, when: format.dateTime(rule.updated || rule.created) }) : undefined} onClose={onClose}
      footer={editable ? <>
        {rule && <button type="button" className="button danger drawer-foot-start" onClick={remove} disabled={busy}><Icon name="trash" size="xs" /><span>{t('Delete rule')}</span></button>}
        <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
        <button type="submit" form="access-rule" className="button primary" disabled={busy || !name.trim() || subjects.length === 0}>{rule ? t('Save') : t('Add rule')}</button>
      </> : undefined}>
      {rule?.direct && <p className="muted-text">{t('This is {subject}\'s own machine access. Change it on its page, or with the command line.', { subject: rule.origin ?? '' })}</p>}
      <form id="access-rule" className="ws-form" onSubmit={save}>
        <fieldset disabled={!editable}>
          <Field label={t('Name')} htmlFor="ar-name"><input id="ar-name" value={name} autoFocus maxLength={100} onChange={e => setName(e.target.value)} /></Field>
          <Field label={t('Description')} htmlFor="ar-desc"><input id="ar-desc" value={description} onChange={e => setDescription(e.target.value)} /></Field>
          <Field label={t('Who')} help={t('A person\'s rules do not reach their agents: name the agent too.')}><SubjectsPicker value={subjects} onChange={setSubjects} /></Field>
          <Field label={t('Machines')}><SelectorPicker value={machines} onChange={setMachines} allLabel={t('All machines, machines added later included')} /></Field>
          <Field label={t('Accounts')} htmlFor="ar-accounts" help={t('Comma-separated; empty for every account of the machines.')}><input id="ar-accounts" value={accounts} spellCheck={false} placeholder="deploy, beacon" onChange={e => setAccounts(e.target.value)} /></Field>
          <Field label={t('Kubernetes clusters')} help={t('Who the rule names uses these clusters through Beacon with kubectl; what they may do in a cluster is its own RBAC.')}>
            <SelectorPicker clusters value={clusters} onChange={setClusters} allLabel={t('All clusters, clusters added later included')} />
          </Field>
          <Field label={t('Databases')} help={t('Who the rule names uses these databases through Beacon: their own client through the SSH channel, run_command and this console; Beacon signs in with the login it keeps.')}>
            <SelectorPicker databases value={databases} onChange={setDatabases} allLabel={t('All databases, databases added later included')} />
          </Field>
          <Field label={t('Database accounts')} htmlFor="ar-db-accounts" help={t('Comma-separated; empty for every account of the databases.')}><input id="ar-db-accounts" value={databaseAccounts} spellCheck={false} placeholder="app, readonly" onChange={e => setDatabaseAccounts(e.target.value)} /></Field>
          <div className="field-pair">
            <Field label={t('Valid from')} htmlFor="ar-from"><input id="ar-from" type="datetime-local" value={from} onChange={e => setFrom(e.target.value)} /></Field>
            <Field label={t('Valid until')} htmlFor="ar-until"><input id="ar-until" type="datetime-local" value={until} onChange={e => setUntil(e.target.value)} /></Field>
          </div>
          <label className="check-line"><input type="checkbox" checked={enabled} onChange={e => setEnabled(e.target.checked)} /> {t('On')}</label>
        </fieldset>
        {error && <p ref={errorAt} className="operation-error" role="alert">{error}</p>}
      </form>
      {confirmDialog}
    </Drawer>
  )
}
