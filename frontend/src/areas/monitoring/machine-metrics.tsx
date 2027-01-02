// A machine's metrics, on its own page: what its collector writes, by resource in the order of the USE method
// (utilisation, saturation, errors): CPU, memory, disks, filesystems, network, the system, and its processes by
// group. The panels are built in and share one range and one refresh; each resource is one request
// (lib/metrics.ts batches its panels' expressions), read no more often than the collector writes. The names are
// node_exporter's and process-exporter's, so the expressions are the ones their dashboards use.
import { useMemo, useState } from 'react'
import type { ReactNode } from 'react'
import { msg, useI18n } from '../../lib/i18n'
import { asRange, batch, byKey, quoted, sizeText, unitText } from '../../lib/metrics'
import type { Labels, Line, Range, Span, Unit } from '../../lib/metrics'
import { setQuery, useQueryParam } from '../../lib/router'
import { Card, Chart, DataTable, EmptyState } from '../../ui'
import type { Column } from '../../ui'
import { Legend, RangeChoice, RefreshChoice, useClock, useInstantQuery, useRangeQuery } from './metric-parts'

type T = (text: string, vars?: Record<string, string | number>) => string

// One line of a panel: its expression for the machine (h is the selector host="NAME", w the window of a rate),
// and what its series are called, from their labels.
type SeriesDef = { key: string; expr: (h: string, w: string) => string; name: (m: Labels, t: T) => string }
type PanelDef = { key: string; title: string; unit: Unit; stacked?: boolean; area?: boolean; max?: number; series: SeriesDef[] }
type SectionDef = { key: string; title: string; panels: PanelDef[] }

const word = (text: string) => (_m: Labels, t: T) => t(text)
const plain = (text: string) => () => text
const label = (key: string) => (m: Labels) => m[key] ?? ''
const labelWith = (key: string, text: string) => (m: Labels, t: T) => (m[key] ?? '') + ' ' + t(text)
const cpu = (mode: string) => (h: string, w: string) => `avg(rate(node_cpu_seconds_total{${h},mode=~"${mode}"}[${w}])) * 100`
// a filesystem a person looks after: no pseudo filesystems
const fs = 'fstype!~"tmpfs|devtmpfs|overlay|squashfs|ramfs|autofs"'

