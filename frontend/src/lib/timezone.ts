// timeZoneNamed is the time zone a person typed under its own name (Europe/London for europe/london), or '' when
// there is none: an offset such as +01:00, which browsers take for a zone, is not one that Beacon keeps.
export function timeZoneNamed(typed: string): string {
  if (!/^[a-z]/i.test(typed.trim())) return ''
  try {
    return new Intl.DateTimeFormat('en', { timeZone: typed.trim() }).resolvedOptions().timeZone
  } catch {
    return ''
  }
}
