// Metric queries as the console asks them (GET /api/v1/metrics/query and /query_range, Prometheus' own answers):
// the ranges a dashboard offers with the step each is drawn at, several expressions asked in one request, the
// answers laid on one time axis, and numbers said with their units.

export const ranges = ['1h', '6h', '24h', '7d'] as const
export type Range = (typeof ranges)[number]

export const rangeSeconds: Record<Range, number> = { '1h': 3600, '6h': 21_600, '24h': 86_400, '7d': 604_800 }

// asRange is a range as the address names it, or the default.
export function asRange(value: string, otherwise: Range = '1h'): Range {
  return (ranges as readonly string[]).includes(value) ? (value as Range) : otherwise
}

// Span is a range query's time: from start to end (Unix seconds) every step seconds, and the window rates are
// taken over.
export type Span = { start: number; end: number; step: number; window: number }

// spanOf is the span of a range that ends now, drawn with about points points. Its end is a whole step, so that a
// query asked again within a step is the same query, and no step is shorter than the collection interval; a rate
// is taken over the step, and over four collections at the least.
export function spanOf(range: Range, now: number, interval = 15, points = 240): Span {
  const step = Math.max(niceStep(rangeSeconds[range] / points), interval)
  const end = Math.floor(now / step) * step
  return { start: end - rangeSeconds[range], end, step, window: Math.max(step, 4 * interval) }
}

const steps = [5, 10, 15, 30, 60, 120, 300, 600, 900, 1800, 3600, 7200, 14_400]

// niceStep is the first of the usual steps that is no shorter than seconds.
export function niceStep(seconds: number): number {
  return steps.find(s => s >= seconds) ?? steps[steps.length - 1]
}

