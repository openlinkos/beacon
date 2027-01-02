// The uPlot half of Chart, in its own chunk.
import { useEffect, useRef } from 'react'
import uPlot from 'uplot'
import 'uplot/dist/uPlot.min.css'
import { useI18n } from '../lib/i18n'
import { useThemeVersion } from '../lib/theme-version'
import { seriesColours as palette } from './Chart'
import type { ChartProps, ChartSeries } from './Chart'

const day = 86_400

function resolve(color: string, css: CSSStyleDeclaration): string {
  const m = /^var\((--[a-z0-9-]+)\)$/.exec(color)
  return m ? css.getPropertyValue(m[1]).trim() : color
}

// node is an element with a class and its text.
function node(tag: string, className: string, text = ''): HTMLElement {
  const el = document.createElement(tag)
  if (className) el.className = className
  el.textContent = text
  return el
}

// faint is a colour at a share of its strength, for what is filled under a line.
function faint(colour: string, share: number): string {
  const hex = /^#([0-9a-f]{6})$/i.exec(colour)
  if (!hex) return `color-mix(in srgb, ${colour} ${Math.round(share * 100)}%, transparent)`
  const n = parseInt(hex[1], 16)
  return `rgba(${n >> 16}, ${(n >> 8) & 255}, ${n & 255}, ${share})`
}

// drawn are the values uPlot draws: as they are, or each series added to those before it where they are stacked.
// A time at which no series has a value stays a gap.
function drawn(times: number[], series: ChartSeries[], stacked?: boolean): uPlot.AlignedData {
  if (!stacked) return [times, ...series.map(s => s.values)] as uPlot.AlignedData
  const sum = times.map(() => 0)
  const any = times.map((_, i) => series.some(s => s.values[i] !== null && s.values[i] !== undefined))
  return [times, ...series.map(s => times.map((_, i) => (any[i] ? (sum[i] += s.values[i] ?? 0) : null)))] as uPlot.AlignedData
}

