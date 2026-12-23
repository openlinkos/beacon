// HeartbeatBar shows the last checks as thin rounded bars, newest on the right, as many as fit (at most
// max). Hovering a bar, or moving along them with the arrow keys once the bar has focus, shows its tip:
// time, status, latency, location, reason, as the caller words it.
import { useEffect, useRef, useState } from 'react'
import { useI18n } from '../lib/i18n'

export type BeatStatus = 'up' | 'down' | 'pending' | 'maintenance' | 'unknown'
// size, from 0 to 1, is how tall the bar stands, where a bar counts something
export type Beat = { status: BeatStatus | 'none'; time: string | number | Date; tip?: string; size?: number }

const BAR = 3 // the thinnest it is drawn (styles/parts.css)
const GAP = 3

export function HeartbeatBar({ beats, max = 50, label }: { beats: Beat[]; max?: number; label?: string }) {
  const { t, format } = useI18n()
  const box = useRef<HTMLDivElement>(null)
  const [fit, setFit] = useState(max)
  const [at, setAt] = useState<number | null>(null)

  useEffect(() => {
    const el = box.current
    if (!el) return
    const observer = new ResizeObserver(([entry]) => {
      setFit(Math.max(1, Math.min(max, Math.floor((entry.contentRect.width + GAP) / (BAR + GAP)))))
    })
    observer.observe(el)
    return () => observer.disconnect()
  }, [max])

  const shown = beats.slice(-fit)
  const pad = fit - shown.length
  const words: Record<BeatStatus | 'none', string> = {
    none: t('Unknown'),
    up: t('Up'), down: t('Down'), pending: t('Pending'), maintenance: t('Under maintenance'), unknown: t('Unknown'),
  }
  const down = shown.filter(b => b.status === 'down').length
  const summary = label ?? t('Last {count} checks, {down} down', { count: shown.length, down })
  const tip = (b: Beat) => b.tip ?? `${format.dateTime(b.time)} · ${words[b.status]}`
  const current = at !== null ? shown[at] : undefined
  const mark = at !== null ? box.current?.children[pad + at] as HTMLElement | undefined : undefined

  return (
    <div
      className="heartbeat"
      data-sized={shown.some(b => b.size !== undefined) || undefined}
      ref={box}
      role="img"
      tabIndex={0}
      aria-label={summary}
      onKeyDown={e => {
        if (e.key !== 'ArrowLeft' && e.key !== 'ArrowRight') return
        e.preventDefault()
        const last = shown.length - 1
        setAt(i => Math.max(0, Math.min(last, i === null ? last : i + (e.key === 'ArrowLeft' ? -1 : 1))))
      }}
      onBlur={() => setAt(null)}
      onPointerLeave={() => setAt(null)}
    >
      {Array.from({ length: pad }, (_, i) => <span key={'pad' + i} className="beat" data-status="none" />)}
      {shown.map((b, i) => (
        <span
          key={i}
          className="beat"
          data-status={b.status}
          data-current={at === i ? 'true' : undefined}
          style={b.size !== undefined ? { height: `${Math.round(b.size * 100)}%` } : undefined}
          onPointerEnter={() => setAt(i)}
        />
      ))}
      {current && (
        <span
          className="beat-tip"
          role="tooltip"
          data-edge={at! > shown.length / 2 ? 'end' : 'start'}
          style={{ ['--at' as string]: `${mark ? mark.offsetLeft + mark.offsetWidth / 2 : 0}px` }}
        >
          {tip(current)}
        </span>
      )}
    </div>
  )
}
