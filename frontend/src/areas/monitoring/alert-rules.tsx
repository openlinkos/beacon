// Alert rules: the Prometheus expressions Beacon evaluates, each series one returns an alert. The list says how each
// rule stands (firing, pending, normal, failing, disabled), which the numbers over it choose (?state=), and a row's
// menu changes, switches off and removes a rule. A rule has a page of its own (/alert-rules/ID): what it says, the
// alerts it has now, and its history, a version under each row with its diff and Revert. The form is a dialog, with
// the expression evaluated where it stands (POST /alert-rules/test): what VictoriaMetrics refuses is said under it. A
// built-in rule is changed and switched off like any other, and put back as it ships. A Prometheus rule file is
// imported in a dialog that first shows what it would make (dry_run) and exported as a file. REST: /alert-rules.
import { useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { api, ApiError, errorText, refresh, say, useResource } from '../../lib/api'
import { durationMillis } from '../../lib/duration'
import { msg, useI18n } from '../../lib/i18n'
import { href, Link, navigate, setQuery } from '../../lib/router'
import { useCan } from '../../lib/session'
import { timeZoneNamed } from '../../lib/timezone'
import { Card, Counts, DataTable, Dialog, DurationInput, EmptyState, Field, Menu, Moment, ObjectPage, PageHeader, SkeletonRows, Tag, Who, saveFile, shut, toast, useConfirm, useOpen } from '../../ui'
import type { Column, MenuItem } from '../../ui'
import { GroupPicker } from '../access/machines'
import type { MachineGroup, MachineList } from '../access/types'
import { labelsOf, labelsText } from '../access/types'
import { opWords, VersionDetail } from '../platform/changes'
import type { Version } from '../platform/changes'
import { weekdayWords } from './maintenance'
import { Check } from './monitor-form'
import { plainSummary } from './rule-summary'
import { RowName, SeverityPill, severities, severityWords } from './shared'

type Effective = { days?: number[]; from?: string; to?: string; timezone?: string }
type NoData = { severity?: string; after?: string }

export type Rule = {
  id: string; name: string; enabled?: boolean; expr: string; for?: string; keep_firing_for?: string; interval?: string; severity?: string
  labels?: Record<string, string>; summary?: string; description?: string; machines?: string[]; groups?: string[]
  effective?: Effective; no_data?: NoData; notify_at_once?: boolean; builtin?: string
}
type Instance = { state: string; labels: Record<string, string>; value?: string; active_at?: string; fired_at?: string; no_data?: boolean }
type Health = { health: string; last_evaluation?: string; error?: string; failing_since?: string; pending: number; firing: number; instances?: Instance[] }
type Row = Rule & { changed: boolean; status: Health }
type RuleList = { rules: Row[]; version: number }
type Saved = { rule?: Row; version: number; warnings?: string[]; reset?: boolean }
type Tried = { series: Record<string, string>; value: string; labels: Record<string, string>; summary?: string }
type Test = { series: Tried[]; more?: boolean; no_data?: Tried[]; effective?: boolean }

type T = ReturnType<typeof useI18n>['t']
type Format = ReturnType<typeof useI18n>['format']

const enc = encodeURIComponent

// What a built-in rule says is Beacon's own text, in the reader's language while nobody has changed the rule;
// what somebody wrote stays as they wrote it.
const said = (t: T, r: Rule & { changed?: boolean }, text?: string) => (text && r.builtin && !r.changed ? t(text) : text)
// lineOf is what a list calls a rule: its summary without the variables, or its name when the summary has no
// such line.
const lineOf = (t: T, r: Rule & { changed?: boolean }) => plainSummary(said(t, r, r.summary)) || r.name
const isOn = (r: Rule) => r.enabled !== false
const rulePath = (id: string) => '/alert-rules/' + enc(id)

// A rule's state, the first that holds: switched off, its evaluation fails, it has alerts firing, or pending, or none.
type State = 'firing' | 'pending' | 'ok' | 'error' | 'disabled'
const states: State[] = ['firing', 'pending', 'ok', 'error', 'disabled']
function stateOf(r: Row): State {
  if (!isOn(r) || r.status.health === 'off') return 'disabled'
  if (r.status.health === 'error') return 'error'
  return r.status.firing > 0 ? 'firing' : r.status.pending > 0 ? 'pending' : 'ok'
}

const stateWords: Record<State, string> = { firing: msg('Firing'), pending: msg('Pending'), ok: msg('Normal'), error: msg('Evaluation failed'), disabled: msg('Disabled') }
const stateTones: Record<State, string> = { firing: 'danger', pending: 'warning', ok: 'success', error: 'danger', disabled: 'neutral' }

function StatePill({ rule: r }: { rule: Row }) {
  const { t } = useI18n()
  const s = stateOf(r)
  if (s === 'ok' && r.status.health === 'outside') return <span className="pill-status neutral">{t('Outside its time')}</span>
  if (s === 'ok' && r.status.health === 'waiting') return <span className="pill-status neutral">{t('Not evaluated')}</span>
  const n = s === 'firing' ? r.status.firing : s === 'pending' ? r.status.pending : 0
  return <span className={'pill-status ' + stateTones[s]}>{t(stateWords[s])}{n > 0 && ' ' + n}</span>
}

// lasts says a duration as the rule has it (5m), in words; a dash for none.
const lasts = (format: Format, d?: string) => {
  const ms = d ? durationMillis(d) : 0
  return ms ? format.duration(ms) : d || '–'
}

const weekOrder = [1, 2, 3, 4, 5, 6, 0] // Monday first

function effectiveText(t: T, e?: Effective): string {
  if (!e || (!e.days?.length && !e.from && !e.to)) return t('Always')
  const days = e.days?.length ? weekOrder.filter(d => e.days!.includes(d)).map(d => t(weekdayWords[d])).join(t(', ')) : t('Every day')
  return [days, e.from || e.to ? (e.from || '00:00') + '–' + (e.to || '24:00') : '', e.timezone || 'UTC'].filter(Boolean).join(' · ')
}

export function AlertRulesPage({ query, selected }: { query: URLSearchParams; selected?: string }) {
  const { t, format } = useI18n()
  const canWrite = useCan('config:write')
  const list = useResource<RuleList>('/alert-rules', { interval: 15_000 })
  const [form, toggleForm, closeForm] = useOpen<string>() // the rule being edited, by its id, or a new one ('+')
  const [importing, toggleImport, closeImport] = useOpen()
  const act = useRuleActions(list.data?.version)
  const rules = list.data?.rules
  const state = (states as string[]).includes(query.get('state') ?? '') ? query.get('state') as State : ''
  const count = (s: State) => rules?.filter(r => stateOf(r) === s).length
  const editing = rules?.find(r => r.id === form)
  const open = (id: string) => navigate(href(rulePath(id)) + location.search)
  const close = () => navigate(href('/alert-rules') + location.search)

  async function exportRules() {
    try {
      const out = await api.get<{ file: string }>('/alert-rules/export')
      saveFile(new Blob([out.file], { type: 'application/yaml' }), 'alert-rules.yaml')
    } catch (err) {
      toast(errorText(err), 'danger')
    }
  }

  const columns: Column<Row>[] = [
    {
      key: 'name', header: t('Name'), primary: true, width: '30%', value: r => lineOf(t, r) + ' ' + r.name + ' ' + r.id + ' ' + (r.summary ?? ''),
      render: r => <RowName mark={null} name={lineOf(t, r)} sub={lineOf(t, r) !== r.name && <code className="rule-ident">{r.name}</code>}>{r.builtin && <Tag name={t('Built-in')} />}</RowName>,
    },
    { key: 'severity', header: t('Severity'), width: '90px', searchable: false, value: r => severities.indexOf((r.severity ?? 'warning') as 'warning'), render: r => <SeverityPill severity={r.severity ?? 'warning'} /> },
    { key: 'expr', header: t('Expression'), sortable: false, phone: false, value: r => r.expr, render: r => <span className="record-text"><code className="cell-clip" title={r.expr}>{r.expr}</code></span> },
    { key: 'for', header: t('Pending period'), width: '100px', searchable: false, value: r => durationMillis(r.for ?? '') ?? 0, render: r => (durationMillis(r.for ?? '') ? lasts(format, r.for) : t('At once')) },
    { key: 'state', header: t('State'), width: '120px', keep: true, searchable: false, value: r => states.indexOf(stateOf(r)), render: r => <StatePill rule={r} /> },
  ]
  if (canWrite) {
    columns.push({
      key: 'actions', header: '', sortable: false, searchable: false, align: 'end', width: '56px',
      render: r => <Menu label={t('Actions for {name}', { name: r.name })} items={[{ label: t('Edit'), icon: 'edit', onSelect: () => toggleForm(r.id) }, ...act.items(r)]} />,
    })
  }
  const add = canWrite && (
    <button type="button" className="button primary" aria-expanded={form === '+'} onClick={() => toggleForm('+')}><Icon name="plus" size="xs" /><span>{t('Add rule')}</span></button>
  )
  const menu: MenuItem[] = [
    ...(canWrite ? [{ label: t('Import rules'), icon: 'upload', onSelect: () => toggleImport() }] : []),
    { label: t('Export rules'), icon: 'download', onSelect: () => void exportRules() },
  ]
  return (
    <div className="page-stack">
      <PageHeader title={t('Alert rules')} actions={add} menu={menu} />
      <Counts label={t('State')} value={state} onChange={v => setQuery({ state: v, page: null })} items={[
        { key: 'firing', label: t('Firing'), icon: 'triangle-alert', tone: 'danger', count: count('firing') },
        { key: 'pending', label: t('Pending'), icon: 'clock', tone: 'warning', count: count('pending') },
        { key: 'ok', label: t('Normal'), icon: 'check-circle', tone: 'success', count: count('ok') },
        { key: 'error', label: t('Evaluation failed'), icon: 'circle-alert', tone: 'danger', count: count('error') },
        { key: 'disabled', label: t('Disabled'), icon: 'pause', tone: 'neutral', count: count('disabled') },
      ]} />
      <DataTable
        label={t('Alert rules')}
        rows={rules?.filter(r => !state || stateOf(r) === state)}
        loading={list.loading}
        error={list.error && errorText(list.error)}
        columns={columns}
        rowKey={r => r.id}
        urlState
        defaultSort={{ key: 'state', dir: 'asc' }}
        searchPlaceholder={t('Search rules')}
        onRowClick={r => open(r.id)}
        activeKey={selected}
        empty={<EmptyState icon="bell" title={t('No alert rules')} action={add} />}
      />
      {selected && <RulePage key={selected} id={selected} onEdit={() => toggleForm(selected)} onClose={close} />}
      {list.data && (editing || form === '+') && (
        <RuleForm key={form} rule={editing} version={list.data.version} onClose={closeForm} onSaved={async id => { await refresh('/alert-rules'); closeForm(); if (!editing) open(id) }} />
      )}
      {importing && <ImportDialog version={list.data?.version} onClose={closeImport} />}
      {act.dialog}
    </div>
  )
}

// useRuleActions are what is done to a rule beside changing it: switching it on and off, putting a built-in one back
// as it ships, and removing one that somebody added.
function useRuleActions(version?: number, gone?: () => void) {
  const { t } = useI18n()
  const [confirm, dialog] = useConfirm()
  const turn = async (r: Row) => {
    try {
      await api.patch(rulePath(r.id), { enabled: !isOn(r) })
      toast(isOn(r) ? t('Rule {name} disabled', { name: r.name }) : t('Rule {name} enabled', { name: r.name }))
      await refresh('/alert-rules')
    } catch (err) {
      toast(errorText(err), 'danger')
    }
  }
  const remove = (r: Row) => confirm({
    title: r.builtin ? t('Reset the rule {name}?', { name: r.name }) : t('Remove the rule {name}?', { name: r.name }),
    consequence: r.builtin ? t('It is in force again as it ships.') : t('Its alerts resolve, and the change can be reverted from the history.'),
    confirmLabel: r.builtin ? t('Reset rule') : t('Remove rule'),
    run: async () => {
      await api.del(rulePath(r.id), { query: { if_version: version } })
      toast(r.builtin ? t('Rule {name} reset', { name: r.name }) : t('Rule {name} removed', { name: r.name }))
      if (!r.builtin) gone?.()
      await refresh('/alert-rules')
    },
  })
  const items = (r: Row): MenuItem[] => [
    { label: isOn(r) ? t('Disable') : t('Enable'), icon: isOn(r) ? 'pause' : 'play', onSelect: () => void turn(r) },
    ...(r.builtin && r.changed ? [{ label: t('Reset'), icon: 'corner-down-left', onSelect: () => remove(r) }] : []),
    ...(!r.builtin ? [{ label: t('Remove'), icon: 'trash', danger: true, onSelect: () => remove(r) }] : []),
  ]
  return { items, dialog }
}

// RulePage is a rule's own page: what it says, its alerts now, and its history.
function RulePage({ id, onEdit, onClose }: { id: string; onEdit: () => void; onClose: () => void }) {
  const { t, format } = useI18n()
  const canWrite = useCan('config:write')
  const d = useResource<{ rule: Row; version: number }>(rulePath(id), { interval: 15_000 })
  const groups = useResource<{ groups: MachineGroup[] }>(d.data?.rule.groups?.length ? '/machine-groups' : null)
  const act = useRuleActions(d.data?.version, onClose)
  if (d.error && (!d.data || d.error.status === 404)) {
    return <ObjectPage title={id} onClose={onClose}><EmptyState icon="search" title={d.error.status === 404 ? t('No alert rule {id}', { id }) : errorText(d.error)} /></ObjectPage>
  }
  if (!d.data) return <ObjectPage title={id} onClose={onClose}><SkeletonRows rows={8} /></ObjectPage>
  const r = d.data.rule
  const st = r.status
  const instances = st.instances ?? []
  const own = Object.entries(r.labels ?? {})
  const groupName = (g: string) => groups.data?.groups.find(x => x.id === g || x.name === g)?.path ?? g

  const details = () => (
    <div className="page-stack">
      <Card title={t('Expression')}>
        <pre className="mono-block">{r.expr}</pre>
        <dl className="facts">
          <div><dt>{t('Pending period')}</dt><dd>{r.for ? lasts(format, r.for) : t('At once')}</dd></div>
          <div><dt>{t('Evaluation interval')}</dt><dd>{lasts(format, r.interval || '15s')}</dd></div>
          {r.keep_firing_for && <div><dt>{t('Keeps firing for')}</dt><dd>{lasts(format, r.keep_firing_for)}</dd></div>}
          <div><dt>{t('Effective time')}</dt><dd>{effectiveText(t, r.effective)}</dd></div>
          <div><dt>{t('Machines')}</dt><dd className="mon-names">{r.machines?.length || r.groups?.length ? <>
            {r.machines?.map(m => <Link key={m} href={href('/machines/' + enc(m))}>{m}</Link>)}
            {r.groups?.map(g => <Tag key={g} name={groupName(g)} />)}
          </> : t('All machines')}</dd></div>
          <div><dt>{t('No-data alert')}</dt><dd>{r.no_data ? t('{severity} after {time}', { severity: t(severityWords[r.no_data.severity ?? 'warning']), time: lasts(format, r.no_data.after || '5m') }) : t('Off')}</dd></div>
          <div><dt>{t('Notify at once')}</dt><dd>{r.notify_at_once ? t('Yes') : t('No')}</dd></div>
          {own.length > 0 && <div><dt>{t('Labels')}</dt><dd className="tag-list">{own.map(([k, v]) => <Tag key={k} name={k} value={v} />)}</dd></div>}
          {r.summary && <div className="fact-wide"><dt>{t('Summary')}</dt><dd>{said(t, r, r.summary)}</dd></div>}
          {r.description && <div className="fact-wide"><dt>{t('Description')}</dt><dd className="pre-wrap">{said(t, r, r.description)}</dd></div>}
          {st.last_evaluation && <div><dt>{t('Last evaluation')}</dt><dd><Moment at={st.last_evaluation} /></dd></div>}
        </dl>
      </Card>
    </div>
  )
  const alerts = () => (
    <DataTable label={t('Alerts')} search={false} pageSize={0} rows={instances} rowKey={i => JSON.stringify(i.labels)}
      actions={<Link className="button" href={href('/alerts?name=' + enc(r.name))}>{t('View alerts')}</Link>}
      columns={[
        { key: 'state', header: t('State'), width: '110px', value: i => i.state, render: i => <span className={'pill-status ' + (i.state === 'firing' ? 'danger' : 'warning')}>{i.state === 'firing' ? t('Firing') : t('Pending')}</span> },
        {
          key: 'labels', header: t('Labels'), primary: true, sortable: false, value: i => labelsText(i.labels),
          render: i => <span className="tag-list rule-labels">{i.no_data && <Tag name={t('No data')} />}{Object.entries(i.labels).filter(([k]) => !['alertname', 'severity', 'rule', 'no_data'].includes(k)).map(([k, v]) => <Tag key={k} name={k} value={v} />)}</span>,
        },
        { key: 'value', header: t('Value'), width: '130px', align: 'end', render: i => (i.value ? <code>{i.value}</code> : '–') },
        { key: 'since', header: t('Since'), width: '150px', keep: true, value: i => i.fired_at ?? i.active_at, render: i => ((i.fired_at ?? i.active_at) ? <Moment at={(i.fired_at ?? i.active_at)!} /> : null) },
      ]}
      empty={<EmptyState icon="check-circle" title={t('No alerts')} />} />
  )
  return (
    <ObjectPage title={lineOf(t, r)} onClose={onClose} meta={lineOf(t, r) !== r.name && <code className="rule-ident">{r.name}</code>}
      status={<><StatePill rule={r} /><SeverityPill severity={r.severity ?? 'warning'} />{r.builtin && <Tag name={t('Built-in')} />}</>}
      menu={canWrite ? act.items(r).slice(1) : undefined}
      actions={canWrite && <>
        <button type="button" className="button" onClick={() => void act.items(r)[0].onSelect?.()}><Icon name={isOn(r) ? 'pause' : 'play'} size="xs" /><span>{isOn(r) ? t('Disable') : t('Enable')}</span></button>
        <button type="button" className="button primary" onClick={onEdit}><Icon name="edit" size="xs" /><span>{t('Edit')}</span></button>
      </>}
      tabs={[
        { key: 'details', label: t('Details'), render: details },
        { key: 'alerts', label: t('Alerts'), count: instances.length, render: alerts },
        { key: 'history', label: t('History'), render: () => <RuleHistory id={r.id} onReverted={() => void refresh('/alert-rules')} /> },
      ]}>
      {d.error && <p className="operation-error" role="alert">{errorText(d.error)}</p>}
      {st.health === 'error' && (
        <div className="mon-banner" data-tone="danger" role="status">
          <div>
            <p><strong>{st.failing_since ? t('Evaluation fails since {when}', { when: format.dateTime(st.failing_since) }) : t('Evaluation fails')}</strong></p>
            {st.error && <p>{say(st.error)}</p>}
          </div>
        </div>
      )}
      {act.dialog}
    </ObjectPage>
  )
}

// RuleHistory are the versions that changed the rule, the newest first: each unfolds to its diff, with Revert.
function RuleHistory({ id, onReverted }: { id: string; onReverted: () => void }) {
  const { t } = useI18n()
  const h = useResource<{ changes: Version[] }>(rulePath(id) + '/history')
  const columns: Column<Version>[] = [
    { key: 'version', header: t('Version'), width: '90px', value: v => v.version, render: v => '#' + v.version },
    { key: 'what', header: t('Change'), primary: true, sortable: false, render: v => <span>{t(opWords[v.reverts ? 'revert' : v.action] ?? v.action)}{v.note && <small className="muted-text"> {v.note}</small>}</span> },
    { key: 'actor', header: t('By'), width: '200px', render: v => <Who name={v.actor} /> },
    { key: 'time', header: t('Time'), width: '160px', keep: true, render: v => <Moment at={v.time} /> },
  ]
  return (
    <DataTable label={t('History')} search={false} rows={h.data?.changes} loading={h.loading} error={h.error && errorText(h.error)} columns={columns.map(c => ({ ...c, sortable: false }))}
      rowKey={v => String(v.version)} expand={v => <VersionDetail version={v.version} revertPath={rulePath(id) + '/history/' + v.version + '/revert'} onReverted={() => { void h.reload(); onReverted() }} />}
      empty={<EmptyState icon="history" title={t('No changes')} />} />
  )
}

type Draft = {
  id: string; name: string; severity: string; expr: string; for: string; interval: string; labels: string; summary: string; description: string
  machines: string[]; groups: string[]; timed: boolean; days: number[]; from: string; to: string; timezone: string
  noData: boolean; noDataSeverity: string; noDataAfter: string; notifyAtOnce: boolean; enabled: boolean
}

function draftOf(r?: Rule): Draft {
  const e = r?.effective
  return {
    id: r?.id ?? '', name: r?.name ?? '', severity: r?.severity ?? 'warning', expr: r?.expr ?? '', for: r?.for ?? (r ? '' : '5m'), interval: r?.interval || '15s',
    labels: labelsText(r?.labels), summary: r?.summary ?? '', description: r?.description ?? '', machines: r?.machines ?? [], groups: r?.groups ?? [],
    timed: !!e && !!(e.days?.length || e.from || e.to), days: e?.days ?? [], from: e?.from ?? '', to: e?.to ?? '',
    timezone: e?.timezone || Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC',
    noData: !!r?.no_data, noDataSeverity: r?.no_data?.severity ?? 'warning', noDataAfter: r?.no_data?.after || '5m', notifyAtOnce: r?.notify_at_once ?? false, enabled: r ? isOn(r) : true,
  }
}

// ruleOf is the rule a draft says, as the API takes it; was has what the form does not show.
function ruleOf(f: Draft, was?: Rule): Partial<Rule> {
  return {
    id: was?.id ?? (f.id.trim() || undefined), name: f.name.trim(), enabled: f.enabled, expr: f.expr.trim(), for: f.for || undefined, keep_firing_for: was?.keep_firing_for,
    interval: f.interval, severity: f.severity, labels: f.labels.trim() ? labelsOf(f.labels) : undefined, summary: f.summary.trim() || undefined, description: f.description.trim() || undefined,
    machines: f.machines.length ? f.machines : undefined, groups: f.groups.length ? f.groups : undefined,
    effective: f.timed ? { days: f.days.length ? [...f.days].sort() : undefined, from: f.from || undefined, to: f.to || undefined, timezone: timeZoneNamed(f.timezone) || f.timezone } : undefined,
    no_data: f.noData ? { severity: f.noDataSeverity, after: f.noDataAfter } : undefined, notify_at_once: f.notifyAtOnce || undefined,
  }
}

function RuleForm({ rule, version, onClose, onSaved }: { rule?: Row; version: number; onClose: () => void; onSaved: (id: string) => Promise<void> }) {
  const { t } = useI18n()
  const [first] = useState(() => draftOf(rule))
  const [form, setForm] = useState(first)
  const set = (change: Partial<Draft>) => setForm(f => ({ ...f, ...change }))
  const machines = useResource<MachineList>('/machines')
  const groups = useResource<{ groups: MachineGroup[] }>('/machine-groups')
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState<string[]>([])
  const [refused, setRefused] = useState('') // what VictoriaMetrics says of the expression
  const [test, setTest] = useState<Test | null>(null)
  const changed = !rule || JSON.stringify(form) !== JSON.stringify(first)
  const names = [...new Set([...(machines.data?.machines.map(m => m.name) ?? []), ...form.machines])].sort()

  const failed = (err: unknown) => {
    if (err instanceof ApiError && err.code === 'alert_rule.expression') setRefused(err.message)
    else if (err instanceof ApiError && err.code === 'config.invalid') setProblem(err.message.split('\n').map(l => say(l.trim())).filter(Boolean))
    else setProblem([errorText(err)])
  }

  async function check() {
    setBusy(true)
    setRefused('')
    setProblem([])
    setTest(null)
    try {
      setTest(await api.post<Test>(rule ? rulePath(rule.id) + '/test' : '/alert-rules/test', { ...ruleOf(form, rule), name: form.name.trim() || 'Check' }))
    } catch (err) {
      failed(err)
    } finally {
      setBusy(false)
    }
  }

  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setRefused('')
    setProblem([])
    if (form.timed && !timeZoneNamed(form.timezone)) {
      setProblem([t('No time zone is called {name}.', { name: form.timezone })])
      return setBusy(false)
    }
    try {
      const body = ruleOf(form, rule)
      const out = rule ? await api.put<Saved>(rulePath(rule.id), body, { query: { if_version: version } }) : await api.post<Saved>('/alert-rules', body, { query: { if_version: version } })
      toast(rule ? t('Rule {name} saved', { name: body.name! }) : t('Rule {name} added', { name: body.name! }))
      for (const w of out.warnings ?? []) toast(say(w), 'info')
      await onSaved(out.rule?.id ?? rule?.id ?? '')
    } catch (err) {
      failed(err)
      setBusy(false)
    }
  }

  const found = test && [...test.series, ...(test.no_data ?? [])]
  return (
    <Dialog title={rule ? t('Edit {name}', { name: rule.name }) : t('Add rule')} wide onClose={onClose} footer={(
      <>
        <button type="button" className="button" onClick={() => shut(onClose)} disabled={busy}>{t('Cancel')}</button>
        <button type="submit" form="alert-rule-form" className="button primary" disabled={busy || !changed || !form.name.trim() || !form.expr.trim()}>{t('Save')}</button>
      </>
    )}>
      <form id="alert-rule-form" className="ws-form" onSubmit={e => void save(e)}>
        <div className="form-row">
          <Field label={t('Name')} htmlFor="rule-name" help={rule ? undefined : t('The alert’s name, such as HostOutOfMemory.')}>
            <input id="rule-name" required autoFocus={!rule} maxLength={100} spellCheck={false} autoComplete="off" value={form.name} onChange={e => set({ name: e.target.value })} />
          </Field>
          <Field label={t('Severity')} htmlFor="rule-severity">
            <select id="rule-severity" value={form.severity} onChange={e => set({ severity: e.target.value })}>
              {severities.map(s => <option key={s} value={s}>{t(severityWords[s])}</option>)}
            </select>
          </Field>
        </div>
        <Field label={t('Expression')} htmlFor="rule-expr" error={refused ? errorText(new ApiError(422, 'alert_rule.expression', refused)) : undefined}>
          <textarea id="rule-expr" className="mono-textarea" rows={3} required spellCheck={false} autoComplete="off" placeholder="node_load1 > 4" value={form.expr}
            onChange={e => { set({ expr: e.target.value }); setRefused(''); setTest(null) }} />
        </Field>
        {refused && <pre className="mono-block rule-refused">{refused}</pre>}
        <div className="rule-check">
          <button type="button" className="button btn-sm" disabled={busy || !form.expr.trim()} onClick={() => void check()}><Icon name="play" size="xs" /><span>{t('Evaluate now')}</span></button>
          {found && <span role="status">{found.length === 0 ? t('No series now') : test.more ? t('More than {count} series now', { count: found.length }) : t('{count} series now', { count: found.length })}</span>}
        </div>
        {found && found.length > 0 && (
          <ul className="rule-series">
            {found.slice(0, 5).map((s, i) => <li key={i}><code>{labelsText(s.series) || s.labels.alertname}</code><code>{s.value}</code></li>)}
          </ul>
        )}
        <div className="form-row">
          <Field label={t('Pending period')} htmlFor="rule-for">
            <DurationInput id="rule-for" value={form.for || '0s'} onChange={v => set({ for: v === '0s' ? '' : v })} never={t('At once')} seconds />
          </Field>
          <Field label={t('Evaluation interval')} htmlFor="rule-interval" help={t('5 seconds to 1 hour.')}>
            <DurationInput id="rule-interval" value={form.interval} onChange={v => set({ interval: v })} seconds />
          </Field>
        </div>
        <div className="form-row">
          <Field label={t('Machines')} help={form.machines.length + form.groups.length === 0 ? t('Every machine when none is chosen.') : undefined}>
            {names.length === 0 ? <p className="muted-text">{t('No machines')}</p> : (
              <ul className="group-picks rule-picks">
                {names.map(n => (
                  <li key={n}><label><input type="checkbox" checked={form.machines.includes(n)} onChange={e => set({ machines: e.target.checked ? [...form.machines, n] : form.machines.filter(x => x !== n) })} /><span>{n}</span></label></li>
                ))}
              </ul>
            )}
          </Field>
          <Field label={t('Machine groups')}>
            <div className="rule-picks"><GroupPicker groups={groups.data?.groups ?? []} value={form.groups} onChange={picked => set({ groups: picked })} /></div>
          </Field>
        </div>
        <Field label={t('Effective time')}>
          <div className="segmented-choice" role="radiogroup" aria-label={t('Effective time')}>
            <label><input type="radio" name="rule-timed" checked={!form.timed} onChange={() => set({ timed: false })} />{t('Always')}</label>
            <label><input type="radio" name="rule-timed" checked={form.timed} onChange={() => set({ timed: true })} />{t('Set times')}</label>
          </div>
        </Field>
        {form.timed && <>
          <div className="mon-weekdays">
            {weekOrder.map(d => <Check key={d} label={t(weekdayWords[d])} checked={form.days.includes(d)} onChange={v => set({ days: v ? [...form.days, d] : form.days.filter(x => x !== d) })} />)}
          </div>
          <div className="form-row">
            <Field label={t('From')} htmlFor="rule-from"><input id="rule-from" type="time" value={form.from} onChange={e => set({ from: e.target.value })} /></Field>
            <Field label={t('Until')} htmlFor="rule-to"><input id="rule-to" type="time" value={form.to} onChange={e => set({ to: e.target.value })} /></Field>
            <Field label={t('Time zone')} htmlFor="rule-tz"><input id="rule-tz" spellCheck={false} value={form.timezone} onChange={e => set({ timezone: e.target.value })} /></Field>
          </div>
        </>}
        <Check label={t('No-data alert')} checked={form.noData} onChange={v => set({ noData: v })} />
        {form.noData && (
          <div className="form-row">
            <Field label={t('Its severity')} htmlFor="rule-nodata-severity">
              <select id="rule-nodata-severity" value={form.noDataSeverity} onChange={e => set({ noDataSeverity: e.target.value })}>
                {severities.map(s => <option key={s} value={s}>{t(severityWords[s])}</option>)}
              </select>
            </Field>
            <Field label={t('Without data for')} htmlFor="rule-nodata-after">
              <DurationInput id="rule-nodata-after" value={form.noDataAfter} onChange={v => set({ noDataAfter: v })} seconds />
            </Field>
          </div>
        )}
        <Check label={t('Notify at once')} hint={t('Without waiting for other alerts of its group')} checked={form.notifyAtOnce} onChange={v => set({ notifyAtOnce: v })} />
        <Field label={t('Labels')} htmlFor="rule-labels" help={t('Comma-separated, such as team=storage, env=prod.')}>
          <input id="rule-labels" className="mono-input" spellCheck={false} autoComplete="off" value={form.labels} onChange={e => set({ labels: e.target.value })} />
        </Field>
        <Field label={t('Summary')} htmlFor="rule-summary" help={<code>{'{{ $labels.host }} {{ $value }}'}</code>}>
          <input id="rule-summary" maxLength={300} value={form.summary} onChange={e => set({ summary: e.target.value })} />
        </Field>
        <Field label={t('Description')} htmlFor="rule-description">
          <textarea id="rule-description" rows={2} value={form.description} onChange={e => set({ description: e.target.value })} />
        </Field>
        <Check label={t('Enabled')} checked={form.enabled} onChange={v => set({ enabled: v })} />
        {problem.map((p, i) => <p key={i} className="operation-error" role="alert">{p}</p>)}
      </form>
    </Dialog>
  )
}

