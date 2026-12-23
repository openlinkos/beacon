// What every list of records (commands, sessions, the logs) has: what narrows it, its pages and its times. A time
// range, choices from what there is, and something to press stand in a row of their own over the list (DataTable's
// filterRow). They and the page are kept in the address, so that a link opens the same list, its CSV export follows
// them, and going back finds them.
import { Fragment, useEffect, useMemo, useRef, useState } from 'react'
import type { FormEvent } from 'react'
import { useResource } from '../lib/api'
import { useI18n } from '../lib/i18n'
import { setQuery, useQuery, useQueryParam } from '../lib/router'
import { Icon } from '../icons'
import { EmptyState, Field } from './bits'
import { Glide } from './Glide'

// useAway closes what is open over the page at a press beside it and at Escape.
export function useAway<T extends HTMLElement>(open: boolean, close: () => void) {
  const root = useRef<T>(null)
  const latest = useRef(close)
  latest.current = close
  useEffect(() => {
    if (!open) return
    const away = (e: Event) => { if (!root.current?.contains(e.target as Node)) latest.current() }
    const esc = (e: KeyboardEvent) => { if (e.key === 'Escape') latest.current() }
    document.addEventListener('pointerdown', away)
    document.addEventListener('keydown', esc)
    return () => { document.removeEventListener('pointerdown', away); document.removeEventListener('keydown', esc) }
  }, [open])
  return root
}

// setFilter narrows a list in the address; it then begins at its first page.
export function setFilter(changes: Record<string, string | null>) {
  setQuery({ ...changes, page: null })
}

// useFilters says how many of a list's filters are set, and clears them.
export function useFilters(names: string[]): { count: number; clear: () => void } {
  const query = useQuery()
  return {
    count: names.filter(n => query.get(n)).length,
    clear: () => setFilter(Object.fromEntries(['q', ...names].map(n => [n, null]))),
  }
}

// useAsked are some of the address's parameters by name, empty where it has none.
export function useAsked<K extends string>(...names: K[]): Record<K, string> {
  const query = useQuery()
  return Object.fromEntries(names.map(n => [n, query.get(n) ?? ''])) as Record<K, string>
}

const day = 86400_000

// useTimeRange is the time chosen (?range=), or a beginning and an end of its own (?from=, ?to=). standard is the one
// without either: the last 7 days, or, where it is empty, any time, for a list that grows by a few records a month.
export function useTimeRange(standard: '7d' | '' = '7d'): { from: string; to: string } {
  const range = useQueryParam('range')
  const from = useQueryParam('from')
  const to = useQueryParam('to')
  return useMemo(() => {
    if (from || to) return { from, to }
    if (!range && !standard) return { from: '', to: '' }
    const since = range === 'today' ? new Date().setHours(0, 0, 0, 0) : Date.now() - (range === '30d' ? 30 : 7) * day
    return { from: new Date(since).toISOString(), to: '' }
  }, [range, from, to, standard])
}

// a moment as the browser's date field writes it, in the reader's own time zone, and back
const written = (d: Date) => new Date(d.getTime() - d.getTimezoneOffset() * 60_000).toISOString().slice(0, 16)

export function TimeRange({ standard = '7d' }: { standard?: '7d' | '' }) {
  const { t, format } = useI18n()
  const range = useQueryParam('range')
  const from = useQueryParam('from')
  const to = useQueryParam('to')
  const [open, setOpen] = useState(false)
  const root = useAway<HTMLDivElement>(open, () => setOpen(false))
  const own = !!(from || to)
  const ranges: [string, string][] = [['today', t('Today')], ['7d', t('7 days')], ['30d', t('30 days')]]
  const chosen = own ? '' : ranges.some(([v]) => v === range) ? range : standard
  const choose = (v: string) => { setOpen(false); setFilter({ range: v === standard || !standard && v === chosen ? null : v, from: null, to: null }) }
  const said = [from, to].map(x => x && format.date(x)).filter(Boolean)
  const apply = (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault()
    const data = new FormData(e.currentTarget)
    const at = (name: string, more = 0) => { const v = String(data.get(name) ?? ''); return v ? new Date(new Date(v).getTime() + more).toISOString() : null }
    setOpen(false)
    setFilter({ range: null, from: at('from'), to: at('to', 59_999) }) // to the end of the minute named
  }
  return (
    <div className="range" ref={root}>
      <Glide className="choice-row" label={t('Time range')}>
        {ranges.map(([v, label]) => (
          <button key={v} type="button" aria-pressed={chosen === v} onClick={() => choose(v)}>{label}</button>
        ))}
        <button type="button" aria-pressed={own} aria-expanded={open} title={own ? [from, to].map(x => format.dateTime(x)).join(' – ') : undefined} onClick={() => setOpen(o => !o)}>
          {own ? [...new Set(said)].join(' – ') : t('Custom')}
        </button>
      </Glide>
      {open && (
        <form className="range-form" onSubmit={apply}>
          <Field label={t('Start time')} htmlFor="range-from"><input id="range-from" name="from" type="datetime-local" defaultValue={written(from ? new Date(from) : new Date(new Date().setHours(0, 0, 0, 0)))} autoFocus /></Field>
          <Field label={t('End time')} htmlFor="range-to"><input id="range-to" name="to" type="datetime-local" defaultValue={to || !from ? written(to ? new Date(to) : new Date()) : ''} /></Field>
          <button type="submit" className="button primary">{t('Apply')}</button>
        </form>
      )}
    </div>
  )
}