const sections: SectionDef[] = [
  {
    key: 'cpu', title: 'CPU', panels: [
      {
        key: 'usage', title: msg('CPU usage'), unit: 'percent', stacked: true, max: 100, series: [
          { key: 'user', expr: cpu('user|nice'), name: plain('user') },
          { key: 'system', expr: cpu('system'), name: plain('system') },
          { key: 'iowait', expr: cpu('iowait'), name: plain('iowait') },
          { key: 'irq', expr: (h, w) => `avg(sum by (cpu) (rate(node_cpu_seconds_total{${h},mode=~"irq|softirq"}[${w}]))) * 100`, name: plain('irq') },
          { key: 'steal', expr: cpu('steal'), name: plain('steal') },
        ],
      },
      {
        key: 'load', title: msg('Load'), unit: 'count', series: [
          { key: '1', expr: h => `node_load1{${h}}`, name: word(msg('1 minute')) },
          { key: '5', expr: h => `node_load5{${h}}`, name: word(msg('5 minutes')) },
          { key: '15', expr: h => `node_load15{${h}}`, name: word(msg('15 minutes')) },
          { key: 'cores', expr: h => `count(node_cpu_online{${h}} == 1)`, name: word(msg('CPU cores')) },
        ],
      },
      {
        key: 'pressure', title: msg('Pressure'), unit: 'percent', series: [
          { key: 'cpu', expr: (h, w) => `rate(node_pressure_cpu_waiting_seconds_total{${h}}[${w}]) * 100`, name: plain('CPU') },
          { key: 'memory', expr: (h, w) => `rate(node_pressure_memory_waiting_seconds_total{${h}}[${w}]) * 100`, name: word(msg('Memory')) },
          { key: 'io', expr: (h, w) => `rate(node_pressure_io_waiting_seconds_total{${h}}[${w}]) * 100`, name: plain('IO') },
        ],
      },
    ],
  },
  {
    key: 'memory', title: msg('Memory'), panels: [
      {
        key: 'memory', title: msg('Memory usage'), unit: 'bytes', stacked: true, series: [
          { key: 'used', expr: h => `node_memory_MemTotal_bytes{${h}} - node_memory_MemAvailable_bytes{${h}}`, name: word(msg('Used')) },
          { key: 'available', expr: h => `node_memory_MemAvailable_bytes{${h}}`, name: word(msg('Available')) },
        ],
      },
      {
        key: 'swap', title: msg('Swap'), unit: 'bytes', area: true, series: [
          { key: 'used', expr: h => `node_memory_SwapTotal_bytes{${h}} - node_memory_SwapFree_bytes{${h}}`, name: word(msg('Used')) },
          { key: 'total', expr: h => `node_memory_SwapTotal_bytes{${h}}`, name: word(msg('Total')) },
        ],
      },
      {
        key: 'oom', title: msg('OOM kills'), unit: 'count', area: true, series: [
          { key: 'kills', expr: (h, w) => `increase(node_vmstat_oom_kill{${h}}[${w}])`, name: word(msg('OOM kills')) },
        ],
      },
    ],
  },
  {
    key: 'disk', title: msg('Disks'), panels: [
      {
        key: 'util', title: msg('Disk utilisation'), unit: 'percent', max: 100, series: [
          { key: 'busy', expr: (h, w) => `rate(node_disk_io_time_seconds_total{${h}}[${w}]) * 100`, name: label('device') },
        ],
      },
      {
        key: 'await', title: msg('IO time'), unit: 'ms', series: [
          { key: 'read', expr: (h, w) => `rate(node_disk_read_time_seconds_total{${h}}[${w}]) / rate(node_disk_reads_completed_total{${h}}[${w}]) * 1000`, name: labelWith('device', msg('read')) },
          { key: 'write', expr: (h, w) => `rate(node_disk_write_time_seconds_total{${h}}[${w}]) / rate(node_disk_writes_completed_total{${h}}[${w}]) * 1000`, name: labelWith('device', msg('write')) },
        ],
      },
      {
        key: 'throughput', title: msg('Disk throughput'), unit: 'bytes/s', series: [
          { key: 'read', expr: (h, w) => `rate(node_disk_read_bytes_total{${h}}[${w}])`, name: labelWith('device', msg('read')) },
          { key: 'write', expr: (h, w) => `rate(node_disk_written_bytes_total{${h}}[${w}])`, name: labelWith('device', msg('write')) },
        ],
      },
    ],
  },
  {
    key: 'filesystem', title: msg('Filesystems'), panels: [
      {
        key: 'space', title: msg('Space used'), unit: 'percent', max: 100, series: [
          { key: 'used', expr: h => `100 - node_filesystem_avail_bytes{${h},${fs}} / node_filesystem_size_bytes{${h},${fs}} * 100`, name: label('mountpoint') },
        ],
      },
      {
        key: 'inodes', title: msg('Inodes used'), unit: 'percent', max: 100, series: [
          { key: 'used', expr: h => `100 - node_filesystem_files_free{${h},${fs}} / node_filesystem_files{${h},${fs}} * 100`, name: label('mountpoint') },
        ],
      },
    ],
  },
  {
    key: 'network', title: msg('Network'), panels: [
      {
        key: 'throughput', title: msg('Network throughput'), unit: 'bytes/s', series: [
          { key: 'in', expr: (h, w) => `rate(node_network_receive_bytes_total{${h}}[${w}])`, name: labelWith('device', msg('in')) },
          { key: 'out', expr: (h, w) => `rate(node_network_transmit_bytes_total{${h}}[${w}])`, name: labelWith('device', msg('out')) },
        ],
      },
      {
        key: 'errors', title: msg('Network errors'), unit: '/s', series: [
          { key: 'in', expr: (h, w) => `sum(rate(node_network_receive_errs_total{${h}}[${w}]))`, name: word(msg('in')) },
          { key: 'out', expr: (h, w) => `sum(rate(node_network_transmit_errs_total{${h}}[${w}]))`, name: word(msg('out')) },
        ],
      },
      {
        key: 'drops', title: msg('Dropped packets'), unit: '/s', series: [
          { key: 'in', expr: (h, w) => `sum(rate(node_network_receive_drop_total{${h}}[${w}]))`, name: word(msg('in')) },
          { key: 'out', expr: (h, w) => `sum(rate(node_network_transmit_drop_total{${h}}[${w}]))`, name: word(msg('out')) },
        ],
      },
      {
        key: 'retransmits', title: msg('TCP retransmits'), unit: '/s', series: [
          { key: 'segments', expr: (h, w) => `rate(node_netstat_Tcp_RetransSegs{${h}}[${w}])`, name: word(msg('Retransmitted segments')) },
          { key: 'listen', expr: (h, w) => `rate(node_netstat_TcpExt_ListenDrops{${h}}[${w}])`, name: word(msg('Listen drops')) },
        ],
      },
      {
        key: 'connections', title: msg('TCP connections'), unit: 'count', series: [
          { key: 'established', expr: h => `node_netstat_Tcp_CurrEstab{${h}}`, name: word(msg('Established')) },
          { key: 'inuse', expr: h => `node_sockstat_TCP_inuse{${h}}`, name: word(msg('In use')) },
          { key: 'tw', expr: h => `node_sockstat_TCP_tw{${h}}`, name: plain('TIME_WAIT') },
        ],
      },
      {
        key: 'conntrack', title: msg('Connection tracking'), unit: 'percent', max: 100, area: true, series: [
          { key: 'used', expr: h => `node_nf_conntrack_entries{${h}} / node_nf_conntrack_entries_limit{${h}} * 100`, name: word(msg('Used')) },
        ],
      },
    ],
  },
  {
    key: 'system', title: msg('Operating system'), panels: [
      {
        key: 'filefd', title: msg('File descriptors'), unit: 'count', area: true, series: [
          { key: 'allocated', expr: h => `node_filefd_allocated{${h}}`, name: word(msg('Allocated')) },
        ],
      },
      {
        key: 'processes', title: msg('Processes'), unit: 'count', series: [
          { key: 'all', expr: h => `node_processes_pids{${h}}`, name: word(msg('Total')) },
          { key: 'running', expr: h => `node_procs_running{${h}}`, name: word(msg('Running')) },
          { key: 'blocked', expr: h => `node_procs_blocked{${h}}`, name: word(msg('Blocked')) },
        ],
      },
      {
        key: 'switches', title: msg('Context switches'), unit: '/s', series: [
          { key: 'switches', expr: (h, w) => `rate(node_context_switches_total{${h}}[${w}])`, name: word(msg('Context switches')) },
        ],
      },
      {
        key: 'clock', title: msg('Clock offset'), unit: 'ms', series: [
          { key: 'offset', expr: h => `node_timex_offset_seconds{${h}} * 1000`, name: word(msg('Clock offset')) },
        ],
      },
    ],
  },
]

