// Small shared pieces: the page header, empty states, stat cards, tags, form fields, the "…" menu and
// skeleton rows.
import { useEffect, useId, useRef, useState } from 'react'
import type { CSSProperties, KeyboardEvent as ReactKeyboardEvent, ReactNode } from 'react'
import { Icon } from '../icons'
import { useT } from '../lib/i18n'

// PageHeader names the page after the kind of thing it holds (plural), with a one-line subtitle only
// when it helps, the primary action on the right and the rest in a "…" menu.
export function PageHeader({ title, subtitle, badge, actions, menu }: {
  title: string
  subtitle?: string
  badge?: ReactNode
  actions?: ReactNode // the primary action last
  menu?: MenuItem[]
}) {
  return (
    <header className="page-heading">
      <div className="page-heading-copy">
        <div className="page-heading-title">
          <h1>{title}</h1>
          {badge}
        </div>
        {subtitle && <p className="page-subtitle">{subtitle}</p>}
      </div>
      {(actions || menu?.length) && (
        <div className="page-actions">
          {menu && menu.length > 0 && <Menu items={menu} />}
          {actions}
        </div>
      )}
    </header>
  )
}

// EmptyState says what the thing is for and offers the first action.
export function EmptyState({ icon = 'inbox', title, children, action }: {
  icon?: string
  title: string
  children?: ReactNode
  action?: ReactNode
}) {
  return (
    <div className="empty-state">
      <span className="empty-state-icon"><Icon name={icon} size="md" /></span>
      <strong>{title}</strong>
      {children && <p>{children}</p>}
      {action && <div className="empty-state-action">{action}</div>}
    </div>
  )
}

export type Tone = 'success' | 'danger' | 'warning' | 'info' | 'neutral'

// StatCard is a number that matters: big value, small label, an optional change and sparkline.
export function StatCard({ label, value, unit, tone, delta, hint, spark }: {
  label: string
  value: ReactNode
  unit?: string
  tone?: Tone
  delta?: { text: string; good: boolean }
  hint?: string
  spark?: number[]
}) {
  return (
    <div className="stat-card" data-tone={tone}>
      <span className="stat-label">{label}</span>
      <span className="stat-value">
        {value}
        {unit && <small>{unit}</small>}
      </span>
      {(delta || hint) && (
        <span className="stat-foot">
          {delta && <span className="stat-delta" data-good={delta.good}>{delta.text}</span>}
          {hint && <span>{hint}</span>}
        </span>
      )}
      {spark && spark.length > 1 && <Sparkline values={spark} />}
    </div>
  )
}

function Sparkline({ values }: { values: number[] }) {
  const max = Math.max(...values)
  const min = Math.min(...values)
  const span = max - min || 1
  const points = values.map((v, i) => `${(i / (values.length - 1)) * 100},${28 - ((v - min) / span) * 26}`).join(' ')
  return (
    <svg className="stat-spark" viewBox="0 0 100 30" preserveAspectRatio="none" aria-hidden="true">
      <polyline points={points} fill="none" stroke="currentColor" strokeWidth="1.5" vectorEffect="non-scaling-stroke" />
    </svg>
  )
}

// Tag is a small pill in its colour, at low opacity, readable in both themes: a label (env), with a
// value (env: prod) when there is one.
export function Tag({ name, value, color, onRemove, removeLabel }: {
  name: string
  value?: string
  color?: string // any CSS colour; none: neutral
  onRemove?: () => void
  removeLabel?: string
}) {
  const style = color ? ({ '--tag': color } as CSSProperties) : undefined
  return (
    <span className="tag" style={style} data-coloured={color ? 'true' : undefined}>
      <span>{name}</span>
      {value && <span className="tag-value">{value}</span>}
      {onRemove && (
        <button type="button" onClick={onRemove} aria-label={removeLabel ?? name}>
          <Icon name="x" size="xs" />
        </button>
      )}
    </span>
  )
}

// Field is a form field: the label above, help under it when needed, and the API's complaint about it.
export function Field({ label, help, error, children, htmlFor }: {
  label: string
  help?: ReactNode
  error?: string
  htmlFor?: string
  children: ReactNode
}) {
  return (
    <div className="form-field" data-invalid={error ? 'true' : undefined}>
      <label htmlFor={htmlFor}>{label}</label>
      {children}
      {help && !error && <small className="form-field-help">{help}</small>}
      {error && <small className="form-field-error" role="alert">{error}</small>}
    </div>
  )
}

