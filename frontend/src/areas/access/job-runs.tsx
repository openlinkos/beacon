// Execution history, as JumpServer's: every run of a command or a file sent to machines, from the quick
// command page, a saved job or an agent, narrowed as every list of records is. A row opens the run's page
// (/jobs/:id): what ran where, and each machine's output as it comes. How a run is shown is here too, for the pages
// that start one.
import { useEffect, useRef, useState } from 'react'
import { Icon } from '../../icons'
import { api, errorText, refresh, say, useResource } from '../../lib/api'
import { bytesText } from '../../lib/bytes'
import { useI18n } from '../../lib/i18n'
import { href, Link, navigate } from '../../lib/router'
import { useCan, useMe } from '../../lib/session'
import { viaText } from '../../lib/words'
import {
  Card, Choose, ClearFilters, DataTable, Mark, Moment, NoRecords, ObjectPage, PAGE, PageHeader, Pager, SearchRecords, setFilter, SkeletonRows, TimeRange, toast, useAsked, useFilters, usePaged,
  useTimeRange, Who,
} from '../../ui'
import type { Column } from '../../ui'
import { TargetFilter, useTargets, WhoFilter } from './filters'
import { Opens, sessionAt } from './records'
import { SessionPage } from './sessions'
import { enc } from './types'
import type { Job, JobOutcome, JobResult, JobSchedule } from './types'

type Translate = (key: string, vars?: Record<string, string | number>) => string

const tones: Record<string, string> = { running: 'info', ok: 'success', done: 'success', failed: 'danger', refused: 'danger', timed_out: 'warning', interrupted: 'warning' }

// machineState names how one machine's part in a run stands.
function machineState(t: Translate, state: string): string {
  return ({
    running: t('Running'), done: t('Done'), stopped: t('Stopped'), interrupted: t('Interrupted'), ok: t('Succeeded'), failed: t('Failed'),
    refused: t('Refused'), timed_out: t('Timed out'), pending: t('Waiting'),
  } as Record<string, string>)[state] ?? state
}

const ended = (state: string) => state !== 'running' && state !== 'pending'
const well = (state: string) => state === 'ok' || state === 'done'

// outcomeOf counts how a run went, as the API does for a saved job's last (last_result).
export function outcomeOf(j: Job): JobOutcome {
  return { state: j.state, machines: j.results.length, failed: j.results.filter(r => ended(r.state) && !well(r.state)).length }
}

// Outcome says how a run went, or goes.
export function Outcome({ of }: { of: JobOutcome }) {
  const { t } = useI18n()
  if (of.state !== 'done') return <span className={'pill-status ' + (tones[of.state] ?? 'neutral')}>{machineState(t, of.state)}</span>
  if (of.failed === 0) return <span className="pill-status success">{t('Succeeded')}</span>
  return <span className="pill-status danger">{of.failed === of.machines ? t('Failed') : t('{failed} of {count} failed', { failed: of.failed, count: of.machines })}</span>
}

// useTime says how long something took, in milliseconds under a second.
export function useTime() {
  const { format } = useI18n()
  return (ms: number) => (ms < 1000 ? Math.max(0, Math.round(ms)) + ' ms' : format.duration(ms))
}

const span = (from?: string, to?: string) => (from ? (to ? Date.parse(to) : Date.now()) - Date.parse(from) : undefined)

// runTook is how long a run took, or has taken so far.
export const runTook = (j: Job) => (j.state === 'running' ? span(j.created) : j.ended && span(j.created, j.ended)) || undefined

// useMayStop is whether the reader may stop a run: whoever started it, or a person who manages machines.
export function useMayStop() {
  const me = useMe()
  return (j: Job) => j.state === 'running' && (me.scopes.includes('machines:write') || j.actor === me.name)
}

export async function stopRun(t: Translate, id: string) {
  try {
    await api.post('/jobs/' + enc(id) + '/stop')
    toast(t('Run stopped'))
  } catch (err) {
    toast(errorText(err), 'danger')
  }
  await refresh('/jobs')
}

