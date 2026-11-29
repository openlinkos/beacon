import { useEffect, useRef, useState, useSyncExternalStore } from 'react'
import type { FormEvent, ReactNode } from 'react'
import type { FeedItem, Label, ListMeta, NavItem, Tone } from './api'
import { request } from './api'
import { Icon } from './icons'
import { Link, navigate, workspaceHref } from './navigation'
import { setTheme } from './theme'

export function Signal({ children, tone = '', pulse = false }: { children: ReactNode; tone?: Tone; pulse?: boolean }) {
  return (
    <span className={`signal${pulse ? ' signal-pulse' : ''}`} data-tone={tone}>
      <span className="signal-dot" aria-hidden="true" />
      <span>{children}</span>
    </span>
  )
}

export function Empty({ children, icon = 'check-circle' }: { children: ReactNode; icon?: string }) {
  return (
    <div className="empty">
      <Icon name={icon} size="md" className="empty-icon" />
      <span>{children}</span>
    </div>
  )
}

export function Loading({ t }: { t: Label }) {
  return (
    <div className="skeleton-stage" role="status" aria-label={t('loading')}>
      <div className="skeleton-bar skeleton-title" />
      <div className="skeleton-grid">
        <div className="skeleton-card" />
        <div className="skeleton-card" />
        <div className="skeleton-card" />
      </div>
      <div className="skeleton-panel" />
    </div>
  )
}

// PageHeading renders a crisp title, optional status badge and single-line actions.
// Subtitles and chatty descriptions are prohibited across the workspace.
export function PageHeading({ title, badge, backHref, backLabel, crumb, actions }: {
  title: string
  badge?: ReactNode
  backHref?: string
  backLabel?: string
  crumb?: string
  actions?: ReactNode
}) {
  // A detail page (one with a way back) names itself in the top bar's breadcrumb.
  useEffect(() => {
    if (!backHref) return
    setDetailCrumb({ parent: backLabel || '', parentHref: backHref, title: crumb || title })
    return () => setDetailCrumb(null)
  }, [backHref, backLabel, crumb, title])
  // The way back is the top bar's breadcrumb, so the heading carries only the page's name.
  return (
    <header className="page-heading">
      <div className="page-heading-title">
        <h1>{title}</h1>
        {badge}
      </div>
      {actions && <div className="page-actions">{actions}</div>}
    </header>
  )
}

// DetailCrumb is the detail page on screen, as the top bar's breadcrumb shows it after the page's
// sidebar name: "Machines / edge-la", or "Machines / edge-la / Browser terminal".
export type DetailCrumb = { parent: string; parentHref: string; title: string }

let detailCrumb: DetailCrumb | null = null
const crumbListeners = new Set<() => void>()

function setDetailCrumb(next: DetailCrumb | null) {
  detailCrumb = next
  crumbListeners.forEach(listener => listener())
}

export function useDetailCrumb(): DetailCrumb | null {
  return useSyncExternalStore(
    listener => {
      crumbListeners.add(listener)
      return () => { crumbListeners.delete(listener) }
    },
    () => detailCrumb,
  )
}

// actorName says who acted in words: "cli:alice" (someone at the host's command line) reads
// "alice (command line)", and "beacon" (Beacon itself) reads Beacon. Other names are shown as they are.
export function actorName(raw: string | undefined, t: Label): string {
  if (!raw) return ''
  if (raw.startsWith('cli:')) return t('actorCommandLine').replace('{name}', raw.slice('cli:'.length))
  if (raw === 'beacon') return 'Beacon'
  return raw
}

