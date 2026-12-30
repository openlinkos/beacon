// What every list of records (commands, sessions, the logs) has: what narrows it, its pages and its times. A time
// range, choices from what there is, and something to press stand in a row of their own over the list (DataTable's
// filterRow). They and the page are kept in the address, so that a link opens the same list, its CSV export follows
// them, and going back finds them.
import { Fragment, useEffect, useMemo, useRef, useState } from 'react'
import type { FormEvent } from 'react'
import { useResource } from '../lib/api'
import { useI18n } from '../lib/i18n'
import { setQuery, useQuery, useQueryParam } from '../lib/router'
import { localInput } from '../lib/zone'
import { Icon } from '../icons'
import { EmptyState, Field } from './bits'
import { Glide } from './Glide'
import { longerThan, rangeOf, spanOf } from './ranges'
import type { Standard } from './ranges'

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

const times = ['range', 'from', 'to']

// useFilters says how many of a list's filters are set, whether one other than the time narrows it, and clears them;
// what was typed to search for stays.
export function useFilters(names: string[]): { count: number; narrowed: boolean; clear: () => void } {
  const query = useQuery()
  const set = names.filter(n => query.get(n))
  return { count: set.length, narrowed: set.some(n => !times.includes(n)), clear: () => setFilter(Object.fromEntries(names.map(n => [n, null]))) }
}

// useAsked are some of the address's parameters by name, empty where it has none.
export function useAsked<K extends string>(...names: K[]): Record<K, string> {
  const query = useQuery()
  return Object.fromEntries(names.map(n => [n, query.get(n) ?? ''])) as Record<K, string>
}

// useTimeRange is the time the list covers (ranges.ts): the last 7 days unless the address says otherwise, or, where
// standard is empty, any time, for a list that grows by a few records a month.
export function useTimeRange(standard: Standard = '7d'): { from: string; to: string } {
  const { range, from, to } = useAsked('range', 'from', 'to')
  return useMemo(() => spanOf({ range, from, to }, standard), [range, from, to, standard])
}

