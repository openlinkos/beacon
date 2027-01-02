// Dashboards: the built-in machine overview. One row for each machine with a collector: its collector's state,
// CPU, memory, the root filesystem, load and network traffic, each the latest value with its course over the range
// chosen, the worst machine first. The numbers over the list count the machines that need a look, and narrow the
// list to them; a machine group narrows it too. A row opens the machine's own page at its tab Monitoring, where
// the rest of its metrics are. All rows come from one range query.
import { useMemo } from 'react'
import { errorText, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { asRange, batch, byKey, countText, last, percentText, sizeText } from '../../lib/metrics'
import type { Span } from '../../lib/metrics'
import { href, Link, navigate, setQuery, useQueryParam } from '../../lib/router'
import { Counts, DataTable, EmptyState, Mark, PageHeader } from '../../ui'
import type { Column, Count } from '../../ui'
import { CollectorState, collectorWord } from '../access/collector'
import { descendants } from '../access/tree'
import { enc } from '../access/types'
import type { Machine, MachineGroup, MachineList } from '../access/types'
import { Meter, RangeChoice, Spark, useClock, useRangeQuery } from './metric-parts'

type Course = { now: number | null; values: (number | null)[] }
type Row = { m: Machine; cpu?: Course; memory?: Course; disk?: Course; load?: Course; rx?: Course; tx?: Course; worst: number }

const high = 80 // percent: from here on a machine needs a look

const all = 'job="host"'
const exprs = (s: Span) => batch({
  cpu: `100 * (1 - avg by (host) (rate(node_cpu_seconds_total{${all},mode="idle"}[${s.window}s])))`,
  memory: `100 * (1 - max by (host) (node_memory_MemAvailable_bytes{${all}}) / max by (host) (node_memory_MemTotal_bytes{${all}}))`,
  disk: `100 * (1 - max by (host) (node_filesystem_avail_bytes{${all},mountpoint="/"}) / max by (host) (node_filesystem_size_bytes{${all},mountpoint="/"}))`,
  load: `max by (host) (node_load1{${all}})`,
  rx: `sum by (host) (rate(node_network_receive_bytes_total{${all}}[${s.window}s]))`,
  tx: `sum by (host) (rate(node_network_transmit_bytes_total{${all}}[${s.window}s]))`,
})

export function DashboardsPage() {
  const { t } = useI18n()
  const range = asRange(useQueryParam('range'))
  const group = useQueryParam('group')
  const state = useQueryParam('state')
  const list = useResource<MachineList>('/machines', { interval: 30_000 })
  const groups = useResource<{ groups: MachineGroup[] }>('/machine-groups')
  const [tick] = useClock(60)
  const q = useRangeQuery(exprs, range, tick, { points: 60 })

  const courses = useMemo(() => {
    const by = new Map<string, Record<string, Course>>()
    for (const [key, lines] of byKey(q.lines)) {
      for (const l of lines) {
        const host = l.metric.host
        if (host) by.set(host, { ...by.get(host), [key]: { now: last(l.values), values: l.values } })
      }
    }
    return by
  }, [q.lines])

  const inGroup = useMemo(() => (group && groups.data ? descendants(groups.data.groups, group) : null), [group, groups.data])
  const machines = useMemo(() => (list.data?.machines ?? []).filter(m => m.collector && m.collector.state !== 'none' && (!inGroup || m.groups.some(g => inGroup.has(g)))), [list.data, inGroup])
  const rows = useMemo(() => machines.map((m): Row => {
    const c = courses.get(m.name) ?? {}
    const reporting = m.collector!.state === 'reporting'
    // the figure beside a line is the collector's latest, and the line's own end where the collector gave none
    const cpu = c.cpu && { ...c.cpu, now: reporting ? m.collector!.cpu ?? c.cpu.now : null }
    const memory = c.memory && { ...c.memory, now: reporting ? m.collector!.memory ?? c.memory.now : null }
    const disk = c.disk && { ...c.disk, now: reporting ? m.collector!.disk ?? c.disk.now : null }
    const quiet = (x?: Course) => x && (reporting ? x : { ...x, now: null })
    const worst = m.collector!.state === 'silent' ? 1000 : Math.max(cpu?.now ?? 0, memory?.now ?? 0, disk?.now ?? 0)
    return { m, cpu, memory, disk, load: quiet(c.load), rx: quiet(c.rx), tx: quiet(c.tx), worst }
  }).sort((a, b) => b.worst - a.worst || a.m.name.localeCompare(b.m.name)), [machines, courses])

  const over = (key: 'cpu' | 'memory' | 'disk') => (r: Row) => (r[key]?.now ?? 0) >= high
  const filters: Record<string, (r: Row) => boolean> = {
    silent: r => r.m.collector!.state === 'silent', cpu: over('cpu'), memory: over('memory'), disk: over('disk'),
  }
  const shown = filters[state] ? rows.filter(filters[state]) : rows
  const count = (key: string) => (list.data ? rows.filter(filters[key]).length : undefined)
  const counts: Count[] = [
    { key: 'silent', label: t('No reports'), count: count('silent'), tone: 'danger', icon: 'circle-alert' },
    { key: 'cpu', label: t('CPU over {percent}', { percent: high + '%' }), count: count('cpu'), tone: 'warning', icon: 'activity' },
    { key: 'memory', label: t('Memory over {percent}', { percent: high + '%' }), count: count('memory'), tone: 'warning', icon: 'layers' },
    { key: 'disk', label: t('Disk over {percent}', { percent: high + '%' }), count: count('disk'), tone: 'warning', icon: 'database' },
  ]

  const share = (key: 'cpu' | 'memory' | 'disk', label: string, spark: boolean) => (r: Row) => {
    const c = r[key]
    if (!c) return <span className="muted-text">–</span>
    return (
      <span className="metric-cell">
        <span className="metric-figure" data-tone={c.now !== null && c.now >= 90 ? 'danger' : c.now !== null && c.now >= high ? 'warning' : undefined}>{c.now === null ? '–' : percentText(c.now)}</span>
        {spark ? <Spark values={c.values} label={label} /> : c.now !== null && <Meter value={c.now} />}
      </span>
    )
  }
  const course = (key: 'load' | 'rx' | 'tx', label: string, say: (v: number) => string) => (r: Row) => {
    const c = r[key]
    if (!c) return <span className="muted-text">–</span>
    return <span className="metric-cell"><span className="metric-figure">{c.now === null ? '–' : say(c.now)}</span><Spark values={c.values} label={label} /></span>
  }
  const columns: Column<Row>[] = [
    {
      key: 'name', header: t('Machine'), primary: true, width: '20%', value: r => r.m.name + ' ' + (r.m.note ?? ''),
      render: r => <span className="marked-name"><Mark icon="server" size="sm" quiet /><strong title={r.m.note}>{r.m.name}</strong></span>,
    },
    { key: 'state', header: t('Collector'), keep: true, value: r => collectorWord(t, r.m.collector), render: r => <CollectorState c={r.m.collector} /> },
    { key: 'cpu', header: 'CPU', value: r => r.cpu?.now ?? -1, searchable: false, render: share('cpu', 'CPU', true) },
    { key: 'memory', header: t('Memory'), value: r => r.memory?.now ?? -1, searchable: false, render: share('memory', t('Memory'), false) },
    { key: 'disk', header: t('Root filesystem'), value: r => r.disk?.now ?? -1, searchable: false, render: share('disk', t('Root filesystem'), false) },
    { key: 'load', header: t('Load'), value: r => r.load?.now ?? -1, searchable: false, render: course('load', t('Load'), countText) },
    { key: 'rx', header: t('Network in'), phone: false, value: r => r.rx?.now ?? -1, searchable: false, render: course('rx', t('Network in'), v => sizeText(v) + '/s') },
    { key: 'tx', header: t('Network out'), phone: false, value: r => r.tx?.now ?? -1, searchable: false, render: course('tx', t('Network out'), v => sizeText(v) + '/s') },
  ]
  const none = !!list.data && !list.data.machines.some(m => m.collector && m.collector.state !== 'none')
  return (
    <div className="page-stack">
      <PageHeader title={t('Dashboards')} meta={t('Machine overview')} actions={<RangeChoice value={range} onChange={r => setQuery({ range: r === '1h' ? null : r })} />} />
      {!none && <Counts label={t('Machines that need a look')} items={counts} value={state} onChange={key => setQuery({ state: key || null, page: null })} />}
      <DataTable
        label={t('Machine overview')}
        rows={list.data ? shown : undefined}
        loading={list.loading}
        error={(list.error && errorText(list.error)) || q.error}
        columns={columns}
        rowKey={r => r.m.name}
        urlState
        pageSize={100}
        searchPlaceholder={t('Search machines')}
        filterRow={group ? 1 : 0}
        filters={(groups.data?.groups.length ?? 0) > 0 && (
          <select className="filter-input" value={group} aria-label={t('Machine group')} onChange={e => setQuery({ group: e.target.value || null, page: null })}>
            <option value="">{t('All machine groups')}</option>
            {groups.data!.groups.map(g => <option key={g.id} value={g.id}>{g.path}</option>)}
          </select>
        )}
        onRowClick={r => navigate(href('/machines/' + enc(r.m.name)) + '?tab=metrics' + (range === '1h' ? '' : '&range=' + range))}
        empty={none
          ? <EmptyState icon="layout-dashboard" title={t('No collectors')} action={<Link className="button primary" href={href('/machines')}>{t('Open machines')}</Link>} />
          : <EmptyState icon="search" title={t('No machines match')} />}
      />
    </div>
  )
}
