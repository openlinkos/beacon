// Lengths of time as the console shows and takes them: a number and a unit. Beacon writes them as Go does (4320h,
// 1h30m), and gets them back so: Go has no days, which go as hours.

export type DurationUnit = 's' | 'm' | 'h' | 'd'

const units: Record<string, number> = { d: 86400e3, h: 3600e3, m: 60e3, s: 1e3, ms: 1, us: 1e-3, µs: 1e-3, ns: 1e-6 }

// durationMillis reads 1d12h, 4320h or 90m0s; null for what is not a duration.
export function durationMillis(text: string): number | null {
  const s = text.trim()
  if (s === '0') return 0
  if (!/^(\d+(\.\d+)?(d|h|ms|m|s|us|µs|ns))+$/.test(s)) return null
  let ms = 0
  for (const [, n, , unit] of s.matchAll(/(\d+(\.\d+)?)(d|h|ms|m|s|us|µs|ns)/g)) ms += Number(n) * units[unit]
  return ms
}

// splitDuration is a duration as a number of the largest unit that says it whole: 4320h is 180 days, 1h30m is
// 90 minutes. Nothing and what is no duration have no number.
export function splitDuration(text: string): { n: string; unit: DurationUnit } {
  const ms = durationMillis(text)
  if (!ms) return { n: ms === 0 ? '0' : '', unit: 'm' }
  const unit = (['d', 'h', 'm'] as const).find(u => ms % units[u] === 0) ?? 's'
  return { n: String(ms / units[unit]), unit }
}

// goDuration is a number and its unit as Beacon takes them; empty without a number.
export function goDuration(n: string, unit: DurationUnit): string {
  if (n.trim() === '' || !Number.isFinite(Number(n))) return ''
  return unit === 'd' ? Number(n) * 24 + 'h' : Number(n) + unit
}