// ImportDialog reads a Prometheus rule file: first what it would make and what it leaves out, then the import.
function ImportDialog({ version, onClose }: { version?: number; onClose: () => void }) {
  const { t } = useI18n()
  const [file, setFile] = useState('')
  const [seen, setSeen] = useState<{ file: string; rules: Rule[]; warnings: string[] } | null>(null)
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState('')
  const checked = seen?.file === file ? seen : null

  async function send(dry: boolean) {
    setBusy(true)
    setProblem('')
    try {
      const out = await api.post<{ rules: Rule[]; warnings?: string[] }>('/alert-rules/import', { file, dry_run: dry }, { query: dry ? undefined : { if_version: version } })
      if (dry) return setSeen({ file, rules: out.rules ?? [], warnings: out.warnings ?? [] })
      toast(t('{count} rules imported', { count: out.rules?.length ?? 0 }))
      await refresh('/alert-rules')
      onClose()
    } catch (err) {
      setProblem(err instanceof ApiError && err.code === 'alert_rule.file' ? errorText(err) + '\n' + err.message : errorText(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog title={t('Import rules')} wide onClose={onClose} footer={(
      <>
        <button type="button" className="button" onClick={() => shut(onClose)} disabled={busy}>{t('Cancel')}</button>
        {checked
          ? <button type="button" className="button primary" disabled={busy || checked.rules.length === 0} onClick={() => void send(false)}>{t('Import {count} rules', { count: checked.rules.length })}</button>
          : <button type="submit" form="rule-import" className="button primary" disabled={busy || !file.trim()}>{t('Check file')}</button>}
      </>
    )}>
      <form id="rule-import" className="ws-form" onSubmit={e => { e.preventDefault(); void send(true) }}>
        <Field label={t('Rule file')} htmlFor="rule-file" help={t('A Prometheus or vmalert rule file, in YAML.')}>
          <textarea id="rule-file" className="mono-textarea" rows={checked ? 5 : 12} spellCheck={false} placeholder={'groups:\n  - name: host\n    rules:\n      - alert: HostHighLoad\n        expr: node_load1 > 4\n        for: 5m'} value={file} onChange={e => setFile(e.target.value)} />
        </Field>
        <div>
          <label className="button btn-sm">
            <Icon name="upload" size="xs" /><span>{t('Choose file')}</span>
            <input type="file" accept=".yml,.yaml,.rules,text/yaml,text/plain" hidden onChange={e => { const f = e.target.files?.[0]; if (f) void f.text().then(setFile); e.target.value = '' }} />
          </label>
        </div>
        {problem && problem.split('\n').map((p, i) => <p key={i} className="operation-error" role="alert">{p}</p>)}
        {checked && <>
          {checked.warnings.length > 0 && (
            <div className="callout callout-warning" role="status">
              {checked.warnings.map((w, i) => <p key={i}>{w}</p>)}
            </div>
          )}
          <DataTable label={t('Rules')} search={false} pageSize={0} rows={checked.rules} rowKey={r => r.id}
            columns={([
              { key: 'name', header: t('Name'), primary: true, width: '30%', render: r => <strong>{r.name}</strong> },
              { key: 'severity', header: t('Severity'), width: '90px', render: r => <SeverityPill severity={r.severity ?? 'warning'} /> },
              { key: 'expr', header: t('Expression'), render: r => <span className="record-text"><code className="cell-clip" title={r.expr}>{r.expr}</code></span> },
              { key: 'for', header: t('Pending period'), width: '80px', render: r => r.for || '–' },
            ] as Column<Rule>[]).map(c => ({ ...c, sortable: false }))}
            empty={<p className="data-none">{t('No alerting rules in the file')}</p>} />
        </>}
      </form>
    </Dialog>
  )
}
