// What self-healing did about an alert, and running a saved job from it by hand. The runs are the
// alert's agents in the API: a healing rule's jobs and callbacks, and the jobs people and agents ran from the alert. A
// job of a person's own is started through POST /alerts/{id}/jobs, on the machines they tick, with the alert on its
// standard input.
import { useMemo, useState } from 'react'
import type { FormEvent } from 'react'
import { api, errorText, refresh, useResource } from '../../lib/api'
import { callState, jobReason } from '../../lib/healing'
import type { HealingCall } from '../../lib/healing'
import { useI18n } from '../../lib/i18n'
import { href, Link } from '../../lib/router'
import { useCan, useMe } from '../../lib/session'
import { DataTable, Dialog, EmptyState, Field, Mark, Moment, shut, toast, Who } from '../../ui'
import type { Column } from '../../ui'
import { MachinePicker, machinesOf, useJobMachines } from '../access/job-machines'
import type { Picked } from '../access/job-machines'
import { enc } from '../access/types'
import type { Job, JobSchedule } from '../access/types'
import { RowName } from './shared'

export { jobEventText } from '../../lib/healing'
export type { HealingCall } from '../../lib/healing'

// useOwnJobs are the reader's own saved jobs, by name: the ones they, and a rule they save, may run.
export function useOwnJobs() {
  const me = useMe()
  const list = useResource<{ schedules: JobSchedule[] }>('/job-schedules')
  const own = useMemo(() => list.data?.schedules.filter(s => s.creator === 'user:' + (me.username ?? me.name)).sort((a, b) => a.name.localeCompare(b.name)), [list.data, me])
  return { jobs: own, error: list.error }
}

export function RunJob({ alert, machines, onClose }: { alert: { id: string; title: string; episode?: string }; machines: string[]; onClose: () => void }) {
  const { t } = useI18n()
  const { jobs, error: unread } = useOwnJobs()
  const all = useJobMachines()
  const [id, setID] = useState('')
  const [picked, setPicked] = useState<Picked | undefined>(machines.length > 0 ? { machines, groups: [] } : undefined) // none: the job's own
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const job = jobs?.find(j => j.id === id)
  const value = picked ?? { machines: job?.machines ?? [], groups: job?.groups ?? [] }
  const names = machinesOf(value, all.machines ?? [], all.groups)

  async function run(e: FormEvent) {
    e.preventDefault()
    if (!job) return
    setBusy(true)
    setError('')
    try {
      await api.post<Job>('/alerts/' + enc(alert.id) + '/jobs', { job: job.id, machines: names, expected_episode: alert.episode })
      toast(t('{name} is running', { name: job.name }))
      await refresh('/alerts')
      onClose()
    } catch (err) {
      setError(errorText(err))
    } finally {
      setBusy(false)
    }
  }

  const none = jobs?.length === 0
  return (
    <Dialog wide={!none} title={t('Run job')} subtitle={alert.title} onClose={onClose}
      footer={!none && <>
        <button type="button" className="button" onClick={() => shut(onClose)} disabled={busy}>{t('Cancel')}</button>
        <button type="submit" form="alert-job" className="button primary" disabled={busy || !job || names.length === 0}>{t('Run')}</button>
      </>}>
      {none
        ? <EmptyState icon="calendar-clock" title={t('No saved jobs')} action={<Link className="button" href={href('/job-schedules')}>{t('Saved jobs')}</Link>} />
        : (
          <form id="alert-job" className="job-form" onSubmit={e => void run(e)}>
            <div className="ws-form">
              <Field label={t('Job')} htmlFor="alert-job-id">
                <select id="alert-job-id" required value={id} onChange={e => setID(e.target.value)}>
                  <option value="">{t('Choose…')}</option>
                  {jobs?.map(j => <option key={j.id} value={j.id}>{j.name}</option>)}
                </select>
              </Field>
              {job && <Field label={t('Command')}><pre className="mono-block">{job.command}</pre></Field>}
              {(error || unread) && <p className="operation-error" role="alert">{error || errorText(unread)}</p>}
            </div>
            <Field label={t('Machines')}>
              {all.machines?.length === 0
                ? <p className="muted-text">{t('No usable machine')}</p>
                : all.machines && <div className="job-picker-box"><MachinePicker machines={all.machines} groups={all.groups} value={value} onChange={setPicked} /></div>}
            </Field>
          </form>
        )}
    </Dialog>
  )
}

const icons = { job: 'calendar-clock', webhook: 'webhook', github: 'git-commit' } as const

// HealingRuns lists what the rules did about an alert, and the jobs run from it, the latest first; null when nothing was.
export function HealingRuns({ calls }: { calls?: HealingCall[] }) {
  const { t } = useI18n()
  const history = useCan('sessions:read|machines:ssh')
  if (!calls?.length) return null
  const columns: Column<HealingCall>[] = [
    {
      key: 'what', header: t('Healing rule'), primary: true, value: c => (c.hook_name || c.hook) + ' ' + (c.job_name ?? ''),
      render: c => (
        <RowName mark={<Mark icon={icons[c.kind]} size="sm" quiet />} name={c.hook_name || c.hook || t('By hand')}
          sub={c.kind !== 'job' ? (c.event === 'resolved' ? t('On recovery') : t('When it fired')) : c.job && history ? <Link href={href('/jobs/' + enc(c.job))}>{c.job_name || t('Job')}</Link> : c.job_name} />
      ),
    },
    { key: 'machines', header: t('Machines'), value: c => (c.machines ?? []).join(', '), render: c => <span className="cell-clip" title={(c.machines ?? []).join(', ')}>{(c.machines ?? []).join(', ') || '–'}</span> },
    { key: 'by', header: t('Run as'), phone: false, value: c => c.by ?? '', render: c => (c.by ? <Who name={c.by} /> : '–') },
    { key: 'state', header: t('Result'), value: c => callState(t, c).text, render: c => <CallState call={c} /> },
    { key: 'at', header: t('Time'), keep: true, value: c => c.at, render: c => <Moment at={c.at} /> },
  ]
  return <DataTable label={t('Self-healing')} rows={calls} columns={columns} rowKey={c => c.delivery} search={false} pageSize={0} defaultSort={{ key: 'at', dir: 'desc' }} />
}

// CallState is how a call went, with why when it did not run or failed (short: in its title).
export function CallState({ call: c, short }: { call: HealingCall; short?: boolean }) {
  const { t } = useI18n()
  const s = callState(t, c)
  const why = c.kind === 'job' ? jobReason(t, c.reason, c.error) : c.run ? (c.run.exit_code ? t('Exit {code}', { code: c.run.exit_code }) : '') : c.status === 'failed' ? c.error : ''
  if (short) return <span className={'pill-status ' + s.tone} title={why || undefined}>{s.text}</span>
  return <span className="healing-state"><span className={'pill-status ' + s.tone}>{s.text}</span>{why && <small>{why}</small>}</span>
}
