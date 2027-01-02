// Instant query: a PromQL expression asked of the metrics (GET /api/v1/metrics/query and /query_range), answered
// as a table of the series' latest values, or as a chart over a range with the series' labels as its legend. The
// expression, the view and the range are in the address, so that a query can be sent to someone; the last
// expressions asked stay in the browser; metric names are completed as they are typed. What the API refuses is
// shown in its own words, which say where the expression is wrong.
import { useEffect, useMemo, useRef, useState } from 'react'
import type { FormEvent, KeyboardEvent } from 'react'
import { Icon } from '../../icons'
import { api } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { asRange, countText, remembered, seriesName, suggestions, wordAt } from '../../lib/metrics'
import type { Vector } from '../../lib/metrics'
import { setQuery, useQueryParam } from '../../lib/router'
import { Card, Chart, DataTable, EmptyState, Menu, PageHeader, Tabs } from '../../ui'
import type { Column } from '../../ui'
import { Legend, RangeChoice, useClock, useInstantQuery, useRangeQuery } from './metric-parts'

const key = 'beacon-metric-queries'
const most = 20 // series drawn in one chart

function recent(): string[] {
  try {
    const kept: unknown = JSON.parse(localStorage.getItem(key) ?? '[]')
    return Array.isArray(kept) ? kept.filter((x): x is string => typeof x === 'string') : []
  } catch {
    return []
  }
}

type Sample = { name: string; value: number | null; text: string }