// ListFilters is a list's one filter row: what comes first (a view switch, say), the search, one
// drop-down per facet the server offers, and a way to clear them all.
export function ListFilters({ list, t, children }: { list: ListMeta; t: Label; children?: ReactNode }) {
  function search(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const query = new URLSearchParams((list.Hidden || []).map(h => [h.K, h.V]))
    const value = String(new FormData(event.currentTarget).get('q') || '').trim()
    if (value) query.set('q', value)
    const qs = query.toString()
    navigate(list.Path + (qs ? `?${qs}` : ''))
  }
  return (
    <div className="list-filters">
      {children}
      <form className="search-input-wrap" role="search" onSubmit={search} key={list.Query}>
        <Icon name="search" size="xs" />
        <input type="search" name="q" defaultValue={list.Query} placeholder={t('search')} aria-label={t('search')} />
      </form>
      {(list.Facets || []).map(facet => {
        const chosen = facet.Values.findIndex(v => v.On)
        return (
          <label className="filter-select" data-on={chosen >= 0 ? 'true' : undefined} key={facet.Title}>
            <span className="filter-select-title">{facet.Title}</span>
            <span className="filter-select-value">{chosen >= 0 ? facet.Values[chosen].Label : t('all')}</span>
            <Icon name="chevron-right" size="xs" className="filter-select-caret" />
            <select
              aria-label={facet.Title}
              value={String(chosen)}
              onChange={event => {
                const index = Number(event.target.value)
                if (index < 0) {
                  if (facet.Clear) navigate(facet.Clear)
                } else if (!facet.Values[index].On) {
                  navigate(facet.Values[index].Href)
                }
              }}
            >
              <option value="-1">{t('all')}</option>
              {facet.Values.map((value, index) => (
                <option key={value.Href} value={String(index)}>
                  {value.Count ? `${value.Label} (${value.Count})` : value.Label}
                </option>
              ))}
            </select>
          </label>
        )
      })}
      {list.On > 0 && (
        <Link className="text-action" href={list.Path}>
          <Icon name="x" size="xs" />
          <span>{t('clearFilters')}</span>
        </Link>
      )}
    </div>
  )
}

export type TabSpec = {
  id: string
  label: string
  icon?: string
  count?: number | string
}

export function Tabs({ tabs, active, onChange, ariaLabel }: {
  tabs: TabSpec[]
  active: string
  onChange: (id: string) => void
  ariaLabel?: string
}) {
  return (
    <div className="ws-tabs" role="tablist" aria-label={ariaLabel}>
      {tabs.map(tab => (
        <button
          key={tab.id}
          type="button"
          role="tab"
          aria-selected={active === tab.id}
          className={`ws-tab${active === tab.id ? ' is-active' : ''}`}
          onClick={() => onChange(tab.id)}
        >
          {tab.icon && <Icon name={tab.icon} size="xs" />}
          <span>{tab.label}</span>
          {tab.count !== undefined && tab.count !== '' && tab.count !== 0 && (
            <span className="tab-count">{tab.count}</span>
          )}
        </button>
      ))}
    </div>
  )
}

export function Modal({ open, title, onClose, wide = false, children }: {
  open: boolean
  title: string
  onClose: () => void
  wide?: boolean
  children: ReactNode
}) {
  const ref = useRef<HTMLDialogElement>(null)
  useEffect(() => {
    const el = ref.current
    if (!el) return
    if (open) {
      if (!el.open) el.showModal()
    } else if (el.open) {
      el.close()
    }
  }, [open])

  if (!open) return null
  return (
    <dialog
      ref={ref}
      className={`ws-modal${wide ? ' ws-modal-wide' : ''}`}
      onClose={onClose}
      onClick={e => { if (e.target === ref.current) onClose() }}
    >
      <div className="ws-modal-head">
        <h2>{title}</h2>
        <button type="button" className="icon-btn" onClick={onClose} aria-label="×">
          <Icon name="x" size="sm" />
        </button>
      </div>
      <div className="ws-modal-body">{children}</div>
    </dialog>
  )
}

