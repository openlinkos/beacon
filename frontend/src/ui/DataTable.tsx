// DataTable is a list of objects of one kind: a toolbar (search, filter chips, actions), sortable
// columns under a sticky header, pages, row selection with a bar of bulk actions, an empty state, and
// on a phone each row as a card. A click on a row opens its object (onRowClick), or, for a record, unfolds the rest
// of it under the row and folds it again (expand). Where the window is narrow the columns that do not fit are left
// out. Search, sort and page may live in the address (urlState), so that back, forward and links keep them. The
// filters stand behind a button in the page's heading, or, where a list is read by them (filterRow), in sight in a
// row over it.
import { Fragment, useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react'
import type { CSSProperties, KeyboardEvent, MouseEvent, ReactNode } from 'react'
import { createPortal } from 'react-dom'
import { Icon } from '../icons'
import { useI18n } from '../lib/i18n'
import { openRow } from '../lib/panels'
import { setQuery, useQuery } from '../lib/router'
import { SkeletonRows } from './bits'
import { useAway } from './RecordFilters'

export type Column<T> = {
  key: string
  header: string
  render?: (row: T) => ReactNode
  value?: (row: T) => string | number | null | undefined // for sorting and searching; default row[key]
  sortable?: boolean // default true
  searchable?: boolean // default true
  align?: 'start' | 'end'
  width?: string // a CSS width, such as '30%' or '120px'
  primary?: boolean // the card's title on a phone
  phone?: boolean // false: left out of the card on a phone
  keep?: boolean // among the last to be left out where the table is narrow; a state is by itself
  className?: string // on the column's header and cells, for a page's own styles (a column left out where the table is narrow)
}

type Sort = { key: string; dir: 'asc' | 'desc' }

export type DataTableProps<T> = {
  label: string // what the table lists, for screen readers
  rows: T[] | undefined
  columns: Column<T>[]
  rowKey: (row: T) => string
  loading?: boolean
  error?: string
  search?: boolean | ReactNode // its own field in the search's place, where the server does the searching
  searchPlaceholder?: string
  filters?: ReactNode // filter chips beside the search
  filterRow?: number // the filters in a row over the list, how many of them are set; on a phone behind their button
  actions?: ReactNode // on the toolbar's right
  pageSize?: number // default 50; 0 shows every row
  selectable?: boolean | 'phone' // 'phone': on a phone too, where a card otherwise has no box
  bulkActions?: (selected: T[], clear: () => void) => ReactNode
  activeKey?: string // the row whose object is open
  footer?: ReactNode // under the rows, in the card: the pages of a list the server cuts
  empty?: ReactNode // when there are no rows at all: an EmptyState
  defaultSort?: Sort
  urlState?: boolean // keep search (q), sort and page in the address
} & Opens<T>

// Opens is what a click on a row does: it opens the row's object, in its page or in a dialog, or it unfolds the
// record under the row (unfolded is the one a link asked for).
type Opens<T> =
  | { onRowClick: (row: T) => void; expand?: undefined; unfolded?: undefined }
  | { onRowClick?: undefined; expand: (row: T) => ReactNode; unfolded?: string }
  | { onRowClick?: undefined; expand?: undefined; unfolded?: undefined }

function cellValue<T>(col: Column<T>, row: T): string | number | null | undefined {
  if (col.value) return col.value(row)
  const v = (row as Record<string, unknown>)[col.key]
  return typeof v === 'string' || typeof v === 'number' ? v : v == null ? null : String(v)
}

function interactive(target: EventTarget | null): boolean {
  return target instanceof Element && !!target.closest('a, button, input, select, textarea, label, [role=menu], .data-check')
}

// Filters is a button that opens the list's filters, with how many narrow the list now.
export function Filters({ count, children }: { count: number; children: ReactNode }) {
  const { t } = useI18n()
  const [open, setOpen] = useState(false)
  const root = useAway<HTMLDivElement>(open, () => setOpen(false))
  return (
    <div className="filter-pop" ref={root}>
      <button type="button" className="button" aria-expanded={open} data-on={count > 0 ? 'true' : undefined} onClick={() => setOpen(o => !o)}>
        <Icon name="sliders" size="xs" /><span>{t('Filters')}</span>{count > 0 && <b>{count}</b>}
      </button>
      {open && <div className="data-filters">{children}</div>}
    </div>
  )
}

// lines is on how many lines a text stands.
const lines = (el: HTMLElement | null) => (el ? Math.round(el.getBoundingClientRect().height / parseFloat(getComputedStyle(el).lineHeight)) : 0)

// usePhone is whether the rows are cards.
const phone = matchMedia('(max-width: 760px)')
const usePhone = () => useSyncExternalStore(l => { phone.addEventListener('change', l); return () => phone.removeEventListener('change', l) }, () => phone.matches)

function inHead(head: HTMLElement | null, bar: ReactNode): ReactNode {
  return head ? createPortal(bar, head) : bar
}

export function DataTable<T>(props: DataTableProps<T>) {
  const { label, rows, columns, rowKey, loading, error, search = true, searchPlaceholder, filters, filterRow, actions,
    pageSize = 50, selectable, bulkActions, onRowClick, expand, unfolded, footer, activeKey, empty, defaultSort, urlState } = props
  const { t, language } = useI18n()
  const params = useQuery()

  const [localQuery, setLocalQuery] = useState('')
  const [localSort, setLocalSort] = useState<Sort | undefined>(defaultSort)
  const [localPage, setLocalPage] = useState(1)
  const query = urlState ? params.get('q') ?? '' : localQuery
  const sortParam = params.get('sort') ?? ''
  const sort: Sort | undefined = urlState
    ? (sortParam ? { key: sortParam.replace(/^-/, ''), dir: sortParam.startsWith('-') ? 'desc' : 'asc' } : defaultSort)
    : localSort
  const page = urlState ? Math.max(1, Number(params.get('page')) || 1) : localPage

  const setSearch = (q: string) => (urlState ? setQuery({ q, page: null }) : (setLocalQuery(q), setLocalPage(1)))
  const setSort = (s: Sort) => (urlState ? setQuery({ sort: (s.dir === 'desc' ? '-' : '') + s.key }) : setLocalSort(s))
  const setPage = (p: number) => (urlState ? setQuery({ page: p > 1 ? String(p) : null }) : setLocalPage(p))

  const collator = useMemo(() => new Intl.Collator(language === 'zh' ? 'zh-CN' : 'en-GB', { numeric: true, sensitivity: 'base' }), [language])

  const shown = useMemo(() => {
    let list = rows ?? []
    const q = query.trim().toLowerCase()
    if (q) {
      const searchable = columns.filter(c => c.searchable !== false)
      list = list.filter(row => searchable.some(c => String(cellValue(c, row) ?? '').toLowerCase().includes(q)))
    }
    const col = sort && columns.find(c => c.key === sort.key)
    if (col) {
      const factor = sort!.dir === 'desc' ? -1 : 1
      list = [...list].sort((a, b) => {
        const x = cellValue(col, a)
        const y = cellValue(col, b)
        if (x == null || x === '') return y == null || y === '' ? 0 : 1
        if (y == null || y === '') return -1
        return factor * (typeof x === 'number' && typeof y === 'number' ? x - y : collator.compare(String(x), String(y)))
      })
    }
    return list
  }, [rows, query, sort, columns, collator])

  const pages = pageSize > 0 ? Math.max(1, Math.ceil(shown.length / pageSize)) : 1
  const current = Math.min(page, pages)
  const visible = pageSize > 0 ? shown.slice((current - 1) * pageSize, current * pageSize) : shown

  // Selection holds keys, so that it survives a quiet reload; what is no longer listed drops out.
  const [selected, setSelected] = useState<Set<string>>(new Set())
  const byKey = useMemo(() => new Map((rows ?? []).map(r => [rowKey(r), r])), [rows, rowKey])
  useEffect(() => {
    setSelected(prev => {
      const next = new Set([...prev].filter(k => byKey.has(k)))
      return next.size === prev.size ? prev : next
    })
  }, [byKey])
  const selectedRows = [...selected].map(k => byKey.get(k)).filter((r): r is T => r !== undefined)
  const visibleKeys = visible.map(rowKey)
  const allOnPage = visibleKeys.length > 0 && visibleKeys.every(k => selected.has(k))
  const someOnPage = visibleKeys.some(k => selected.has(k))
  const headerBox = useRef<HTMLInputElement>(null)
  useEffect(() => {
    if (headerBox.current) headerBox.current.indeterminate = someOnPage && !allOnPage
  }, [someOnPage, allOnPage])
  const clear = () => setSelected(new Set())
  const toggle = (key: string) => setSelected(prev => {
    const next = new Set(prev)
    if (next.has(key)) next.delete(key)
    else next.add(key)
    return next
  })

  const [folds, setFolds] = useState<Set<string>>(() => new Set(unfolded ? [unfolded] : []))
  useEffect(() => { if (unfolded) setFolds(prev => new Set(prev).add(unfolded)) }, [unfolded])
  const open = (row: T, e: MouseEvent | KeyboardEvent) => {
    if ((!onRowClick && !expand) || interactive(e.target)) return
    if ('key' in e && e.key !== 'Enter') return
    if (String(getSelection() ?? '') && e.type === 'click') return // the end of a selection of its text
    if (onRowClick) return openRow('open', () => onRowClick(row))
    const key = rowKey(row)
    setFolds(prev => {
      const next = new Set(prev)
      if (!next.delete(key)) next.add(key)
      return next
    })
  }

  // Where the table is narrow, only the columns that fit are shown: the name, what can be done, a state, then
  // the others in their order. It is narrow under 760 pixels, and where all columns together need more than there is
  // or leave the name so little that it wraps word by word.
  const scroll = useRef<HTMLDivElement>(null)
  // what was measured of these columns: about how wide the cells of each are, the exact width of those that turned out
  // to be too many, and the room it takes to show all of them
  const sizes = useRef({ of: '', needs: new Map<string, number>(), exact: new Map<string, number>(), all: 0 })
  const [out, setOut] = useState<string | null>(null) // the columns left out; null where there is room for all
  const fit = () => {
    const box = scroll.current
    const table = box?.querySelector('table')
    if (!box || !table || getComputedStyle(table).display !== 'table') return setOut(null)
    const of = language + ' ' + columns.map(c => c.key).join(' ')
    if (sizes.current.of !== of) sizes.current = { of, needs: new Map(), exact: new Map(), all: 0 }
    const { needs, exact } = sizes.current
    const room = box.clientWidth
    const heads = table.querySelectorAll<HTMLElement>('th[data-key]')
    const names = [...table.querySelectorAll<HTMLElement>('tbody tr:nth-child(-n + 20) > td[data-primary]')]
    const nameWidth = names[0]?.offsetWidth ?? 0
    if (room >= 760) {
      if (out === null) {
        if (table.offsetWidth > room + 1) sizes.current.all = table.offsetWidth
        else if (nameWidth < 150 && names.some(td => lines(td.querySelector('strong')) > 2)) sizes.current.all = room + 150 - nameWidth
      }
      if (room >= sizes.current.all) return setOut(null)
    }
    if (out !== null && names.length > 0 && (table.offsetWidth > room + 1 || nameWidth < 120)) {
      for (const th of heads) exact.set(th.dataset.key!, Math.max(th.offsetWidth, exact.get(th.dataset.key!) ?? 0))
    }
    for (const th of heads) {
      const at = [...th.parentElement!.children].indexOf(th) + 1
      const cells = [...table.querySelectorAll<HTMLElement>(`tbody tr:nth-child(-n + 20) > td:nth-child(${at}) > .data-cell`)]
      const width = Math.max(48, ...cells.map(c => c.scrollWidth || c.getBoundingClientRect().width))
      needs.set(th.dataset.key!, Math.max(width, needs.get(th.dataset.key!) ?? 0))
    }
    const need = (c: Column<T>) => exact.get(c.key) ?? Math.min(needs.get(c.key) ?? 110, 170) + 20
    const rank = (c: Column<T>) => (c === primary ? 0 : c.align === 'end' && !c.header ? 1 : c.keep ? 2 : /^(state|status)$/.test(c.key) ? 3 : 4)
    let left = room - (selectable ? 32 : 0) - (expand ? 32 : 0)
    const gone: string[] = []
    for (const c of [...columns].sort((a, b) => rank(a) - rank(b))) {
      const w = c === primary ? 200 : need(c)
      if (rank(c) < 2 || (gone.length === 0 && w <= left)) left -= w
      else gone.push(c.key)
    }
    setOut(gone.join(' '))
  }
  const latestFit = useRef(fit)
  latestFit.current = fit
  useLayoutEffect(() => { latestFit.current() })
  useEffect(() => {
    const el = scroll.current
    if (!el) return
    const watch = new ResizeObserver(() => latestFit.current())
    watch.observe(el)
    return () => watch.disconnect()
  }, [rows === undefined, (rows?.length ?? 0) === 0])

  // The first list of a page puts its search and filters in the page's heading.
  const root = useRef<HTMLElement>(null)
  const [head, setHead] = useState<HTMLElement | null>(null)
  useLayoutEffect(() => {
    const near = root.current?.parentElement
    const page = near?.classList.contains('table-pane') ? near.parentElement : near // a list in a section of the page keeps its own
    const el = page?.classList.contains('page-stack') ? page.querySelector<HTMLElement>(':scope > .page-heading > .page-tools') : null
    if (!el || el.dataset.taken) return
    el.dataset.taken = 'true'
    setHead(el)
    return () => { delete el.dataset.taken; setHead(null) }
  }, [])

  const primary = columns.find(c => c.primary) ?? columns[0]
  const nothing = !loading && !error && (rows?.length ?? 0) === 0
  const gone = new Set(out?.split(' '))
  const seen = columns.filter(c => !gone.has(c.key))
  // the filters: behind their button, in a row of their own under the heading, or beside the search
  const small = usePhone()
  const filtersAre = filterRow === undefined ? (head ? 'behind' : 'beside') : small ? 'behind' : head ? 'under' : 'beside'

  return (
    <section className="data-table" aria-label={label} ref={root}>
      {(search || filters || actions) && inHead(head, (
        <div className="data-toolbar">
          {search !== true ? search : (
            <label className="search-input-wrap data-search">
              <Icon name="search" size="xs" />
              <input
                type="search"
                data-page-search=""
                value={query}
                placeholder={searchPlaceholder ?? t('Search')}
                aria-label={searchPlaceholder ?? t('Search')}
                onChange={e => setSearch(e.target.value)}
              />
              <kbd aria-hidden="true">/</kbd>
            </label>
          )}
          {filters && filtersAre === 'behind' && (
            <Filters count={filterRow ?? [...params].filter(([k, v]) => !['q', 'sort', 'page', 'view', 'group'].includes(k) && v !== activeKey).length}>{filters}</Filters>
          )}
          {filters && filtersAre === 'beside' && <div className="data-filters">{filters}</div>}
          {actions && <div className="data-actions">{actions}</div>}
        </div>
      ))}
      {filters && filtersAre === 'under' && <div className="data-toolbar"><div className="data-filters">{filters}</div></div>}

      {error && <p className="operation-error" role="alert">{error}</p>}
      {loading && !rows && <SkeletonRows />}
      {nothing && (empty ?? <p className="data-none">{t('Nothing here')}</p>)}

      {rows && rows.length > 0 && (
        <div className="data-scroll" ref={scroll}>
          <table className="data-grid" data-narrow={out === null ? undefined : 'true'}>
            <thead>
              <tr>
                {expand && <th className="data-unfold" scope="col"><span className="sr-only">{t('Details')}</span></th>}
                {selectable && (
                  <th className="data-check" scope="col">
                    <input
                      ref={headerBox}
                      type="checkbox"
                      checked={allOnPage}
                      aria-label={t('Select all on this page')}
                      onChange={() => setSelected(prev => {
                        const next = new Set(prev)
                        visibleKeys.forEach(k => (allOnPage ? next.delete(k) : next.add(k)))
                        return next
                      })}
                    />
                  </th>
                )}
                {seen.map(col => {
                  const sortable = col.sortable !== false
                  const dir = sort?.key === col.key ? sort.dir : undefined
                  return (
                    <th
                      key={col.key}
                      data-key={col.key}
                      scope="col"
                      className={col.className}
                      style={col.width ? { width: col.width } : undefined}
                      data-align={col.align}
                      aria-sort={dir === 'asc' ? 'ascending' : dir === 'desc' ? 'descending' : undefined}
                    >
                      {sortable ? (
                        <button
                          type="button"
                          className="data-sort"
                          onClick={() => setSort({ key: col.key, dir: dir === 'asc' ? 'desc' : 'asc' })}
                        >
                          <span>{col.header}</span>
                          <Icon name={dir === 'asc' ? 'arrow-up' : dir === 'desc' ? 'arrow-down' : 'arrow-up-down'} size="xs" className={dir ? '' : 'data-sort-idle'} />
                        </button>
                      ) : col.header}
                    </th>
                  )
                })}
              </tr>
            </thead>
            <tbody>
              {visible.map((row, i) => {
                const key = rowKey(row)
                const isOpen = expand ? folds.has(key) : undefined
                return (
                  <Fragment key={key}>
                  <tr
                    tabIndex={onRowClick || expand ? 0 : undefined}
                    data-clickable={onRowClick || expand ? 'true' : undefined}
                    data-row={key}
                    data-unfolded={isOpen ? 'true' : undefined}
                    style={{ '--i': Math.min(i, 14) } as CSSProperties}
                    aria-current={activeKey === key ? 'true' : undefined}
                    data-active={activeKey === key ? 'true' : undefined}
                    data-selected={selected.has(key) ? 'true' : undefined}
                    onClick={e => open(row, e)}
                    onKeyDown={e => open(row, e)}
                  >
                    {expand && (
                      <td className="data-unfold">
                        <button type="button" className="icon-btn" aria-expanded={isOpen} aria-label={isOpen ? t('Fold') : t('Details')}
                          onClick={() => setFolds(prev => { const next = new Set(prev); if (!next.delete(key)) next.add(key); return next })}>
                          <Icon name="chevron-right" size="xs" />
                        </button>
                      </td>
                    )}
                    {selectable && (
                      <td className={selectable === 'phone' ? 'data-check on-phone' : 'data-check'} onClick={e => { if (e.target === e.currentTarget) toggle(key) }}>
                        <input
                          type="checkbox"
                          checked={selected.has(key)}
                          aria-label={t('Select {name}', { name: String(cellValue(primary, row) ?? key) })}
                          onChange={() => toggle(key)}
                        />
                      </td>
                    )}
                    {seen.map(col => (
                      <td
                        key={col.key}
                        className={col.className}
                        data-align={col.align}
                        data-primary={col === primary ? 'true' : undefined}
                        data-phone={col.phone === false ? 'hide' : undefined}
                      >
                        {col !== primary && <span className="data-cell-label" aria-hidden="true">{col.header}</span>}
                        <span className="data-cell">{col.render ? col.render(row) : String(cellValue(col, row) ?? '')}</span>
                      </td>
                    ))}
                  </tr>
                  {expand && isOpen && <tr className="data-detail"><td colSpan={seen.length + 1 + (selectable ? 1 : 0)}><div className="data-detail-body">{expand(row)}</div></td></tr>}
                  </Fragment>
                )
              })}
            </tbody>
          </table>
          {visible.length === 0 && <p className="data-none">{t('No matches')}</p>}
        </div>
      )}

      {pageSize > 0 && shown.length > pageSize && (
        <nav className="data-pager" aria-label={t('Pagination')}>
          <span>{t('{from}–{to} of {total}', { from: (current - 1) * pageSize + 1, to: Math.min(current * pageSize, shown.length), total: shown.length })}</span>
          <div className="pager-btns">
            <button type="button" className="button btn-sm" disabled={current <= 1} onClick={() => setPage(current - 1)}>
              <Icon name="chevron-left" size="xs" /><span>{t('Previous')}</span>
            </button>
            <button type="button" className="button btn-sm" disabled={current >= pages} onClick={() => setPage(current + 1)}>
              <span>{t('Next')}</span><Icon name="chevron-right" size="xs" />
            </button>
          </div>
        </nav>
      )}

      {footer && <div className="data-pager">{footer}</div>}

      {selectable && selectedRows.length > 0 && (
        <div className="bulk-bar" role="region" aria-label={t('Selected rows')}>
          <span>{t('{count} selected', { count: selectedRows.length })}</span>
          <div className="bulk-actions">{bulkActions?.(selectedRows, clear)}</div>
          <button type="button" className="button btn-sm" onClick={clear}>{t('Clear selection')}</button>
        </div>
      )}
    </section>
  )
}