type Drawn = { names: string[]; series: { label: string; values: (number | null)[] }[] }

// drawnOf are a panel's series in its order, those of one expression by name.
function drawnOf(p: PanelDef, section: string, by: Map<string, Line[]>, t: T): Drawn {
  const series = p.series.flatMap(s => (by.get(section + '.' + p.key + '.' + s.key) ?? [])
    .map(l => ({ label: s.name(l.metric, t).trim(), values: l.values }))
    .sort((a, b) => a.label.localeCompare(b.label, undefined, { numeric: true })))
    .filter(s => s.values.some(v => v !== null))
  return { names: series.map(s => s.label), series }
}

// Section is one resource: its panels side by side, from one request.
function Section({ s, host, range, tick, interval }: { s: SectionDef; host: string; range: Range; tick: number; interval: number }) {
  const { t } = useI18n()
  const expr = (span: Span) => {
    const h = 'host=' + quoted(host)
    const w = span.window + 's'
    return batch(Object.fromEntries(s.panels.flatMap(p => p.series.map(x => [s.key + '.' + p.key + '.' + x.key, x.expr(h, w)]))))
  }
  const q = useRangeQuery(expr, range, tick, { interval })
  const by = useMemo(() => byKey(q.lines), [q.lines])
  return (
    <section className="metric-section" aria-label={t(s.title)} aria-busy={q.loading}>
      <h2>{t(s.title)}</h2>
      <div className="metric-panels">
        {s.panels.map(p => <Panel key={p.key} p={p} drawn={drawnOf(p, s.key, by, t)} times={q.times} span={q.span} state={q.error ? q.error : q.read ? '' : t('Loading…')} />)}
      </div>
    </section>
  )
}

