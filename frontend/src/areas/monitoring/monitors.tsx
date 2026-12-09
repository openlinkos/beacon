// Monitors: Uptime Kuma's two panes. The list on the left (search, state chips, tag and type filters,
// the last checks of each as a heartbeat bar, bulk pause, resume and remove, each group's monitors
// folded under it), down and degraded first, then pending, not yet checked, up, in maintenance and
// paused, by name within each; the selected
// monitor on the right (its state, stat cards, heartbeat bar, response times by location, each
// location's latest result, its changes of state, maintenance and status pages). The address carries
// the selection (/monitors/shop) and the filters (?status=down&tag=env:prod&type=http&q=shop). REST:
// /monitors (by name, as it has always been), /tags.
import { useMemo, useState } from 'react'
import type { CSSProperties } from 'react'
import { Icon } from '../../icons'
import { api, ApiError, errorText, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { href, navigate, setQuery } from '../../lib/router'
import { useCan } from '../../lib/session'
import { Chart, EmptyState, HeartbeatBar, Menu, Mono, SkeletonRows, StatCard, copyText, toast, useConfirm } from '../../ui'
import type { MenuItem } from '../../ui'
import {
  beatStatus, byState, Chips, locationName, monitorTypes, ms, percent, reasonText, Screenshots, serviceSummary, severityWords, statuses, StatusPill,
  statusWord, Tags, typeWords, useLocations,
} from './shared'
import { regionWords } from './shared'
import type { Beat, Maintenance, MonitorEvent, MonitorItem, MonitorList, Location, Screenshot, TagView } from './shared'

export type Detail = MonitorItem & {
  stats: Stats
  location_results: LocationResult[]
  events: MonitorEvent[]
  maintenance: Maintenance[]
  status_pages: { name: string; title: string }[]
  screenshots?: Screenshot[]
}

type LocationRow = {
  location: string
  status: string
  at?: string
  latency_ms?: number
  reason?: string
  message?: string
  http_status?: number
  failures?: number
  cert_expires_at?: string
}

export type LocationResult = LocationRow & { name?: string; region?: string }

type Stats = {
  uptime_24h?: number
  uptime_30d?: number
  uptime_1y?: number
  avg_latency_24h_ms?: number
  latency_ms?: number
  cert_expires_at?: string
  cert_days_left?: number
  domain_expires_at?: string
  domain_days_left?: number
  checks_24h: number
  down_checks_24h: number
  last_push?: string
  expected_locations: number
  reporting_locations: number
}

type ResponseTimes = { range: string; step_seconds: number; source: string; series: { location: string; points: [number, number][] }[] }

const ranges = ['1h', '3h', '6h', '24h', '7d'] as const

// legendColours are the chart's colours, in its order (ui/chart-uplot.tsx).
const legendColours = ['--accent', '--success', '--warning', '--danger', '--info', '--ember']

export function MonitorsPage({ selected, query }: { selected?: string; query: URLSearchParams }) {
  const { t } = useI18n()
  const canWrite = useCan('config:write')
  const status = query.get('status') ?? ''
  const tag = query.get('tag') ?? ''
  const type = query.get('type') ?? ''
  const q = query.get('q') ?? ''
  const list = useResource<MonitorList>('/monitors', { interval: 15_000, query: { beats: 30 } })
  const tags = useResource<{ tags: TagView[] }>('/tags')
  const colours = useMemo(() => new Map((tags.data?.tags ?? []).map(x => [x.name, x.color])), [tags.data])
  const { locations } = useLocations()
  const [picking, setPicking] = useState<string[] | null>(null)
  const [confirm, confirmDialog] = useConfirm()

  const all = list.data?.monitors ?? []
  const names = useMemo(() => new Map((list.data?.monitors ?? []).map(m => [m.id, m.name])), [list.data])
  const needle = q.trim().toLowerCase()
  const [tagName, tagValue] = tag.split(':')
  const matches = status || tag || type || needle ? (m: MonitorItem) =>
    (!status || m.state.status === status)
    && (!tag || (m.tags ?? []).some(x => x.name === tagName && (tagValue === undefined || x.value === tagValue)))
    && (!type || m.type === type)
    && (!needle || [m.id, m.name, m.target ?? '', m.description ?? ''].some(s => s.toLowerCase().includes(needle)))
    : null
  const [opened, setOpened] = useState(readOpenGroups)
  const rows = listRows(all, matches, opened, selected)
  const fold = (id: string) => setOpened(prev => {
    const next = new Set(prev)
    if (!next.delete(id)) next.add(id)
    writeOpenGroups(next)
    return next
  })
  const nested = all.some(m => m.type === 'group')
  const membersOf = useMemo(() => {
    const out = new Map<string, MonitorItem[]>()
    for (const m of all) if (m.parent) out.set(m.parent, [...(out.get(m.parent) ?? []), m])
    return out
  }, [all])
  const typeCounts = new Map<string, number>()
  for (const m of all) typeCounts.set(m.type, (typeCounts.get(m.type) ?? 0) + 1)

  const open = (id: string) => navigate(href('/monitors/' + encodeURIComponent(id)) + location.search)
  const add = canWrite && (
    <button type="button" className="button primary" onClick={() => navigate(href('/monitors/new'))}>
      <Icon name="plus" size="xs" />
      <span>{t('Add monitor')}</span>
    </button>
  )

  async function bulk(action: 'pause' | 'resume' | 'delete', ids: string[]) {
    const run = async () => {
      await api.post('/monitors/bulk', { action, ids })
      toast(action === 'pause' ? t('{count} monitors paused', { count: ids.length })
        : action === 'resume' ? t('{count} monitors resumed', { count: ids.length })
          : t('{count} monitors removed', { count: ids.length }))
      setPicking(null)
      if (action === 'delete' && selected && ids.includes(selected)) navigate(href('/monitors'))
      await list.reload()
    }
    if (action !== 'delete') {
      try { await run() } catch (err) { toast(errorText(err), 'danger') }
      return
    }
    confirm({
      title: t('Remove {count} monitors?', { count: ids.length }),
      consequence: t('The probes stop checking them and their alerts resolve. The change is kept in the configuration history and can be reverted.'),
      confirmLabel: t('Remove monitors'),
      run,
    })
  }

  const counts = list.data?.counts ?? {}
  const chipOptions = [
    { value: '', label: t('All'), count: list.data?.total },
    ...statuses.filter(s => counts[s]).map(s => ({ value: s, label: t(statusWord(s)), count: counts[s] })),
  ]

  return (
    <div className="mon-page" data-open={selected ? 'true' : undefined}>
      <div className="mon-layout">
        <section className="mon-list" aria-label={t('Monitors')}>
          <div className="mon-list-head">
            <div className="mon-list-title">
              <h1>{t('Monitors')}</h1>
              {add}
            </div>
            <label className="search-input-wrap">
              <Icon name="search" size="xs" />
              <input
                type="search"
                value={q}
                placeholder={t('Search monitors')}
                aria-label={t('Search monitors')}
                data-page-search="true"
                onChange={e => setQuery({ q: e.target.value })}
              />
            </label>
            <Chips label={t('State')} value={status} options={chipOptions} onChange={v => setQuery({ status: v })} />
            <div className="mon-filters">
              {(tags.data?.tags.length ?? 0) > 0 && (
                <select className="mon-tag-filter" value={tag} aria-label={t('Tag')} onChange={e => setQuery({ tag: e.target.value })}>
                  <option value="">{t('Every tag')}</option>
                  {tags.data!.tags.map(x => <option key={x.name} value={x.name}>{x.name} ({x.monitors})</option>)}
                </select>
              )}
              {(typeCounts.size > 1 || type) && (
                <select className="mon-tag-filter" value={type} aria-label={t('Type')} onChange={e => setQuery({ type: e.target.value })}>
                  <option value="">{t('Every type')}</option>
                  {monitorTypes.filter(x => typeCounts.has(x) || x === type).map(x => (
                    <option key={x} value={x}>{t(typeWords[x])} ({typeCounts.get(x) ?? 0})</option>
                  ))}
                </select>
              )}
            </div>
            {canWrite && all.length > 0 && (
              picking === null
                ? <button type="button" className="button btn-sm" onClick={() => setPicking([])}>{t('Select')}</button>
                : (
                  <div className="mon-bulk" role="toolbar" aria-label={t('Selected monitors')}>
                    <span className="muted-text">{t('{count} selected', { count: picking.length })}</span>
                    <button type="button" className="button btn-sm" disabled={!picking.length} onClick={() => void bulk('pause', picking)}>{t('Pause')}</button>
                    <button type="button" className="button btn-sm" disabled={!picking.length} onClick={() => void bulk('resume', picking)}>{t('Resume')}</button>
                    <button type="button" className="button btn-sm danger" disabled={!picking.length} onClick={() => void bulk('delete', picking)}>{t('Remove')}</button>
                    <button type="button" className="button btn-sm" onClick={() => setPicking(null)}>{t('Done')}</button>
                  </div>
                )
            )}
          </div>
          {list.error && <p className="operation-error">{errorText(list.error)}</p>}
          {list.loading ? <SkeletonRows rows={8} /> : (
            all.length === 0
              ? <EmptyState icon="activity" title={t('No monitors yet')} action={add}>{t('A monitor checks a website, a port, a name or a job from every probe location, and alerts when they agree it is down.')}</EmptyState>
              : (
                <ul className="mon-rows">
                  {rows.map(({ m, depth, members, open: unfolded }) => (
                    <MonitorRow
                      key={m.id}
                      m={m}
                      depth={depth}
                      members={m.type === 'group' ? membersOf.get(m.id) ?? [] : undefined}
                      fold={!nested ? undefined : members ? { open: unfolded, fixed: matches !== null, onToggle: () => fold(m.id) } : null}
                      active={m.id === selected}
                      colours={colours}
                      locations={locations}
                      picked={picking?.includes(m.id)}
                      onPick={picking === null ? undefined : on => setPicking(p => (on ? [...(p ?? []), m.id] : (p ?? []).filter(x => x !== m.id)))}
                      onOpen={() => open(m.id)}
                    />
                  ))}
                  {rows.length === 0 && <li className="muted-text mon-none">{t('No monitor matches.')}</li>}
                </ul>
              )
          )}
        </section>
        <section className="mon-detail">
          {selected
            ? <MonitorDetail key={selected} id={selected} colours={colours} names={names} members={all.filter(x => x.parent === selected)}
              onChanged={() => void list.reload()} />
            : <MonitorsSummary list={list.data} />}
        </section>
      </div>
      {confirmDialog}
    </div>
  )
}

type ListRow = { m: MonitorItem; depth: number; members: number; open: boolean }

// listRows lays the monitors out as the list shows them, as Uptime Kuma nests them: each group's monitors
// under it, by state, the group folded unless it was opened or holds the selected monitor. With a filter
// or a search (matches), what it finds is shown within its groups, opened, and nothing else.
function listRows(all: MonitorItem[], matches: ((m: MonitorItem) => boolean) | null, opened: Set<string>, selected?: string): ListRow[] {
  const byId = new Map(all.map(m => [m.id, m]))
  const under = new Map<string, MonitorItem[]>()
  for (const m of all) {
    const parent = m.parent && byId.has(m.parent) ? m.parent : ''
    under.set(parent, [...(under.get(parent) ?? []), m])
  }
  const kept = new Map<string, boolean>() // with a filter: it matches, or a monitor under it does
  const keep = (m: MonitorItem, seen: Set<string>): boolean => {
    if (!matches) return true
    if (!kept.has(m.id)) {
      const inner = new Set(seen).add(m.id)
      kept.set(m.id, matches(m) || (under.get(m.id) ?? []).some(c => !inner.has(c.id) && keep(c, inner)))
    }
    return kept.get(m.id)!
  }
  const holding = new Set<string>() // the groups above the selected monitor
  for (let p = selected ? byId.get(selected)?.parent : undefined; p && !holding.has(p); p = byId.get(p)?.parent) holding.add(p)
  const out: ListRow[] = []
  const walk = (parent: string, depth: number, seen: Set<string>) => {
    for (const m of (under.get(parent) ?? []).filter(x => !seen.has(x.id) && keep(x, seen)).sort(byState)) {
      const inner = new Set(seen).add(m.id)
      const members = (under.get(m.id) ?? []).filter(c => !inner.has(c.id) && keep(c, inner)).length
      const open = members > 0 && (matches !== null || opened.has(m.id) || holding.has(m.id))
      out.push({ m, depth, members, open })
      if (open) walk(m.id, depth + 1, inner)
    }
  }
  walk('', 0, new Set())
  return out
}

// The groups the person opened in the list, kept in this browser; a group is folded until opened.
const openGroupsKey = 'beacon.monitors.open-groups'

function readOpenGroups(): Set<string> {
  try {
    const ids = JSON.parse(localStorage.getItem(openGroupsKey) ?? '[]') as unknown
    return new Set(Array.isArray(ids) ? ids.filter((x): x is string => typeof x === 'string') : [])
  } catch {
    return new Set()
  }
}

function writeOpenGroups(ids: Set<string>) {
  try {
    localStorage.setItem(openGroupsKey, JSON.stringify([...ids]))
  } catch {
    // not kept; the list still folds now
  }
}

// MonitorRow is one monitor in the list, indented by its depth among groups. fold is a group's control
// (fixed open while a filter shows what it found in it), null a monitor's place for one beside groups,
// and undefined where no monitor is a group. A group's row counts its monitors up and down (members), as
// a monitor's names its target, and has its own heartbeat bar.
function MonitorRow({ m, depth, members, fold, active, colours, locations, picked, onPick, onOpen }: {
  m: MonitorItem
  depth: number
  members?: MonitorItem[]
  fold?: { open: boolean; fixed: boolean; onToggle: () => void } | null
  active: boolean
  colours: Map<string, string>
  locations: Location[]
  picked?: boolean
  onPick?: (on: boolean) => void
  onOpen: () => void
}) {
  const { t, format } = useI18n()
  const beats = (m.state.beats ?? []).map(b => ({ status: beatStatus(b), time: b.at, tip: beatTip(t, format, locations, b) }))
  return (
    <li className="mon-row" aria-current={active ? 'true' : undefined} data-status={m.state.status} style={depth ? { '--depth': depth } as CSSProperties : undefined}>
      {onPick && (
        <input type="checkbox" className="mon-pick" checked={!!picked} aria-label={t('Select {name}', { name: m.name })} onChange={e => onPick(e.target.checked)} />
      )}
      {fold === null && <span className="mon-fold" aria-hidden="true" />}
      {fold && (
        <button type="button" className="mon-fold" aria-expanded={fold.open} disabled={fold.fixed} onClick={fold.onToggle}
          aria-label={fold.open ? t('Collapse {name}', { name: m.name }) : t('Expand {name}', { name: m.name })}>
          <Icon name={fold.open ? 'chevron-down' : 'chevron-right'} size="xs" />
        </button>
      )}
      <button type="button" className="mon-row-main" onClick={onOpen}>
        <span className="mon-row-top">
          <span className="mon-uptime" data-status={m.state.status}>{percent(format, m.state.uptime_24h)}</span>
          <span className="mon-row-name">
            <strong>{m.name}</strong>
            <small>{members ? memberCounts(t, members) : m.target || t(typeWords[m.type])}</small>
          </span>
        </span>
        {m.tags?.length ? <Tags tags={m.tags} colours={colours} /> : null}
        <HeartbeatBar beats={beats} max={30} />
      </button>
    </li>
  )
}

// memberCounts says how many of a group's monitors are up and how many down: 2 of 3 up · 1 down.
function memberCounts(t: (s: string, v?: Record<string, string | number>) => string, members: MonitorItem[]): string {
  if (!members.length) return t('No monitors yet')
  const up = members.filter(x => x.state.status === 'up').length
  const down = members.filter(x => x.state.status === 'down' || x.state.status === 'degraded').length
  return [t('{up} of {total} up', { up, total: members.length }), down ? t('{count} down', { count: down }) : ''].filter(Boolean).join(' · ')
}

function beatTip(t: (s: string, v?: Record<string, string | number>) => string, format: { dateTime: (d: string) => string; number: (n: number) => string },
  locations: Location[], b: Beat): string {
  const parts = [format.dateTime(b.at), t(statusWord(b.status))]
  if (b.location) parts.push(locationName(locations, b.location))
  if (b.latency_ms !== undefined) parts.push(ms(format, b.latency_ms))
  if (b.reason) parts.push(reasonText(t, b.reason))
  if (b.message) parts.push(b.message)
  if (b.players) parts.push(t('{online} of {max} players', { online: format.number(b.players.online), max: format.number(b.players.max) }))
  if (b.path) parts.push(b.path === 'direct' ? t('direct') : t('relayed'))
  return parts.join(' · ')
}

// whereName names where a failure is: a probe location, or a group's monitor.
function whereName(locations: Location[], names: Map<string, string> | undefined, id: string): string {
  const name = locationName(locations, id)
  return name === id ? names?.get(id) ?? id : name
}

// MonitorsSummary fills the right pane when no monitor is chosen: the counts and the latest changes.
function MonitorsSummary({ list }: { list?: MonitorList }) {
  const { t, format } = useI18n()
  const events = useResource<{ events: MonitorEvent[] }>('/monitors/events', { interval: 30_000, query: { limit: 20 } })
  if (!list) return <SkeletonRows rows={4} />
  const c = list.counts
  const names = new Map(list.monitors.map(m => [m.id, m.name]))
  return (
    <div className="mon-summary">
      <div className="stat-row">
        <StatCard label={t('Up')} value={c.up ?? 0} tone="success" />
        <StatCard label={t('Down')} value={(c.down ?? 0) + (c.degraded ?? 0)} tone={(c.down ?? 0) + (c.degraded ?? 0) ? 'danger' : undefined} />
        <StatCard label={t('Maintenance')} value={c.maintenance ?? 0} />
        <StatCard label={t('Paused')} value={c.paused ?? 0} />
      </div>
      <h2 className="mon-section-title">{t('Latest changes')}</h2>
      <EventList events={events.data?.events} names={names} format={format} />
    </div>
  )
}

export function EventList({ events, names, format }: {
  events?: MonitorEvent[]
  names?: Map<string, string>
  format: { dateTime: (d: string) => string; duration: (ms: number) => string; relative: (d: string) => string }
}) {
  const { t } = useI18n()
  const { locations } = useLocations()
  if (!events) return <SkeletonRows rows={3} />
  if (!events.length) return <p className="muted-text">{t('No changes of state yet.')}</p>
  return (
    <ul className="mon-events">
      {events.map((e, i) => (
        <li key={i}>
          <StatusPill status={e.status} />
          <span className="mon-event-text">
            {e.monitor && names && (
              <a href={href('/monitors/' + encodeURIComponent(e.monitor))} onClick={ev => { ev.preventDefault(); navigate(href('/monitors/' + encodeURIComponent(e.monitor!))) }}>
                {names.get(e.monitor) ?? e.monitor}
              </a>
            )}
            <span>{[reasonText(t, e.reason), e.locations?.length ? e.locations.map(l => whereName(locations, names, l)).join(', ') : ''].filter(Boolean).join(' · ')}</span>
            {e.duration_seconds && e.duration_seconds >= 1 ? <small className="muted-text">{t('after {duration} {state}', { duration: format.duration(e.duration_seconds * 1000), state: t(statusWord(e.previous ?? '')) })}</small> : null}
          </span>
          <time dateTime={e.at} title={format.dateTime(e.at)}>{format.relative(e.at)}</time>
        </li>
      ))}
    </ul>
  )
}

function MonitorDetail({ id, colours, names, members, onChanged }: {
  id: string
  colours: Map<string, string>
  names: Map<string, string>
  members: MonitorItem[] // a group's monitors
  onChanged: () => void
}) {
  const { t, format } = useI18n()
  const canWrite = useCan('config:write')
  const canProbe = useCan('alerts:write')
  const d = useResource<Detail>('/monitors/' + encodeURIComponent(id), { interval: 15_000, query: { beats: 100 } })
  const { locations } = useLocations()
  const [range, setRange] = useState<(typeof ranges)[number]>('24h')
  const rt = useResource<{ response_time: ResponseTimes }>('/monitors/' + encodeURIComponent(id) + '/stats', { interval: 60_000, query: { range } })
  const [confirm, confirmDialog] = useConfirm()
  const [push, setPush] = useState<string>('')
  const [busy, setBusy] = useState(false)

  if (d.error) {
    return (
      <EmptyState icon="search" title={d.error.code === 'monitor.not_found' ? t('There is no monitor called {name}.', { name: id }) : t('The monitor could not be read.')}>
        {errorText(d.error)}
      </EmptyState>
    )
  }
  if (!d.data) return <SkeletonRows rows={8} />
  const m = d.data
  const path = '/monitors/' + encodeURIComponent(m.id)

  async function act(fn: () => Promise<unknown>, done: string) {
    setBusy(true)
    try {
      await fn()
      toast(done)
      await d.reload()
      onChanged()
    } catch (err) {
      toast(errorText(err), 'danger')
    } finally {
      setBusy(false)
    }
  }

  async function probe() {
    setBusy(true)
    try {
      const out = await api.post<{ summary: string }>('/probe-now', { service: m.id })
      toast(out.summary || t('Checked again'))
      await d.reload()
    } catch (err) {
      toast(err instanceof ApiError && err.code === 'probe.busy' ? t('A check is already running; try again shortly.') : errorText(err), 'danger')
    } finally {
      setBusy(false)
    }
  }

  const menu: MenuItem[] = []
  if (canWrite) {
    menu.push({
      label: t('Clone'), icon: 'copy', onSelect: () => void act(async () => {
        const out = await api.post<{ monitor: { id: string } }>(path + '/clone', {})
        navigate(href('/monitors/' + encodeURIComponent(out.monitor.id) + '/edit'))
      }, t('Monitor cloned')),
    })
    if (m.type === 'push') {
      menu.push({
        label: t('New push token'), icon: 'key-round', onSelect: () => confirm({
          title: t('Make a new push token for {name}?', { name: m.name }),
          consequence: t('The old token stops working at once: the job must use the new address.'),
          confirmLabel: t('Make new token'),
          danger: false,
          run: async () => {
            const out = await api.post<{ push_path: string }>(path + '/push-token')
            setPush(out.push_path)
            await d.reload()
          },
        }),
      })
    }
    menu.push({
      label: t('Clear statistics'), icon: 'history', danger: true, onSelect: () => confirm({
        title: t('Clear the statistics of {name}?', { name: m.name }),
        consequence: t('Its uptime over 24 hours, 30 days and a year, its latest checks and its changes of state start again from nothing. Its state now and its alerts stay, and so do the probes\' results in VictoriaMetrics, which the response-time chart and the status pages read. This cannot be undone.'),
        confirmLabel: t('Clear statistics'),
        run: async () => {
          await api.del(path + '/stats')
          toast(t('Statistics of {name} cleared', { name: m.name }))
          await d.reload()
          onChanged()
        },
      }),
    })
    menu.push({
      label: t('Remove'), icon: 'trash', danger: true, onSelect: () => confirm({
        title: t('Remove the monitor {name}?', { name: m.name }),
        consequence: t('The probes stop checking it and its alerts resolve. The change is kept in the configuration history and can be reverted.'),
        confirmLabel: t('Remove monitor'),
        run: async () => {
          await api.del(path)
          toast(t('Monitor {name} removed', { name: m.name }))
          onChanged()
          navigate(href('/monitors'))
        },
      }),
    })
  }

  const beats = (m.state.beats ?? []).map(b => ({ status: beatStatus(b), time: b.at, tip: beatTip(t, format, locations, b) }))
  const st = m.stats
  const series = rt.data?.response_time.series ?? []
  const ranged = chartData(series)
  // A new monitor's range has one point or none yet (a 24-hour range has one every 15 minutes): until
  // it has more, the chart draws the latest checks, as their bar shows them.
  const latest = ranged.times.length > 1 || rt.loading ? null : chartData(beatSeries(m.state.beats ?? []))
  const chart = latest && latest.times.length > 1 ? latest : ranged
  const meta = [t(typeWords[m.type]), ...serviceSummary(t, m), t('every {interval}', { interval: format.duration(m.interval * 1000) }),
    t(severityWords[m.severity] ?? m.severity)]

  return (
    <article className="mon-monitor">
      <header className="mon-head">
        <button type="button" className="icon-button mon-back" onClick={() => navigate(href('/monitors') + location.search)} aria-label={t('Back to the list')}>
          <Icon name="arrow-left" size="sm" />
        </button>
        <div className="mon-head-title">
          <h2>{m.name}</h2>
          <div className="mon-head-meta">
            <StatusPill status={m.state.status} />
            {m.target && <Mono copy={s => void copyText(s, t('Copied'))}>{m.target}</Mono>}
            <span className="muted-text">{meta.join(' · ')}</span>
          </div>
          <Tags tags={m.tags} colours={colours} />
          {m.description && <p className="muted-text">{m.description}</p>}
        </div>
        <div className="mon-head-actions">
          {canProbe && m.type !== 'push' && m.type !== 'group' && !m.paused && (
            <button type="button" className="button" disabled={busy} onClick={() => void probe()}>
              <Icon name="refresh-cw" size="xs" />
              <span>{t('Check now')}</span>
            </button>
          )}
          {canWrite && (
            <button type="button" className="button" disabled={busy}
              onClick={() => void act(() => api.post(path + (m.paused ? '/resume' : '/pause')), m.paused ? t('Monitor resumed') : t('Monitor paused'))}>
              <Icon name={m.paused ? 'play' : 'pause'} size="xs" />
              <span>{m.paused ? t('Resume') : t('Pause')}</span>
            </button>
          )}
          {canWrite && (
            <button type="button" className="button" onClick={() => navigate(href(path + '/edit'))}>
              <Icon name="edit" size="xs" />
              <span>{t('Edit')}</span>
            </button>
          )}
          {menu.length > 0 && <Menu items={menu} label={t('More actions for {name}', { name: m.name })} />}
        </div>
      </header>

      {m.state.status !== 'up' && m.state.reason && (
        <p className="mon-reason" data-status={m.state.status}>
          <Icon name="circle-alert" size="xs" />
          <span>
            {reasonText(t, m.state.reason)}
            {m.state.failing?.length ? ' · ' + t('from {locations}', { locations: m.state.failing.map(l => whereName(locations, names, l)).join(', ') }) : ''}
            {m.state.since ? ' · ' + t('since {when}', { when: format.dateTime(m.state.since) }) : ''}
          </span>
        </p>
      )}

      <section className="mon-card">
        <HeartbeatBar beats={beats} max={100} />
        <div className="mon-beat-foot muted-text">
          <span>{m.state.last_check ? t('Last check {when}', { when: format.relative(m.state.last_check) }) : t('No check yet')}</span>
          {m.type === 'group'
            ? <span>{memberCounts(t, members)}</span>
            : m.type !== 'push' && <span>{t('{reporting} of {expected} locations reporting', { reporting: st.reporting_locations, expected: st.expected_locations })}</span>}
        </div>
      </section>

      <div className="stat-row">
        {m.type !== 'group' && <StatCard label={t('Response')} {...msCard(format, st.latency_ms ?? m.state.latency_ms)} hint={t('Current')} />}
        {m.type !== 'group' && <StatCard label={t('Average response')} {...msCard(format, st.avg_latency_24h_ms)} hint={t('24 hours')} />}
        <StatCard label={t('Uptime')} value={percent(format, st.uptime_24h)} hint={t('24 hours')} tone={uptimeTone(st.uptime_24h)} />
        <StatCard label={t('Uptime')} value={percent(format, st.uptime_30d)} hint={t('30 days')} tone={uptimeTone(st.uptime_30d)} />
        <StatCard label={t('Uptime')} value={percent(format, st.uptime_1y)} hint={t('1 year')} tone={uptimeTone(st.uptime_1y)} />
        {st.cert_days_left !== undefined && (
          <StatCard label={t('Certificate')} value={st.cert_days_left} unit={t('days')} hint={format.date(st.cert_expires_at)} tone={st.cert_days_left < 14 ? 'warning' : undefined} />
        )}
        {st.domain_days_left !== undefined && (
          <StatCard label={t('Domain')} value={st.domain_days_left} unit={t('days')} hint={format.date(st.domain_expires_at)} tone={st.domain_days_left < 30 ? 'warning' : undefined} />
        )}
      </div>

      {m.type === 'group' && (
        <section className="mon-card">
          <h3 className="mon-section-title">{t('Monitors in the group')}</h3>
          <GroupMembers members={members} query={location.search} />
        </section>
      )}

      {m.type === 'push' && (
        <section className="mon-card">
          <h3 className="mon-section-title">{t('Push address')}</h3>
          {push
            ? (
              <>
                <Mono copy={s => void copyText(s, t('Copied'), true)}>{push}</Mono>
                <p className="muted-text">{t('Shown once. The job calls this path on the gateway (port 17006) with GET or POST; add ?status=down&msg=… to report a failure.')}</p>
              </>
            )
            : <p className="muted-text">{m.has_push_token ? t('The job reports to /api/v1/push/<token> on the gateway. The token was shown once; make a new one if it is lost.') : t('No push token yet: make one from the actions menu.')}</p>}
          <LastPush m={m} />
        </section>
      )}

      {m.type !== 'push' && m.type !== 'group' && (
        <section className="mon-card">
          <div className="mon-card-head">
            <h3 className="mon-section-title">{t('Response time')}</h3>
            <div className="button-group" role="group" aria-label={t('Range')}>
              {ranges.map(r => (
                <button key={r} type="button" className="button btn-sm" aria-pressed={r === range} onClick={() => setRange(r)}>{r}</button>
              ))}
            </div>
          </div>
          {chart.times.length > 1
            ? (
              <>
                {chart === latest && <p className="muted-text">{t('The latest checks, until this range has more.')}</p>}
                <Chart label={t('Response time by location')} times={chart.times} series={chart.series.map(s => ({ ...s, label: locationName(locations, s.label) }))} format={v => format.number(v < 10 ? Math.round(v * 10) / 10 : Math.round(v)) + ' ms'} />
                <ul className="mon-legend" aria-hidden="true">
                  {chart.series.map((s, i) => <li key={s.label} style={{ ['--swatch' as string]: `var(${legendColours[i % legendColours.length]})` }}>{locationName(locations, s.label)}</li>)}
                </ul>
              </>
            )
            : <p className="muted-text mon-chart-empty">{rt.loading ? t('Loading…') : t('No response times in this range yet.')}</p>}
        </section>
      )}

      {m.type === 'browser' && (
        <section className="mon-card">
          <h3 className="mon-section-title">{t('What the browser saw')}</h3>
          {m.screenshots?.length
            ? <Screenshots shots={m.screenshots} locations={locations} />
            : <p className="muted-text">{t('No screenshot yet. A probe keeps one when a check fails, every five minutes while it keeps failing, and when it passes again, then every hour.')}</p>}
        </section>
      )}

      {m.type !== 'push' && m.location_results.length > 0 && (
        <section className="mon-card">
          <h3 className="mon-section-title">{t('Locations')}</h3>
          <LocationTable rows={m.location_results} locations={locations} upsideDown={m.upside_down} />
        </section>
      )}

      <section className="mon-card">
        <h3 className="mon-section-title">{t('Changes of state')}</h3>
        <EventList events={m.events} names={m.type === 'group' ? names : undefined} format={format} />
      </section>

      {(m.maintenance.length > 0 || m.status_pages.length > 0) && (
        <section className="mon-card mon-facts">
          {m.maintenance.length > 0 && (
            <div>
              <h3 className="mon-section-title">{t('Maintenance')}</h3>
              <ul className="mon-plain">
                {m.maintenance.map(w => (
                  <li key={w.id}>
                    <a href={href('/maintenance')} onClick={e => { e.preventDefault(); navigate(href('/maintenance')) }}>{w.title}</a>
                    <small className="muted-text"> {format.dateTime(w.starts_at)} – {format.dateTime(w.ends_at)}</small>
                  </li>
                ))}
              </ul>
            </div>
          )}
          {m.status_pages.length > 0 && (
            <div>
              <h3 className="mon-section-title">{t('Status pages')}</h3>
              <ul className="mon-plain">
                {m.status_pages.map(p => (
                  <li key={p.name}>
                    <a href={href('/status-pages/' + encodeURIComponent(p.name))} onClick={e => { e.preventDefault(); navigate(href('/status-pages/' + encodeURIComponent(p.name))) }}>{p.title || p.name}</a>
                  </li>
                ))}
              </ul>
            </div>
          )}
        </section>
      )}
      {confirmDialog}
    </article>
  )
}

function uptimeTone(v?: number) {
  if (v === undefined) return undefined
  return v >= 0.999 ? 'success' as const : v < 0.99 ? 'danger' as const : 'warning' as const
}

// beatSeries are the latest checks' response times by location, oldest first, as the chart takes them.
function beatSeries(beats: Beat[]): ResponseTimes['series'] {
  const by = new Map<string, [number, number][]>()
  for (const b of beats) {
    if (b.latency_ms === undefined || !b.location) continue
    by.set(b.location, [...(by.get(b.location) ?? []), [Math.round(Date.parse(b.at) / 1000), b.latency_ms]])
  }
  return [...by.entries()].sort(([a], [b]) => a.localeCompare(b)).map(([location, points]) => ({ location, points: points.sort((a, b) => a[0] - b[0]) }))
}

// msCard is a response time as a stat card shows it: the number, and its unit apart.
function msCard(fmt: { number: (n: number) => string }, v?: number | null): { value: string; unit?: string } {
  return v === undefined || v === null ? { value: '–' } : { value: fmt.number(Math.round(v)), unit: 'ms' }
}

// chartData aligns the locations' points on one time axis, leaving gaps where one has none.
function chartData(series: ResponseTimes['series']) {
  const times = [...new Set(series.flatMap(s => s.points.map(p => p[0])))].sort((a, b) => a - b)
  const index = new Map(times.map((x, i) => [x, i]))
  return {
    times,
    series: series.map(s => {
      const values: (number | null)[] = times.map(() => null)
      for (const [x, y] of s.points) values[index.get(x)!] = y
      return { label: s.location, values }
    }),
  }
}

// GroupMembers lists a group's monitors, the worst first, each with its state and why it fails; query
// is kept in the links to them (the list's filters).
export function GroupMembers({ members, query = '' }: { members: MonitorItem[]; query?: string }) {
  const { t } = useI18n()
  if (!members.length) return <p className="muted-text">{t('No monitor is in the group yet. Choose the group under Group in a monitor’s form.')}</p>
  return (
    <ul className="mon-plain">
      {[...members].sort(byState).map(x => (
        <li key={x.id}>
          <StatusPill status={x.state.status} />
          <a href={href('/monitors/' + encodeURIComponent(x.id))} onClick={e => { e.preventDefault(); navigate(href('/monitors/' + encodeURIComponent(x.id)) + query) }}>{x.name}</a>
          {x.state.status !== 'up' && x.state.reason ? <small className="muted-text">{reasonText(t, x.state.reason)}</small> : null}
        </li>
      ))}
    </ul>
  )
}

// LastPush says a push monitor's last push and what its job reported with it: up or down, why, what it
// said and how long it took.
export function LastPush({ m }: { m: Detail }) {
  const { t, format } = useI18n()
  const r = m.location_results.find(x => x.location === '')
  if (!r?.at) return <p className="muted-text">{t('No push yet.')}</p>
  return (
    <p className="mon-head-meta">
      <StatusPill status={r.status} />
      <time dateTime={r.at} title={format.dateTime(r.at)}>{t('Last push {when}', { when: format.relative(r.at) })}</time>
      {r.status !== 'up' && r.reason && <span>{reasonText(t, r.reason)}</span>}
      {r.message && <span className="mon-code">{r.message}</span>}
      {r.latency_ms !== undefined && <span className="muted-text">{ms(format, r.latency_ms)}</span>}
    </p>
  )
}

// UpsideDownCheck says what a location's check of an upside-down monitor found, and what that makes of
// the monitor: reached (the check passed) makes it down, not reached makes it up.
export function UpsideDownCheck({ reached, pill }: { reached: boolean; pill?: boolean }) {
  const { t } = useI18n()
  const found = reached ? t('Reachable') : t('Unreachable')
  return (
    <>
      {pill ? <span className="mon-pill" data-tone={reached ? 'danger' : 'success'}>{found}</span> : found}
      <small className="muted-text"> · {reached ? t('Upside down: down when it is reachable') : t('Upside down: up when it is unreachable')}</small>
    </>
  )
}

// LocationTable lists each location's latest result as the monitor judged it; an upside-down monitor's
// (upsideDown) say what each check found as well.
export function LocationTable({ rows, locations, upsideDown }: { rows: LocationResult[]; locations: Location[]; upsideDown?: boolean }) {
  const { t, format } = useI18n()
  return (
    <div className="mon-table-wrap">
      <table className="mon-table">
        <thead>
          <tr>
            <th>{t('Location')}</th>
            <th>{t('State')}</th>
            <th>{t('Response')}</th>
            <th>{t('Why')}</th>
            <th>{t('Checked')}</th>
          </tr>
        </thead>
        <tbody>
          {rows.map(r => (
            <tr key={r.location}>
              <td>
                <strong>{r.name || locationName(locations, r.location)}</strong>
                {r.region && <small className="muted-text"> {t(regionWords[r.region] ?? r.region)}</small>}
              </td>
              <td><StatusPill status={r.status === 'stale' ? 'unknown' : r.status} /></td>
              <td data-label={t('Response')}>{ms(format, r.latency_ms)}</td>
              <td data-label={r.reason || upsideDown ? undefined : t('Why')}>
                {upsideDown && r.status !== 'stale' && (r.status === 'up' || r.reason === 'upside_down')
                  ? <UpsideDownCheck reached={r.status !== 'up'} />
                  : reasonText(t, r.reason) || '–'}
                {r.http_status ? <small className="muted-text"> HTTP {r.http_status}</small> : null}
                {r.failures ? <small className="muted-text"> · {t('{count} failed in a row', { count: r.failures })}</small> : null}
              </td>
              <td data-label={t('Checked')}>{r.at ? <time dateTime={r.at} title={format.dateTime(r.at)}>{format.relative(r.at)}</time> : '–'}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}