export function CopyBlock({ code, title, label, copyLabel = 'Copy', copiedLabel = 'Copied' }: {
  code: string; title?: string; label?: string; copyLabel?: string; copiedLabel?: string
}) {
  const [state, setState] = useState<'idle' | 'copied'>('idle')
  function handleCopy() {
    navigator.clipboard.writeText(code).then(() => {
      setState('copied')
      window.setTimeout(() => setState('idle'), 1800)
    }, () => undefined)
  }
  return (
    <div className="code-card">
      <div className="code-card-head">
        <div className="code-card-meta">
          {title && <strong>{title}</strong>}
          {label && <span className="code-card-tag">{label}</span>}
        </div>
        <button className="copy-btn" type="button" onClick={handleCopy}>
          <Icon name={state === 'copied' ? 'check' : 'copy'} size="xs" />
          <span>{state === 'copied' ? copiedLabel : copyLabel}</span>
        </button>
      </div>
      <pre className="code-card-body" tabIndex={0}><code>{code}</code></pre>
    </div>
  )
}

export function Feed({ rows, empty, icon = 'history' }: { rows: FeedItem[] | null; empty: string; icon?: string }) {
  if (!rows?.length) return <Empty icon={icon}>{empty}</Empty>
  return (
    <ul className="feed">
      {rows.map((item, index) => (
        <li key={`${item.Href || item.Title}-${index}`}>
          <div className="feed-main">
            {item.Href ? <Link href={item.Href}>{item.Title}</Link> : <strong>{item.Title}</strong>}
            {item.Sub && <span className={item.Mono ? 'mono-text' : undefined}>{item.Sub}</span>}
          </div>
          <div className="feed-aside">
            {item.Badge && <Signal tone={item.Tone}>{item.Badge}</Signal>}
            <span>{item.When}</span>
          </div>
        </li>
      ))}
    </ul>
  )
}

export function PagerBar({ list, t }: { list?: ListMeta; t: Label }) {
  if (!list?.Pager?.Summary) return null
  return (
    <nav className="pager" aria-label={list.Pager.Summary}>
      <span>{list.Pager.Summary}</span>
      <div className="pager-btns">
        {list.Pager.Prev && <Link className="button btn-sm" href={list.Pager.Prev}>{t('prev')}</Link>}
        {list.Pager.Next && <Link className="button btn-sm" href={list.Pager.Next}>{t('next')}</Link>}
      </div>
    </nav>
  )
}

type JumpThing = { kind: string; name: string; sub?: string; href: string }

type JumpEntry = {
  id: string
  label: string
  group: string
  icon: string
  count?: string
  action: () => void
}