export function TimeRange({ standard = '7d' }: { standard?: Standard }) {
  const { t, format } = useI18n()
  const range = useQueryParam('range')
  const from = useQueryParam('from')
  const to = useQueryParam('to')
  const [open, setOpen] = useState(false)
  const root = useAway<HTMLDivElement>(open, () => setOpen(false))
  const own = !!(from || to)
  const ranges: [string, string][] = [['24h', t('24 hours')], ['7d', t('7 days')], ['30d', t('30 days')]]
  const chosen = rangeOf({ range, from, to }, standard)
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
          <Field label={t('Start time')} htmlFor="range-from"><input id="range-from" name="from" type="datetime-local" defaultValue={localInput(from || new Date().setHours(0, 0, 0, 0))} autoFocus /></Field>
          <Field label={t('End time')} htmlFor="range-to"><input id="range-to" name="to" type="datetime-local" defaultValue={to || !from ? localInput(to || Date.now()) : ''} /></Field>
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

// FilterBy is a value of an unfolded record, in its words, that filters the list by it; pressed again, it stops.
export function FilterBy({ name, value, code }: { name: string; value: string; code?: boolean }) {
  const { t } = useI18n()
  const on = useQueryParam(name) === value
  return (
    <button type="button" className="link-button" aria-pressed={on} title={on ? t('Clear filter') : t('Filter by {what}', { what: value })} onClick={() => setFilter({ [name]: on ? null : value })}>
      {code ? <code>{value}</code> : value}
    </button>
  )
}

// ClearFilters is at the end of the row while something narrows the list.
export function ClearFilters({ count, onClear }: { count: number; onClear: () => void }) {
  const { t } = useI18n()
  return count > 0 ? <button type="button" className="filter-chip" onClick={onClear}><Icon name="x" size="xs" /><span>{t('Clear filter')}</span></button> : null
}

// ---- its pages and its times

export const PAGE = 100

// usePaged reads the page of a list that the address names; the first one again every so often.
// What is on the screen stays until the answer to what was typed or chosen replaces it.
export function usePaged<T>(path: string | null, query: Record<string, string>, every = 15_000) {
  const page = Math.max(1, Number(useQueryParam('page')) || 1)
  const res = useResource<T & { total?: number }>(path, { interval: page === 1 ? every : undefined, query: { ...query, limit: PAGE, offset: (page - 1) * PAGE } })
  const last = useRef(res.data)
  if (res.data || res.error) last.current = res.data
  return { ...res, data: last.current, loading: res.loading && !last.current, page, total: last.current?.total ?? 0 }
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

const pause = 300 // milliseconds without a key after which what is typed is looked for

// SearchRecords looks for what is typed as it is typed, a pause after the last key, or at Enter: the server has the
// whole list, the page a part of it.
export function SearchRecords({ label }: { label: string }) {
  const q = useQueryParam('q')
  const [text, setText] = useState(q)
  const [composing, setComposing] = useState(false) // a word is being put together, in Chinese say
  const sent = useRef(q)
  useEffect(() => { if (q !== sent.current) { sent.current = q; setText(q) } }, [q]) // changed elsewhere: a link, going back
  const send = (typed: string) => {
    if (typed.trim() === sent.current) return
    sent.current = typed.trim()
    setFilter({ q: sent.current })
  }
  useEffect(() => {
    if (composing || text.trim() === sent.current) return
    const page = location.pathname
    const timer = setTimeout(() => { if (location.pathname === page) send(text) }, pause)
    return () => clearTimeout(timer)
  }, [text, composing])
  return (
    <form className="search-input-wrap data-search" onSubmit={e => { e.preventDefault(); send(text) }}>
      <Icon name="search" size="xs" />
      <input name="q" type="search" data-page-search="" value={text} placeholder={label} aria-label={label} onChange={e => setText(e.target.value)}
        onCompositionStart={() => setComposing(true)} onCompositionEnd={() => setComposing(false)} />
      <kbd aria-hidden="true">/</kbd>
    </form>
  )
}

// NoRecords is an empty list of records: nothing in the time shown, or nothing that the search and the filters let
// through (narrowed: one other than the time is set). It says the time looked in and offers a longer one; standard is
// the list's (useTimeRange), and null one that has no time, such as what is open now.
export function NoRecords({ icon, what, narrowed, onClear, standard = '7d' }: { icon: string; what: string; narrowed: boolean; onClear: () => void; standard?: Standard | null }) {
  const { t, format } = useI18n()
  const { q, range, from, to } = useAsked('q', 'range', 'from', 'to')
  const asked = { range, from, to }
  const timed = standard !== null
  const longer = timed ? longerThan(asked, standard) : undefined
  const chosen = timed ? rangeOf(asked, standard) : ''
  const looked = !timed ? '' : from && to ? format.dateTime(from) + ' – ' + format.dateTime(to) : from ? t('From {when}', { when: format.date(from) }) : to ? t('Until {when}', { when: format.date(to) }) : chosen === '24h' ? t('Last 24 hours') : chosen && t('Last {count} days', { count: parseInt(chosen) })
  return (
    <EmptyState icon={narrowed || q ? 'search' : icon} title={narrowed || q ? t('No matches') : what}
      action={(longer || narrowed) && <>
        {longer && <button type="button" className="button" onClick={() => setFilter(longer.change)}>{longer.days === 365 ? t('Show a year') : t('Show {count} days', { count: longer.days })}</button>}
        {narrowed && <button type="button" className="button" onClick={onClear}>{t('Clear filter')}</button>}
      </>}>
      {looked}
    </EmptyState>
  )
}

// Moment is when a record was made, to the second: its day too unless it is today. The whole of it is its title.
export function Moment({ at }: { at: string }) {
  const { format } = useI18n()
  return <time className="nowrap" dateTime={at} title={format.dateTime(at)}>{format.moment(at)}</time>
}
