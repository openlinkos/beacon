// Maintenance: planned work that quiets the monitors it names and is announced on the status pages, once, until
// ended, or recurring every so many days, weekly, monthly or by cron in a time zone. A list of what is in progress
// and to come, or of what is over (?view=), each unfolding under its row (/maintenance/ID unfolds it); planning one
// and changing one are the same dialog. REST: GET/POST /maintenance, PUT /maintenance/{id} (at the version read),
// DELETE /maintenance/{id} (end it, or call it off).
import { useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { api, ApiError, errorText, useResource } from '../../lib/api'
import { cronWords } from '../../lib/cron'
import { msg, useI18n } from '../../lib/i18n'
import { shut } from '../../lib/panels'
import { href, Link, setQuery } from '../../lib/router'
import { useCan } from '../../lib/session'
import { Counts, DataTable, Dialog, EmptyState, Field, FormProblem, Mark, PageHeader, Who, toast, useConfirm, useDraft, useOpen } from '../../ui'
import type { Column, Labels } from '../../ui'
import { Check } from './monitor-form'
import { RowName } from './shared'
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

export const weekdayWords = [msg('Sun'), msg('Mon'), msg('Tue'), msg('Wed'), msg('Thu'), msg('Fri'), msg('Sat')]

type State = 'active' | 'planned' | 'ended'

const stateOf = (m: Row): State => (m.active ? 'active' : m.ended || Date.parse(m.ends_at) < Date.now() ? 'ended' : 'planned')

export function MaintenancePage({ query, selected }: { query: URLSearchParams; selected?: string }) {
  const { t, format } = useI18n()
  const canWrite = useCan('maintenance:write')
  const list = useResource<{ maintenance: Row[] }>('/maintenance', { interval: 30_000 })
  const monitors = useResource<MonitorList>('/monitors')
  const names = new Map((monitors.data?.monitors ?? []).map(m => [m.id, m.name]))
  const [adding, toggleAdding, closeAdding] = useOpen()
  const [editing, edit, closeEditing] = useOpen<Row>()
  const [confirm, confirmDialog] = useConfirm()
  const all = list.data?.maintenance
  const linked = all?.find(m => m.id === selected)
  const asked = query.get('view') ?? ''
  const view = asked === 'active' || asked === 'planned' || asked === 'ended' ? asked : linked && stateOf(linked) === 'ended' ? 'ended' : ''
  const count = (s: State) => all?.filter(m => stateOf(m) === s).length

  const end = (m: Row) => confirm({
    title: m.active ? t('End {title} now?', { title: m.title }) : t('Call off {title}?', { title: m.title }),
    consequence: m.active ? t('Its monitors alert again, and the status pages say the work is over.') : t('Its monitors alert as usual, and the status pages no longer announce it.'),
    confirmLabel: m.active ? t('End maintenance') : t('Call off maintenance'),
    cancelLabel: m.active ? undefined : t('Keep maintenance'),
    run: async () => {
      await api.del('/maintenance/' + encodeURIComponent(m.id))
      toast(m.active ? t('Maintenance ended') : t('Maintenance called off'))
      await list.reload()
    },
  })

  const columns: Column<Row>[] = [
    {
      key: 'title', header: t('Title'), primary: true, value: m => m.title,
      render: m => <RowName mark={<Mark icon="wrench" size="sm" quiet />} name={m.title} sub={m.services.map(s => names.get(s) ?? s).join(t(', '))} />,
    },
    { key: 'state', header: t('State'), width: '170px', keep: true, sortable: false, searchable: false, render: m => <StatePills m={m} /> },
    {
      key: 'when', header: view === 'ended' ? t('Time') : t('Next occurrence'), width: '260px', searchable: false, value: m => (m.active ? '0' : m.next_start ?? m.starts_at),
      render: m => <time dateTime={m.next_start ?? m.starts_at}>{when(format, m)}</time>,
    },
    { key: 'created_by', header: t('By'), width: '160px', phone: false, render: m => <Who name={m.created_by} /> },
  ]

  const add = canWrite && (
    <button type="button" className="button primary" aria-expanded={!!adding} onClick={() => toggleAdding()}>
      <Icon name="plus" size="xs" />
      <span>{t('Add maintenance')}</span>
    </button>
  )

  return (
    <div className="page-stack">
      <PageHeader title={t('Maintenance')} actions={add} />
      <Counts label={t('State')} value={view} onChange={v => setQuery({ view: v || null })} items={[
        { key: 'active', label: t('In progress'), icon: 'wrench', tone: 'warning', count: count('active') },
        { key: 'planned', label: t('Planned'), icon: 'calendar-clock', tone: 'neutral', count: count('planned') },
        { key: 'ended', label: t('Past'), icon: 'check-circle', tone: 'neutral', count: count('ended') },
      ]} />
      <DataTable
        key={view === 'ended' ? 'ended' : 'current'}
        label={t('Maintenance')}
        rows={all?.filter(m => (view ? stateOf(m) === view : stateOf(m) !== 'ended'))}
        loading={list.loading}
        error={list.error && errorText(list.error)}
        columns={columns}
        rowKey={m => m.id}
        defaultSort={{ key: 'when', dir: view === 'ended' ? 'desc' : 'asc' }}
        unfolded={linked?.id}
        expand={m => (
          <>
            <Details m={m} names={names} />
            {canWrite && stateOf(m) !== 'ended' && (
              <div className="button-row">
                <button type="button" className="button" onClick={() => edit(m)}>{t('Edit')}</button>
                <button type="button" className="button" onClick={() => end(m)}>{m.active ? t('End maintenance') : t('Call off maintenance')}</button>
              </div>
            )}
          </>
        )}
        empty={<EmptyState icon="wrench" title={view === 'ended' ? t('No past maintenance') : t('No maintenance planned')} action={view === 'ended' ? undefined : add} />}
      />
      {adding && <MaintenanceForm monitors={monitors.data} onClose={closeAdding} onSaved={async () => { closeAdding(); await list.reload() }} />}
      {editing && <MaintenanceForm key={editing.id} was={all?.find(m => m.id === editing.id) ?? editing} monitors={monitors.data} onClose={closeEditing} onSaved={async () => { closeEditing(); await list.reload() }} onChanged={list.reload} />}
      {confirmDialog}
    </div>
  )
}

function StatePills({ m }: { m: Row }) {
  const { t } = useI18n()
  const state = stateOf(m)
  return (
    <span className="tag-list">
      {state === 'active' ? <span className="pill-status warning">{t('In progress')}</span>
        : state === 'planned' ? <span className="pill-status neutral">{t('Planned')}</span>
          : <span className="pill-status neutral">{m.cancelled ? t('Called off') : t('Past')}</span>}
      {m.by_agent && <span className="pill-status neutral">{t('Announced only')}</span>}
    </span>
  )
}

// when is the time of the occurrence to come, or of the last. Maintenance until ended has no end to show but
// its own, when someone ended it; an end on another day than the start has its date; what was called off
// before it began keeps the time it was planned for.
function when(format: ReturnType<typeof useI18n>['format'], m: Row): string {
  const start = m.next_start ?? m.starts_at
  const end = m.next_start ? m.next_end : m.cancelled ? m.ends_at : m.ended ?? m.ends_at
  if (m.schedule?.strategy === 'manual' && (!m.ended || m.cancelled)) return format.dateTime(m.starts_at)
  return `${format.dateTime(start)} – ${end && sameDay(start, end) ? format.time(end) : format.dateTime(end)}`
}

// Details is the rest of one, under its row.
function Details({ m, names }: { m: Row; names: Map<string, string> }) {
  const { t, format } = useI18n()
  return (
    <dl className="facts">
      {m.description && <div className="fact-wide"><dt>{t('Description')}</dt><dd className="pre-wrap">{m.description}</dd></div>}
      <div>
        <dt>{t('Monitors')}</dt>
        <dd className="mon-names">{m.services.map(s => <Link key={s} href={href('/monitors/' + encodeURIComponent(s))}>{names.get(s) ?? s}</Link>)}</dd>
      </div>
      <div><dt>{t('Repeats')}</dt><dd>{describe(t, m)}</dd></div>
      {m.cancelled && <div><dt>{t('Called off')}</dt><dd>{format.dateTime(m.ended)}</dd></div>}
      <div><dt>{t('Created')}</dt><dd><time dateTime={m.created}>{format.dateTime(m.created)}</time></dd></div>
    </dl>
  )
}

function describe(t: (s: string, v?: Record<string, string | number>) => string, m: Maintenance): string {
  const s = m.schedule
  if (!s || s.strategy === 'once') return t(strategyWords.once)
  const tz = s.timezone ? ' (' + s.timezone + ')' : ''
  switch (s.strategy) {
    case 'interval':
      return t('Every {count} days at {time} for {minutes} min', { count: s.interval_days ?? 1, time: s.start_time ?? '', minutes: s.minutes ?? 0 }) + tz
    case 'weekly':
      return t('Every {days} at {time} for {minutes} min', { days: (s.weekdays ?? []).map(d => t(weekdayWords[d])).join(t(', ')), time: s.start_time ?? '', minutes: s.minutes ?? 0 }) + tz
    case 'monthly':
      return t('On day {days} at {time} for {minutes} min', { days: (s.days_of_month ?? []).map(d => (d === -1 ? t('last') : String(d))).join(t(', ')), time: s.start_time ?? '', minutes: s.minutes ?? 0 }) + tz
    case 'cron':
      return (cronWords(t, s.cron ?? '') ?? s.cron ?? '') + ' · ' + t('{minutes} min', { minutes: s.minutes ?? 0 }) + tz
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

const day = 86400_000

// daysOf reads the days of the month as typed, 1, 15, -1; null when one is none.
function daysOf(text: string): number[] | null {
  const days = text.split(/[,\uff0c]/).map(x => Number(x.trim() || NaN))
  return days.every(d => Number.isInteger(d) && (d === -1 || (d >= 1 && d <= 31))) ? days : null
}

function isTimeZone(name: string): boolean {
  try {
    new Intl.DateTimeFormat('en', { timeZone: name })
    return true
  } catch {
    return false
  }
}

// MaintenanceForm plans maintenance, or changes what was planned (was). What has begun keeps its start, unless a later
// one is given.
function MaintenanceForm({ was, monitors, onClose, onSaved, onChanged }: {
  was?: Row
  monitors?: MonitorList
  onClose: () => void
  onSaved: () => void | Promise<void>
  onChanged?: () => Promise<void> // it is over meanwhile
}) {
  const { t } = useI18n()
  const soon = new Date(Date.now() + 60 * 60 * 1000)
  soon.setMinutes(0, 0, 0)
  const s = was?.schedule
  const began = !!was && Date.parse(was.starts_at) <= Date.now()
  const wasStarts = was && localInput(new Date(was.starts_at))
  const wasEnds = was && localInput(new Date(was.ends_at))
  const draft = useDraft({
    title: was?.title ?? '', description: was?.description ?? '', services: was?.services ?? [], strategy: s?.strategy ?? 'once',
    starts: wasStarts ?? localInput(soon), ends: wasEnds ?? localInput(new Date(soon.getTime() + 60 * 60 * 1000)),
    intervalDays: String(s?.interval_days ?? 7), weekdays: s?.weekdays ?? [0], days: s?.days_of_month?.join(', ') ?? '1', startTime: s?.start_time ?? '02:00',
    minutes: String(s?.minutes ?? 60), cron: s?.cron ?? '0 2 * * 0', timezone: (s?.minutes ? s.timezone || 'UTC' : '') || Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC',
  }, was?.version)
  const { value: { title, description, services, strategy, starts, ends, intervalDays, weekdays, days, startTime, minutes, cron, timezone }, set } = draft
  const [filter, setFilter] = useState('')
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState('')
  const recurring = strategy === 'interval' || strategy === 'weekly' || strategy === 'monthly' || strategy === 'cron'

  // Times left as they were read are sent as they are, seconds and all.
  const startsAt = starts === wasStarts ? was!.starts_at : starts && new Date(starts).toISOString()
  const endsAt = strategy === 'manual' ? '' : ends === wasEnds ? was!.ends_at : ends && new Date(ends).toISOString()

  // wrong says what the API would refuse, in the person's language.
  function wrong(): string {
    const now = Date.now()
    const from = startsAt ? Date.parse(startsAt) : now
    if (began && startsAt && startsAt !== was.starts_at && from <= now) return t('It has begun. Keep its start, or give a later one.')
    if (from - now > 90 * day) return t('It starts within 90 days.')
    if (endsAt && Date.parse(endsAt) <= Math.max(from, now)) return t('Give an end later than the start and than now.')
    if (strategy === 'once' && Date.parse(endsAt) - (began ? from : Math.max(from, now)) > 7 * day) return t('It lasts at most 7 days.')
    if (recurring && endsAt && Date.parse(endsAt) - Math.max(from, now) > 366 * day) return t('It ends within a year.')
    if (strategy === 'weekly' && !weekdays.length) return t('Choose at least one day.')
    if (strategy === 'monthly' && !daysOf(days)) return t('The days are 1 to 31, or -1 for the last.')
    if (strategy === 'cron' && cron.trim().split(/\s+/).length !== 5) return t('A cron expression has five fields, such as 0 2 * * 0.')
    if (recurring && !isTimeZone(timezone.trim())) return t('No time zone is called {name}.', { name: timezone })
    return ''
  }

  async function save(e: FormEvent) {
    e.preventDefault()
    const mistake = wrong()
    setProblem(mistake)
    if (mistake) return
    setBusy(true)
    try {
      const body: Record<string, unknown> = {
        title: title.trim(), description: description.trim() || undefined, services, starts_at: startsAt || undefined, ends_at: endsAt || undefined,
      }
      if (strategy !== 'once') {
        body.schedule = {
          strategy,
          interval_days: strategy === 'interval' ? Number(intervalDays) : undefined,
          weekdays: strategy === 'weekly' ? weekdays : undefined,
          days_of_month: strategy === 'monthly' ? daysOf(days) : undefined,
          start_time: strategy === 'interval' || strategy === 'weekly' || strategy === 'monthly' ? startTime : undefined,
          cron: strategy === 'cron' ? cron.trim() : undefined,
          minutes: recurring ? Number(minutes) : undefined,
          timezone: recurring ? timezone.trim() : undefined,
        }
      }
      await draft.save((_, version) => was ? api.put('/maintenance/' + encodeURIComponent(was.id), { ...body, if_version: version }) : api.post('/maintenance', body))
      toast(was ? t('Maintenance changed') : t('Maintenance planned'))
      await onSaved()
    } catch (err) {
      setProblem(errorText(err))
      if (err instanceof ApiError && err.code === 'maintenance.ended') await onChanged?.()
    } finally {
      setBusy(false)
    }
  }

  const q = filter.trim().toLowerCase()
  const candidates = (monitors?.monitors ?? []).filter(m => !q || m.name.toLowerCase().includes(q) || m.id.includes(q))
  const local = (s: string) => s.replace('T', ' ')
  const labels: Labels<typeof draft.value> = {
    title: t('Title'), description: t('Description'), services: [t('Monitors'), ids => ids.map(id => monitors?.monitors.find(m => m.id === id)?.name ?? id).join(t(', '))],
    strategy: [t('Repeats'), x => t(strategyWords[x] ?? x)], starts: [t('Starts'), local], ends: [t('Ends'), local], intervalDays: t('Every (days)'),
    weekdays: [t('On'), list => list.map(d => t(weekdayWords[d])).join(t(', '))], days: t('Days of the month'), startTime: t('At'), minutes: t('For (minutes)'), cron: t('Cron expression'),
    timezone: t('Time zone'),
  }
  return (
    <Dialog title={was ? t('Edit {name}', { name: was.title }) : t('Add maintenance')} wide onClose={onClose} footer={(
      <>
        <button type="button" className="button" onClick={() => shut(onClose)} disabled={busy}>{t('Cancel')}</button>
        <button type="submit" form="maintenance-form" className="button primary" disabled={busy || !title.trim() || services.length === 0}>{was ? t('Save') : t('Add maintenance')}</button>
      </>
    )}>
      <form id="maintenance-form" className="ws-form" onSubmit={save}>
        <Field label={t('Title')} htmlFor="mw-title" help={t('Shown on the public status pages.')}>
          <input id="mw-title" required maxLength={200} value={title} onChange={e => set({ title: e.target.value })} />
        </Field>
        <Field label={t('Description')} htmlFor="mw-description">
          <textarea id="mw-description" rows={2} value={description} onChange={e => set({ description: e.target.value })} />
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
                  onChange={v => set({ services: v ? [...services, m.id] : services.filter(x => x !== m.id) })} />
              ))}
            </div>
          </div>
        </Field>
        <Field label={t('Repeats')} htmlFor="mw-strategy">
          <select id="mw-strategy" value={strategy} onChange={e => {
            const next = e.target.value
            // Maintenance until ended is in force from now unless a later start is given; the others
            // start at the next hour unless another start is given.
            const from = next === 'manual' && !was ? '' : starts || localInput(soon)
            // One window needs its end; a recurring one runs for a year unless an end is given, so the
            // one-time window's end (an hour from its start) is not kept as the end of every occurrence.
            const until = next === 'once' && (!ends || strategy === 'manual') ? localInput(new Date(Math.max(Date.parse(from), Date.now()) + 60 * 60 * 1000))
              : next !== 'once' && strategy === 'once' ? '' : ends
            set({ strategy: next, starts: from, ends: until })
          }}>
            {Object.keys(strategyWords).map(s => <option key={s} value={s}>{t(strategyWords[s])}</option>)}
          </select>
        </Field>
        <div className="form-row">
          <Field label={strategy === 'once' ? t('Starts') : t('From')} htmlFor="mw-starts" help={strategy === 'manual' && !began ? t('Now when left empty.') : undefined}>
            <input id="mw-starts" type="datetime-local" required={strategy === 'once'} value={starts} onChange={e => set({ starts: e.target.value })} />
          </Field>
          {strategy !== 'manual' && (
            <Field label={strategy === 'once' ? t('Ends') : t('Until')} htmlFor="mw-ends" help={strategy === 'once' ? t('At most 7 days.') : t('A year from now when left empty.')}>
              <input id="mw-ends" type="datetime-local" required={strategy === 'once'} value={ends} onChange={e => set({ ends: e.target.value })} />
            </Field>
          )}
        </div>
        {strategy === 'interval' && (
          <Field label={t('Every (days)')} htmlFor="mw-interval" help={t('Counted from the day it starts: 1 is every day, 14 every other week.')}>
            <input id="mw-interval" type="number" min={1} max={365} required value={intervalDays} onChange={e => set({ intervalDays: e.target.value })} />
          </Field>
        )}
        {strategy === 'weekly' && (
          <Field label={t('On')}>
            <div className="mon-weekdays">
              {weekdayWords.map((w, i) => (
                <Check key={i} label={t(w)} checked={weekdays.includes(i)} onChange={v => set({ weekdays: v ? [...weekdays, i].sort() : weekdays.filter(x => x !== i) })} />
              ))}
            </div>
          </Field>
        )}
        {strategy === 'monthly' && (
          <Field label={t('Days of the month')} htmlFor="mw-days" help={t('Comma-separated, 1 to 31, or -1 for the last day.')}>
            <input id="mw-days" value={days} onChange={e => set({ days: e.target.value })} />
          </Field>
        )}
        {strategy === 'cron' && (
          <Field label={t('Cron expression')} htmlFor="mw-cron" help={t('Minute, hour, day of month, month and day of week.')}>
            <input id="mw-cron" className="mono" value={cron} spellCheck={false} onChange={e => set({ cron: e.target.value })} />
          </Field>
        )}
        {recurring && (
          <div className="form-row">
            {strategy !== 'cron' && (
              <Field label={t('At')} htmlFor="mw-time"><input id="mw-time" type="time" required value={startTime} onChange={e => set({ startTime: e.target.value })} /></Field>
            )}
            <Field label={t('For (minutes)')} htmlFor="mw-minutes"><input id="mw-minutes" type="number" min={1} max={10080} required value={minutes} onChange={e => set({ minutes: e.target.value })} /></Field>
            <Field label={t('Time zone')} htmlFor="mw-tz"><input id="mw-tz" value={timezone} spellCheck={false} onChange={e => set({ timezone: e.target.value })} /></Field>
          </div>
        )}
        {was?.by_agent && <p className="form-field-help">{t('Saved by you, it keeps its monitors quiet while it lasts.')}</p>}
        <FormProblem draft={draft} labels={labels} error={problem} />
      </form>
    </Dialog>
  )
}
