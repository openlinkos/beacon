// When the overview still shows a new installation's first steps.
const week = 7 * 24 * 3_600_000

// isNew is whether Beacon is still being set up: its first account is less than a week old, or it has neither a
// machine nor a monitor yet. After that it is in use, and what it lacks is left out by choice.
export function isNew(accounts: { created: string }[], things: { monitors: number; machines: number }, now = Date.now()): boolean {
  if (things.monitors + things.machines === 0) return true
  return accounts.length > 0 && now - Math.min(...accounts.map(a => Date.parse(a.created))) < week
}