// SecretInput is a secret field: hidden as it is typed, and shown on asking, so that a long URL, a token
// or a new password can be checked before it is saved. What was saved is never sent back, so only what
// is typed shows.
export function SecretInput({ id, value, required, placeholder, mono, label, onChange }: {
  id?: string
  value: string
  required?: boolean
  placeholder?: string
  mono?: boolean
  label?: string // the field's name, when no label names it by id
  onChange: (v: string) => void
}) {
  const t = useT()
  const [shown, setShown] = useState(false)
  return (
    <span className="secret-input">
      <input id={id} type={shown && value ? 'text' : 'password'} className={mono ? 'mono' : undefined} autoComplete="new-password" spellCheck={false}
        required={required} value={value} placeholder={placeholder} aria-label={label} onChange={e => onChange(e.target.value)} />
      {value && (
        <button type="button" className="icon-button" aria-label={shown ? t('Hide') : t('Show')} title={shown ? t('Hide') : t('Show')} aria-pressed={shown} onClick={() => setShown(!shown)}>
          <Icon name={shown ? 'eye-off' : 'eye'} size="xs" />
        </button>
      )}
    </span>
  )
}

export type MenuItem = { label: string; icon?: string; danger?: boolean; disabled?: boolean; onSelect: () => void }

// Menu is the "…" button holding the less frequent actions.
export function Menu({ items, label }: { items: MenuItem[]; label?: string }) {
  const t = useT()
  const [open, setOpen] = useState(false)
  const root = useRef<HTMLDivElement>(null)
  const id = useId()
  useEffect(() => {
    if (!open) return
    const away = (e: Event) => { if (!root.current?.contains(e.target as Node)) setOpen(false) }
    const esc = (e: KeyboardEvent) => { if (e.key === 'Escape') { e.stopPropagation(); setOpen(false) } }
    document.addEventListener('pointerdown', away)
    document.addEventListener('keydown', esc, true)
    // a button near the left edge (a toolbar wrapped on a phone) opens its list rightwards, on screen
    const list = root.current?.querySelector<HTMLElement>('[role=menu]')
    if (list && list.getBoundingClientRect().left < 0) list.classList.add('menu-list-start')
    root.current?.querySelector<HTMLButtonElement>('[role=menuitem]:not(:disabled)')?.focus()
    return () => {
      document.removeEventListener('pointerdown', away)
      document.removeEventListener('keydown', esc, true)
    }
  }, [open])
  const move = (e: ReactKeyboardEvent) => {
    if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp') return
    e.preventDefault()
    const all = [...(root.current?.querySelectorAll<HTMLButtonElement>('[role=menuitem]:not(:disabled)') ?? [])]
    const at = all.indexOf(document.activeElement as HTMLButtonElement)
    all[(at + (e.key === 'ArrowDown' ? 1 : all.length - 1)) % all.length]?.focus()
  }
  return (
    <div className="menu" ref={root}>
      <button
        type="button"
        className="button icon-only"
        aria-haspopup="menu"
        aria-expanded={open}
        aria-controls={id}
        aria-label={label ?? t('More actions')}
        onClick={() => setOpen(o => !o)}
      >
        <Icon name="more-horizontal" size="sm" />
      </button>
      {open && (
        <div className="menu-list" role="menu" id={id} onKeyDown={move}>
          {items.map(item => (
            <button
              key={item.label}
              type="button"
              role="menuitem"
              className="menu-item"
              data-danger={item.danger ? 'true' : undefined}
              disabled={item.disabled}
              onClick={() => { setOpen(false); item.onSelect() }}
            >
              {item.icon && <Icon name={item.icon} size="xs" />}
              <span>{item.label}</span>
            </button>
          ))}
        </div>
      )}
    </div>
  )
}

// SkeletonRows stand in for a list while it loads.
export function SkeletonRows({ rows = 6 }: { rows?: number }) {
  return (
    <div className="skeleton-rows" aria-hidden="true">
      {Array.from({ length: rows }, (_, i) => <div key={i} className="skeleton-row" />)}
    </div>
  )
}

// Mono shows a command, host name, path or fingerprint in monospace, with a copy button on hover.
export function Mono({ children, copy }: { children: string; copy?: (text: string) => void }) {
  const t = useT()
  return (
    <span className="mono-copy">
      <code>{children}</code>
      {copy && (
        <button type="button" className="icon-btn" aria-label={t('Copy')} onClick={() => copy(children)}>
          <Icon name="copy" size="xs" />
        </button>
      )}
    </span>
  )
}
