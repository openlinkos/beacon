// DataTable is a list of objects of one kind: a toolbar (search, filter chips, actions), sortable
// columns under a sticky header, pages, row selection with a bar of bulk actions, an empty state, and
// on a phone each row as a card. Search, sort and page may live in the address (urlState), so that
// back, forward and links keep them.
import { useEffect, useMemo, useRef, useState } from 'react'
import type { KeyboardEvent, MouseEvent, ReactNode } from 'react'
import { Icon } from '../icons'
import { useI18n } from '../lib/i18n'
import { setQuery, useLocation } from '../lib/router'
import { SkeletonRows } from './bits'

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
  search?: boolean
  searchPlaceholder?: string
  filters?: ReactNode // filter chips beside the search
  actions?: ReactNode // on the toolbar's right
  pageSize?: number // default 50; 0 shows every row
  selectable?: boolean
  bulkActions?: (selected: T[], clear: () => void) => ReactNode
  onRowClick?: (row: T) => void
  activeKey?: string // the row whose detail is open
  empty?: ReactNode // when there are no rows at all: an EmptyState
  defaultSort?: Sort
  urlState?: boolean // keep search (q), sort and page in the address
}

function cellValue<T>(col: Column<T>, row: T): string | number | null | undefined {
  if (col.value) return col.value(row)
  const v = (row as Record<string, unknown>)[col.key]
  return typeof v === 'string' || typeof v === 'number' ? v : v == null ? null : String(v)
}

function interactive(target: EventTarget | null): boolean {
  return target instanceof Element && !!target.closest('a, button, input, select, textarea, label, [role=menu]')
}

export function DataTable<T>(props: DataTableProps<T>) {
  const { label, rows, columns, rowKey, loading, error, search = true, searchPlaceholder, filters, actions,
    pageSize = 50, selectable, bulkActions, onRowClick, activeKey, empty, defaultSort, urlState } = props
  const { t, language } = useI18n()
  const url = new URL(useLocation())

  const [localQuery, setLocalQuery] = useState('')
  const [localSort, setLocalSort] = useState<Sort | undefined>(defaultSort)
  const [localPage, setLocalPage] = useState(1)
  const query = urlState ? url.searchParams.get('q') ?? '' : localQuery
  const sortParam = url.searchParams.get('sort') ?? ''
  const sort: Sort | undefined = urlState
    ? (sortParam ? { key: sortParam.replace(/^-/, ''), dir: sortParam.startsWith('-') ? 'desc' : 'asc' } : defaultSort)
    : localSort
  const page = urlState ? Math.max(1, Number(url.searchParams.get('page')) || 1) : localPage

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

  const open = (row: T, e: MouseEvent | KeyboardEvent) => {
    if (!onRowClick || interactive(e.target)) return
    if ('key' in e && e.key !== 'Enter') return
    onRowClick(row)
  }

  const nothing = !loading && !error && (rows?.length ?? 0) === 0
  const primary = columns.find(c => c.primary) ?? columns[0]

  return (
    <section className="data-table" aria-label={label}>
      {(search || filters || actions) && (
        <div className="data-toolbar">
          {search && (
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
          {filters && <div className="data-filters">{filters}</div>}
          {actions && <div className="data-actions">{actions}</div>}
        </div>
      )}

      {selectable && selectedRows.length > 0 && (
        <div className="bulk-bar" role="region" aria-label={t('Selected rows')}>
          <span>{t('{count} selected', { count: selectedRows.length })}</span>
          <div className="bulk-actions">{bulkActions?.(selectedRows, clear)}</div>
          <button type="button" className="button btn-sm" onClick={clear}>{t('Clear selection')}</button>
        </div>
      )}

      {error && <p className="operation-error" role="alert">{error}</p>}
      {loading && !rows && <SkeletonRows />}
      {nothing && (empty ?? <p className="data-none">{t('Nothing here yet.')}</p>)}

      {rows && rows.length > 0 && (
        <div className="data-scroll">
          <table className="data-grid">
            <thead>
              <tr>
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
                {columns.map(col => {
                  const sortable = col.sortable !== false
                  const dir = sort?.key === col.key ? sort.dir : undefined
                  return (
                    <th
                      key={col.key}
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
              {visible.map(row => {
                const key = rowKey(row)
                return (
                  <tr
                    key={key}
                    tabIndex={onRowClick ? 0 : undefined}
                    data-clickable={onRowClick ? 'true' : undefined}
                    data-active={activeKey === key ? 'true' : undefined}
                    data-selected={selected.has(key) ? 'true' : undefined}
                    onClick={e => open(row, e)}
                    onKeyDown={e => open(row, e)}
                  >
                    {selectable && (
                      <td className="data-check">
                        <input
                          type="checkbox"
                          checked={selected.has(key)}
                          aria-label={t('Select {name}', { name: String(cellValue(primary, row) ?? key) })}
                          onChange={() => toggle(key)}
                        />
                      </td>
                    )}
                    {columns.map(col => (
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
                )
              })}
            </tbody>
          </table>
          {visible.length === 0 && <p className="data-none">{t('Nothing matches the search.')}</p>}
        </div>
      )}

      {pageSize > 0 && shown.length > pageSize && (
        <nav className="data-pager" aria-label={t('Pages')}>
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
    </section>
  )
}