export function CommandPalette({ open, onClose, navigation, homeHref, docsHref, openApiHref, t }: {
  open: boolean
  onClose: () => void
  navigation: { Label: string; Items: NavItem[] }[]
  homeHref: string
  docsHref: string
  openApiHref: string
  t: Label
}) {
  const dialog = useRef<HTMLDialogElement>(null)
  const input = useRef<HTMLInputElement>(null)
  const [query, setQuery] = useState('')
  const [selected, setSelected] = useState(0)
  const [things, setThings] = useState<JumpThing[]>([])

  useEffect(() => {
    const el = dialog.current
    if (!el) return
    if (open) {
      setQuery('')
      setSelected(0)
      if (!el.open) el.showModal()
      window.setTimeout(() => input.current?.focus(), 20)
      // The machines, agents, monitors and status pages it finds by name, read afresh each time it opens.
      request<{ items: JumpThing[] }>('/jump').then(res => setThings(res.items || []), () => undefined)
    } else if (el.open) {
      el.close()
    }
  }, [open])

  const entries: JumpEntry[] = []
  for (const group of navigation) {
    for (const item of group.Items) {
      entries.push({
        id: item.Key,
        label: item.Label,
        group: group.Label || t('overview'),
        icon: item.Icon || 'chevron-right',
        count: item.Count,
        action: () => navigate(workspaceHref(item.Href)),
      })
    }
  }
  entries.push(
    { id: 'my-account', label: t('myAccount'), group: 'Beacon', icon: 'user', action: () => navigate('/workspace/account') },
    { id: 'theme-light', label: `${t('theme')}: ${t('themeLight')}`, group: t('theme'), icon: 'sun', action: () => setTheme('light') },
    { id: 'theme-dark', label: `${t('theme')}: ${t('themeDark')}`, group: t('theme'), icon: 'moon', action: () => setTheme('dark') },
    { id: 'theme-system', label: `${t('theme')}: ${t('themeSystem')}`, group: t('theme'), icon: 'monitor', action: () => setTheme('system') },
    { id: 'openapi', label: t('openApiSpec'), group: t('api'), icon: 'external-link', action: () => window.open(openApiHref, '_blank', 'noopener') },
    { id: 'home', label: t('publicHome'), group: 'Beacon', icon: 'home', action: () => location.assign(homeHref) },
    { id: 'docs', label: t('docs'), group: 'Beacon', icon: 'book-open', action: () => window.open(docsHref, '_blank', 'noopener') },
  )

  const q = query.trim().toLowerCase()
  const kinds: Record<string, { group: string; icon: string }> = {
    machine: { group: t('machines'), icon: 'server' },
    agent: { group: t('agents'), icon: 'bot' },
    monitor: { group: t('monitors'), icon: 'activity' },
    statusPage: { group: t('statusPages'), icon: 'globe' },
  }
  const found: JumpEntry[] = q
    ? things
      .filter(it => it.name.toLowerCase().includes(q) || (it.sub || '').toLowerCase().includes(q))
      .map(it => ({
        id: `${it.kind}:${it.href}`,
        label: it.sub && it.kind !== 'agent' ? `${it.name} · ${it.sub}` : it.name,
        group: kinds[it.kind]?.group || it.kind,
        icon: kinds[it.kind]?.icon || 'chevron-right',
        action: () => navigate(it.href),
      }))
    : []
  const filtered = q
    ? [...entries.filter(e => e.label.toLowerCase().includes(q) || e.group.toLowerCase().includes(q) || e.id.toLowerCase().includes(q)), ...found]
    : entries

  const activeIndex = Math.min(selected, Math.max(0, filtered.length - 1))

  function run(entry: JumpEntry) {
    onClose()
    entry.action()
  }

  return (
    <dialog
      ref={dialog}
      className="palette"
      aria-label={t('quickJump')}
      onClose={onClose}
      onClick={e => { if (e.target === dialog.current) onClose() }}
    >
      <div className="palette-head">
        <Icon name="search" size="sm" />
        <input
          ref={input}
          type="text"
          value={query}
          onChange={e => { setQuery(e.target.value); setSelected(0) }}
          onKeyDown={e => {
            if (e.key === 'ArrowDown') {
              e.preventDefault()
              setSelected(i => Math.min(filtered.length - 1, i + 1))
            } else if (e.key === 'ArrowUp') {
              e.preventDefault()
              setSelected(i => Math.max(0, i - 1))
            } else if (e.key === 'Enter' && filtered[activeIndex]) {
              e.preventDefault()
              run(filtered[activeIndex])
            }
          }}
          placeholder={t('jumpPlaceholder')}
          aria-label={t('quickJump')}
        />
        <kbd>ESC</kbd>
      </div>
      <div className="palette-list" role="listbox">
        {filtered.length ? filtered.map((entry, idx) => (
          <button
            key={entry.id}
            type="button"
            role="option"
            aria-selected={idx === activeIndex}
            className={`palette-item${idx === activeIndex ? ' is-active' : ''}`}
            onMouseEnter={() => setSelected(idx)}
            onClick={() => run(entry)}
          >
            <Icon name={entry.icon} size="sm" />
            <span className="palette-label">{entry.label}</span>
            <span className="palette-group">{entry.group}</span>
            {entry.count && <span className="nav-count">{entry.count}</span>}
          </button>
        )) : <p className="palette-empty">{t('noJumpResults')}</p>}
      </div>
    </dialog>
  )
}

