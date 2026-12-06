// Maintenance: planned work that quiets the monitors it names and is announced on the status pages,
// once, until ended, or recurring every so many days, weekly, monthly or by cron in a time zone. A table page with a drawer
// to plan one. REST: GET/POST /maintenance, DELETE /maintenance/{id} (end it, or call it off).
import { useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { api, errorText, useResource } from '../../lib/api'
import { msg, useI18n } from '../../lib/i18n'
import { useCan } from '../../lib/session'
import { Chips } from './shared'
import { DataTable, Drawer, EmptyState, Field, PageHeader, Tag, toast, useConfirm } from '../../ui'
import type { Column } from '../../ui'
import { Check } from './monitor-form'
import type { Maintenance, MonitorList } from './shared'

type Row = Maintenance & { active: boolean; next_start?: string; next_end?: string }

const strategyWords: Record<string, string> = {
  once: msg('Once'),
  manual: msg('Until ended'),
  interval: msg('Every few days'),
  weekly: msg('Weekly'),
  monthly: msg('Monthly'),
  cron: msg('Cron'),
}

const weekdayWords = [msg('Sun'), msg('Mon'), msg('Tue'), msg('Wed'), msg('Thu'), msg('Fri'), msg('Sat')]

export function MaintenancePage() {
  const { t, format } = useI18n()
  const canWrite = useCan('maintenance:write')
  const list = useResource<{ maintenance: Row[] }>('/maintenance', { interval: 30_000 })
  const monitors = useResource<MonitorList>('/monitors')
  const names = new Map((monitors.data?.monitors ?? []).map(m => [m.id, m.name]))
  const [adding, setAdding] = useState(false)
  const [show, setShow] = useState<'current' | 'past'>('current')
  const [confirm, confirmDialog] = useConfirm()
  const now = Date.now()
  const over = (m: Row) => !!m.ended || new Date(m.ends_at).getTime() < now
  const rows = (list.data?.maintenance ?? []).filter(m => (show === 'past') === over(m))

  const columns: Column<Row>[] = [
    {
      key: 'title', header: t('Title'), primary: true, value: m => m.title,
      render: m => (
        <span className="mon-alert-title">
          <strong>{m.title}</strong>
          <small className="muted-text">{m.services.map(s => names.get(s) ?? s).join(', ')}</small>
        </span>
      ),
    },
    {
      key: 'state', header: t('State'), sortable: false, searchable: false,
      render: m => (
        <span className="tag-list">
          {m.active ? <Tag name={t('In progress')} color="var(--info)" /> : over(m) ? <Tag name={m.cancelled ? t('Called off') : t('Ended')} /> : <Tag name={t('Planned')} />}
          {m.by_agent && <Tag name={t('Announced only')} color="var(--warning)" />}
        </span>
      ),
    },
    { key: 'strategy', header: t('Repeats'), value: m => m.schedule?.strategy ?? 'once', render: m => describe(t, m) },
    {
      key: 'when', header: t('Next occurrence'), value: m => m.next_start ?? m.starts_at,
      render: m => {
        // maintenance until ended has no end to show but its own, when someone ended it; an end on
        // another day than the start is shown with its date
        if (m.schedule?.strategy === 'manual' && !m.ended) return <span>{format.dateTime(m.starts_at)}</span>
        const start = m.next_start ?? m.starts_at
        const end = m.next_start ? m.next_end : m.ended ?? m.ends_at
        return <span>{format.dateTime(start)} – {end && sameDay(start, end) ? format.time(end) : format.dateTime(end)}</span>
      },
    },
    { key: 'created_by', header: t('By'), phone: false },
  ]
  if (canWrite && show === 'current') {
    columns.push({
      key: 'actions', header: '', sortable: false, searchable: false, align: 'end', width: '120px',
      render: m => (
        <button type="button" className="button btn-sm" onClick={() => confirm({
          title: m.active ? t('End {title} now?', { title: m.title }) : t('Call off {title}?', { title: m.title }),
          consequence: t('Its monitors alert again, and the status pages say the work is over.'),
          confirmLabel: m.active ? t('End maintenance') : t('Call off'),
          run: async () => {
            await api.del('/maintenance/' + encodeURIComponent(m.id))
            toast(t('Maintenance ended'))
            await list.reload()
          },
        })}>{m.active ? t('End') : t('Call off')}</button>
      ),
    })
  }

  const add = canWrite && (
    <button type="button" className="button primary" onClick={() => setAdding(true)}>
      <Icon name="plus" size="xs" />
      <span>{t('Plan maintenance')}</span>
    </button>
  )

  return (
    <div className="page-stack">
      <PageHeader title={t('Maintenance')} subtitle={t('Planned work: its monitors stay quiet, and the status pages announce it.')} actions={add} />
      <Chips label={t('Show')} value={show} onChange={setShow} options={[{ value: 'current', label: t('Current and planned') }, { value: 'past', label: t('Past') }]} />
      <DataTable
        label={t('Maintenance')}
        rows={list.data ? rows : undefined}
        loading={list.loading}
        error={list.error && errorText(list.error)}
        columns={columns}
        rowKey={m => m.id}
        defaultSort={{ key: 'when', dir: show === 'past' ? 'desc' : 'asc' }}
        empty={<EmptyState icon="wrench" title={t('No maintenance planned')} action={add}>{t('Plan work ahead so that its monitors stay quiet and visitors of the status pages know.')}</EmptyState>}
      />
      {adding && <MaintenanceDrawer monitors={monitors.data} onClose={() => setAdding(false)} onSaved={async () => { setAdding(false); await list.reload() }} />}
      {confirmDialog}
    </div>
  )
}

export function describe(t: (s: string, v?: Record<string, string | number>) => string, m: Maintenance): string {
  const s = m.schedule
  if (!s || s.strategy === 'once') return t(strategyWords.once)
  const tz = s.timezone ? ' (' + s.timezone + ')' : ''
  switch (s.strategy) {
    case 'interval':
      return t('Every {count} days at {time} for {minutes} min', { count: s.interval_days ?? 1, time: s.start_time ?? '', minutes: s.minutes ?? 0 }) + tz
    case 'weekly':
      return t('Every {days} at {time} for {minutes} min', { days: (s.weekdays ?? []).map(d => t(weekdayWords[d])).join(', '), time: s.start_time ?? '', minutes: s.minutes ?? 0 }) + tz
    case 'monthly':
      return t('On day {days} at {time} for {minutes} min', { days: (s.days_of_month ?? []).map(d => (d === -1 ? t('last') : String(d))).join(', '), time: s.start_time ?? '', minutes: s.minutes ?? 0 }) + tz
    case 'cron':
      return (s.cron ?? '') + ' · ' + t('{minutes} min', { minutes: s.minutes ?? 0 }) + tz
  }
  return t(strategyWords[s.strategy] ?? s.strategy)
}

function sameDay(a: string, b: string): boolean {
  return new Date(a).toDateString() === new Date(b).toDateString()
}

function localInput(d: Date): string {
  const p = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}T${p(d.getHours())}:${p(d.getMinutes())}`
}

function MaintenanceDrawer({ monitors, onClose, onSaved }: { monitors?: MonitorList; onClose: () => void; onSaved: () => void | Promise<void> }) {
  const { t } = useI18n()
  const soon = new Date(Date.now() + 60 * 60 * 1000)
  soon.setMinutes(0, 0, 0)
  const [title, setTitle] = useState('')
  const [description, setDescription] = useState('')
  const [services, setServices] = useState<string[]>([])
  const [strategy, setStrategy] = useState('once')
  const [starts, setStarts] = useState(localInput(soon))
  const [ends, setEnds] = useState(localInput(new Date(soon.getTime() + 60 * 60 * 1000)))
  const [intervalDays, setIntervalDays] = useState('7')
  const [weekdays, setWeekdays] = useState<number[]>([0])
  const [days, setDays] = useState('1')
  const [startTime, setStartTime] = useState('02:00')
  const [minutes, setMinutes] = useState('60')
  const [cron, setCron] = useState('0 2 * * 0')
  const [timezone, setTimezone] = useState(Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC')
  const [filter, setFilter] = useState('')
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState('')
  const recurring = strategy === 'interval' || strategy === 'weekly' || strategy === 'monthly' || strategy === 'cron'

  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setProblem('')
    try {
      const body: Record<string, unknown> = { title: title.trim(), description: description.trim() || undefined, services }
      if (strategy === 'once' || starts) body.starts_at = new Date(starts).toISOString()
      if (strategy === 'once' || (ends && strategy !== 'manual')) body.ends_at = new Date(ends).toISOString()
      if (strategy !== 'once') {
        body.schedule = {
          strategy,
          interval_days: strategy === 'interval' ? Number(intervalDays) : undefined,
          weekdays: strategy === 'weekly' ? weekdays : undefined,
          days_of_month: strategy === 'monthly' ? days.split(',').map(x => Number(x.trim())).filter(n => Number.isFinite(n) && n !== 0) : undefined,
          start_time: strategy === 'interval' || strategy === 'weekly' || strategy === 'monthly' ? startTime : undefined,
          cron: strategy === 'cron' ? cron : undefined,
          minutes: recurring ? Number(minutes) : undefined,
          timezone: recurring ? timezone : undefined,
        }
      }
      await api.post('/maintenance', body)
      toast(t('Maintenance planned'))
      await onSaved()
    } catch (err) {
      setProblem(errorText(err))
    } finally {
      setBusy(false)
    }
  }

  const q = filter.trim().toLowerCase()
  const candidates = (monitors?.monitors ?? []).filter(m => !q || m.name.toLowerCase().includes(q) || m.id.includes(q))
  return (
    <Drawer open title={t('Plan maintenance')} onClose={onClose} wide footer={(
      <>
        <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
        <button type="submit" form="maintenance-form" className="button primary" disabled={busy || !title.trim() || services.length === 0}>{t('Plan maintenance')}</button>
      </>
    )}>
      <form id="maintenance-form" className="ws-form" onSubmit={save}>
        <Field label={t('Title')} htmlFor="mw-title" help={t('Shown on the public status pages.')}>
          <input id="mw-title" required maxLength={200} value={title} onChange={e => setTitle(e.target.value)} />
        </Field>
        <Field label={t('Description')} htmlFor="mw-description" help={t('What visitors will notice.')}>
          <textarea id="mw-description" rows={2} value={description} onChange={e => setDescription(e.target.value)} />
        </Field>
        <Field label={t('Monitors ({count})', { count: services.length })}>
          <div className="member-picker">
            <label className="search-input-wrap">
              <Icon name="search" size="xs" />
              <input type="search" value={filter} placeholder={t('Search monitors')} aria-label={t('Search monitors')} onChange={e => setFilter(e.target.value)} />
            </label>
            <div className="mon-checks mon-checks-scroll">
              {candidates.map(m => (
                <Check key={m.id} label={m.name} hint={m.id} checked={services.includes(m.id)}
                  onChange={v => setServices(s => (v ? [...s, m.id] : s.filter(x => x !== m.id)))} />
              ))}
            </div>
          </div>
        </Field>
        <Field label={t('Repeats')} htmlFor="mw-strategy">
          <select id="mw-strategy" value={strategy} onChange={e => {
            const next = e.target.value
            setStrategy(next)
            // Maintenance until ended is in force from now unless a later start is given; the others
            // start at the next hour unless another start is given.
            const from = next === 'manual' ? '' : starts || localInput(soon)
            setStarts(from)
            // One window needs its end; a recurring one runs for a year unless an end is given, so the
            // one-time window's end (an hour from its start) is not kept as the end of every occurrence.
            if (next === 'once' && !ends) setEnds(localInput(new Date(new Date(from).getTime() + 60 * 60 * 1000)))
            else if (next !== 'once' && strategy === 'once') setEnds('')
          }}>
            {Object.keys(strategyWords).map(s => <option key={s} value={s}>{t(strategyWords[s])}</option>)}
          </select>
        </Field>
        <div className="form-row">
          <Field label={strategy === 'once' ? t('Starts') : t('From')} htmlFor="mw-starts" help={strategy === 'manual' ? t('Now when left empty.') : undefined}>
            <input id="mw-starts" type="datetime-local" required={strategy === 'once'} value={starts} onChange={e => setStarts(e.target.value)} />
          </Field>
          {strategy !== 'manual' && (
            <Field label={strategy === 'once' ? t('Ends') : t('Until')} htmlFor="mw-ends" help={strategy === 'once' ? t('At most 7 days.') : t('A year from now when left empty.')}>
              <input id="mw-ends" type="datetime-local" required={strategy === 'once'} value={ends} onChange={e => setEnds(e.target.value)} />
            </Field>
          )}
        </div>
        {strategy === 'interval' && (
          <Field label={t('Every (days)')} htmlFor="mw-interval" help={t('Counted from the day it starts: 1 is every day, 14 every other week.')}>
            <input id="mw-interval" type="number" min={1} max={365} required value={intervalDays} onChange={e => setIntervalDays(e.target.value)} />
          </Field>
        )}
        {strategy === 'weekly' && (
          <Field label={t('On')}>
            <div className="mon-weekdays">
              {weekdayWords.map((w, i) => (
                <Check key={i} label={t(w)} checked={weekdays.includes(i)} onChange={v => setWeekdays(d => (v ? [...d, i].sort() : d.filter(x => x !== i)))} />
              ))}
            </div>
          </Field>
        )}
        {strategy === 'monthly' && (
          <Field label={t('Days of the month')} htmlFor="mw-days" help={t('Comma-separated, 1 to 31, or -1 for the last day.')}>
            <input id="mw-days" value={days} onChange={e => setDays(e.target.value)} />
          </Field>
        )}
        {strategy === 'cron' && (
          <Field label={t('Cron expression')} htmlFor="mw-cron" help={t('Five fields: minute, hour, day of month, month, day of week.')}>
            <input id="mw-cron" className="mono" value={cron} spellCheck={false} onChange={e => setCron(e.target.value)} />
          </Field>
        )}
        {recurring && (
          <div className="form-row">
            {strategy !== 'cron' && (
              <Field label={t('At')} htmlFor="mw-time"><input id="mw-time" type="time" value={startTime} onChange={e => setStartTime(e.target.value)} /></Field>
            )}
            <Field label={t('For (minutes)')} htmlFor="mw-minutes"><input id="mw-minutes" type="number" min={1} value={minutes} onChange={e => setMinutes(e.target.value)} /></Field>
            <Field label={t('Time zone')} htmlFor="mw-tz"><input id="mw-tz" value={timezone} spellCheck={false} onChange={e => setTimezone(e.target.value)} /></Field>
          </div>
        )}
        {problem && <p className="operation-error" role="alert">{problem}</p>}
      </form>
    </Drawer>
  )
}