export type Choices = { label?: string; options: [value: string, text: string][] }[]

// Choose narrows a list by one of what there is; without a choice it shows its own name. A value of the address
// that is no longer there keeps its place among the choices.
export function Choose({ label, value, choices, onChange }: { label: string; value: string; choices: Choices; onChange: (value: string) => void }) {
  const { t } = useI18n()
  const known = !value || choices.some(g => g.options.some(([v]) => v === value))
  const options = (list: [string, string][]) => list.map(([v, text]) => <option key={v} value={v}>{text}</option>)
  const filled = choices.filter(g => g.options.length)
  return (
    <select className="filter-choice" data-on={value ? 'true' : undefined} value={value} aria-label={t('Filter by {what}', { what: label })} onChange={e => onChange(e.target.value)}>
      <option value="">{label}</option>
      {!known && <option value={value}>{value.replace(/^\w+:/, '')}</option>}
      {filled.map((g, i) => g.label && filled.length > 1 ? <optgroup key={g.label} label={g.label}>{options(g.options)}</optgroup> : <Fragment key={i}>{options(g.options)}</Fragment>)}
    </select>
  )
}

// Only narrows a list to one kind of its records; pressed again, it stops.
export function Only({ on, onChange, children }: { on: boolean; onChange: (on: boolean) => void; children: string }) {
  return <button type="button" className={'filter-chip' + (on ? ' active' : '')} aria-pressed={on} onClick={() => onChange(!on)}>{children}</button>
}

// ClearFilters is at the end of the row while something narrows the list.
export function ClearFilters({ count, onClear }: { count: number; onClear: () => void }) {
  const { t } = useI18n()
  return count > 0 ? <button type="button" className="filter-chip" onClick={onClear}><Icon name="x" size="xs" /><span>{t('Clear filter')}</span></button> : null
}

// ---- its pages and its times

export const PAGE = 100

// usePaged reads the page of a list that the address names; the first one again every so often.
export function usePaged<T>(path: string | null, query: Record<string, string>, every = 15_000) {
  const page = Math.max(1, Number(useQueryParam('page')) || 1)
  const res = useResource<T & { total?: number }>(path, { interval: page === 1 ? every : undefined, query: { ...query, limit: PAGE, offset: (page - 1) * PAGE } })
  return { ...res, page, total: res.data?.total ?? 0 }
}

// Pager is at the foot of a list that has more than one page.
export function Pager({ page, total }: { page: number; total: number }) {
  const { t } = useI18n()
  const go = (n: number) => setQuery({ page: n > 1 ? String(n) : null })
  return (
    <>
      <span>{t('{from}–{to} of {total}', { from: Math.min((page - 1) * PAGE + 1, total), to: Math.min(page * PAGE, total), total })}</span>
      <div className="pager-btns">
        <button type="button" className="button btn-sm" disabled={page <= 1} onClick={() => go(page - 1)}><Icon name="chevron-left" size="xs" /><span>{t('Newer')}</span></button>
        <button type="button" className="button btn-sm" disabled={page * PAGE >= total} onClick={() => go(page + 1)}><span>{t('Older')}</span><Icon name="chevron-right" size="xs" /></button>
      </div>
    </>
  )
}

// SearchRecords looks for what is typed once Enter is pressed: the server has the whole list, the page a part of it.
export function SearchRecords({ label }: { label: string }) {
  const q = useQueryParam('q')
  return (
    <form key={q} className="search-input-wrap data-search" onSubmit={(e: FormEvent<HTMLFormElement>) => { e.preventDefault(); setFilter({ q: String(new FormData(e.currentTarget).get('q') ?? '').trim() }) }}>
      <Icon name="search" size="xs" />
      <input name="q" type="search" data-page-search="" defaultValue={q} placeholder={label} aria-label={label} onChange={e => { if (!e.target.value && q) setFilter({ q: null }) }} />
      <kbd aria-hidden="true">/</kbd>
    </form>
  )
}

// NoRecords is an empty list of records: nothing in the time shown, or nothing that the filters let through.
export function NoRecords({ icon, what, narrowed, onClear }: { icon: string; what: string; narrowed: boolean; onClear: () => void }) {
  const { t } = useI18n()
  return narrowed
    ? <EmptyState icon="search" title={t('No matches')} action={<button type="button" className="button" onClick={onClear}>{t('Clear filter')}</button>} />
    : <EmptyState icon={icon} title={what} />
}

// Moment is when a record was made, to the second: its day too unless it is today. The whole of it is its title.
export function Moment({ at }: { at: string }) {
  const { format } = useI18n()
  return <time className="nowrap" dateTime={at} title={format.dateTime(at)}>{format.moment(at)}</time>
}