// Confirm asks before an action that cannot be undone or that others feel at once: it names the action,
// says what happens, and runs it only on the confirming button. Every destructive or irreversible action
// in the console goes through it, so they all ask the same way.
export type ConfirmRequest = {
  title: string
  consequence: string
  confirmLabel: string
  danger?: boolean
  run: () => Promise<void> | void
}

export function useConfirm(t: Label): [(request: ConfirmRequest) => void, ReactNode] {
  const [request, setRequest] = useState<ConfirmRequest | null>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const close = () => { if (!busy) { setRequest(null); setError('') } }
  const dialog = (
    <Modal open={request !== null} title={request?.title ?? ''} onClose={close}>
      {request && (
        <div className="confirm-body">
          <p className="confirm-consequence">{request.consequence}</p>
          {error && <p className="operation-error" role="alert">{error}</p>}
          <div className="modal-actions">
            <button type="button" className="button" onClick={close} disabled={busy}>{t('cancel')}</button>
            <button
              type="button"
              className={request.danger === false ? 'button primary' : 'button danger'}
              disabled={busy}
              onClick={async () => {
                setBusy(true)
                setError('')
                try {
                  await request.run()
                  setRequest(null)
                } catch (err) {
                  setError(err instanceof Error ? err.message : String(err))
                } finally {
                  setBusy(false)
                }
              }}
            >
              {request.confirmLabel}
            </button>
          </div>
        </div>
      )}
    </Modal>
  )
  return [setRequest, dialog]
}

// DurationInput edits a Go duration ("720h", "30m", "0s") as a number and a unit, and gives back the
// same string form the server stores. A value it cannot read is shown as it is, for the person to fix.
const durationUnits: [string, number][] = [['d', 86400], ['h', 3600], ['m', 60], ['s', 1]]

function parseDuration(raw: string): [number, string] | null {
  const m = /^(\d+)(d|h|m|s)$/.exec(raw.trim())
  if (!m) return raw.trim() === '' ? [0, 'h'] : null
  let seconds = Number(m[1]) * (durationUnits.find(u => u[0] === m[2])?.[1] ?? 1)
  if (m[2] === 's' && seconds === 0) return [0, 'm']
  for (const [unit, size] of durationUnits) {
    if (seconds % size === 0 && seconds >= size) return [seconds / size, unit]
  }
  seconds = Number(m[1])
  return [seconds, m[2]]
}

export function DurationInput({ value, onChange, t, id, allowZero = true, disabled = false, label }: {
  value: string
  onChange: (next: string) => void
  t: Label
  id?: string
  allowZero?: boolean
  disabled?: boolean
  label?: string // names the number field where no <label> does (in a table cell, say)
}) {
  const parsed = parseDuration(value)
  if (!parsed) {
    return <input id={id} className="input" aria-label={label} disabled={disabled} value={value} onChange={e => onChange(e.target.value)} />
  }
  const [amount, unit] = parsed
  const emit = (n: number, u: string) => {
    const size = durationUnits.find(x => x[0] === u)?.[1] ?? 1
    const seconds = Math.max(0, Math.round(n)) * size
    // the server reads Go durations, which have no day unit
    if (seconds % 3600 === 0 && seconds > 0) onChange(`${seconds / 3600}h`)
    else if (seconds % 60 === 0 && seconds > 0) onChange(`${seconds / 60}m`)
    else onChange(`${seconds}s`)
  }
  return (
    <span className="duration-input">
      <input
        id={id}
        className="input"
        type="number"
        min={allowZero ? 0 : 1}
        aria-label={label}
        disabled={disabled}
        value={amount}
        onChange={e => emit(Number(e.target.value), unit)}
      />
      <select className="input" value={unit} disabled={disabled} onChange={e => emit(amount, e.target.value)} aria-label={t('unit')}>
        <option value="m">{t('unitMinutes')}</option>
        <option value="h">{t('unitHours')}</option>
        <option value="d">{t('unitDays')}</option>
        {unit === 's' && <option value="s">{t('unitSeconds')}</option>}
      </select>
    </span>
  )
}
