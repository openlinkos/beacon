// How good an uptime is, in the steps badges have too (internal/web/monitor_badges.go): it colours the figure, whatever
// the monitor's state is now. undefined is an uptime nothing is known of.
export type Uptime = 'good' | 'fair' | 'poor'

export function uptimeOf(share?: number | null): Uptime | undefined {
  return share === undefined || share === null ? undefined : share >= 0.999 ? 'good' : share >= 0.99 ? 'fair' : 'poor'
}

// uptimeTone is the colour of its figure; a good one has none.
export const uptimeTone = (share?: number | null) => ({ good: undefined, fair: 'warning', poor: 'danger' } as const)[uptimeOf(share) ?? 'good']
