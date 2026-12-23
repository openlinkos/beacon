// What a check on demand found (POST /probe-now), in one line of the reader's words and with the tone it has.
type Words = (s: string, v?: Record<string, string | number>) => string

export type CheckResult = { location: string; ok: boolean; reason?: string; seen?: string; http_status?: number }
export type Checked = { results: CheckResult[]; missing: string[] }

// checked says it: that all is well, how many locations fail and why, or who did not answer. reason and place
// put a result's reason and a location in words; reverse is an upside-down monitor's, where a check that
// passes is the failure. No success for a check that failed or was not made.
export function checked(t: Words, out: Checked, reason: (r: CheckResult) => string, place: (location: string) => string, reverse = false): [string, 'success' | 'danger'] {
  const all = new Set(out.results.map(r => r.location))
  const failed = out.results.filter(r => r.ok === reverse)
  const where = new Set(failed.map(r => r.location))
  const why = [...new Set(failed.map(r => reason(reverse ? { location: r.location, ok: false, reason: 'upside_down' } : r)).filter(Boolean))].join(t(', '))
  const said: string[] = []
  if (where.size) {
    said.push(where.size < all.size
      ? t('{failed} of {total} locations fail: {reason}', { failed: where.size, total: all.size, reason: why })
      : why ? t('Check failed: {reason}', { reason: why }) : t('Check failed'))
  }
  if (out.missing.length) said.push(t('No answer from {locations}', { locations: out.missing.map(place).join(t(', ')) }))
  return said.length ? [said.join(' · '), 'danger'] : [t('Check passed'), 'success']
}
