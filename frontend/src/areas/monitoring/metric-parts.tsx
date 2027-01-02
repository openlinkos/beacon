// What the pages that draw metrics share: the queries read again on one clock, never faster than the collectors
// write, the range and the refresh chosen over the panels, a chart's legend, and the small line a row of a list
// carries. lib/metrics.ts has the arithmetic.
import { useEffect, useMemo, useRef, useState } from 'react'
import { Icon } from '../../icons'
import { api, ApiError } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { aligned, ranges, spanOf, toneOf } from '../../lib/metrics'
import type { InstantAnswer, Line, Range, RangeAnswer, Span, Vector } from '../../lib/metrics'
import { Glide } from '../../ui'
import { seriesColours } from '../../ui/Chart'

// rangeName says a range in words: 1 hour, 6 hours, 7 days.
export function useRangeName(): (r: Range) => string {
  const { t } = useI18n()
  return r => (r === '7d' ? t('{count} days', { count: 7 }) : r === '1h' ? t('1 hour') : t('{count} hours', { count: parseInt(r) }))
}

// RangeChoice chooses the time the panels cover.
export function RangeChoice({ value, onChange }: { value: Range; onChange: (r: Range) => void }) {
  const { t } = useI18n()
  const name = useRangeName()
  return (
    <Glide className="choice-row" label={t('Range')}>
      {ranges.map(r => <button key={r} type="button" aria-pressed={r === value} onClick={() => onChange(r)}>{name(r)}</button>)}
    </Glide>
  )
}

const everies = [30, 60, 300]

// RefreshChoice chooses how often the panels are read again, never more often than the collector writes, and reads
// them now.
export function RefreshChoice({ value, least = 15, busy, onChange, onNow }: { value: number; least?: number; busy?: boolean; onChange: (seconds: number) => void; onNow: () => void }) {
  const { t, format } = useI18n()
  const offered = everies.filter(s => s >= least)
  return (
    <div className="metric-refresh">
      <select className="filter-input" aria-label={t('Refresh')} value={offered.includes(value) ? value : 0} onChange={e => onChange(Number(e.target.value))}>
        <option value={0}>{t('No refresh')}</option>
        {offered.map(s => <option key={s} value={s}>{t('Every {time}', { time: format.duration(s * 1000) })}</option>)}
      </select>
      <button type="button" className="button icon-only" aria-label={t('Refresh now')} title={t('Refresh now')} aria-busy={busy} onClick={onNow}><Icon name="refresh-cw" size="xs" /></button>
    </div>
  )
}

// useClock is a number that changes every seconds while the page is in sight (0: never), and when now() is called:
// the queries that take it are asked again.
export function useClock(seconds: number): [number, () => void] {
  const [tick, setTick] = useState(0)
  useEffect(() => {
    if (!seconds) return
    const timer = window.setInterval(() => { if (document.visibilityState === 'visible') setTick(n => n + 1) }, seconds * 1000)
    return () => window.clearInterval(timer)
  }, [seconds])
  return [tick, () => setTick(n => n + 1)]
}

type Asked<T> = { data?: T; error?: string; loading: boolean }

// useAnswer asks path with query again whenever key changes, keeps the last answer in sight meanwhile, and says an
// error as the API said it.
function useAnswer<T>(path: string, query: Record<string, string | number> | null, key: string): Asked<T> {
  const [state, setState] = useState<{ data?: T; error?: string; of?: string }>({})
  const [loading, setLoading] = useState(false)
  const asked = useRef(query)
  asked.current = query
  useEffect(() => {
    if (!asked.current) { setState({}); return }
    const c = new AbortController()
    setLoading(true)
    api.get<T>(path, { query: asked.current, signal: c.signal })
      .then(data => { if (!c.signal.aborted) setState({ data, of: key }) })
      .catch((err: unknown) => {
        if (c.signal.aborted || (err instanceof DOMException && err.name === 'AbortError')) return
        setState({ error: err instanceof ApiError ? err.message : String(err), of: key })
      })
      .finally(() => { if (!c.signal.aborted) setLoading(false) })
    return () => c.abort()
  }, [path, key])
  return { data: state.data, error: state.error, loading }
}

export type Ranged = { times: number[]; lines: Line[]; span: Span; error?: string; loading: boolean; read: boolean }

// useRangeQuery reads expr over range, ending now, again at every tick.
export function useRangeQuery(expr: (span: Span) => string, range: Range, tick: number, o: { interval?: number; points?: number; off?: boolean } = {}): Ranged {
  const span = useMemo(() => spanOf(range, Date.now() / 1000, o.interval, o.points), [range, tick, o.interval, o.points])
  const query = o.off ? null : expr(span)
  const a = useAnswer<RangeAnswer>('/metrics/query_range', query === null ? null : { query, start: span.start, end: span.end, step: span.step }, query + ' ' + span.end + ' ' + tick)
  // the span an answer was asked with stays with it until the next one comes
  const kept = useRef<{ answer?: RangeAnswer; span: Span }>({ span })
  if (a.data && a.data !== kept.current.answer) kept.current = { answer: a.data, span }
  const drawn = useMemo(() => aligned(kept.current.answer?.data.result ?? [], kept.current.span), [kept.current.answer])
  return { ...drawn, span: kept.current.span, error: a.error, loading: a.loading, read: !!kept.current.answer || !!a.error }
}

// useInstantQuery reads expr now, again at every tick.
export function useInstantQuery(expr: string | null, tick: number): { result: Vector; error?: string; loading: boolean; read: boolean } {
  const a = useAnswer<InstantAnswer>('/metrics/query', expr === null ? null : { query: expr }, expr + ' ' + tick)
  const result = useMemo(() => (Array.isArray(a.data?.data.result) && a.data?.data.resultType === 'vector' ? (a.data.data.result as Vector) : []), [a.data])
  return { result, error: a.error, loading: a.loading, read: !!a.data || !!a.error }
}

// Legend names a chart's series in its colours, in its order.
export function Legend({ names }: { names: string[] }) {
  return (
    <ul className="mon-legend" aria-hidden="true">
      {names.map((n, i) => <li key={i + n} style={{ ['--swatch' as string]: `var(${seriesColours[i % seriesColours.length]})` }}>{n}</li>)}
    </ul>
  )
}

// Spark is a value's course in a row of a list: one line from nought to its largest value, or to top.
export function Spark({ values, top, label }: { values: (number | null)[]; top?: number; label: string }) {
  const width = 72
  const height = 20
  const known = values.filter((v): v is number => v !== null)
  if (known.length < 2) return <span className="spark" aria-hidden="true" />
  const max = Math.max(top ?? 0, ...known) || 1
  const x = (i: number) => (i / (values.length - 1)) * width
  const y = (v: number) => height - 1.5 - (Math.min(v, max) / max) * (height - 3)
  // a gap in the values is a gap in the line
  let d = ''
  let pen = false
  values.forEach((v, i) => {
    if (v === null) { pen = false; return }
    d += (pen ? 'L' : 'M') + x(i).toFixed(1) + ' ' + y(v).toFixed(1)
    pen = true
  })
  return <svg className="spark" viewBox={`0 0 ${width} ${height}`} width={width} height={height} role="img" aria-label={label}><path d={d} /></svg>
}

// Meter is a share of a whole as a bar: plain until it is high, then in the state's colour.
export function Meter({ value, critical }: { value: number; critical?: boolean }) {
  return <span className="meter" data-tone={toneOf(value, critical)} aria-hidden="true"><i style={{ width: Math.max(0, Math.min(100, value)) + '%' }} /></span>
}
