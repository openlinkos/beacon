// Access rules (who reaches which machines, as which accounts, to do what) and command rules (which
// commands are refused or flagged). Table pages whose rows open a drawer with the rule's form; the open
// rule is in the address (?rule=ID).
import { useMemo, useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { api, errorText, useResource } from '../../lib/api'
import { msg, useI18n } from '../../lib/i18n'
import { setQuery, useQueryParam } from '../../lib/router'
import { useCan, useMe } from '../../lib/session'
import { DataTable, Drawer, EmptyState, Field, PageHeader, Tag, toast, useConfirm } from '../../ui'
import type { Column } from '../../ui'
import { actionText, actions, enc, ruleTitle, subjectKey } from './types'
import type { AccessRule, Action, Cluster, CommandRule, MachineGroup, MachineList, MachineSelector, Subject, TimeWindow } from './types'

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

const stateTone: Record<string, string> ={ active: 'success', scheduled: 'info', expired: 'neutral', disabled: 'neutral' }

const weekdayWords = [msg('Sun'), msg('Mon'), msg('Tue'), msg('Wed'), msg('Thu'), msg('Fri'), msg('Sat')]
const weekOrder = [1, 2, 3, 4, 5, 6, 0] // Monday first, as people read a working week

// windowText says a time window in words: Mon, Tue 09:00–18:00, or Every day 22:00–06:00.
function windowText(t: (s: string, v?: Record<string, string | number>) => string, w: TimeWindow): string {
  const days = w.days?.length ? weekOrder.filter(d => w.days!.includes(d)).map(d => t(weekdayWords[d])).join(', ') : t('All week')
  return days + ' ' + w.from + '–' + w.until
}

// conditionTags are a rule's conditions as short tags: its networks and its windows.
function conditionTags(t: (s: string, v?: Record<string, string | number>) => string, r: AccessRule): string[] {
  const out: string[] = []
  if (r.sources?.length) out.push(r.sources.length === 1 ? t('From {network}', { network: r.sources[0] }) : t('From {count} networks', { count: r.sources.length }))
  for (const w of r.windows ?? []) out.push(windowText(t, w) + (r.time_zone ? ' ' + r.time_zone : ' UTC'))
  return out
}

export function AccessRulesPage() {
  const { t, format } = useI18n()
  const me = useMe()
  const writer = useCan('machines:write') && me.kind === 'person'
  const rules = useResource<{ rules: AccessRule[] }>('/access-rules', { interval: 60_000 })
  const groups = useResource<{ groups: MachineGroup[] }>('/machine-groups')
  const paths = useMemo(() => new Map((groups.data?.groups ?? []).map(g => [g.id, g.path])), [groups.data])
  const open = useQueryParam('rule')
  const [adding, setAdding] = useState(false)
  const selected = rules.data?.rules.find(r => r.id === open)

  const stateLabel = (s: string) => ({ active: t('Active'), scheduled: t('Scheduled'), expired: t('Expired'), disabled: t('Off') } as Record<string, string>)[s] ?? s
  const columns: Column<AccessRule>[] = [
    {
      key: 'name', header: t('Rule'), primary: true, width: '24%',
      render: r => <span className="machine-name"><strong>{ruleTitle(t, r)}</strong>{r.direct && <small>{t('A subject\'s own machine access')}</small>}</span>,
      value: r => ruleTitle(t, r) + ' ' + (r.description ?? ''),
    },
    { key: 'subjects', header: t('Who'), value: r => r.subjects.map(subjectKey).join(' '), render: r => <span className="tag-list">{r.subjects.map(s => <SubjectText key={subjectKey(s)} s={s} />)}</span> },
    { key: 'machines', header: t('Machines'), value: r => selectorText(r.machines, paths, t).join(' '), render: r => <span className="tag-list">{selectorText(r.machines, paths, t).map(x => <Tag key={x} name={x} />)}</span> },
    {
      key: 'clusters', header: t('Clusters'), phone: false, value: r => clusterText(r, paths, t).join(' '),
      render: r => clusterText(r, paths, t).length ? <span className="tag-list">{clusterText(r, paths, t).map(x => <Tag key={x} name={x} />)}</span> : <span className="muted-text">—</span>,
    },
    { key: 'accounts', header: t('As'), phone: false, value: r => (r.accounts ?? []).join(' '), render: r => r.accounts?.length ? r.accounts.join(', ') : <span className="muted-text">{t('Every account')}</span> },
    { key: 'actions', header: t('May'), value: r => r.actions.join(' '), render: r => <span className="tag-list">{r.actions.map(a => <Tag key={a} name={actionText(t, a)} />)}</span> },
    {
      key: 'conditions', header: t('Where and when'), phone: false, value: r => conditionTags(t, r).join(' '),
      render: r => conditionTags(t, r).length ? <span className="tag-list">{conditionTags(t, r).map(x => <Tag key={x} name={x} />)}</span> : <span className="muted-text">{t('Anywhere, any time')}</span>,
    },
    {
      key: 'state', header: t('State'), width: '120px', value: r => r.state,
      render: r => <span className={'pill-status ' + stateTone[r.state]} title={r.valid_until ? t('Until {when}', { when: format.dateTime(r.valid_until) }) : undefined}>{stateLabel(r.state)}</span>,
    },
  ]

  return (
    <div className="page-stack">
      <PageHeader title={t('Access rules')} subtitle={t('Who reaches which machines, as which accounts, to do what. What a subject reaches is the union of its rules; an agent never more than its owner.')}
        actions={writer && <button type="button" className="button primary" onClick={() => setAdding(true)}><Icon name="plus" size="xs" /><span>{t('Add rule')}</span></button>} />
      <DataTable label={t('Access rules')} rows={rules.data?.rules} loading={rules.loading} error={rules.error && errorText(rules.error)} columns={columns}
        rowKey={r => r.id} urlState searchPlaceholder={t('Search rules')} onRowClick={r => setQuery({ rule: r.id })} activeKey={open}
        empty={<EmptyState icon="shield" title={t('No access rules')}>{t('Without a rule, only owners reach machines. Add one to let people, groups and agents reach machines.')}</EmptyState>} />
      {(adding || selected) && (
        <AccessRuleDrawer key={selected?.id ?? 'new'} rule={adding ? undefined : selected} editable={writer && !selected?.direct}
          onClose={() => { setAdding(false); setQuery({ rule: null }) }}
          onSaved={async r => { setAdding(false); await rules.reload(); setQuery({ rule: r?.id ?? null }) }} />
      )}
    </div>
  )
}

function SubjectsPicker({ value, onChange }: { value: Subject[]; onChange: (v: Subject[]) => void }) {
  const { t } = useI18n()
  const { people, groups, agents } = useSubjects()
  const [kind, setKind] = useState<Subject['kind']>('group')
  const [name, setName] = useState('')
  const options: { value: string; label: string }[] = kind === 'person' ? people.map(p => ({ value: p.username, label: p.display_name || p.username }))
    : kind === 'group' ? groups.map(g => ({ value: g.name, label: g.name }))
      : kind === 'agent' ? agents.map(a => ({ value: a.name, label: a.name + ' (' + a.owner + ')' })) : []
  const add = () => {
    const s: Subject = kind === 'everyone' ? { kind } : { kind, name: name.trim() }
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
        <select aria-label={t('Kind')} value={kind} onChange={e => setKind(e.target.value as Subject['kind'])}>
          <option value="group">{t('User group')}</option>
          <option value="person">{t('Member')}</option>
          <option value="agent">{t('Agent')}</option>
          <option value="token">{t('Token')}</option>
          <option value="everyone">{t('Everyone')}</option>
        </select>
        {kind !== 'everyone' && (options.length
          ? <select aria-label={t('Name')} value={name} onChange={e => setName(e.target.value)}><option value="">{t('Choose…')}</option>{options.map(o => <option key={o.value} value={o.value}>{o.label}</option>)}</select>
          : <input aria-label={t('Name')} value={name} spellCheck={false} onChange={e => setName(e.target.value)} />)}
        <button type="button" className="button btn-sm" onClick={add}><Icon name="plus" size="xs" /><span>{t('Add')}</span></button>
      </div>
    </div>
  )
}

// SelectorPicker picks machines, or with clusters Kubernetes clusters, as rules select them.
function SelectorPicker({ value, onChange, allLabel, clusters }: { value: MachineSelector; onChange: (v: MachineSelector) => void; allLabel: string; clusters?: boolean }) {
  const { t } = useI18n()
  const machineList = useResource<MachineList>(clusters ? null : '/machines')
  const clusterList = useResource<{ clusters: Cluster[] }>(clusters ? '/kubernetes/clusters' : null)
  const targets: { name: string; critical?: boolean }[] = clusters ? clusterList.data?.clusters ?? [] : machineList.data?.machines ?? []
  const groups = useResource<{ groups: MachineGroup[] }>('/machine-groups')
  const [label, setLabel] = useState('')
  const toggle = (list: string[] | undefined, x: string, on: boolean) => on ? [...(list ?? []), x] : (list ?? []).filter(y => y !== x)
  return (
    <div className="row-editor">
      <label className="check-line"><input type="checkbox" checked={!!value.all} onChange={e => onChange({ ...value, all: e.target.checked })} /> {allLabel}</label>
      <details open={!value.all}>
        <summary>{clusters ? t('Or choose machine groups, clusters and labels') : t('Or choose machine groups, machines and labels')}</summary>
        <div className="picker-columns">
          <div>
            <h4>{t('Machine groups')}</h4>
            <ul className="member-list">
              {(groups.data?.groups ?? []).map(g => <li key={g.id}><label><input type="checkbox" checked={!!value.groups?.includes(g.id)} onChange={e => onChange({ ...value, groups: toggle(value.groups, g.id, e.target.checked) })} /> {g.path}</label></li>)}
              {groups.data?.groups.length === 0 && <li className="muted-text">{t('No machine groups')}</li>}
            </ul>
          </div>
          <div>
            <h4>{clusters ? t('Clusters') : t('Machines')}</h4>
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

// WindowsEditor edits a rule's time windows: the days of each, and its hours.
function WindowsEditor({ value, onChange }: { value: TimeWindow[]; onChange: (v: TimeWindow[]) => void }) {
  const { t } = useI18n()
  const set = (i: number, w: TimeWindow) => onChange(value.map((x, k) => (k === i ? w : x)))
  return (
    <div className="row-editor">
      {value.length === 0 && <span className="muted-text">{t('No time windows: at any time')}</span>}
      {value.map((w, i) => (
        <div key={i} className="window-row">
          <div className="window-days" role="group" aria-label={t('Days of the window')}>
            {weekOrder.map(d => (
              <label key={d} className="check-line">
                <input type="checkbox" checked={!w.days?.length || w.days.includes(d)} onChange={e => {
                  const all = w.days?.length ? w.days : [0, 1, 2, 3, 4, 5, 6]
                  const days = e.target.checked ? [...all, d] : all.filter(x => x !== d)
                  set(i, { ...w, days: days.length === 7 ? [] : days.sort() })
                }} /> {t(weekdayWords[d])}
              </label>
            ))}
          </div>
          <div className="row-editor-row">
            <input type="time" aria-label={t('From')} value={w.from} onChange={e => set(i, { ...w, from: e.target.value })} />
            <span aria-hidden="true">–</span>
            <input type="time" aria-label={t('Until')} value={w.until} onChange={e => set(i, { ...w, until: e.target.value })} />
            <button type="button" className="button btn-sm" onClick={() => onChange(value.filter((_, k) => k !== i))}><Icon name="trash" size="xs" /><span>{t('Remove')}</span></button>
          </div>
        </div>
      ))}
      <div className="row-editor-row">
        <button type="button" className="button btn-sm" onClick={() => onChange([...value, { days: [1, 2, 3, 4, 5], from: '09:00', until: '18:00' }])}><Icon name="plus" size="xs" /><span>{t('Add time window')}</span></button>
      </div>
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
  const [accounts, setAccounts] = useState((rule?.accounts ?? []).join(', '))
  const [acts, setActs] = useState<Action[]>(rule?.actions ?? ['shell', 'exec', 'upload', 'download', 'copy', 'paste'])
  const [from, setFrom] = useState(localInput(rule?.valid_from))
  const [until, setUntil] = useState(localInput(rule?.valid_until))
  const [enabled, setEnabled] = useState(rule?.enabled ?? true)
  const [sources, setSources] = useState((rule?.sources ?? []).join('\n'))
  const [windows, setWindows] = useState<TimeWindow[]>(rule?.windows ?? [])
  const [zone, setZone] = useState(rule?.time_zone || (rule?.windows?.length ? 'UTC' : Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'))
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [confirm, confirmDialog] = useConfirm()
  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    // the actions on machines when it selects machines, and kube when it selects clusters
    const selected = (s: MachineSelector) => !!(s.all || s.names?.length || s.groups?.length || s.labels?.length)
    const body = {
      name, description, subjects, machines, clusters, enabled,
      actions: [...(selected(machines) ? acts.filter(a => a !== 'kube') : []), ...(selected(clusters) ? ['kube'] : [])],
      accounts: accounts.split(',').map(a => a.trim()).filter(Boolean),
      valid_from: from ? new Date(from).toISOString() : '', valid_until: until ? new Date(until).toISOString() : '',
      sources: sources.split(/[\s,]+/).map(s => s.trim()).filter(Boolean),
      windows, time_zone: windows.length ? zone.trim() : '',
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
        <button type="submit" form="access-rule" className="button primary" disabled={busy || !name.trim()}>{rule ? t('Save') : t('Add rule')}</button>
      </> : undefined}>
      {rule?.direct && <p className="muted-text">{t('This is {subject}\'s own machine access. Change it on its page, or with the command line.', { subject: rule.origin ?? '' })}</p>}
      <form id="access-rule" className="ws-form" onSubmit={save}>
        <fieldset disabled={!editable}>
          <Field label={t('Name')} htmlFor="ar-name"><input id="ar-name" value={name} autoFocus maxLength={100} onChange={e => setName(e.target.value)} /></Field>
          <Field label={t('Description')} htmlFor="ar-desc"><input id="ar-desc" value={description} onChange={e => setDescription(e.target.value)} /></Field>
          <Field label={t('Who')} help={t('A person\'s rules do not reach their agents: name the agent too.')}><SubjectsPicker value={subjects} onChange={setSubjects} /></Field>
          <Field label={t('Machines')} help={t('A core machine is selected only by name.')}><SelectorPicker value={machines} onChange={setMachines} allLabel={t('All machines that are not core, machines added later included')} /></Field>
          <Field label={t('Accounts')} htmlFor="ar-accounts" help={t('Comma-separated; empty for every account of the machines.')}><input id="ar-accounts" value={accounts} spellCheck={false} placeholder="deploy, beacon" onChange={e => setAccounts(e.target.value)} /></Field>
          <Field label={t('Actions')} help={t('Copy and paste apply to the console\'s terminal; an SSH client of one\'s own is not Beacon\'s to limit.')}>
            <div className="check-grid">
              {actions.map(a => <label key={a} className="check-line"><input type="checkbox" checked={acts.includes(a)} onChange={e => setActs(e.target.checked ? [...acts, a] : acts.filter(x => x !== a))} /> {actionText(t, a)}</label>)}
            </div>
          </Field>
          <Field label={t('Kubernetes clusters')} help={t('Who the rule names uses these clusters through Beacon with kubectl; what they may do in a cluster is its own RBAC. A core cluster is selected only by name.')}>
            <SelectorPicker clusters value={clusters} onChange={setClusters} allLabel={t('All clusters that are not core, clusters added later included')} />
          </Field>
          <div className="field-pair">
            <Field label={t('Valid from')} htmlFor="ar-from"><input id="ar-from" type="datetime-local" value={from} onChange={e => setFrom(e.target.value)} /></Field>
            <Field label={t('Valid until')} htmlFor="ar-until"><input id="ar-until" type="datetime-local" value={until} onChange={e => setUntil(e.target.value)} /></Field>
          </div>
          <h3 className="form-section-title">{t('Where and when')}</h3>
          <Field label={t('Source networks')} htmlFor="ar-sources" help={t('One per line: a network such as 192.0.2.0/24, or one address. Empty: from anywhere. The SSH client\'s address counts, or the browser\'s and the API client\'s.')}>
            <textarea id="ar-sources" className="mono-input" rows={3} value={sources} spellCheck={false} placeholder={'192.0.2.0/24\n2001:db8::/32'} onChange={e => setSources(e.target.value)} />
          </Field>
          <Field label={t('Time windows')} help={t('The rule gives nothing outside them; what is open closes within a minute of a window\'s end. A window ending before it starts runs past midnight.')}>
            <WindowsEditor value={windows} onChange={setWindows} />
          </Field>
          {windows.length > 0 && <Field label={t('Time zone')} htmlFor="ar-zone"><input id="ar-zone" value={zone} spellCheck={false} placeholder="Asia/Shanghai" onChange={e => setZone(e.target.value)} /></Field>}
          <label className="check-line"><input type="checkbox" checked={enabled} onChange={e => setEnabled(e.target.checked)} /> {t('On')}</label>
        </fieldset>
        {error && <p className="operation-error" role="alert">{error}</p>}
      </form>
      {confirmDialog}
    </Drawer>
  )
}

export function CommandRulesPage() {
  const { t } = useI18n()
  const me = useMe()
  const writer = useCan('machines:write') && me.kind === 'person'
  const rules = useResource<{ rules: CommandRule[] }>('/command-rules', { interval: 60_000 })
  const groups = useResource<{ groups: MachineGroup[] }>('/machine-groups')
  const paths = useMemo(() => new Map((groups.data?.groups ?? []).map(g => [g.id, g.path])), [groups.data])
  const open = useQueryParam('rule')
  const [adding, setAdding] = useState(false)
  const selected = rules.data?.rules.find(r => r.id === open)
  const actionTone: Record<string, string> = { block: 'danger', alert: 'warning', allow: 'success' }
  const actionLabel: Record<string, string> = { block: t('Block'), alert: t('Alert'), allow: t('Allow') }
  const columns: Column<CommandRule>[] = [
    { key: 'priority', header: t('Priority'), width: '90px', value: r => r.priority },
    { key: 'name', header: t('Rule'), primary: true, render: r => <span className="machine-name"><strong>{r.name}</strong>{r.disabled && <small>{t('Off')}</small>}</span>, value: r => r.name },
    { key: 'pattern', header: t('Pattern'), render: r => <code className="mono-text">{r.pattern}</code> },
    { key: 'action', header: t('Action'), width: '110px', render: r => <span className={'pill-status ' + actionTone[r.action]}>{actionLabel[r.action]}</span>, value: r => r.action },
    { key: 'subjects', header: t('Who'), phone: false, value: r => (r.subjects ?? []).map(subjectKey).join(' '), render: r => r.subjects?.length ? <span className="tag-list">{r.subjects.map(s => <SubjectText key={subjectKey(s)} s={s} />)}</span> : <span className="muted-text">{t('Everyone, agents included')}</span> },
    {
      key: 'machines', header: t('Machines'), phone: false, value: r => (r.machines ? selectorText(r.machines, paths, t) : []).join(' '),
      render: r => r.machines && selectorText(r.machines, paths, t).length
        ? <span className="tag-list">{selectorText(r.machines, paths, t).map(x => <Tag key={x} name={x} />)}</span>
        : <span className="muted-text">{t('Every machine, core ones included')}</span>,
    },
  ]
  return (
    <div className="page-stack">
      <PageHeader title={t('Command rules')} subtitle={t('Refuse or flag commands by a regular expression; the first rule that applies decides. A brake against mistakes, not a boundary.')}
        actions={writer && <button type="button" className="button primary" onClick={() => setAdding(true)}><Icon name="plus" size="xs" /><span>{t('Add rule')}</span></button>} />
      <DataTable label={t('Command rules')} rows={rules.data?.rules} loading={rules.loading} error={rules.error && errorText(rules.error)} columns={columns}
        rowKey={r => r.id} defaultSort={{ key: 'priority', dir: 'asc' }} searchPlaceholder={t('Search rules')} onRowClick={r => setQuery({ rule: r.id })} activeKey={open}
        empty={<EmptyState icon="shield-check" title={t('No command rules')}>{t('Add a rule to refuse a dangerous command, or to flag it and tell the chat.')}</EmptyState>} />
      {(adding || selected) && (
        <CommandRuleDrawer key={selected?.id ?? 'new'} rule={adding ? undefined : selected} editable={writer}
          onClose={() => { setAdding(false); setQuery({ rule: null }) }}
          onSaved={async r => { setAdding(false); await rules.reload(); setQuery({ rule: r?.id ?? null }) }} />
      )}
    </div>
  )
}

function CommandRuleDrawer({ rule, editable, onClose, onSaved }: { rule?: CommandRule; editable: boolean; onClose: () => void; onSaved: (r?: CommandRule) => void | Promise<void> }) {
  const { t } = useI18n()
  const [name, setName] = useState(rule?.name ?? '')
  const [pattern, setPattern] = useState(rule?.pattern ?? '')
  const [action, setAction] = useState<CommandRule['action']>(rule?.action ?? 'block')
  const [priority, setPriority] = useState(rule?.priority ?? 100)
  const [subjects, setSubjects] = useState<Subject[]>(rule?.subjects ?? [])
  const [machines, setMachines] = useState<MachineSelector>(rule?.machines ?? { all: true })
  const [message, setMessage] = useState(rule?.message ?? '')
  const [enabled, setEnabled] = useState(!rule?.disabled)
  const [sample, setSample] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [confirm, confirmDialog] = useConfirm()
  let matches: boolean | null = null
  try {
    matches = sample && pattern ? new RegExp(pattern).test(sample) : null
  } catch {
    matches = null
  }
  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    const body = { name, pattern, action, priority, subjects, machines, message, enabled, if_version: rule?.version ?? 0 }
    try {
      const saved = rule ? await api.patch<CommandRule>('/command-rules/' + enc(rule.id), body) : await api.post<CommandRule>('/command-rules', body)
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
      consequence: t('Commands it refused or flagged run without it from now on.'),
      confirmLabel: t('Delete rule'),
      run: async () => { await api.del('/command-rules/' + enc(rule.id)); toast(t('Rule {name} deleted', { name: rule.name })); await onSaved(undefined) },
    })
  }
  return (
    <Drawer open wide title={rule ? rule.name : t('Add rule')} onClose={onClose}
      footer={editable ? <>
        {rule && <button type="button" className="button danger drawer-foot-start" onClick={remove} disabled={busy}><Icon name="trash" size="xs" /><span>{t('Delete rule')}</span></button>}
        <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
        <button type="submit" form="command-rule" className="button primary" disabled={busy || !name.trim() || !pattern}>{rule ? t('Save') : t('Add rule')}</button>
      </> : undefined}>
      <form id="command-rule" className="ws-form" onSubmit={save}>
        <fieldset disabled={!editable}>
          <Field label={t('Name')} htmlFor="cr-name"><input id="cr-name" value={name} autoFocus maxLength={100} onChange={e => setName(e.target.value)} /></Field>
          <Field label={t('Pattern')} htmlFor="cr-pattern" help={t('A regular expression (RE2) matched against the whole command line; (?i) ignores case.')}>
            <input id="cr-pattern" className="mono-input" value={pattern} spellCheck={false} placeholder={'rm\\s+-rf\\s+/'} onChange={e => setPattern(e.target.value)} />
          </Field>
          <Field label={t('Try a command')} htmlFor="cr-sample" help={matches === null ? undefined : matches ? t('The pattern matches.') : t('The pattern does not match.')}>
            <input id="cr-sample" className="mono-input" value={sample} spellCheck={false} onChange={e => setSample(e.target.value)} />
          </Field>
          <div className="field-pair">
            <Field label={t('Action')} htmlFor="cr-action">
              <select id="cr-action" value={action} onChange={e => setAction(e.target.value as CommandRule['action'])}>
                <option value="block">{t('Block: refuse it')}</option>
                <option value="alert">{t('Alert: run it, mark it high risk and tell the chat')}</option>
                <option value="allow">{t('Allow: an exception to a rule below')}</option>
              </select>
            </Field>
            <Field label={t('Priority')} htmlFor="cr-priority" help={t('Lowest first.')}><input id="cr-priority" type="number" min={0} max={10000} value={priority} onChange={e => setPriority(Number(e.target.value))} /></Field>
          </div>
          {action === 'block' && <Field label={t('Message')} htmlFor="cr-message" help={t('What whoever is refused reads.')}><input id="cr-message" value={message} maxLength={300} onChange={e => setMessage(e.target.value)} /></Field>}
          <Field label={t('Who')} help={t('Nobody named: everyone, agents and tokens included. A person\'s rules apply to their agents too.')}><SubjectsPicker value={subjects} onChange={setSubjects} /></Field>
          <Field label={t('Machines')}><SelectorPicker value={machines} onChange={setMachines} allLabel={t('Every machine, core ones included')} /></Field>
          <label className="check-line"><input type="checkbox" checked={enabled} onChange={e => setEnabled(e.target.checked)} /> {t('On')}</label>
        </fieldset>
        {error && <p className="operation-error" role="alert">{error}</p>}
      </form>
      {confirmDialog}
    </Drawer>
  )
}
