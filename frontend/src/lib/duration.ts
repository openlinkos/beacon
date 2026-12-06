// Durations as the console's settings show and take them: a duration of a day or more in days (4320h is
// 180d, 36h is 1d12h), and days as well as Beacon's own units typed (180d, 1d12h, 90m), sent as Beacon
// writes durations (4320h): the settings themselves keep Go's units, which have no days.

const units: Record<string, number> = { d: 86400e3, h: 3600e3, m: 60e3, s: 1e3, ms: 1, us: 1e-3, µs: 1e-3, ns: 1e-6 }

// durationMillis reads 1d12h, 4320h or 90m0s; null for what is not a duration.
export function durationMillis(text: string): number | null {
  const s = text.trim()
  if (!/^(\d+(\.\d+)?(d|h|ms|m|s|us|µs|ns))+$/.test(s)) return null
  let ms = 0
  for (const [, n, , unit] of s.matchAll(/(\d+(\.\d+)?)(d|h|ms|m|s|us|µs|ns)/g)) ms += Number(n) * units[unit]
  return ms
}

// inDays is a duration as a field shows it: in days and what is left, when it is a day or more; else as
// it is.
export function inDays(text: string): string {
  const ms = durationMillis(text)
  if (ms === null || ms < 86400e3) return text
  const d = Math.floor(ms / 86400e3)
  const h = Math.floor((ms % 86400e3) / 3600e3)
  const m = Math.floor((ms % 3600e3) / 60e3)
  const s = (ms % 60e3) / 1000
  return d + 'd' + (h ? h + 'h' : '') + (m ? m + 'm' : '') + (s ? s + 's' : '')
}

// goDuration is what is typed as Beacon takes it, days as hours (180d is 4320h); what is not a duration,
// or has no days, goes as it is, for Beacon to take or to say why not.
export function goDuration(text: string): string {
  const ms = durationMillis(text)
  if (ms === null || !text.includes('d')) return text.trim()
  const h = Math.floor(ms / 3600e3)
  const m = Math.floor((ms % 3600e3) / 60e3)
  const s = (ms % 60e3) / 1000
  return (h ? h + 'h' : '') + (m ? m + 'm' : '') + (s ? s + 's' : '') || '0s'
}
