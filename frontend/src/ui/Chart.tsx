// Chart draws time series with uPlot, loaded only when a page shows a chart: one line per series in
// the theme's colours, a faint grid, a tooltip at the cursor, and the width of its box, redrawn when
// the theme or the box changes. Ranges and other controls belong to the page, above the chart.
import { lazy, Suspense } from 'react'

export type ChartSeries = {
  label: string
  values: (number | null)[] // one per time; null leaves a gap
  color?: string // a CSS colour or var(--token); default the theme's accent, then success, warning…
}

export type ChartProps = {
  label: string // what the chart shows, for screen readers
  times: number[] // Unix seconds
  series: ChartSeries[]
  height?: number
  format?: (value: number) => string // the y axis and tooltip, such as `${v} ms`
}

const UPlotChart = lazy(() => import('./chart-uplot'))

export function Chart(props: ChartProps) {
  const height = props.height ?? 220
  return (
    <Suspense fallback={<div className="chart chart-loading" style={{ height }} aria-hidden="true" />}>
      <UPlotChart {...props} height={height} />
    </Suspense>
  )
}