// quoted is a label's value as PromQL writes it.
export function quoted(value: string): string {
  return '"' + value.replace(/\\/g, '\\\\').replace(/"/g, '\\"').replace(/\n/g, '\\n') + '"'
}

// batch asks several expressions as one: each one's series come back with its key as the label q.
export function batch(parts: Record<string, string>): string {
  const all = Object.entries(parts).map(([key, expr]) => `label_set(${expr}, "q", ${quoted(key)})`)
  return all.length === 1 ? all[0] : 'union(' + all.join(', ') + ')'
}

export type Labels = Record<string, string>
export type Matrix = { metric: Labels; values: [number, string][] }[]
export type Vector = { metric: Labels; value: [number, string] }[]
export type RangeAnswer = { status: string; data: { resultType: string; result: Matrix } }
export type InstantAnswer = { status: string; data: { resultType: string; result: Vector | [number, string] } }

// Line is one series on the shared time axis: its labels, and a value for each time or null where it has none.
export type Line = { metric: Labels; values: (number | null)[] }

const number = (text: string): number | null => {
  const v = Number(text)
  return Number.isFinite(v) ? v : null
}

// aligned lays a range query's series on the span's times.
export function aligned(result: Matrix, span: Span): { times: number[]; lines: Line[] } {
  const count = Math.floor((span.end - span.start) / span.step) + 1
  const times = Array.from({ length: count }, (_, i) => span.start + i * span.step)
  const lines = result.map(s => {
    const values: (number | null)[] = times.map(() => null)
    for (const [at, text] of s.values) {
      const i = Math.round((at - span.start) / span.step)
      if (i >= 0 && i < count) values[i] = number(text)
    }
    return { metric: s.metric, values: bridged(values) }
  })
  return { times, lines }
}

// bridged joins the samples of a series that is written less often than it is drawn (a collector every minute, a
// step of 15 seconds): the times between two samples take the line between them. How far apart samples may be
// follows the spacing around them, the largest of the two distances before and the two after, so that a series whose interval was
// changed stays one line. A gap of more than twice that stays a gap, since there the series stopped.
export function bridged(values: (number | null)[]): (number | null)[] {
  const at: number[] = []
  values.forEach((v, i) => { if (v !== null) at.push(i) })
  if (at.length < 2) return values
  const gap = (k: number) => (k >= 1 && k < at.length ? at[k] - at[k - 1] : 0) // the distance that ends at sample k
  const out = [...values]
  for (let k = 1; k < at.length; k++) {
    const from = at[k - 1], to = at[k]
    const around = Math.max(gap(k - 2), gap(k - 1), gap(k + 1), gap(k + 2))
    // among samples at every step a time without a value is a gap
    if (to - from < 2 || (around > 0 && (around < 2 || to - from > 2 * around))) continue
    for (let i = from + 1; i < to; i++) out[i] = values[from]! + ((values[to]! - values[from]!) * (i - from)) / (to - from)
  }
  return out
}

// warnAt and criticalAt are the shares, in percent, from which the built-in alert rules speak (internal/rules/builtin.go):
// CPU over 90, memory and a filesystem with less than 10 % left, and critical with less than 5 %. The pages colour
// and count by the same numbers, so that a page and an alert never say different things.
export const warnAt = 90
export const criticalAt = 95

// toneOf is the state of a share: critical only where a rule is (memory and filesystems, not CPU).
export function toneOf(value: number | null | undefined, critical = false): 'danger' | 'warning' | undefined {
  if (value === null || value === undefined) return undefined
  return critical && value >= criticalAt ? 'danger' : value >= warnAt ? 'warning' : undefined
}

// byKey sorts lines by the expression they answer (batch's label q).
export function byKey(lines: Line[]): Map<string, Line[]> {
  const by = new Map<string, Line[]>()
  for (const l of lines) by.set(l.metric.q ?? '', [...(by.get(l.metric.q ?? '') ?? []), l])
  return by
}

// last is a line's latest value, when it is among its last few: a series that stopped has none.
export function last(values: (number | null)[], within = 3): number | null {
  for (let i = values.length - 1; i >= Math.max(0, values.length - within); i--) {
    if (values[i] !== null) return values[i]
  }
  return null
}

// seriesName is a series as PromQL writes it: name{label="value"}.
export function seriesName(metric: Labels): string {
  const labels = Object.entries(metric).filter(([k]) => k !== '__name__').map(([k, v]) => k + '=' + quoted(v))
  return (metric.__name__ ?? '') + (labels.length || !metric.__name__ ? '{' + labels.join(', ') + '}' : '')
}

const trim = (v: number, digits: number) => String(Number(v.toFixed(digits)))

// percentText is a percentage: 7.4%, 83%.
export function percentText(v: number): string {
  return trim(v, Math.abs(v) < 10 ? 1 : 0) + '%'
}

const binary = ['B', 'KiB', 'MiB', 'GiB', 'TiB', 'PiB']

// sizeText is a number of bytes in binary units: 512 B, 1.5 MiB, 32 GiB.
export function sizeText(v: number): string {
  let i = 0
  let n = Math.abs(v)
  while (n >= 1024 && i < binary.length - 1) { n /= 1024; i++ }
  return (v < 0 ? '-' : '') + trim(n, n < 10 && i > 0 ? 1 : 0) + ' ' + binary[i]
}

// countText is a count, short: 0.25, 812, 1.2 k, 3.4 M.
export function countText(v: number): string {
  const n = Math.abs(v)
  if (n >= 1e9) return trim(v / 1e9, 1) + ' G'
  if (n >= 1e6) return trim(v / 1e6, 1) + ' M'
  if (n >= 1e4) return trim(v / 1e3, 1) + ' k'
  return trim(v, n < 10 ? 2 : n < 100 ? 1 : 0)
}

export type Unit = 'percent' | 'bytes' | 'bytes/s' | 'count' | '/s' | 'ms'

// unitText says a value in its unit, as an axis and a tooltip have it.
export function unitText(unit: Unit, v: number): string {
  switch (unit) {
    case 'percent': return percentText(v)
    case 'bytes': return sizeText(v)
    case 'bytes/s': return sizeText(v) + '/s'
    case '/s': return countText(v) + '/s'
    case 'ms': return trim(v, Math.abs(v) < 10 ? 2 : 0) + ' ms'
  }
  return countText(v)
}

// remembered keeps the last expressions asked, the newest first, each once.
export function remembered(before: string[], expr: string, most = 20): string[] {
  const text = expr.trim()
  return text ? [text, ...before.filter(x => x !== text)].slice(0, most) : before
}

// wordAt is the metric name being typed before the caret, and where it begins: nothing inside a string or after
// a character no name has.
export function wordAt(text: string, caret: number): { word: string; from: number } {
  const before = text.slice(0, caret)
  const m = /[a-zA-Z_:][a-zA-Z0-9_:]*$/.exec(before)
  if (!m) return { word: '', from: caret }
  const quotes = before.slice(0, m.index).split('"').length - 1
  return quotes % 2 ? { word: '', from: caret } : { word: m[0], from: m.index }
}

// suggestions are the names that begin with word, then those that have it inside, at most most.
export function suggestions(names: string[], word: string, most = 8): string[] {
  if (word.length < 2) return []
  const w = word.toLowerCase()
  const starts = names.filter(n => n.toLowerCase().startsWith(w) && n !== word)
  const has = names.filter(n => !n.toLowerCase().startsWith(w) && n.toLowerCase().includes(w))
  return [...starts, ...has].slice(0, most)
}
