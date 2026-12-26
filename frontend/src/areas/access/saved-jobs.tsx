// Saved jobs, as JumpServer's job list: a command with its machines, account and, when it has one, its
// schedule (every so many minutes, or cron in a time zone). A job runs as whoever saved it, by hand or on its
// schedule, and each run goes into the execution history. A row opens the job's page (/job-schedules/:id):
// what it runs, and its executions, each of which unfolds to what every machine answered.
import { useEffect, useMemo, useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { api, errorText, refresh, say, useResource } from '../../lib/api'
import { cronWords } from '../../lib/cron'
import { useI18n } from '../../lib/i18n'
import { href, Link, navigate, setQuery, useQueryParam } from '../../lib/router'
import { useCan, useMe } from '../../lib/session'
import { Card, DataTable, Dialog, EmptyState, Field, FormProblem, Mark, Menu, Moment, ObjectPage, openRow, PageHeader, shut, SkeletonRows, Tag, toast, useConfirm, useDraft, useOpen, Who } from '../../ui'
import type { Column, Labels, MenuItem } from '../../ui'
import { MachinePicker, useJobMachines } from './job-machines'
import type { Picked } from './job-machines'
import { Outcome, outcomeOf, RunResults, runTook, useRun, useTime } from './job-runs'
import { enc } from './types'
import type { Job, JobOutcome, JobSchedule, MachineGroup, ScheduleRun } from './types'

type Translate = (key: string, vars?: Record<string, string | number>) => string

const scheduled = (s: Pick<JobSchedule, 'cron' | 'every'>) => !!s.cron || !!s.every

// whenText says when a job runs.
function whenText(t: Translate, s: Pick<JobSchedule, 'cron' | 'every' | 'time_zone'>): string {
  if (s.every) return t('Every {count} minutes', { count: s.every })
  const words = s.cron && cronWords(t, s.cron)
  if (words) return words + ' (' + (s.time_zone || 'UTC') + ')'
  if (s.cron) return t('Cron {expression} ({zone})', { expression: s.cron, zone: s.time_zone || 'UTC' })
  return t('By hand')
}

// useMine is whether a job is the reader's own: only its maker changes or runs it.
function useMine() {
  const me = useMe()
  return (s: JobSchedule) => s.creator === 'user:' + (me.username ?? me.name)
}

// useJobActions runs, switches and removes saved jobs, for the list and a job's page.
function useJobActions() {
  const { t } = useI18n()
  const [confirm, dialog] = useConfirm()
  const [starting, setStarting] = useState(false)
  const run = async (s: JobSchedule) => {
    setStarting(true)
    try {
      const j = await api.post<Job>('/job-schedules/' + enc(s.id) + '/run')
      toast(t('{name} is running', { name: s.name }))
      await refresh('/job-schedules')
      return j
    } catch (err) {
      toast(errorText(err), 'danger')
    } finally {
      setStarting(false)
    }
  }
  const turn = async (s: JobSchedule) => {
    try {
      await api.patch('/job-schedules/' + enc(s.id), { enabled: !s.enabled, if_version: s.version })
      toast(t('{name} saved', { name: s.name }))
    } catch (err) {
      toast(errorText(err), 'danger')
    }
    await refresh('/job-schedules')
  }
  const remove = (s: JobSchedule, removed?: () => void) => confirm({
    title: t('Remove the job {name}?', { name: s.name }),
    consequence: t('Its runs stay in the execution history.'),
    confirmLabel: t('Remove job'),
    run: async () => {
      await api.del('/job-schedules/' + enc(s.id))
      toast(t('{name} removed', { name: s.name }))
      removed?.()
      await refresh('/job-schedules')
    },
  })
  return { run, starting, turn, remove, dialog }
}

// useMay is what the reader may do with a job: its maker runs and changes it, whoever manages machines
// switches its schedule off and removes it, and so does a person with the jobs of their agents. On, it runs with its
// maker's rights: only the maker, the person of the agent that made it, or an owner switches it on.
function useMay() {
  const me = useMe()
  const ssh = useCan('machines:ssh') && me.kind === 'person'
  const overseer = useCan('machines:write') && me.kind === 'person'
  const mine = useMine()
  const agents = (s: JobSchedule) => me.kind === 'person' && s.creator.startsWith('agent:') && s.creator_name.startsWith((me.username ?? me.name) + ' / ')
  return (s: JobSchedule) => ({
    change: mine(s) && ssh,
    turn: scheduled(s) && ((mine(s) || agents(s)) && ssh || overseer && (s.enabled || me.role === 'owner')),
    remove: mine(s) || agents(s) && ssh || overseer,
  })
}

// RunState is how a run of a saved job went: result is its outcome, once known.
function RunState({ run, result }: { run: ScheduleRun; result?: JobOutcome }) {
  const { t } = useI18n()
  if (run.state === 'refused') return <span className="pill-status danger" title={run.error && say(run.error)}>{t('Refused')}</span>
  if (run.state === 'skipped') return <span className="pill-status warning" title={t('The last run was still going')}>{t('Skipped')}</span>
  return result ? <Outcome of={result} /> : null
}

export function SavedJobsPage({ selected }: { selected?: string }) {
  const { t, format } = useI18n()
  const me = useMe()
  const ssh = useCan('machines:ssh') && me.kind === 'person'
  const may = useMay()
  const [going, setGoing] = useState(false) // a job is running: its end is soon to be seen
  const list = useResource<{ schedules: JobSchedule[] }>('/job-schedules', { interval: going ? 1_500 : 15_000 })
  const running = !!list.data?.schedules.some(s => s.running)
  useEffect(() => setGoing(running), [running])
  const groups = useResource<{ groups: MachineGroup[] }>('/machine-groups')
  const paths = useMemo(() => new Map((groups.data?.groups ?? []).map(g => [g.id, g.path])), [groups.data])
  const [form, toggleForm, closeForm] = useOpen<string>() // the job being edited, by its ID, or a new one ('+')
  const { run, turn, remove, dialog } = useJobActions()
  const where = (s: JobSchedule) => [...(s.groups ?? []).map(g => paths.get(g) ?? g), ...(s.machines ?? [])].join(', ')
  const asked = useQueryParam('schedule') // where a link had a job before it had a page
  useEffect(() => { if (asked && !selected) navigate(href('/job-schedules/' + enc(asked)), true) }, [asked, selected])
  const editing = list.data?.schedules.find(s => s.id === form)

  const columns: Column<JobSchedule>[] = [
    {
      key: 'name', header: t('Name'), primary: true, width: '30%', value: s => s.name + ' ' + s.command,
      render: s => (
        <span className="marked-name">
          <Mark icon="calendar-clock" size="sm" quiet />
          <span className="machine-name">
            <span className="machine-title"><strong title={s.name}>{s.name}</strong></span>
            <small title={s.command}><code className="mono-text">{s.command}</code></small>
          </span>
        </span>
      ),
    },
    { key: 'where', header: t('Machines'), value: where, render: s => <span className="cell-clip" title={where(s)}>{where(s)}</span> },
    { key: 'when', header: t('Schedule'), value: s => whenText(t, s), render: s => <When job={s} /> },
    {
      key: 'last', header: t('Last run'), width: '190px', keep: true, value: s => s.runs?.[0]?.at ?? '',
      render: s => s.runs?.[0]
        ? <span className="job-last"><RunState run={s.runs[0]} result={s.last_result} /><small title={format.dateTime(s.runs[0].at)}>{format.relative(s.runs[0].at)}</small></span>
        : <span className="muted-text">{t('Never')}</span>,
    },
    { key: 'maker', header: t('Creator'), width: '150px', phone: false, value: s => s.creator_name, render: s => <Who name={s.creator_name} /> },
    {
      key: 'actions', header: '', sortable: false, searchable: false, align: 'end', width: '56px',
      render: s => {
        const can = may(s)
        const items: MenuItem[] = []
        if (can.change) items.push({ label: t('Run now'), icon: 'play', disabled: s.running, onSelect: () => void run(s) }, { label: t('Edit'), icon: 'edit', onSelect: () => toggleForm(s.id) })
        if (can.turn) items.push({ label: s.enabled ? t('Disable') : t('Enable'), icon: s.enabled ? 'pause' : 'play', onSelect: () => void turn(s) })
        if (can.remove) items.push({ label: t('Remove'), icon: 'trash', danger: true, onSelect: () => remove(s) })
        return items.length ? <Menu label={t('Actions for {name}', { name: s.name })} items={items} /> : null
      },
    },
  ]
  const add = ssh && <button type="button" className="button primary" aria-expanded={form === '+'} onClick={() => toggleForm('+')}><Icon name="plus" size="xs" /><span>{t('Add job')}</span></button>
  return (
    <div className="page-stack">
      <PageHeader title={t('Saved jobs')} actions={add} />
      <DataTable label={t('Saved jobs')} rows={list.data?.schedules} loading={list.loading} error={list.error && errorText(list.error)} columns={columns}
        rowKey={s => s.id} urlState searchPlaceholder={t('Search saved jobs')} defaultSort={{ key: 'name', dir: 'asc' }}
        onRowClick={s => navigate(href('/job-schedules/' + enc(s.id)))} activeKey={selected}
        empty={<EmptyState icon="calendar-clock" title={t('No saved jobs')} action={add} />} />
      {selected && list.data && (
        <JobPage key={selected} id={selected} job={list.data.schedules.find(s => s.id === selected)} paths={paths} onEdit={() => toggleForm(selected)}
          onClose={() => navigate(href('/job-schedules'))} />
      )}
      {editing && <JobForm key={'edit:' + editing.id} job={editing} onClose={closeForm} onSaved={closeForm} />}
      {form === '+' && <JobForm onClose={closeForm} onSaved={s => { closeForm(); openRow('open', () => navigate(href('/job-schedules/' + enc(s.id)))) }} />}
      {dialog}
    </div>
  )
}

// When says when a job runs, and that its schedule is off.
function When({ job }: { job: JobSchedule }) {
  const { t } = useI18n()
  const text = whenText(t, job)
  return (
    <span className="machine-title">
      <span className={'cell-clip' + (scheduled(job) ? '' : ' muted-text')} title={text}>{text}</span>
      {scheduled(job) && !job.enabled && <span className="pill-status neutral">{t('Off')}</span>}
    </span>
  )
}

// JobPage is one saved job: what it runs, where and when, and its executions.
function JobPage({ id, job, paths, onClose, onEdit }: { id: string; job?: JobSchedule; paths: Map<string, string>; onClose: () => void; onEdit: () => void }) {
  const { t, format } = useI18n()
  const may = useMay()
  const { run, starting, turn, remove, dialog } = useJobActions()
  const [begun, setBegun] = useState<string>() // the run started here, shown as it goes
  if (!job) {
    return <ObjectPage title={id} onClose={onClose}><EmptyState icon="search" title={t('No saved job called {name}', { name: id })} /></ObjectPage>
  }
  const can = may(job)
  const start = async () => {
    const j = await run(job)
    if (!j) return
    setBegun(j.id)
    setQuery({ tab: 'runs' })
  }
  const menu: MenuItem[] = []
  if (can.turn) menu.push({ label: job.enabled ? t('Disable') : t('Enable'), icon: job.enabled ? 'pause' : 'play', onSelect: () => void turn(job) })
  if (can.remove) menu.push({ label: t('Remove'), icon: 'trash', danger: true, onSelect: () => remove(job, onClose) })
  const last = job.runs?.[0]
  return (
    <ObjectPage title={job.name} onClose={onClose} menu={menu}
      status={scheduled(job) && !job.enabled && <span className="pill-status neutral">{t('Off')}</span>}
      meta={t('Runs as {person}', { person: job.creator_name })}
      actions={can.change && <>
        <button type="button" className="button" onClick={onEdit}><Icon name="edit" size="xs" /><span>{t('Edit')}</span></button>
        <button type="button" className="button primary" disabled={job.running || starting} onClick={() => void start()}><Icon name="play" size="xs" /><span>{t('Run now')}</span></button>
      </>}
      tabs={[
        { key: 'basic', label: t('Basic'), render: () => (
          <Card>
            <pre className="mono-block">{job.command}</pre>
            <dl className="facts">
              <div><dt>{t('Machines')}</dt><dd className="links-line">
                {(job.groups ?? []).map(g => <Tag key={g} name={paths.get(g) ?? g} />)}
                {(job.machines ?? []).map(m => <Link key={m} href={href('/machines/' + enc(m))}>{m}</Link>)}
              </dd></div>
              <div><dt>{t('Account')}</dt><dd>{job.account || t('Default')}</dd></div>
              {job.cwd && <div><dt>{t('Working directory')}</dt><dd className="fact-mono">{job.cwd}</dd></div>}
              <div><dt>{t('Timeout')}</dt><dd>{t('{count} seconds', { count: job.timeout || 120 })}</dd></div>
              <div><dt>{t('Schedule')}</dt><dd>{whenText(t, job)}</dd></div>
              {job.enabled && job.next_run && <div><dt>{t('Next run')}</dt><dd><time dateTime={job.next_run} title={format.relative(job.next_run)}>{format.dateTime(job.next_run)}</time></dd></div>}
              <div><dt>{t('Last run')}</dt><dd>{last ? <span className="job-last"><RunState run={last} result={job.last_result} /><small title={format.dateTime(last.at)}>{format.relative(last.at)}</small></span> : <span className="muted-text">{t('Never')}</span>}</dd></div>
            </dl>
          </Card>
        ) },
        { key: 'runs', label: t('Execution history'), count: job.runs?.length || undefined, render: () => <JobRuns job={job} begun={begun} /> },
      ]}>
      {dialog}
    </ObjectPage>
  )
}

// JobRuns lists a job's executions, those that never began among them. One that did unfolds to what each
// machine answered.
function JobRuns({ job, begun }: { job: JobSchedule; begun?: string }) {
  const { t } = useI18n()
  const time = useTime()
  const jobs = useResource<{ jobs: Job[] | null }>('/jobs', { interval: job.running ? 1_000 : 30_000, query: { schedule: job.id, limit: 50 } })
  useEffect(() => { void jobs.reload() }, [job.runs?.[0]?.at, job.running])
  const byID = new Map((jobs.data?.jobs ?? []).map(j => [j.id, j]))
  const of = (r: ScheduleRun) => byID.get(r.job ?? '')
  const machines = (r: ScheduleRun) => (of(r)?.results ?? []).map(x => x.machine).join(', ')
  const columns: Column<ScheduleRun>[] = [
    { key: 'state', header: t('Result'), primary: true, value: r => r.state, render: r => { const j = of(r); return <RunState run={r} result={j && outcomeOf(j)} /> } },
    { key: 'machines', header: t('Machines'), value: machines, render: r => <span className="cell-clip" title={machines(r)}>{machines(r)}</span> },
    { key: 'at', header: t('Started'), value: r => r.at, render: r => <Moment at={r.at} /> },
    { key: 'took', header: t('Duration'), width: '120px', align: 'end', value: r => { const j = of(r); return j && runTook(j) }, render: r => { const j = of(r); const took = j && runTook(j); return took === undefined ? null : time(took) } },
  ]
  return (
    <DataTable label={t('Execution history')} rows={job.runs ?? []} columns={columns} rowKey={r => r.job ?? r.at} search={false} pageSize={0}
      expand={r => r.job
        ? of(r) || r.job === begun || !jobs.data ? <RunDetail id={r.job} given={of(r)} /> : <p className="muted-text">{t('Its output is no longer kept')}</p>
        : <p className={r.error ? 'operation-error' : 'muted-text'}>{r.error ? say(r.error) : t('The last run was still going')}</p>}
      unfolded={begun}
      empty={<EmptyState icon="history" title={t('Not run yet')} />} />
  )
}

// RunDetail is one execution: what each machine answered, as it comes.
function RunDetail({ id, given }: { id: string; given?: Job }) {
  const { t } = useI18n()
  const run = useRun(id, given)
  if (!run.data) return run.error ? <p className="operation-error">{errorText(run.error)}</p> : <SkeletonRows rows={2} />
  return <><RunResults run={run.data} /><Link className="button btn-sm detail-link" href={href('/jobs/' + enc(id))}>{t('Details')}</Link></>
}

type Kind = 'hand' | 'every' | 'cron'

// JobForm adds a saved job, from what the quick command page has when given, or changes one of the reader's.
export function JobForm({ job, from, onClose, onSaved }: {
  job?: JobSchedule
  from?: Picked & { command: string; cwd: string; timeout: number; account: string }
  onClose: () => void
  onSaved: (s: JobSchedule) => void
}) {
  const { t } = useI18n()
  const all = useJobMachines()
  const draft = useDraft({
    name: job?.name ?? '', command: job?.command ?? from?.command ?? '', machines: job?.machines ?? from?.machines ?? [], groups: job?.groups ?? from?.groups ?? [],
    account: job?.account ?? from?.account ?? '', cwd: job?.cwd ?? from?.cwd ?? '', timeout: job?.timeout || from?.timeout || 120, enabled: job?.enabled ?? true,
    when: {
      kind: (job?.cron ? 'cron' : job?.every ? 'every' : 'hand') as Kind, every: job?.every || 60, cron: job?.cron || '0 3 * * *',
      zone: job?.time_zone || Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC',
    },
  }, job?.version)
  const { value: v, set } = draft
  const { kind, every, cron, zone } = v.when
  const setWhen = (w: Partial<typeof v.when>) => set({ when: { ...v.when, ...w } })
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const ready = v.name.trim() !== '' && v.command.trim() !== '' && v.machines.length + v.groups.length > 0

  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    const body = ({ when, enabled, ...f }: Partial<typeof v>) => ({
      ...f, name: f.name?.trim(), ...(when && { cron: kind === 'cron' ? cron.trim() : '', every: kind === 'every' ? every : 0, time_zone: kind === 'cron' ? zone.trim() : '' }),
      ...((when || enabled !== undefined) && { enabled: kind === 'hand' || v.enabled }),
    })
    try {
      const saved = await draft.save((own, version) => job
        ? api.patch<JobSchedule>('/job-schedules/' + enc(job.id), { ...body(own), if_version: version })
        : api.post<JobSchedule>('/job-schedules', body(v)))
      toast(t('{name} saved', { name: saved.name }))
      await refresh('/job-schedules')
      onSaved(saved)
    } catch (err) {
      setError(errorText(err))
    } finally {
      setBusy(false)
    }
  }
  const choice = (k: Kind, text: string) => <label><input type="radio" name="job-kind" checked={kind === k} onChange={() => setWhen({ kind: k })} />{text}</label>
  const labels: Labels<typeof v> = {
    name: t('Name'), command: t('Command'), machines: t('Machines'), account: t('Account'), cwd: t('Working directory'), timeout: t('Timeout (seconds)'), enabled: t('Enabled'),
    groups: [t('Machine groups'), ids => ids.map(id => all.groups.find(g => g.id === id)?.path ?? id).join(t(', '))],
    when: [t('Schedule'), w => whenText(t, { cron: w.kind === 'cron' ? w.cron : undefined, every: w.kind === 'every' ? w.every : undefined, time_zone: w.zone })],
  }
  return (
    <Dialog wide title={job ? t('Edit {name}', { name: job.name }) : t('Add job')} onClose={onClose}
      footer={<>
        <button type="button" className="button" onClick={() => shut(onClose)} disabled={busy}>{t('Cancel')}</button>
        <button type="submit" form="job-form" className="button primary" disabled={busy || !ready}>{t('Save')}</button>
      </>}>
      <form id="job-form" className="job-form" onSubmit={e => void save(e)}>
        <div className="ws-form">
          <Field label={t('Name')} htmlFor="sj-name"><input id="sj-name" value={v.name} maxLength={100} required autoFocus onChange={e => set({ name: e.target.value })} /></Field>
          <Field label={t('Command')} htmlFor="sj-command"><textarea id="sj-command" className="mono-textarea" rows={5} required spellCheck={false} value={v.command} onChange={e => set({ command: e.target.value })} /></Field>
          <div className="field-pair">
            <Field label={t('Account')} htmlFor="sj-account"><input id="sj-account" value={v.account} spellCheck={false} placeholder={t('Default')} onChange={e => set({ account: e.target.value.trim() })} /></Field>
            <Field label={t('Timeout (seconds)')} htmlFor="sj-timeout"><input id="sj-timeout" type="number" min={1} max={600} required value={v.timeout || ''} onChange={e => set({ timeout: Number(e.target.value) })} /></Field>
          </div>
          <Field label={t('Working directory')} htmlFor="sj-cwd"><input id="sj-cwd" className="mono-input" value={v.cwd} spellCheck={false} placeholder="~" onChange={e => set({ cwd: e.target.value.trim() })} /></Field>
          <Field label={t('Schedule')}>
            <div className="segmented-choice" role="radiogroup" aria-label={t('Schedule')}>
              {choice('hand', t('By hand'))}{choice('every', t('Interval'))}{choice('cron', 'Cron')}
            </div>
          </Field>
          {kind === 'every' && <Field label={t('Minutes between runs')} htmlFor="sj-every"><input id="sj-every" type="number" min={1} max={10080} required value={every || ''} onChange={e => setWhen({ every: Number(e.target.value) })} /></Field>}
          {kind === 'cron' && (
            <div className="field-pair">
              <Field label={t('Cron expression')} htmlFor="sj-cron" help={t('Such as 0 3 * * *, every day at 03:00')}><input id="sj-cron" className="mono-input" value={cron} required spellCheck={false} onChange={e => setWhen({ cron: e.target.value })} /></Field>
              <Field label={t('Time zone')} htmlFor="sj-zone"><input id="sj-zone" value={zone} required spellCheck={false} placeholder="Asia/Shanghai" onChange={e => setWhen({ zone: e.target.value })} /></Field>
            </div>
          )}
          {kind !== 'hand' && <label className="check-line"><input type="checkbox" checked={v.enabled} onChange={e => set({ enabled: e.target.checked })} /> {t('Enabled')}</label>}
          <FormProblem draft={draft} labels={labels} error={error} />
        </div>
        <Field label={t('Machines')}>
          {all.machines?.length === 0 && v.machines.length + v.groups.length === 0
            ? <p className="muted-text">{t('No usable machine')}</p>
            : all.machines && <div className="job-picker-box"><MachinePicker machines={all.machines} groups={all.groups} value={{ machines: v.machines, groups: v.groups }} onChange={set} /></div>}
        </Field>
      </form>
    </Dialog>
  )
}
