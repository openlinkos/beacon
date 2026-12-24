// The console shows times in the browser's zone, while Beacon's messages and status pages use the one of its
// settings (System settings › General). What a time is in each is said here: on hover, by every <time> of the
// console, and in the bar while the two zones differ.

// offset is how far a zone, or the browser's own without one, is from UTC at a moment: UTC+8, UTC-3:30, UTC.
// It is empty for a zone the browser does not know.
export function offset(at: Date | number, zone?: string): string {
  try {
    const said = new Intl.DateTimeFormat('en', { timeZone: zone || undefined, timeZoneName: 'longOffset' }).formatToParts(at).find(p => p.type === 'timeZoneName')?.value ?? ''
    return said.replace('GMT', 'UTC').replace(/([+-])0?(\d+):(\d\d).*$/, (_, sign: string, h: string, m: string) => h === '0' && m === '00' ? '' : sign + h + (m === '00' ? '' : ':' + m))
  } catch {
    return ''
  }
}

// inFull is a moment to the second with its offset, and under it the same in Beacon's zone where that is another.
export function inFull(at: Date, locale: string, zone?: string): string {
  const say = (timeZone?: string) => new Intl.DateTimeFormat(locale, { dateStyle: 'medium', timeStyle: 'medium', timeZone }).format(at) + ' ' + offset(at, timeZone)
  const beacons = zone ? offset(at, zone) : ''
  return say() + (beacons && beacons !== offset(at) ? '\n' + say(zone) + ' (' + zone + ')' : '')
}

// localInput is a moment as a datetime-local field takes it, in the browser's zone; '' for none.
export function localInput(at?: string | number | Date): string {
  const d = new Date(at ?? NaN)
  return Number.isNaN(d.getTime()) ? '' : new Date(d.getTime() - d.getTimezoneOffset() * 60_000).toISOString().slice(0, 16)
}

// sayTimes gives every <time> the pointer comes to its moment in full: in the place of the plain date (dateTime's)
// in its title, or after what else that says.
export function sayTimes(root: Document, dateTime: (at: Date) => string, locale: string, zone?: string): () => void {
  const titles = new WeakMap<Element, { given: string; said: string }>() // the page's own title, and what became of it
  const say = (e: Event) => {
    const el = (e.target as Element | null)?.closest?.<HTMLTimeElement>('time[datetime*="T"]')
    if (!el) return
    const at = new Date(el.dateTime)
    if (Number.isNaN(at.getTime()) || at.getTime() <= 0) return
    const before = titles.get(el)
    const given = before && before.said === el.title ? before.given : el.title
    const plain = dateTime(at), full = inFull(at, locale, zone)
    const said = !given ? full : given.includes(plain) ? given.replace(plain, () => full) : given + '\n' + full
    titles.set(el, { given, said })
    if (el.title !== said) el.title = said
  }
  root.addEventListener('pointerover', say, { passive: true })
  return () => root.removeEventListener('pointerover', say)
}
