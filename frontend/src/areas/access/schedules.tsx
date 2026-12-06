// Scheduled jobs: a person's command on machines, run on a schedule (a cron expression in a time zone,
// or every so many minutes), each run a job of its own, always as its maker and only as far as they
// may still reach the machines. A table page; a row opens the schedule's form and its latest runs
// (?schedule=ID).
import { useMemo, useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { api, errorText, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { href, setQuery, useQueryParam } from '../../lib/router'
import { useCan, useMe } from '../../lib/session'
import { DataTable, Drawer, EmptyState, Field, PageHeader, toast, useConfirm } from '../../ui'
import type { Column } from '../../ui'
import { enc } from './types'
import type { JobSchedule, MachineGroup, MachineList } from './types'

type Translate = (key: string, vars?: Record<string, string | number>) => string

// whenText says when a schedule runs.
export function whenText(t: Translate, s: Pick<JobSchedule, 'cron' | 'every' | 'time_zone'>): string {
  if (s.every) return t('Every {count} minutes', { count: s.every })
  return t('Cron {expression} ({zone})', { expression: s.cron ?? '', zone: s.time_zone || 'UTC' })
}

const runTone: Record<string, string> = { started: 'success', refused: 'danger', skipped: 'warning' }

export function SchedulesPage() {
  const { t, format } = useI18n()
  const me = useMe()
  const ssh = useCan('machines:ssh') && me.kind === 'person'
  const list = useResource<{ schedules: JobSchedule[] }>('/job-schedules', { interval: 30_000 })
  const groups = useResource<{ groups: MachineGroup[] }>('/machine-groups')
  const paths = useMemo(() => new Map((groups.data?.groups ?? []).map(g => [g.id, g.path])), [groups.data])
  const open = useQueryParam('schedule')
  const [adding, setAdding] = useState(false)
  const selected = list.data?.schedules.find(s => s.id === open)
  const runText = (state: string) => ({ started: t('Started a job'), refused: t('Refused'), skipped: t('Skipped: the run before was still going') } as Record<string, string>)[state] ?? state
  const where = (s: JobSchedule) => [...(s.machines ?? []), ...(s.groups ?? []).map(g => '▸ ' + (paths.get(g) ?? g))].join(', ')

  const columns: Column<JobSchedule>[] = [
    {
      key: 'name', header: t('Name'), primary: true, width: '26%', value: s => s.name + ' ' + s.command,
      render: s => (
        <span className="machine-name">
          <span className="machine-title"><strong title={s.name}>{s.name}</strong></span>
          <small title={s.command}><code className="mono-text">{s.command}</code></small>
        </span>
      ),
    },
    { key: 'where', header: t('Machines'), value: where, render: s => where(s) },
    { key: 'when', header: t('Runs when'), value: s => whenText(t, s), render: s => whenText(t, s) },
    { key: 'next', header: t('Runs next'), width: '140px', value: s => s.next_run ?? '', render: s => s.enabled && s.next_run ? <time dateTime={s.next_run} title={format.dateTime(s.next_run)}>{format.relative(s.next_run)}</time> : <span className="muted-text">—</span> },
    {
      key: 'last', header: t('Ran last'), width: '170px', phone: false, value: s => s.runs?.[0]?.at ?? '',
      render: s => {
        const r = s.runs?.[0]
        if (!r) return <span className="muted-text">{t('Never')}</span>
        return <span className={'pill-status ' + (s.running ? 'info' : runTone[r.state])} title={r.error}>{s.running ? t('Running') : runText(r.state)} · {format.relative(r.at)}</span>
      },
    },
    { key: 'maker', header: t('Runs as'), phone: false, value: s => s.creator_name, render: s => s.creator_name },
    { key: 'state', header: t('State'), width: '90px', value: s => (s.enabled ? 'on' : 'off'), render: s => <span className={'pill-status ' + (s.enabled ? 'success' : 'neutral')}>{s.enabled ? t('On') : t('Off')}</span> },
  ]

  return (
    <div className="page-stack">
      <PageHeader title={t('Scheduled jobs')} subtitle={t('A command on machines on a schedule, each run a job of its own, run as whoever made it and only as far as they still reach the machines.')}
        actions={<>
          <a className="button" href={href('/jobs')}><Icon name="layers" size="xs" /><span>{t('Jobs')}</span></a>
          {ssh && <button type="button" className="button primary" onClick={() => setAdding(true)}><Icon name="plus" size="xs" /><span>{t('Add schedule')}</span></button>}
        </>} />
      <DataTable label={t('Scheduled jobs')} rows={list.data?.schedules} loading={list.loading} error={list.error && errorText(list.error)} columns={columns}
        rowKey={s => s.id} urlState searchPlaceholder={t('Search scheduled jobs')} onRowClick={s => setQuery({ schedule: s.id })} activeKey={open}
        empty={<EmptyState icon="calendar-clock" title={t('No scheduled jobs')}>{t('Schedule a command to run on machines every so many minutes, or when a cron expression says, such as a nightly clean-up.')}</EmptyState>} />
      {(adding || selected) && (
        <ScheduleDrawer key={selected?.id ?? 'new'} schedule={adding ? undefined : selected}
          onClose={() => { setAdding(false); setQuery({ schedule: null }) }}
          onSaved={async s => { setAdding(false); await list.reload(); setQuery({ schedule: s?.id ?? null }) }} />
      )}
    </div>
  )
}

function ScheduleDrawer({ schedule, onClose, onSaved }: { schedule?: JobSchedule; onClose: () => void; onSaved: (s?: JobSchedule) => void | Promise<void> }) {
  const { t, format } = useI18n()
  const me = useMe()
  const mine = !schedule || schedule.creator === 'user:' + (me.username ?? me.name)
  const overseer = me.kind === 'person' && me.scopes.includes('machines:write')
  const machines = useResource<MachineList>('/machines')
  const groups = useResource<{ groups: MachineGroup[] }>('/machine-groups')
  const [name, setName] = useState(schedule?.name ?? '')
  const [command, setCommand] = useState(schedule?.command ?? '')
  const [picked, setPicked] = useState<string[]>(schedule?.machines ?? [])
  const [group, setGroup] = useState(schedule?.groups?.[0] ?? '')
  const [account, setAccount] = useState(schedule?.account ?? '')
  const [timeout, setTimeoutSecs] = useState(schedule?.timeout || 120)
  const [kind, setKind] = useState<'every' | 'cron'>(schedule?.cron ? 'cron' : 'every')
  const [every, setEvery] = useState(schedule?.every || 60)
  const [cron, setCron] = useState(schedule?.cron ?? '0 3 * * *')
  const [zone, setZone] = useState(schedule?.time_zone || Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC')
  const [enabled, setEnabled] = useState(schedule?.enabled ?? true)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [confirm, confirmDialog] = useConfirm()
  const runnable = useMemo(() => (machines.data?.machines ?? []).filter(m => m.access.length > 0 || picked.includes(m.name)), [machines.data, picked])

  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    const body = mine
      ? {
        name, command, machines: picked, groups: group ? [group] : [], account, timeout, enabled,
        cron: kind === 'cron' ? cron : '', every: kind === 'every' ? every : 0, time_zone: kind === 'cron' ? zone : '',
        if_version: schedule?.version ?? 0,
      }
      : { enabled, if_version: schedule?.version ?? 0 }
    try {
      const saved = schedule ? await api.patch<JobSchedule>('/job-schedules/' + enc(schedule.id), body) : await api.post<JobSchedule>('/job-schedules', body)
      toast(schedule ? t('Schedule {name} saved', { name: saved.name }) : t('Schedule {name} added', { name: saved.name }))
      await onSaved(saved)
    } catch (err) {
      setError(errorText(err))
    } finally {
      setBusy(false)
    }
  }
  async function runNow() {
    if (!schedule) return
    try {
      const j = await api.post<{ id: string }>('/job-schedules/' + enc(schedule.id) + '/run')
      toast(t('The job has started'))
      location.href = href('/jobs/' + enc(j.id))
    } catch (err) {
      toast(errorText(err), 'danger')
    }
  }
  function remove() {
    if (!schedule) return
    confirm({
      title: t('Delete the schedule {name}?', { name: schedule.name }),
      consequence: t('It runs no more. The jobs it ran stay on record.'),
      confirmLabel: t('Delete schedule'),
      run: async () => { await api.del('/job-schedules/' + enc(schedule.id)); toast(t('Schedule {name} deleted', { name: schedule.name })); await onSaved(undefined) },
    })
  }
  const runText = (state: string) => ({ started: t('Started a job'), refused: t('Refused'), skipped: t('Skipped: the run before was still going') } as Record<string, string>)[state] ?? state
  const editable = mine || overseer

  return (
    <Drawer open wide title={schedule ? schedule.name : t('Add schedule')}
      subtitle={schedule ? t('Runs as {person}; version {version}', { person: schedule.creator_name, version: schedule.version }) : t('It runs as you, only as far as you reach its machines at each run.')} onClose={onClose}
      footer={editable ? <>
        {schedule && <button type="button" className="button danger drawer-foot-start" onClick={remove} disabled={busy}><Icon name="trash" size="xs" /><span>{t('Delete schedule')}</span></button>}
        {schedule && mine && <button type="button" className="button" onClick={() => void runNow()} disabled={busy}><Icon name="play" size="xs" /><span>{t('Run it now')}</span></button>}
        <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
        <button type="submit" form="job-schedule" className="button primary" disabled={busy || (mine && (!name.trim() || !command.trim() || (picked.length === 0 && !group)))}>{schedule ? t('Save') : t('Add schedule')}</button>
      </> : undefined}>
      {schedule && !mine && <p className="muted-text">{t('Only {person} changes what this schedule runs. You may switch it off or delete it.', { person: schedule.creator_name })}</p>}
      <form id="job-schedule" className="ws-form" onSubmit={save}>
        <fieldset disabled={!mine}>
          <Field label={t('Name')} htmlFor="js-name"><input id="js-name" value={name} maxLength={100} autoFocus onChange={e => setName(e.target.value)} /></Field>
          <Field label={t('Command')} htmlFor="js-command" help={t('It runs in sh, without a terminal, ten machines at a time. Every run is recorded.')}>
            <textarea id="js-command" className="mono-textarea" rows={3} value={command} onChange={e => setCommand(e.target.value)} />
          </Field>
          <Field label={t('A machine group')} htmlFor="js-group">
            <select id="js-group" value={group} onChange={e => setGroup(e.target.value)}>
              <option value="">{t('None')}</option>
              {(groups.data?.groups ?? []).map(g => <option key={g.id} value={g.id}>{g.path}</option>)}
            </select>
          </Field>
          <Field label={t('Machines ({count})', { count: picked.length })}>
            <ul className="member-list">
              {runnable.map(m => <li key={m.name}><label><input type="checkbox" checked={picked.includes(m.name)} onChange={e => setPicked(e.target.checked ? [...picked, m.name] : picked.filter(x => x !== m.name))} /> {m.name}</label></li>)}
              {machines.data && runnable.length === 0 && <li className="muted-text">{t('You may run commands on no machine.')}</li>}
            </ul>
          </Field>
          <div className="field-pair">
            <Field label={t('Account')} htmlFor="js-account" help={t('Empty: each machine\'s default the rules allow.')}><input id="js-account" value={account} spellCheck={false} onChange={e => setAccount(e.target.value)} /></Field>
            <Field label={t('Timeout (seconds)')} htmlFor="js-timeout"><input id="js-timeout" type="number" min={1} max={600} value={timeout} onChange={e => setTimeoutSecs(Number(e.target.value))} /></Field>
          </div>
          <Field label={t('Runs when')}>
            <div className="segmented-choice" role="radiogroup" aria-label={t('Runs when')}>
              <label><input type="radio" name="js-kind" checked={kind === 'every'} onChange={() => setKind('every')} /> {t('Every so many minutes')}</label>
              <label><input type="radio" name="js-kind" checked={kind === 'cron'} onChange={() => setKind('cron')} /> {t('A cron expression')}</label>
            </div>
          </Field>
          {kind === 'every'
            ? <Field label={t('Minutes between runs')} htmlFor="js-every"><input id="js-every" type="number" min={1} max={10080} value={every} onChange={e => setEvery(Number(e.target.value))} /></Field>
            : <div className="field-pair">
              <Field label={t('Cron expression')} htmlFor="js-cron" help={t('Minute, hour, day of the month, month, day of the week: 0 3 * * * is every day at 03:00.')}>
                <input id="js-cron" className="mono-input" value={cron} spellCheck={false} onChange={e => setCron(e.target.value)} />
              </Field>
              <Field label={t('Time zone')} htmlFor="js-zone"><input id="js-zone" value={zone} spellCheck={false} placeholder="Asia/Shanghai" onChange={e => setZone(e.target.value)} /></Field>
            </div>}
        </fieldset>
        <label className="check-line"><input type="checkbox" checked={enabled} disabled={!editable} onChange={e => setEnabled(e.target.checked)} /> {t('On')}</label>
        {error && <p className="operation-error" role="alert">{error}</p>}
      </form>
      {schedule && (
        <section className="drawer-section">
          <header><h3>{t('Its latest runs')}</h3>{schedule.enabled && schedule.next_run && <span className="muted-text">{t('Next: {when}', { when: format.dateTime(schedule.next_run) })}</span>}</header>
          {(schedule.runs ?? []).length === 0
            ? <p className="muted-text">{t('It has not run yet.')}</p>
            : (
              <table className="mini-table">
                <thead><tr><th>{t('Runs when')}</th><th>{t('State')}</th><th>{t('Job')}</th></tr></thead>
                <tbody>
                  {(schedule.runs ?? []).map((r, i) => (
                    <tr key={i}>
                      <td className="nowrap">{format.dateTime(r.at)}</td>
                      <td><span className={'pill-status ' + runTone[r.state]}>{runText(r.state)}</span>{r.error && <div className="import-why">{r.error}</div>}</td>
                      <td>{r.job ? <a href={href('/jobs/' + enc(r.job))}><code className="mono-text">{r.job}</code></a> : <span className="muted-text">—</span>}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            )}
        </section>
      )}
      {confirmDialog}
    </Drawer>
  )
}