// useRun reads a run, every second while it goes. given is the run as it started, until the first answer.
export function useRun(id: string, given?: Job) {
  const [going, setGoing] = useState(true)
  const run = useResource<Job>(id ? '/jobs/' + enc(id) : null, { interval: going ? 1000 : undefined })
  const state = run.data?.state
  useEffect(() => setGoing(state === undefined || state === 'running'), [state])
  return { ...run, data: run.data ?? (given?.id === id ? given : undefined) }
}

// Output is what a machine printed, kept at its end while more comes, unless it was scrolled up.
function Output({ text }: { text: string }) {
  const pre = useRef<HTMLPreElement>(null)
  const end = useRef(true)
  useEffect(() => { if (end.current && pre.current) pre.current.scrollTop = pre.current.scrollHeight }, [text])
  return <pre className="mono-block" ref={pre} onScroll={e => { const el = e.currentTarget; end.current = el.scrollHeight - el.scrollTop - el.clientHeight < 24 }}>{text}</pre>
}

// RunResults lists a run's machines: each one's state, exit code and time, and what it printed under its
// name. All are open for a few machines; for more, those that went wrong.
export function RunResults({ run }: { run: Job }) {
  const { t } = useI18n()
  const time = useTime()
  const [turned, setTurned] = useState<Record<string, boolean>>({})
  const facts = (r: JobResult) => {
    const took = r.duration_ms ?? span(r.started, r.ended)
    return <>
      <Mark icon="server" size="sm" quiet />
      <strong>{r.machine}</strong>
      <small>{r.account}</small>
      <span className={'pill-status ' + (tones[r.state] ?? 'neutral')}>{machineState(t, r.state)}</span>
      {r.exit_code !== undefined && r.exit_code > 0 && <small>{t('Exit {code}', { code: r.exit_code })}</small>}
      {took !== undefined && <time>{time(took)}</time>}
    </>
  }
  return (
    <ul className="job-results">
      {run.results.map(r => {
        const over = r.session && sessionAt('/jobs/' + enc(run.id), r.session)
        // what a command printed is here already: its session is for the replay
        const session = over && (run.file || !ended(r.state) ? <Opens to={over}>{t('Session')}</Opens>
          : <Opens to={over + '?tab=replay#t=0'} className="button btn-sm" label={t('Replay of {command}', { command: r.machine })}><Icon name="play" size="xs" /><span>{t('Replay')}</span></Opens>)
        if (run.file) return <li key={r.machine}><div className="job-result">{facts(r)}{session}</div>{r.error && <p className="operation-error">{say(r.error)}</p>}</li>
        const open = turned[r.machine] ?? (run.results.length <= 5 || (ended(r.state) && !well(r.state)))
        return (
          <li key={r.machine}>
            <div className="job-head">
              <button type="button" className="job-result" aria-expanded={open} onClick={() => setTurned({ ...turned, [r.machine]: !open })}>
                <Icon name="chevron-right" size="xs" />{facts(r)}
              </button>
              {session}
            </div>
            {open && (
              <div className="job-output">
                {r.error && <p className="operation-error">{say(r.error)}</p>}
                {r.output ? <Output text={r.output} /> : !r.error && <p className="muted-text">{ended(r.state) ? t('No output') : t('No output yet')}</p>}
              </div>
            )}
          </li>
        )
      })}
    </ul>
  )
}

const firstLine = (s: string) => { const l = s.trim().split('\n')[0]; return l.length > 90 ? l.slice(0, 90) + '…' : l }

// runIcon is the icon of what a run did: a command, or a file sent.
const runIcon = (j: Job) => (j.file ? 'upload' : 'zap')