// Panel is one chart with its name over it, its series named in their colours; without data it says so.
function Panel({ p, drawn, times, span, state }: { p: PanelDef; drawn: Drawn; times: number[]; span: Span; state: string }) {
  const { t } = useI18n()
  const format = useMemo(() => (v: number) => unitText(p.unit, v), [p.unit])
  const range = useMemo((): [number, number] => [span.start, span.end], [span.start, span.end])
  return (
    <Card title={t(p.title)}>
      {drawn.series.length > 0
        ? (
          <div className="metric-chart">
            <Legend names={drawn.names} />
            <Chart label={t(p.title)} times={times} series={drawn.series} height={150} format={format} stacked={p.stacked} area={p.area} max={p.max} range={range} sync="machine" />
          </div>
        )
        : <p className="metric-empty" role={state && state !== t('Loading…') ? 'alert' : undefined}>{state || t('No data')}</p>}
    </Card>
  )
}

type ProcessGroup = { name: string; count?: number; cpu?: number; memory?: number; files?: number; threads?: number }

// Processes are the machine's process groups as its collector counts them: the ones its collection configuration
// names, and those that use the most CPU or memory.
function Processes({ host, tick, window }: { host: string; tick: number; window: number }) {
  const { t, format } = useI18n()
  const h = 'host=' + quoted(host)
  const q = useInstantQuery(batch({
    count: `namedprocess_namegroup_num_procs{${h}}`,
    cpu: `sum by (groupname) (rate(namedprocess_namegroup_cpu_seconds_total{${h}}[${window}s]))`,
    memory: `namedprocess_namegroup_memory_bytes{${h},memtype="resident"}`,
    files: `namedprocess_namegroup_open_filedesc{${h}}`,
    threads: `namedprocess_namegroup_num_threads{${h}}`,
  }), tick)
  const rows = useMemo(() => {
    const by = new Map<string, ProcessGroup>()
    for (const s of q.result) {
      const name = s.metric.groupname
      const v = Number(s.value[1])
      if (!name || !Number.isFinite(v)) continue
      const row = by.get(name) ?? { name }
      row[s.metric.q as 'count'] = v
      by.set(name, row)
    }
    return [...by.values()]
  }, [q.result])
  const figure = (v: number | undefined, say: (v: number) => string) => (v === undefined ? <span className="muted-text">–</span> : <span className="metric-figure">{say(v)}</span>)
  const columns: Column<ProcessGroup>[] = [
    { key: 'name', header: t('Process'), primary: true, render: r => <code className="mono-text">{r.name}</code> },
    { key: 'count', header: t('Instances'), align: 'end', value: r => r.count ?? -1, render: r => figure(r.count, v => format.number(v)) },
    { key: 'cpu', header: t('CPU (cores)'), align: 'end', value: r => r.cpu ?? -1, render: r => figure(r.cpu, v => v.toFixed(2)) }, // as many cores as the group keeps busy
    { key: 'memory', header: t('Memory'), align: 'end', value: r => r.memory ?? -1, render: r => figure(r.memory, sizeText) },
    { key: 'files', header: t('Open files'), align: 'end', value: r => r.files ?? -1, render: r => figure(r.files, v => format.number(v)) },
    { key: 'threads', header: t('Threads'), align: 'end', value: r => r.threads ?? -1, render: r => figure(r.threads, v => format.number(v)) },
  ]
  return (
    <>
      <h2 className="metric-heading">{t('Processes')}</h2>
      <DataTable label={t('Processes')} rows={q.read ? rows : undefined} loading={!q.read} error={q.error} columns={columns} rowKey={r => r.name}
        search={false} pageSize={0} defaultSort={{ key: 'cpu', dir: 'desc' }} empty={<EmptyState icon="layers" title={t('No data')} />} />
    </>
  )
}

