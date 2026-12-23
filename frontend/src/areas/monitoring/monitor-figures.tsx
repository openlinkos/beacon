// What a monitor's page draws: Health, the latest checks beside the last 90 days with its figures under them, and
// ResponseTimes, each location's response time over the range chosen, with the outages behind the lines.
import { useEffect, useMemo, useRef, useState } from 'react'
import { useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { Card, Chart, Glide, HeartbeatBar, StatCard } from '../../ui'
import type { ChartSpan } from '../../ui/Chart'
import type { Beat as StripBeat } from '../../ui'
import { warnDays } from './expiry-warning'
import { beatStatus, locationName, percent } from './shared'
import type { Beat, Location, MonitorEvent, MonitorItem } from './shared'
import { uptimeOf, uptimeTone } from './uptime'

export type Stats = {
  uptime_24h?: number
  uptime_30d?: number
  uptime_1y?: number
  daily_uptime?: { day: string; uptime: number; checks: number }[] // the last 90 days (UTC), the oldest first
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

const days = 90

// Health is a monitor's state over time, in figures and as they came about.
export function Health({ m, stats: st, timed, note, tipOf }: {
  m: MonitorItem
  stats: Stats
  timed: boolean // whether it has response times
  note?: string // what stands beside the time of the last check
  tipOf: (b: Beat) => string
}) {
  const { t, format } = useI18n()
  const beats = m.state.beats ?? []
  const said = [m.state.last_check ? t('Last check {when}', { when: format.relative(m.state.last_check) }) : t('No check yet'), note]
  const warn = warnDays(m)
  const expires = (at?: string) => <>{at && <time dateTime={at} title={format.dateTime(at)}>{format.day(at)}</time>}{!warn && (at ? ' · ' : '') + t('No warning')}</>
  const time = (at: string) => (Date.now() - Date.parse(at) < 20 * 3600_000 ? format.time(at) : format.dateTime(at))
  return (
    <div className="mon-health">
      <div className="mon-strips">
        <Strip label={t('Latest checks')} note={said.filter(Boolean).join(' · ')} max={Math.max(100, beats.length)}
          beats={beats.map(b => ({ status: beatStatus(b), time: b.at, tip: tipOf(b), size: 1 }))} endOf={b => time(String(b.time))} />
        <Strip label={t('Uptime')} note={t('{count} days', { count: days })} max={days} name={t('Uptime') + ' · ' + t('{count} days', { count: days })}
          beats={dayBeats(st.daily_uptime ?? [], (day, share) => format.date(day) + ' · ' + (share === undefined ? t('No data') : percent(format, share)))} endOf={b => format.date(b.time)} />
      </div>
      <div className="mon-figures">
        {timed && <StatCard label={t('Response')} {...msCard(format, st.latency_ms ?? m.state.latency_ms)} hint={t('Current')} />}
        {timed && <StatCard label={t('Average response')} {...msCard(format, st.avg_latency_24h_ms)} hint={t('24 hours')} />}
        <StatCard label={t('Uptime')} value={percent(format, st.uptime_24h)} hint={t('24 hours')} tone={uptimeTone(st.uptime_24h)} />
        <StatCard label={t('Uptime')} value={percent(format, st.uptime_30d)} hint={t('30 days')} tone={uptimeTone(st.uptime_30d)} />
        <StatCard label={t('Uptime')} value={percent(format, st.uptime_1y)} hint={t('1 year')} tone={uptimeTone(st.uptime_1y)} />
        {st.cert_days_left !== undefined && (
          <StatCard label={t('Certificate')} value={st.cert_days_left} unit={t('days')} hint={expires(st.cert_expires_at)} tone={st.cert_days_left < (warn || 14) ? 'warning' : undefined} />
        )}
        {st.domain_days_left !== undefined && (
          <StatCard label={t('Domain')} value={st.domain_days_left} unit={t('days')} hint={expires(st.domain_expires_at)} tone={st.domain_days_left < (warn || 30) ? 'warning' : undefined} />
        )}
      </div>
    </div>
  )
}

const barOf = { good: 'up', fair: 'pending', poor: 'down' } as const

// dayBeats are the last 90 days, each in the colour a status page gives its share: all of it up, a little of it
// down, or more. A day nothing was checked on has none.
function dayBeats(shares: NonNullable<Stats['daily_uptime']>, tipOf: (day: string, share?: number) => string): StripBeat[] {
  const by = new Map(shares.map(s => [s.day, s.uptime]))
  const last = Date.parse(shares.at(-1)?.day ?? new Date().toISOString().slice(0, 10))
  return Array.from({ length: days }, (_, i) => {
    const day = new Date(last - (days - 1 - i) * 86_400_000).toISOString().slice(0, 10)
    const share = by.get(day)
    const noon = day + 'T12:00:00' // the same day wherever it is read
    const uptime = uptimeOf(share)
    return { status: uptime ? barOf[uptime] : 'none', time: noon, tip: tipOf(noon, share), size: 1 }
  })
}

// Strip is a row of bars with what it shows over it and when it begins and ends under it: as many bars as there is
// room for, the latest ones (ui/HeartbeatBar.tsx draws a bar and its gap on six pixels).
function Strip({ label, note, name, beats, max, endOf }: { label: string; note: string; name?: string; beats: StripBeat[]; max: number; endOf: (b: StripBeat) => string }) {
  const box = useRef<HTMLDivElement>(null)
  const [room, setRoom] = useState(max)
  useEffect(() => {
    const observer = new ResizeObserver(([entry]) => setRoom(Math.max(1, Math.floor((entry.contentRect.width + 3) / 6))))
    observer.observe(box.current!)
    return () => observer.disconnect()
  }, [])
  const shown = beats.slice(-Math.min(max, room))
  return (
    <div className="mon-strip">
      <p><span>{label}</span><small>{note}</small></p>
      <div ref={box}><HeartbeatBar beats={shown} max={max} label={name} /></div>
      <p className="mon-strip-ends">
        {shown.length > 1 && <><time>{shown.length >= Math.min(max, room) && endOf(shown[0])}</time><time>{endOf(shown.at(-1)!)}</time></>}
      </p>
    </div>
  )
}

const ranges = ['1h', '3h', '6h', '24h', '7d'] as const

// legendColours are the chart's colours, in its order (ui/chart-uplot.tsx).
const legendColours = ['--series-1', '--series-2', '--series-3', '--series-4', '--series-5', '--series-6']

export function ResponseTimes({ m, events, locations }: { m: MonitorItem; events: MonitorEvent[]; locations: Location[] }) {
  const { t, format } = useI18n()
  const [range, setRange] = useState<(typeof ranges)[number]>('24h')
  const rt = useResource<{ response_time: ResponseTimes }>('/monitors/' + encodeURIComponent(m.id) + '/stats', { interval: 60_000, query: { range } })
  // The range before stays in sight until the next is read.
  const kept = useRef(rt.data)
  if (rt.data) kept.current = rt.data
  const read = rt.data ?? kept.current
  // A new monitor's range has one point or none yet (a 24-hour range has one every 15 minutes): until it has more,
  // the chart draws the latest checks, as their bar shows them.
  const { times, series, latest } = useMemo(() => {
    const ranged = chartData(read?.response_time.series ?? [])
    if (ranged.times.length > 1 || !read) return { ...ranged, latest: false }
    const checks = chartData(beatSeries(m.state.beats ?? []))
    return checks.times.length > 1 ? { ...checks, latest: true } : { ...ranged, latest: false }
  }, [read, m.state.beats])
  const named = useMemo(() => series.map(s => ({ ...s, label: locationName(locations, s.label) })), [series, locations])
  const word = t('Down')
  const outages = useMemo(() => outagesOf(events, word), [events, word])
  return (
    <Card title={t('Response time')} actions={(
      <Glide className="choice-row" label={t('Range')}>
        {ranges.map(r => (
          <button key={r} type="button" aria-pressed={r === range} onClick={() => setRange(r)}>{r === '7d' ? t('{count} days', { count: 7 }) : r === '1h' ? t('1 hour') : t('{count} hours', { count: parseInt(r) })}</button>
        ))}
      </Glide>
    )}>
      <div className="mon-chart" aria-busy={rt.loading && !!read}>
        {times.length > 1
          ? (
            <>
              {(named.length > 1 || latest) && (
                <ul className="mon-legend" aria-hidden="true">
                  {named.length > 1 && named.map((s, i) => <li key={s.label} style={{ ['--swatch' as string]: `var(${legendColours[i % legendColours.length]})` }}>{s.label}</li>)}
                  {latest && <li className="mon-legend-note">{t('Latest checks')}</li>}
                </ul>
              )}
              <Chart label={t('Response time by location')} times={times} series={named} outages={outages}
                format={v => format.number(v < 10 ? Math.round(v * 10) / 10 : Math.round(v)) + ' ms'} />
            </>
          )
          : <p className="mon-chart-empty">{rt.loading ? t('Loading…') : t('No response times in this range')}</p>}
      </div>
    </Card>
  )
}

// outagesOf are the spans a monitor was down, from its changes of state (the newest first).
function outagesOf(events: MonitorEvent[], label: string): ChartSpan[] {
  return events.flatMap((e, i) => (e.status === 'down' ? [{ from: Date.parse(e.at) / 1000, to: (i ? Date.parse(events[i - 1].at) : Date.now()) / 1000, label }] : []))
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
  return v === undefined || v === null ? { value: '–' } : { value: v < 1 ? '<1' : fmt.number(Math.round(v)), unit: 'ms' }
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