// RunPage is one run: what ran, for whom and from which saved job, and each machine's result; the session it was on one
// of them lies over it.
function RunPage({ id, session, saved, onClose }: { id: string; session?: string; saved?: JobSchedule[]; onClose: () => void }) {
  const { t, format } = useI18n()
  const time = useTime()
  const ssh = useCan('machines:ssh')
  const mayStop = useMayStop()
  const run = useRun(id)
  const j = run.data
  const job = j?.schedule ? saved?.find(s => s.id === j.schedule) : undefined
  const took = j && runTook(j)
  const name = !j ? id : job?.name ?? (j.file ? j.file.name : firstLine(j.command))
  return (<>
    <ObjectPage title={name} at={'/jobs/' + enc(id)} onClose={onClose} mark={j && <Mark icon={runIcon(j)} size="lg" />}
      status={j && <Outcome of={outcomeOf(j)} />}
      meta={j && <><Who name={j.actor} /><time dateTime={j.created}>{format.dateTime(j.created)}</time></>}
      actions={j && <>
        {mayStop(j) && <button type="button" className="button danger" onClick={() => void stopRun(t, id)}><Icon name="x" size="xs" /><span>{t('Stop')}</span></button>}
        {ssh && !j.file && <Link className="button primary" href={href('/quick-command?job=' + enc(id))}><Icon name="zap" size="xs" /><span>{t('Run again')}</span></Link>}
      </>}>
      {run.error && !j && <p className="operation-error">{errorText(run.error)}</p>}
      {run.loading && !j && <SkeletonRows rows={3} />}
      {j && <>
        <dl className="facts-line">
          {job && <div><dt>{t('Saved job')}</dt><dd><Link href={href('/job-schedules/' + enc(job.id))}>{job.name}</Link></dd></div>}
          {j.trigger && <div><dt>{t('Alert')}</dt><dd><TriggerLink of={j.trigger} /></dd></div>}
          <div><dt>{t('Through')}</dt><dd>{viaText(t, j.via)}</dd></div>
          {took !== undefined && <div><dt>{t('Duration')}</dt><dd>{time(took)}</dd></div>}
          {j.cwd && <div><dt>{t('Working directory')}</dt><dd className="fact-mono">{j.cwd}</dd></div>}
          {j.stopped_by && <div><dt>{t('Stopped by')}</dt><dd><Who name={j.stopped_by} /></dd></div>}
          {j.file && <div><dt>{t('Path')}</dt><dd className="fact-mono">{j.file.path}</dd></div>}
          {j.file && <div><dt>{t('Size')}</dt><dd>{bytesText(j.file.size)}</dd></div>}
          {j.file && <div><dt>SHA-256</dt><dd className="fact-mono">{j.file.sha256}</dd></div>}
        </dl>
        {!j.file && name !== j.command && <Card title={t('Command')}><pre className="mono-block">{j.command}</pre></Card>}
        <Card title={t('Result')}><RunResults run={j} /></Card>
      </>}
    </ObjectPage>
    {session && <SessionPage key={session} id={session} back={name} onClose={() => navigate(href('/jobs/' + enc(id)))} />}
  </>)
}

// TriggerLink is the alert a run was for, by the healing rule that ran it.
function TriggerLink({ of }: { of: NonNullable<Job['trigger']> }) {
  const { t } = useI18n()
  const text = of.rule_name || of.rule || t('Alert')
  return useCan('status:read') ? <Link href={href('/alerts/' + enc(of.alert))}>{text}</Link> : <>{text}</>
}

