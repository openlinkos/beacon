// The time a list of records covers, as its address has it: a length up to now (?range=), or a beginning and an end of
// its own (?from=, ?to=). standard is the one without either: the last 7 days, or any time where it is empty.
export type Standard = '7d' | ''
export type Asked = { range: string; from: string; to: string }

const day = 86400_000
const days: Record<string, number> = { '24h': 1, today: 1, '7d': 7, '30d': 30 } // today is what older links have for the last 24 hours

// rangeOf is the length asked for by its name of today, or '' for a time of its own and for any time.
export function rangeOf({ range, from, to }: Asked, standard: Standard = '7d'): string {
  if (from || to) return ''
  return range === 'today' ? '24h' : days[range] ? range : standard
}

// spanOf is the time asked for, for the API; both ends empty are any time.
export function spanOf(asked: Asked, standard: Standard = '7d', now = Date.now()): { from: string; to: string } {
  if (asked.from || asked.to) return { from: asked.from, to: asked.to }
  const range = rangeOf(asked, standard)
  return range ? { from: new Date(now - days[range] * day).toISOString(), to: '' } : { from: '', to: '' }
}

// longerThan is the next longer time to look in when nothing was found, up to a year, and the address's change that
// asks for it; undefined when the list looks as far back already.
export function longerThan(asked: Asked, standard: Standard = '7d', now = Date.now()): { days: number; change: Record<string, string | null> } | undefined {
  const { from } = spanOf(asked, standard, now)
  if (!from) return undefined
  const back = (now - Date.parse(from)) / day
  const next = [7, 30, 365].find(n => n > back + 0.001)
  if (!next) return undefined
  const clear = { range: null, from: null, to: null }
  return { days: next, change: next === 365 ? { ...clear, from: new Date(now - 365 * day).toISOString() } : { ...clear, range: next === 7 && standard === '7d' ? null : next + 'd' } }
}