export function MetricsQueryPage() {
  const { t, format } = useI18n()
  const asked = useQueryParam('expr')
  const view = useQueryParam('view') === 'chart' ? 'chart' : 'table'
  const range = asRange(useQueryParam('range'))
  const [text, setText] = useState(asked)
  const [history, setHistory] = useState(recent)
  const [tick, again] = useClock(0)
  const box = useRef<HTMLTextAreaElement>(null)
  useEffect(() => { setText(asked) }, [asked])

  // the names of the metrics there are, read once, for completion
  const [names, setNames] = useState<string[]>([])
  useEffect(() => {
    const c = new AbortController()
    api.get<{ data?: string[] }>('/metrics/label/__name__/values', { signal: c.signal }).then(a => setNames(a.data ?? []), () => undefined)
    return () => c.abort()
  }, [])
  const [caret, setCaret] = useState(0)
  const [picked, setPicked] = useState(0)
  const [closed, setClosed] = useState(true)
  const typing = wordAt(text, caret)
  const offered = useMemo(() => (closed ? [] : suggestions(names, typing.word)), [closed, names, typing.word])

  function run(expr = text) {
    const q = expr.trim()
    setClosed(true)
    if (!q) return
    const kept = remembered(history, q)
    setHistory(kept)
    try { localStorage.setItem(key, JSON.stringify(kept)) } catch { /* a full or closed store keeps nothing */ }
    if (q === asked) again()
    else setQuery({ expr: q })
  }
  function take(name: string) {
    const next = text.slice(0, typing.from) + name + text.slice(caret)
    setText(next)
    setClosed(true)
    const at = typing.from + name.length
    requestAnimationFrame(() => { box.current?.focus(); box.current?.setSelectionRange(at, at); setCaret(at) })
  }
  function keys(e: KeyboardEvent<HTMLTextAreaElement>) {
    if (offered.length > 0) {
      if (e.key === 'ArrowDown' || e.key === 'ArrowUp') { e.preventDefault(); setPicked(p => (p + (e.key === 'ArrowDown' ? 1 : offered.length - 1)) % offered.length); return }
      if (e.key === 'Tab' || (e.key === 'Enter' && !e.metaKey && !e.ctrlKey)) { e.preventDefault(); take(offered[Math.min(picked, offered.length - 1)]); return }
      if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); setClosed(true); return }
    }
    if (e.key === 'Enter' && !e.shiftKey) { e.preventDefault(); run() }
  }

  const instant = useInstantQuery(asked && view === 'table' ? asked : null, tick)
  const ranged = useRangeQuery(() => asked, range, tick, { off: !asked || view !== 'chart' })
  const error = view === 'table' ? instant.error : ranged.error
  const loading = view === 'table' ? instant.loading : ranged.loading

  const samples = useMemo(() => (instant.result as Vector).map((s): Sample => {
    const v = Number(s.value[1])
    return { name: seriesName(s.metric), value: Number.isFinite(v) ? v : null, text: s.value[1] }
  }), [instant.result])
  const columns: Column<Sample>[] = [
    { key: 'name', header: t('Series'), primary: true, render: s => <code className="mono-text series-name">{s.name}</code> },
    { key: 'value', header: t('Value'), align: 'end', width: '180px', value: s => s.value ?? -Infinity, searchable: false, render: s => <span className="metric-figure" title={s.text}>{s.value === null ? s.text : format.number(s.value, { maximumFractionDigits: 4 })}</span> },
  ]
  const lines = useMemo(() => ranged.lines.filter(l => l.values.some(v => v !== null)), [ranged.lines])
  const drawn = useMemo(() => lines.slice(0, most).map(l => ({ label: seriesName(l.metric), values: l.values })), [lines])
  const span = useMemo((): [number, number] => [ranged.span.start, ranged.span.end], [ranged.span.start, ranged.span.end])

  return (
    <div className="page-stack">
      <PageHeader title={t('Instant query')} />
      <Card>
        <form className="query-form" onSubmit={(e: FormEvent) => { e.preventDefault(); run() }}>
          <div className="query-box">
            <textarea ref={box} className="mono-text" rows={Math.min(8, Math.max(2, text.split('\n').length))} value={text} spellCheck={false} autoFocus
              aria-label={t('Expression')} placeholder="node_load1" aria-autocomplete="list" aria-expanded={offered.length > 0} aria-controls="query-names" role="combobox"
              onChange={e => { setText(e.target.value); setCaret(e.target.selectionStart); setClosed(false); setPicked(0) }}
              onSelect={e => setCaret(e.currentTarget.selectionStart)} onKeyDown={keys} onBlur={() => setClosed(true)} />
            {offered.length > 0 && (
              <ul className="query-names" id="query-names" role="listbox" aria-label={t('Metric names')}>
                {offered.map((n, i) => (
                  <li key={n} role="option" aria-selected={i === picked} onMouseDown={e => { e.preventDefault(); take(n) }}>{n}</li>
                ))}
              </ul>
            )}
          </div>
          <div className="query-actions">
            {history.length > 0 && <Menu label={t('Recent expressions')} items={history.map(h => ({ label: h, onSelect: () => { setText(h); run(h) } }))} />}
            <button type="submit" className="button primary" disabled={!text.trim()} aria-busy={loading}><Icon name="play" size="xs" /><span>{t('Run query')}</span></button>
          </div>
        </form>
      </Card>
      {error && <pre className="query-error" role="alert">{error}</pre>}
      {asked && (
        <>
          <div className="query-views">
            <Tabs label={t('Result')} items={[{ key: 'table', label: t('Table') }, { key: 'chart', label: t('Chart') }]} value={view} onChange={v => setQuery({ view: v === 'table' ? null : v })} />
            {view === 'chart' && <RangeChoice value={range} onChange={r => setQuery({ range: r === '1h' ? null : r })} />}
          </div>
          {view === 'table' && !error && (
            <DataTable label={t('Result')} rows={instant.read ? samples : undefined} loading={!instant.read} columns={columns} rowKey={s => s.name} pageSize={100}
              searchPlaceholder={t('Search series')} empty={<EmptyState icon="search" title={t('No data')} />} />
          )}
          {view === 'chart' && !error && (
            <Card>
              {drawn.length > 0
                ? (
                  <div className="metric-chart" aria-busy={loading}>
                    <Chart label={t('Result')} times={ranged.times} series={drawn} height={320} range={span} format={countText} />
                    <Legend names={drawn.map(s => s.label)} />
                    {lines.length > most && <p className="muted-text">{t('The first {count} of {total} series are drawn.', { count: most, total: lines.length })}</p>}
                  </div>
                )
                : <p className="metric-empty">{ranged.read ? t('No data') : t('Loading…')}</p>}
            </Card>
          )}
        </>
      )}
    </div>
  )
}