export function JobRunsPage({ selected, session }: { selected?: string; session?: string }) {
  const { t } = useI18n()
  const time = useTime()
  const saved = useResource<{ schedules: JobSchedule[] }>('/job-schedules')
  const { state, job, ...asked } = useAsked('q', 'person', 'actor', 'machine', 'state', 'job', 'rule')
  const list = usePaged<{ jobs: Job[] | null }>('/jobs', { ...asked, ...useTimeRange(), schedule: job, ...(state === 'failed' ? { result: 'failed' } : { state }) }, 5_000)
  const [machines] = useTargets().targets
  const { count, narrowed, clear } = useFilters(['range', 'from', 'to', 'person', 'actor', 'machine', 'state', 'job', 'rule'])
  const known = useResource<{ rules: { id: string; name: string; kind: string }[] }>(useCan('config:write|accounts:write') ? '/healing-rules' : null).data?.rules ?? []
  const rules = known.filter(r => r.kind === 'job').map((r): [string, string] => [r.id, r.name]).sort((a, b) => a[1].localeCompare(b[1]))
  if (asked.rule && !rules.some(([id]) => id === asked.rule)) rules.push([asked.rule, asked.rule]) // one that is gone
  const jobs = (saved.data?.schedules ?? []).map((s): [string, string] => [s.id, s.name]).sort((a, b) => a[1].localeCompare(b[1]))
  const nameOf = (id?: string) => jobs.find(([v]) => v === id)?.[1]
  const names = (j: Job) => j.results.map(r => r.machine).join(', ')
  const columns: Column<Job>[] = [
    {
      key: 'command', header: t('Command'), primary: true, className: 'record-cell',
      render: j => (
        <span className="record-text">
          <Mark icon={runIcon(j)} size="sm" quiet />
          <code title={j.file ? j.file.path : j.command}>{j.file ? j.file.name + ' → ' + j.file.path : firstLine(j.command)}</code>
        </span>
      ),
    },
    { key: 'actor', header: t('Done by'), render: j => <Who name={j.actor} /> },
    { key: 'machines', header: t('Machines'), render: j => <span className="cell-clip" title={names(j)}>{names(j)}</span> },
    { key: 'job', header: t('Saved job'), phone: false, render: j => nameOf(j.schedule) && <span className="cell-clip" title={nameOf(j.schedule)}><Link href={href('/job-schedules/' + enc(j.schedule!))}>{nameOf(j.schedule)}</Link></span> },
    { key: 'trigger', header: t('Trigger'), phone: false, render: j => (j.trigger ? <span className="cell-clip" title={j.trigger.rule_name || j.trigger.rule}><TriggerLink of={j.trigger} /></span> : <span className="muted-text nowrap">{j.via === 'schedule' ? t('Schedule') : t('By hand')}</span>) },
    { key: 'state', header: t('Result'), render: j => <Outcome of={outcomeOf(j)} /> },
    { key: 'created', header: t('Started'), keep: true, render: j => <Moment at={j.created} /> },
    { key: 'took', header: t('Duration'), align: 'end', render: j => { const took = runTook(j); return took === undefined ? null : <span className="nowrap">{time(took)}</span> } },
  ]
  return (
    <div className="page-stack">
      <PageHeader title={t('Execution history')} />
      <DataTable label={t('Execution history')} rows={list.data && (list.data.jobs ?? [])} loading={list.loading} error={list.error && errorText(list.error)} columns={columns.map(c => ({ ...c, sortable: false }))}
        rowKey={j => j.id} pageSize={0} search={<SearchRecords label={t('Search runs')} />} filterRow={count}
        filters={<>
          <TimeRange />
          <WhoFilter />
          <TargetFilter targets={[machines]} />
          <Choose label={t('Saved job')} value={job} choices={[{ options: jobs }]} onChange={v => setFilter({ job: v })} />
          {rules.length > 0 && <Choose label={t('Healing rule')} value={asked.rule} choices={[{ options: rules }]} onChange={v => setFilter({ rule: v })} />}
          <Choose label={t('Result')} value={state} choices={[{ options: [['running', t('Running')], ['failed', t('Failed')]] }]} onChange={v => setFilter({ state: v })} />
          <ClearFilters count={count} onClear={clear} />
        </>}
        onRowClick={j => navigate(href('/jobs/' + enc(j.id)))} activeKey={selected}
        footer={(list.total > PAGE || list.page > 1) && <Pager page={list.page} total={list.total} />}
        empty={<NoRecords icon="history" what={t('No runs in this time')} narrowed={narrowed} onClear={clear} />} />
      {selected && <RunPage key={selected} id={selected} session={session} saved={saved.data?.schedules} onClose={() => navigate(href('/jobs'))} />}
    </div>
  )
}
