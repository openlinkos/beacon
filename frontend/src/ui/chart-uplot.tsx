// The uPlot half of Chart, in its own chunk.
import { useEffect, useRef } from 'react'
import uPlot from 'uplot'
import 'uplot/dist/uPlot.min.css'
import { useI18n } from '../lib/i18n'
import { useThemeVersion } from '../lib/theme-version'
import type { ChartProps } from './Chart'

const palette = ['--accent', '--success', '--warning', '--danger', '--info', '--ember']

function resolve(color: string, css: CSSStyleDeclaration): string {
  const m = /^var\((--[a-z0-9-]+)\)$/.exec(color)
  return m ? css.getPropertyValue(m[1]).trim() : color
}

export default function UPlotChart({ label, times, series, height = 220, format }: ChartProps) {
  const box = useRef<HTMLDivElement>(null)
  const plot = useRef<uPlot | null>(null)
  const { format: fmt } = useI18n()
  const theme = useThemeVersion()

  useEffect(() => {
    const el = box.current
    if (!el) return
    const css = getComputedStyle(document.documentElement)
    const v = (name: string) => css.getPropertyValue(name).trim()
    const axis = { stroke: v('--muted'), grid: { stroke: v('--border'), width: 1 }, ticks: { stroke: v('--border'), width: 1 }, font: '11px ' + v('--font-sans') }
    const value = format ?? ((n: number) => fmt.number(n))

    const tip = document.createElement('div')
    tip.className = 'chart-tip'
    const opts: uPlot.Options = {
      width: el.clientWidth || 600,
      height,
      legend: { show: false },
      cursor: { points: { size: 6 }, drag: { x: false, y: false } },
      scales: { x: { time: true } },
      axes: [
        { ...axis, values: (_u, ticks) => ticks.map(s => fmt.time(s * 1000)) },
        { ...axis, size: 56, values: (_u, ticks) => ticks.map(n => value(n)) },
      ],
      series: [
        {},
        ...series.map((s, i) => {
          const stroke = resolve(s.color ?? `var(${palette[i % palette.length]})`, css)
          return { label: s.label, stroke, width: 1.5, points: { show: false }, spanGaps: false }
        }),
      ],
      hooks: {
        init: [u => { u.over.appendChild(tip) }],
        setCursor: [u => {
          const i = u.cursor.idx
          if (i === null || i === undefined || u.cursor.left === undefined || u.cursor.left < 0) {
            tip.style.display = 'none'
            return
          }
          tip.replaceChildren()
          const head = document.createElement('strong')
          head.textContent = fmt.dateTime(times[i] * 1000)
          tip.appendChild(head)
          series.forEach(s => {
            const row = document.createElement('span')
            const n = s.values[i]
            row.textContent = `${s.label}: ${n === null || n === undefined ? '–' : value(n)}`
            tip.appendChild(row)
          })
          tip.style.display = 'flex'
          const left = u.cursor.left
          tip.style.left = `${Math.min(left + 12, u.over.clientWidth - tip.offsetWidth - 4)}px`
          tip.style.top = `${Math.max(4, (u.cursor.top ?? 0) - tip.offsetHeight - 8)}px`
        }],
      },
    }
    const data: uPlot.AlignedData = [times, ...series.map(s => s.values)] as uPlot.AlignedData
    plot.current = new uPlot(opts, data, el)
    const observer = new ResizeObserver(([entry]) => {
      plot.current?.setSize({ width: Math.floor(entry.contentRect.width), height })
    })
    observer.observe(el)
    return () => {
      observer.disconnect()
      plot.current?.destroy()
      plot.current = null
    }
  }, [times, series, height, format, fmt, theme])

  return <div className="chart" ref={box} role="img" aria-label={label} />
}