export default function UPlotChart({ height = 220, ...props }: ChartProps) {
  const box = useRef<HTMLDivElement>(null)
  const plot = useRef<uPlot | null>(null)
  const latest = useRef(props)
  latest.current = props
  const { format: fmt, language } = useI18n()
  const theme = useThemeVersion()
  const { label, times, series, outages, area, stacked, max, range, sync } = props
  // The chart is made anew for other series, and otherwise takes the new values in its place.
  const shape = series.map(s => s.label + ' ' + (s.color ?? '')).join('\n') + [area, stacked, max, sync].join(' ')

  useEffect(() => {
    const el = box.current
    if (!el) return
    const css = getComputedStyle(document.documentElement)
    const v = (name: string) => css.getPropertyValue(name).trim()
    // whole pixels: uPlot scales only the digits right before px to the screen, of 11.5px the 5
    const font = '12px ' + v('--font-sans')
    const value = (n: number) => latest.current.format?.(n) ?? fmt.number(n)
    const dayOf = new Intl.DateTimeFormat(language === 'zh' ? 'zh-CN' : 'en-GB', { month: 'numeric', day: 'numeric' })
    const colours = latest.current.series.map((s, i) => resolve(s.color ?? `var(${palette[i % palette.length]})`, css))
    const during = (at: number) => latest.current.outages?.find(o => at >= o.from && at <= o.to)

    const tip = node('div', 'chart-tip')
    const opts: uPlot.Options = {
      width: el.clientWidth || 600,
      height,
      padding: [8, 10, 0, 0],
      legend: { show: false },
      cursor: {
        points: { size: 9, width: 2, stroke: v('--surface'), fill: (_u, i) => colours[i - 1] }, drag: { x: false, y: false },
        ...(sync ? { sync: { key: sync, scales: ['x', null] as [string, null] } } : {}),
      },
      scales: {
        x: { time: true, ...(latest.current.range ? { range: () => latest.current.range! } : {}) },
        y: { range: (_u, _min, top) => [0, max ?? (top > 0 ? top * 1.06 : 1)] },
      },
      // a stacked series is filled down to the one under it
      bands: stacked ? latest.current.series.slice(1).map((_, i) => ({ series: [i + 2, i + 1] as [number, number] })) : undefined,
      axes: [
        {
          stroke: v('--muted'), font, size: 26, gap: 9, space: 92, grid: { show: false }, ticks: { show: false },
          // a day has its date where it begins; ticks a day or more apart have nothing but dates
          values: (_u, ticks, _axis, _space, step) => ticks.map(s => (step >= day || new Date(s * 1000).getHours() + new Date(s * 1000).getMinutes() === 0 ? dayOf.format(s * 1000) : fmt.time(s * 1000))),
        },
        {
          stroke: v('--muted'), font, gap: 10, space: 44, grid: { stroke: v('--border'), width: 1 }, ticks: { show: false },
          values: (_u, ticks) => ticks.map(value),
          size: (u, words) => { // as wide as its longest number, so that the plot begins where the card's words do
            if (!words?.length) return 40
            u.ctx.font = font.replace('12', String(12 * devicePixelRatio))
            return Math.ceil(Math.max(...words.map(w => u.ctx.measureText(w).width)) / devicePixelRatio) + 11
          },
        },
      ],
      series: [
        {},
        ...latest.current.series.map((s, i) => ({
          label: s.label, stroke: colours[i], width: stacked ? 1 : 1.5, points: { show: false }, spanGaps: false,
          ...(stacked || area ? { fill: faint(colours[i], stacked ? 0.55 : 0.1) } : {}),
        })),
      ],
      hooks: {
        init: [u => { u.over.appendChild(tip) }],
        drawAxes: [u => { // behind the lines: when it was down
          const { left, top, width, height: tall } = u.bbox
          u.ctx.save()
          const px = devicePixelRatio
          const spans: [number, number][] = [] // those too close to be told apart are drawn as one
          for (const o of [...latest.current.outages ?? []].sort((a, b) => a.from - b.from)) {
            const from = Math.max(left, u.valToPos(o.from, 'x', true)), to = Math.min(left + width, u.valToPos(o.to, 'x', true))
            if (to < left || from > left + width) continue
            const before = spans.at(-1)
            if (before && from - before[1] < 3 * px) before[1] = Math.max(before[1], to)
            else spans.push([from, to])
          }
          for (const [from, to] of spans) {
            const wide = Math.max(to - from, 2 * px)
            u.ctx.fillStyle = v('--danger-soft')
            u.ctx.fillRect(from, top, wide, tall)
            u.ctx.fillStyle = v('--ember')
            u.ctx.fillRect(from, top + tall - 2 * px, wide, 2 * px)
          }
          u.ctx.restore()
        }],
        setCursor: [u => {
          const i = u.cursor.idx
          const { times, series } = latest.current
          // of the charts that share a cursor, the one under the pointer or with the keys says the values
          const here = !sync || el.matches(':hover') || el === document.activeElement
          if (!here || i === null || i === undefined || times[i] === undefined || u.cursor.left === undefined || u.cursor.left < 0) {
            tip.style.display = 'none'
            return
          }
          const down = during(times[i])
          tip.replaceChildren(node('span', 'chart-tip-at', fmt.dateTime(times[i] * 1000)), ...series.map((s, n) => {
            const row = node('span', 'chart-tip-row')
            const key = node('i', '')
            key.style.background = colours[n]
            const at = s.values[i]
            row.append(key, node('span', '', s.label), node('b', '', at === null || at === undefined ? '–' : value(at)))
            return row
          }), ...(down ? [node('span', 'chart-tip-down', down.label)] : []))
          tip.style.display = 'grid'
          // beside the cursor, on the side with room
          const at = u.cursor.left
          tip.style.left = `${at + 14 + tip.offsetWidth <= u.over.clientWidth ? at + 14 : Math.max(0, at - 14 - tip.offsetWidth)}px`
          tip.style.top = '6px'
        }],
      },
    }
    const made = new uPlot(opts, drawn(latest.current.times, latest.current.series, stacked), el)
    plot.current = made
    const observer = new ResizeObserver(([entry]) => made.setSize({ width: Math.floor(entry.contentRect.width), height }))
    observer.observe(el)
    return () => {
      observer.disconnect()
      made.destroy()
      plot.current = null
    }
  }, [shape, height, fmt, language, theme])

  const shown = useRef<unknown[]>([])
  useEffect(() => {
    const now = [times, series, outages, range?.[0], range?.[1]]
    if (shown.current.length && shown.current.some((x, i) => x !== now[i])) plot.current?.setData(drawn(times, series, stacked))
    shown.current = now
  }, [times, series, outages, stacked, range?.[0], range?.[1]])

  const move = (to: number | null) => {
    const u = plot.current
    if (!u) return
    if (to === null) u.setCursor({ left: -10, top: -10 })
    else u.setCursor({ left: u.valToPos(times[Math.max(0, Math.min(times.length - 1, to))], 'x'), top: 0 })
  }
  return (
    <div className="chart" ref={box} role="img" aria-label={label} tabIndex={0} onBlur={() => move(null)}
      onKeyDown={e => {
        if (e.key !== 'ArrowLeft' && e.key !== 'ArrowRight') return
        e.preventDefault()
        const at = plot.current?.cursor.left !== undefined && plot.current.cursor.left >= 0 ? plot.current.cursor.idx ?? times.length : times.length
        move(at + (e.key === 'ArrowLeft' ? -1 : 1))
      }} />
  )
}
