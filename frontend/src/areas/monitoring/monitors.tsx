// Monitors: Uptime Kuma's list and details. The list (search, the numbers of each state, tag and type filters, the
// last checks of each as a heartbeat bar, pause, resume and remove for those ticked, each group's monitors folded
// under it) has what is down and degraded first, then pending, not yet checked, up, in maintenance and paused,
// by name within each. A monitor's own page (/monitors/shop) has its checks, figures, response times by location,
// each location's latest result and its changes of state; its form (/monitors/shop/edit) is a dialog over it, and a
// new one's (/monitors/new) over the list. The address keeps the filters (?status=down&tag=env:prod&type=http&q=shop).
// REST: /monitors (by name, as it has always been), /monitors/{id}, /tags, /alerts (the one a monitor raised).
import { useLayoutEffect, useMemo, useRef, useState } from 'react'
import type { CSSProperties, ReactNode } from 'react'
import { Icon } from '../../icons'
import { api, ApiError, errorText, refresh, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { shut } from '../../lib/panels'
import { href, Link, navigate, setQuery } from '../../lib/router'
import { useCan } from '../../lib/session'
import { Card, Counts, DataTable, EmptyState, Filters, HeartbeatBar, Mark, Mono, ObjectPage, PageHeader, SkeletonRows, Who, copyText, toast, useConfirm } from '../../ui'
import type { Column, MenuItem } from '../../ui'
import type { Checked } from './checked'
import { useExpired } from './expiry'
import { Health, ResponseTimes } from './monitor-figures'
import type { Stats } from './monitor-figures'
import { MonitorForm } from './monitor-form'
import {
  afterDoubleClick, beatStatus, byState, Chips, locationName, monitorTypes, ms, ownAddress, percent, reasonText, regionWords, Screenshots, serviceSummary, severityWords, StatusPill,
  statuses, statusIcons, statusTone, statusWord, Tags, typeMarks, typeWords, useCheckedToast, useLocations,
} from './shared'
import type { Beat, Maintenance, MonitorEvent, MonitorItem, MonitorList, Location, Screenshot, Status, TagView } from './shared'
import { uptimeTone } from './uptime'

type Detail = MonitorItem & {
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
  seen?: string
  expected?: string
  message?: string
  http_status?: number
  failures?: number
  cert_expires_at?: string
}

type LocationResult = LocationRow & { name?: string; region?: string }

export function MonitorsPage({ selected, form, query }: {
  selected?: string
  form?: boolean // the selected monitor's form over its page, or without one a new monitor's
  query: URLSearchParams
}) {
  const { t, format } = useI18n()
  const canWrite = useCan('config:write')
  const status = query.get('status') ?? ''
  const tag = query.get('tag') ?? ''
  const type = query.get('type') ?? ''
  const q = query.get('q') ?? ''
  const list = useResource<MonitorList>('/monitors', { interval: 15_000, query: { beats: 100 } })
  const tags = useResource<{ tags: TagView[] }>('/tags')
  const colours = useMemo(() => new Map((tags.data?.tags ?? []).map(x => [x.name, x.color])), [tags.data])
  const { locations } = useLocations()
  const [confirm, confirmDialog] = useConfirm()
  const adding = !!form && !selected

  const all = useMemo(() => list.data?.monitors ?? [], [list.data])
  const names = useMemo(() => new Map(all.map(m => [m.id, m.name])), [all])
  const needle = q.trim().toLowerCase()
  const [tagName, tagValue] = tag.split(':')
  const matches = status || tag || type || needle ? (m: MonitorItem) =>
    (!status || m.state.status === status)
    && (!tag || (m.tags ?? []).some(x => x.name === tagName && (tagValue === undefined || x.value === tagValue)))
    && (!type || m.type === type)
    && (!needle || [m.id, m.name, m.target ?? '', m.description ?? ''].some(s => s.toLowerCase().includes(needle)))
    : null

  // A group is folded until opened, and with a filter, which shows what it found in it, open until folded.
  const [opened, setOpened] = useState(readOpenGroups)
  const filter = [status, tag, type, needle].join('\n')
  const [folded, setFolded] = useState({ filter, ids: new Set<string>() })
  const foldedNow = folded.filter === filter ? folded.ids : new Set<string>()
  const isOpen = (id: string) => (matches ? !foldedNow.has(id) : opened.has(id))
  const fold = (id: string) => {
    if (matches) return setFolded({ filter, ids: flip(foldedNow, id) })
    const next = flip(opened, id)
    writeOpenGroups(next)
    setOpened(next)
  }
  // The groups of a monitor unfold when it opens; from then on their arrows fold them as ever.
  const unfolded = useRef<string | undefined>(undefined)
  useLayoutEffect(() => {
    if (unfolded.current === selected || (selected && !all.length)) return
    unfolded.current = selected
    const above = groupsAbove(all, selected)
    if (above.length) setOpened(prev => new Set([...prev, ...above]))
  }, [all, selected])

  const rows = listRows(all, matches, isOpen)
  const nested = all.some(m => m.type === 'group')
  const membersOf = useMemo(() => {
    const out = new Map<string, MonitorItem[]>()
    for (const m of all) if (m.parent) out.set(m.parent, [...(out.get(m.parent) ?? []), m])
    return out
  }, [all])
  const typeCounts = new Map<string, number>()
  for (const m of all) typeCounts.set(m.type, (typeCounts.get(m.type) ?? 0) + 1)

  const close = () => navigate(href('/monitors') + location.search)
  const open = (id: string) => navigate(href('/monitors/' + encodeURIComponent(id)) + location.search)
  // the form comes over the monitor's page and leaves it as it was: the address changes in its place
  const endEdit = () => navigate(href('/monitors/' + encodeURIComponent(selected ?? '')) + location.search, true)
  const add = canWrite && (
    <button type="button" className="button primary" aria-expanded={adding}
      onClick={() => (adding ? shut(close) : navigate(href('/monitors/new') + location.search))}>
      <Icon name="plus" size="xs" />
      <span>{t('Add monitor')}</span>
    </button>
  )

  async function bulk(action: 'pause' | 'resume' | 'delete', ids: string[], clear: () => void) {
    const run = async () => {
      await api.post('/monitors/bulk', { action, ids })
      toast(action === 'pause' ? t('{count} monitors paused', { count: ids.length })
        : action === 'resume' ? t('{count} monitors resumed', { count: ids.length })
          : t('{count} monitors removed', { count: ids.length }))
      clear()
      if (action === 'delete' && selected && ids.includes(selected)) close()
      await list.reload()
    }
    if (action !== 'delete') {
      try { await run() } catch (err) { toast(errorText(err), 'danger') }
      return
    }
    confirm({
      title: t('Remove {count} monitors?', { count: ids.length }),
      consequence: t('Their alerts resolve, and the change can be reverted from the history.'),
      confirmLabel: t('Remove monitors'),
      run,
    })
  }

  const counts = list.data?.counts ?? {}
  // The numbers over the list, each a filter: up, down and every state a monitor is in now; with room left, the
  // others Uptime Kuma counts too.
  const states = statuses.filter(s => s === 'up' || s === 'down' || counts[s] || status === s)
  for (const s of ['maintenance', 'paused'] as const) if (states.length < 4 && !states.includes(s)) states.push(s)
  const stateOrder: Status[] = ['up', 'down', 'degraded', 'pending', 'unknown', 'maintenance', 'paused']
  states.sort((a, b) => stateOrder.indexOf(a) - stateOrder.indexOf(b))
  const tagOptions = [
    { value: '', label: t('Every tag') },
    ...(tags.data?.tags ?? []).map(x => ({ value: x.name, label: x.name, count: x.monitors })),
    ...(tagValue === undefined ? [] : [{ value: tag, label: tagName + ': ' + tagValue }]),
  ]

  const columns: Column<ListRow>[] = [
    {
      key: 'name', header: t('Name'), primary: true, sortable: false, className: 'mon-name', value: r => r.m.name,
      render: ({ m, depth, members, open: unfolded }) => (
        <MonitorName m={m} depth={depth} members={m.type === 'group' ? membersOf.get(m.id) ?? [] : undefined}
          fold={!nested ? undefined : members ? { open: unfolded, onToggle: () => fold(m.id) } : null} />
      ),
    },
    {
      key: 'beats', header: t('Latest checks'), sortable: false, className: 'mon-beats',
      render: ({ m }) => <HeartbeatBar max={100} beats={(m.state.beats ?? []).map(b => ({ status: beatStatus(b), time: b.at, tip: beatTip(t, format, locations, b) }))} />,
    },
    {
      key: 'latency', header: t('Response'), sortable: false, align: 'end', phone: false, className: 'mon-figure',
      render: ({ m }) => (m.state.latency_ms === undefined ? '' : <span className="muted-text">{ms(format, m.state.latency_ms)}</span>),
    },
    {
      key: 'uptime', header: t('Uptime'), sortable: false, align: 'end', keep: true, className: 'mon-figure',
      render: ({ m }) => <span className="mon-uptime" data-tone={uptimeTone(m.state.uptime_24h)}>{percent(format, m.state.uptime_24h)}</span>,
    },
  ]

  return (
    <div className="page-stack">
      <PageHeader title={t('Monitors')} actions={add} />
      <Counts label={t('State')} value={status} onChange={v => setQuery({ status: v || null })} items={states.map(s => ({
        key: s, label: t(statusWord(s)), icon: statusIcons[s], tone: statusTone(s), count: list.data ? counts[s] ?? 0 : undefined,
      }))} />
      <DataTable
        label={t('Monitors')}
        rows={list.data && rows}
        loading={list.loading}
        error={list.error && errorText(list.error)}
        columns={columns}
        rowKey={r => r.m.id}
        pageSize={0}
        search={(
          <>
            <label className="search-input-wrap data-search">
              <Icon name="search" size="xs" />
              <input type="search" data-page-search="" value={q} placeholder={t('Search monitors')} aria-label={t('Search monitors')} onChange={e => setQuery({ q: e.target.value })} />
              <kbd aria-hidden="true">/</kbd>
            </label>
            {(tagOptions.length > 1 || typeCounts.size > 1 || type) && (
              <Filters count={(tag ? 1 : 0) + (type ? 1 : 0)}>
                {tagOptions.length > 1 && <Chips label={t('Tag')} value={tag} options={tagOptions} onChange={v => setQuery({ tag: v })} />}
                {(typeCounts.size > 1 || type) && (
                  <select value={type} aria-label={t('Type')} onChange={e => setQuery({ type: e.target.value })}>
                    <option value="">{t('Every type')}</option>
                    {monitorTypes.filter(x => typeCounts.has(x) || x === type).map(x => (
                      <option key={x} value={x}>{t(typeWords[x])} ({typeCounts.get(x) ?? 0})</option>
                    ))}
                  </select>
                )}
              </Filters>
            )}
          </>
        )}
        selectable={canWrite}
        bulkActions={(picked, clear) => {
          const ids = picked.map(r => r.m.id)
          return (
            <>
              <button type="button" className="button btn-sm" onClick={() => void bulk('pause', ids, clear)}>{t('Pause')}</button>
              <button type="button" className="button btn-sm" onClick={() => void bulk('resume', ids, clear)}>{t('Resume')}</button>
              <button type="button" className="button btn-sm danger" onClick={() => void bulk('delete', ids, clear)}>{t('Remove')}</button>
            </>
          )
        }}
        onRowClick={r => open(r.m.id)}
        activeKey={adding ? 'new' : selected}
        empty={all.length ? <p className="data-none">{t('No matching monitors')}</p> : <EmptyState icon="activity" title={t('No monitors')} action={add} />}
      />
      {selected
        ? (
          <MonitorPage key={selected} id={selected} colours={colours} names={names} members={membersOf.get(selected) ?? []} onClose={close} onChanged={list.reload}>
            {form && <MonitorForm key="form" id={selected} list={list.data} onClose={endEdit} onSaved={async () => { await refresh('/monitors'); endEdit() }} />}
          </MonitorPage>
        )
        : form && <MonitorForm list={list.data} onClose={close} onSaved={async id => { await list.reload(); open(id) }} />}
      {confirmDialog}
    </div>
  )
}

type ListRow = { m: MonitorItem; depth: number; members: number; open: boolean }

function flip(ids: Set<string>, id: string): Set<string> {
  const next = new Set(ids)
  if (!next.delete(id)) next.add(id)
  return next
}

// groupsAbove are the groups a monitor is in, the nearest first.
function groupsAbove(all: MonitorItem[], id?: string): string[] {
  const byId = new Map(all.map(m => [m.id, m]))
  const out: string[] = []
  for (let p = id ? byId.get(id)?.parent : undefined; p && !out.includes(p); p = byId.get(p)?.parent) out.push(p)
  return out
}

// listRows lays the monitors out as the list shows them, as Uptime Kuma nests them: each group's monitors
// under it, by state, unless the group is folded. With a filter or a search (matches), what it finds is
// shown within its groups, and nothing else.
function listRows(all: MonitorItem[], matches: ((m: MonitorItem) => boolean) | null, isOpen: (group: string) => boolean): ListRow[] {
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
  const out: ListRow[] = []
  const walk = (parent: string, depth: number, seen: Set<string>) => {
    for (const m of (under.get(parent) ?? []).filter(x => !seen.has(x.id) && keep(x, seen)).sort(byState)) {
      const inner = new Set(seen).add(m.id)
      const members = (under.get(m.id) ?? []).filter(c => !inner.has(c.id) && keep(c, inner)).length
      const open = members > 0 && isOpen(m.id)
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

// MonitorName is a monitor's name in the list over its target, indented by its depth among groups, with a
// mark for any state but up. A group counts its monitors up and down (members) instead, and fold is its
// arrow; null is the arrow's room beside groups, and undefined where no monitor is one.
function MonitorName({ m, depth, members, fold }: {
  m: MonitorItem
  depth: number
  members?: MonitorItem[]
  fold?: { open: boolean; onToggle: () => void } | null
}) {
  const { t } = useI18n()
  const word = t(statusWord(m.state.status))
  return (
    <span className="mon-row-name" style={depth ? { '--depth': depth } as CSSProperties : undefined}>
      {fold === null && <span className="mon-fold" aria-hidden="true" />}
      {fold && (
        <button type="button" className="mon-fold" aria-expanded={fold.open} onClick={fold.onToggle}
          aria-label={fold.open ? t('Collapse {name}', { name: m.name }) : t('Expand {name}', { name: m.name })}>
          <Icon name="chevron-right" size="xs" />
        </button>
      )}
      <Mark icon={typeMarks[m.type]?.icon ?? 'activity'} hue={typeMarks[m.type]?.hue} size="sm" quiet />
      <span className="mon-row-text">
        <span className="mon-row-title">
          <strong>{m.name}</strong>
          {m.state.status !== 'up' && <i className="mon-dot" data-tone={statusTone(m.state.status)} role="img" aria-label={word} title={word} />}
        </span>
        <small>{members ? memberCounts(t, members) : m.target || t(typeWords[m.type])}</small>
      </span>
    </span>
  )
}

// memberCounts says how many of a group's monitors are up and how many down: 2 of 3 up · 1 down.
function memberCounts(t: (s: string, v?: Record<string, string | number>) => string, members: MonitorItem[]): string {
  if (!members.length) return t('No monitors')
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

// shownEvents is how many changes of state a page shows until asked for the rest.
const shownEvents = 8

// EventList is a monitor's changes of state, the latest first: to what, why, where and after how long.
function EventList({ events, names }: { events: MonitorEvent[]; names?: Map<string, string> }) {
  const { t, format } = useI18n()
  const { locations } = useLocations()
  const [whole, setWhole] = useState(false)
  if (!events.length) return <p className="muted-text">{t('No changes of state')}</p>
  return (
    <>
      <ul className="mon-events">
        {(whole ? events : events.slice(0, shownEvents)).map((e, i) => (
          <li key={i}>
            <StatusPill status={e.status} />
            <span className="mon-event-text">
              {e.monitor && names && <Link href={href('/monitors/' + encodeURIComponent(e.monitor))}>{names.get(e.monitor) ?? e.monitor}</Link>}
              <span>{[reasonText(t, e.reason, e), e.locations?.length ? e.locations.map(l => whereName(locations, names, l)).join(t(', ')) : ''].filter(Boolean).join(' · ')}</span>
              {e.duration_seconds && e.duration_seconds >= 1 ? <small className="muted-text">{t('after {duration} {state}', { duration: format.duration(e.duration_seconds * 1000), state: t(statusWord(e.previous ?? '')) })}</small> : null}
            </span>
            <time dateTime={e.at} title={format.dateTime(e.at)}>{format.relative(e.at)}</time>
          </li>
        ))}
      </ul>
      {!whole && events.length > shownEvents && <button type="button" className="button btn-sm mon-more" onClick={() => setWhole(true)}>{t('Show all {count}', { count: events.length })}</button>}
    </>
  )
}

// MonitorPage is one monitor's page; its form, when open, comes over it (children).
function MonitorPage({ id, colours, names, members, onClose, onChanged, children }: {
  id: string
  colours: Map<string, string>
  names: Map<string, string>
  members: MonitorItem[] // a group's monitors
  onClose: () => void
  onChanged: () => Promise<void>
  children?: ReactNode
}) {
  const { t, format } = useI18n()
  const canWrite = useCan('config:write')
  const canProbe = useCan('alerts:write')
  const d = useResource<Detail>('/monitors/' + encodeURIComponent(id), { interval: 15_000, query: { beats: 100 } })
  const { locations } = useLocations()
  const [confirm, confirmDialog] = useConfirm()
  const [push, setPush] = useState<string>('')
  const say = useCheckedToast()
  const [busy, setBusy] = useState(false)
  // The alert the monitor raised, for the way to it and who has it.
  const failing = d.data?.state.status === 'down' || d.data?.state.status === 'degraded'
  const alerts = useResource<{ alerts: { id: string; ack?: { by: string; kind?: string } }[] }>(failing ? '/alerts' : null, { interval: 15_000, query: { state: 'firing', service: id, limit: 1 } })
  const alert = failing ? alerts.data?.alerts[0] : undefined

  // What was read stays, with what is typed over it, when it cannot be read again; a monitor that is gone goes.
  if (d.error && (!d.data || d.error.code === 'monitor.not_found')) {
    return (
      <ObjectPage title={names.get(id) ?? id} onClose={onClose}>
        <EmptyState icon="search" title={d.error.code === 'monitor.not_found' ? t('No monitor called {name}', { name: id }) : t('The monitor could not be read.')}>
          {d.error.code === 'monitor.not_found' ? undefined : errorText(d.error)}
        </EmptyState>
      </ObjectPage>
    )
  }
  if (!d.data) return <ObjectPage title={names.get(id) ?? id} onClose={onClose}><SkeletonRows rows={8} />{children}</ObjectPage>
  const m = d.data
  const path = '/monitors/' + encodeURIComponent(m.id)

  async function act(fn: () => Promise<unknown>, done: string) {
    setBusy(true)
    try {
      await fn()
      toast(done)
      await Promise.all([d.reload(), onChanged()])
    } catch (err) {
      toast(errorText(err), 'danger')
    } finally {
      afterDoubleClick(() => setBusy(false))
    }
  }

  async function probe() {
    setBusy(true)
    try {
      say(await api.post<Checked>('/probe-now', { service: m.id }), m.upside_down)
      await d.reload()
    } catch (err) {
      toast(err instanceof ApiError && err.code === 'probe.busy' ? t('A check is already running. Try again shortly.') : errorText(err), 'danger')
    } finally {
      afterDoubleClick(() => setBusy(false))
    }
  }

  const menu: MenuItem[] = []
  if (canWrite) {
    menu.push({
      label: t('Clone'), icon: 'copy', onSelect: () => void act(async () => {
        const out = await api.post<{ monitor: { id: string } }>(path + '/clone', {})
        await onChanged()
        navigate(href('/monitors/' + encodeURIComponent(out.monitor.id) + '/edit') + location.search)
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
            const out = await api.post<{ push_url?: string; push_path: string }>(path + '/push-token')
            setPush(out.push_url ?? ownAddress() + out.push_path)
            await d.reload()
          },
        }),
      })
    }
    menu.push({
      label: t('Clear statistics'), icon: 'history', danger: true, onSelect: () => confirm({
        title: t('Clear the statistics of {name}?', { name: m.name }),
        consequence: t('Its uptime, latest checks and changes of state are deleted for good.'),
        confirmLabel: t('Clear statistics'),
        run: async () => {
          await api.del(path + '/stats')
          toast(t('Statistics of {name} cleared', { name: m.name }))
          await Promise.all([d.reload(), onChanged()])
        },
      }),
    })
    menu.push({
      label: t('Remove'), icon: 'trash', danger: true, onSelect: () => confirm({
        title: t('Remove the monitor {name}?', { name: m.name }),
        consequence: t('Its alerts resolve, and the change can be reverted from the history.'),
        confirmLabel: t('Remove monitor'),
        run: async () => {
          await api.del(path)
          toast(t('Monitor {name} removed', { name: m.name }))
          onClose()
          await onChanged()
        },
      }),
    })
  }

  const st = m.stats
  // a group measures no response time, and a push monitor only when its reports say one
  const timed = m.type !== 'group' && (m.type !== 'push' || (st.latency_ms ?? m.state.latency_ms ?? st.avg_latency_24h_ms) !== undefined)
  const meta = [t(typeWords[m.type]), ...serviceSummary(t, m), t('every {interval}', { interval: format.duration(m.interval * 1000) }),
    t(severityWords[m.severity] ?? m.severity)]

  return (
    <ObjectPage title={m.name} onClose={onClose} menu={menu}
      mark={<Mark icon={typeMarks[m.type]?.icon ?? 'activity'} hue={typeMarks[m.type]?.hue} size="lg" />}
      status={<StatusPill status={m.state.status} />}
      meta={<>
        {m.target && <Mono copy={s => void copyText(s, t('Copied'))}>{m.target}</Mono>}
        <span>{meta.join(' · ')}</span>
        {m.description && <span>{m.description}</span>}
        <Tags tags={m.tags} colours={colours} />
      </>}
      actions={<>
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
            <button type="button" className="button" onClick={() => navigate(href(path + '/edit') + location.search, true)}>
              <Icon name="edit" size="xs" />
              <span>{t('Edit')}</span>
            </button>
          )}
      </>}>
      {d.error && <p className="operation-error" role="alert">{errorText(d.error)}</p>}
      {m.state.status !== 'up' && m.state.reason && (
        <p className="mon-banner" data-tone={statusTone(m.state.status)}>
          <strong>{reasonText(t, m.state.reason, m.state)}</strong>
          <span>
            {[m.state.failing?.length ? t('from {locations}', { locations: m.state.failing.map(l => whereName(locations, names, l)).join(t(', ')) }) : '',
              m.state.since ? t('since {when}', { when: format.dateTime(m.state.since) }) : ''].filter(Boolean).join(' · ')}
          </span>
          {alert?.ack && <Who name={alert.ack.by} kind={alert.ack.kind} />}
          {alert && <Link className="button btn-sm" href={href('/alerts/' + encodeURIComponent(alert.id))}>{t('Open alert')}</Link>}
        </p>
      )}

      <Health m={m} stats={st} timed={timed} tipOf={b => beatTip(t, format, locations, b)}
        note={m.type === 'group' ? memberCounts(t, members)
          : m.type === 'push' ? undefined : t('{reporting} of {expected} locations reporting', { reporting: st.reporting_locations, expected: st.expected_locations })} />

      {m.type !== 'push' && m.type !== 'group' && <ResponseTimes m={m} events={m.events} locations={locations} />}

      {m.type === 'browser' && (
        <Card title={t('What the browser saw')}>
          {m.screenshots?.length
            ? <Screenshots shots={m.screenshots} locations={locations} />
            : <p className="muted-text">{t('No screenshots')}</p>}
        </Card>
      )}

      <div className="mon-abreast">
        <div>
          {m.type === 'group' && <Card title={t('Monitors in the group')}><GroupMembers members={members} /></Card>}
          {m.type === 'push' && (
            <Card title={t('Push address')}>
              <LastPush m={m} />
              {push
                ? (
                  <>
                    <Mono copy={s => void copyText(s, t('Copied'), true)}>{push}</Mono>
                    <p className="muted-text">{t('Shown once. The job calls it with GET or POST.')}</p>
                    <p className="muted-text">{t('Add ?status=down&msg=… to report a failure, and &ping=… for how long the job took in milliseconds.')}</p>
                  </>
                )
                : <p className="muted-text">{m.has_push_token ? t('The job calls {address}. Make a new token if it is lost.', { address: (m.push_url ?? ownAddress() + m.push_path).replace('{token}', '<token>') }) : t('No push token. Make one from the actions menu.')}</p>}
            </Card>
          )}
          {m.type !== 'push' && m.location_results.length > 0 && (
            <Card title={t('Locations')}><LocationTable rows={m.location_results} locations={locations} upsideDown={m.upside_down} /></Card>
          )}
          {(m.parent || m.machine || m.maintenance.length > 0 || m.status_pages.length > 0) && (
            <Card>
              <dl className="facts">
                {m.parent && <div><dt>{t('Group')}</dt><dd><Link href={href('/monitors/' + encodeURIComponent(m.parent))}>{names.get(m.parent) ?? m.parent}</Link></dd></div>}
                {m.machine && <div><dt>{t('Machine')}</dt><dd><Link href={href('/machines/' + encodeURIComponent(m.machine.name))}>{m.machine.name}</Link></dd></div>}
                {m.status_pages.length > 0 && (
                  <div>
                    <dt>{t('Status pages')}</dt>
                    <dd className="mon-names">{m.status_pages.map(p => <Link key={p.name} href={href('/status-pages/' + encodeURIComponent(p.name))}>{p.title || p.name}</Link>)}</dd>
                  </div>
                )}
                {m.maintenance.map((w, i) => (
                  <div key={w.id}>
                    <dt>{i === 0 && t('Maintenance')}</dt>
                    <dd><Link href={href('/maintenance/' + encodeURIComponent(w.id))}>{w.title}</Link> <small className="muted-text">{format.dateTime(w.starts_at)}</small></dd>
                  </div>
                ))}
              </dl>
            </Card>
          )}
        </div>
        <Card title={t('Changes of state')}><EventList events={m.events} names={m.type === 'group' ? names : undefined} /></Card>
      </div>
      {children}
      {confirmDialog}
    </ObjectPage>
  )
}

// GroupMembers lists a group's monitors, the worst first, each with its state and why it fails.
function GroupMembers({ members }: { members: MonitorItem[] }) {
  const { t, format } = useI18n()
  if (!members.length) return <p className="muted-text">{t('No monitors in the group')}</p>
  return (
    <ul className="mon-members">
      {[...members].sort(byState).map(x => (
        <li key={x.id}>
          <Mark icon={typeMarks[x.type]?.icon ?? 'activity'} hue={typeMarks[x.type]?.hue} size="sm" quiet />
          <span>
            <Link href={href('/monitors/' + encodeURIComponent(x.id))}>{x.name}</Link>
            {x.state.status !== 'up' && x.state.reason ? <small className="muted-text">{reasonText(t, x.state.reason, x.state)}</small> : null}
          </span>
          <span className="mon-uptime" data-status={x.state.status}>{percent(format, x.state.uptime_24h)}</span>
          <StatusPill status={x.state.status} />
        </li>
      ))}
    </ul>
  )
}

// LastPush says a push monitor's last push and what its job reported with it: up or down, why, what it
// said and how long it took.
function LastPush({ m }: { m: Detail }) {
  const { t, format } = useI18n()
  const r = m.location_results.find(x => x.location === '')
  if (!r?.at) return <p className="muted-text">{t('No push yet')}</p>
  return (
    <p className="mon-push">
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
function UpsideDownCheck({ reached }: { reached: boolean }) {
  const { t } = useI18n()
  return (
    <>
      {reached ? t('Reachable') : t('Unreachable')}
      <small className="muted-text"> · {reached ? t('Upside down: down when it is reachable') : t('Upside down: up when it is unreachable')}</small>
    </>
  )
}

// LocationTable lists each location's latest result as the monitor judged it; an upside-down monitor's
// (upsideDown) say what each check found as well.
function LocationTable({ rows, locations, upsideDown }: { rows: LocationResult[]; locations: Location[]; upsideDown?: boolean }) {
  const { t, format } = useI18n()
  const expired = useExpired()
  return (
    <div className="mon-table-wrap">
      <table className="mon-table">
        <thead>
          <tr>
            <th>{t('Location')}</th>
            <th>{t('State')}</th>
            <th data-end="">{t('Response')}</th>
            <th>{t('Why')}</th>
            <th data-end="">{t('Checked')}</th>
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
              <td className="nowrap" data-end="" data-label={t('Response')}>{ms(format, r.latency_ms)}</td>
              <td className="mon-why">
                {r.status === 'stale' && expired.has(r.location) && <Link href={href('/locations/' + encodeURIComponent(r.location))}>{t('Machine expired')}</Link>}
                {upsideDown && r.status !== 'stale' && (r.status === 'up' || r.reason === 'upside_down')
                  ? <UpsideDownCheck reached={r.status !== 'up'} />
                  : reasonText(t, r.reason) && <span>{reasonText(t, r.reason, r)}</span>}
                {(r.http_status || r.failures) && (
                  <small className="muted-text">{[r.http_status && String(r.http_status) !== r.seen ? 'HTTP ' + r.http_status : '', r.failures ? t('{count} failed in a row', { count: r.failures }) : ''].filter(Boolean).join(' · ')}</small>
                )}
              </td>
              <td className="nowrap" data-end="" data-label={t('Checked')}>{r.at ? <time dateTime={r.at} title={format.dateTime(r.at)}>{format.relative(r.at)}</time> : '–'}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}