export type CollectorState = { state: 'none' | 'installing' | 'reporting' | 'silent'; version?: string; last_seen?: string | null; interval_seconds?: number }

// Facts are what the machine is, over its panels: how long it has run, its CPUs, its memory, its kernel.
function Facts({ host, tick, collector, state }: { host: string; tick: number; collector: CollectorState; state: ReactNode }) {
  const { t, format } = useI18n()
  const h = 'host=' + quoted(host)
  const q = useInstantQuery(batch({
    uptime: `node_time_seconds{${h}} - node_boot_time_seconds{${h}}`,
    cores: `count(node_cpu_online{${h}} == 1)`,
    memory: `node_memory_MemTotal_bytes{${h}}`,
    uname: `node_uname_info{${h}}`,
  }), tick)
  const of = (key: string) => q.result.find(s => s.metric.q === key)
  const value = (key: string) => { const s = of(key); return s ? Number(s.value[1]) : undefined }
  const uname = of('uname')?.metric
  const facts: [string, ReactNode][] = [
    [t('Collector'), <>{state}{collector.version && <small className="muted-text"> {collector.version}</small>}</>],
    [t('Running for'), value('uptime') !== undefined ? format.duration(value('uptime')! * 1000) : '–'],
    [t('CPU cores'), value('cores') !== undefined ? format.number(value('cores')!) : '–'],
    [t('Memory'), value('memory') !== undefined ? sizeText(value('memory')!) : '–'],
    [t('Kernel'), uname ? [uname.sysname, uname.release, uname.machine].filter(Boolean).join(' ') : '–'],
    [t('Collection interval'), collector.interval_seconds ? format.duration(collector.interval_seconds * 1000) : '–'],
  ]
  return (
    <Card>
      <dl className="facts-line">
        {facts.map(([name, said]) => <div key={name}><dt>{name}</dt><dd>{said}</dd></div>)}
      </dl>
    </Card>
  )
}

// MachineMetrics is the tab Monitoring of a machine's page. state is the collector's, drawn by the page that
// knows its words; install its action where there is no collector yet.
export function MachineMetrics({ host, collector, state, install, configure }: {
  host: string
  collector?: CollectorState
  state: ReactNode
  install?: ReactNode
  configure?: ReactNode
}) {
  const { t } = useI18n()
  const range = asRange(useQueryParam('range'))
  const interval = collector?.interval_seconds || 15
  const [every, setEvery] = useState(() => Math.max(60, [30, 60, 300].find(s => s >= interval) ?? 0))
  const [tick, now] = useClock(every)
  if (!collector || collector.state === 'none' || (collector.state === 'installing' && !collector.last_seen)) {
    return collector?.state === 'installing'
      ? <EmptyState icon="activity" title={t('Installing the collector')} />
      : <EmptyState icon="activity" title={t('No collector')} action={install} />
  }
  return (
    <>
      <div className="metric-bar">
        <RangeChoice value={range} onChange={r => setQuery({ range: r === '1h' ? null : r })} />
        <RefreshChoice value={every} least={interval} onChange={setEvery} onNow={now} />
        {configure}
      </div>
      <Facts host={host} tick={tick} collector={collector} state={state} />
      {sections.map(s => <Section key={s.key} s={s} host={host} range={range} tick={tick} interval={interval} />)}
      <Processes host={host} tick={tick} window={Math.max(60, 4 * interval)} />
    </>
  )
}
