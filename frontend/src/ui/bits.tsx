// Small shared pieces: empty states, stat cards, tags, form fields, the "…" menu and
// skeleton rows.
import { createContext, useContext, useEffect, useId, useLayoutEffect, useRef, useState } from 'react'
import type { CSSProperties, KeyboardEvent as ReactKeyboardEvent, ReactNode } from 'react'
import { Icon } from '../icons'
import { useT } from '../lib/i18n'
import { placeMenu } from '../lib/place'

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

// StatCard is a number that matters: big value, small label, and what it covers.
export function StatCard({ label, value, unit, tone, hint }: {
  label: string
  value: ReactNode
  unit?: string
  tone?: Tone
  hint?: ReactNode
}) {
  return (
    <div className="stat-card" data-tone={tone}>
      <span className="stat-label">{label}</span>
      <span className="stat-value">
        {value}
        {unit && <small>{unit}</small>}
      </span>
      {hint && <span className="stat-foot"><span>{hint}</span></span>}
    </div>
  )
}

// Few shows the first of a cell's items and how many more there are, the rest named on hover.
export function Few<X>({ items, max, text, render }: { items: X[]; max: number; text: (x: X) => string; render: (x: X) => ReactNode }) {
  const rest = items.slice(max)
  return <span className="few">{items.slice(0, max).map(render)}{rest.length > 0 && <span className="few-more" title={rest.map(text).join(', ')}>+{rest.length}</span>}</span>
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

// FieldErrors are what was refused of a form's fields, by the id of the input each is for: a Field finds its own.
export const FieldErrors = createContext<Record<string, string>>({})

// Field is a form field: the label above, help under it when needed, and the API's complaint about it.
export function Field({ label, help, error: said, children, htmlFor }: {
  label: string
  help?: ReactNode
  error?: string
  htmlFor?: string
  children: ReactNode
}) {
  const refused = useContext(FieldErrors)
  const error = said || (htmlFor && refused[htmlFor]) || undefined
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
export function Menu({ items, label, named }: { items: MenuItem[]; label?: string; named?: boolean }) { // named: the button says its label
  const t = useT()
  const [open, setOpen] = useState(false)
  const root = useRef<HTMLDivElement>(null)
  const id = useId()
  // Focus goes back to the button before the list goes, so that a dialog opened from it returns there too.
  const back = () => root.current?.querySelector<HTMLButtonElement>(':scope > button')?.focus({ preventScroll: true })
  // The list lies over everything (the top layer), so that no list or dialog that scrolls cuts it off.
  useLayoutEffect(() => {
    const list = root.current?.querySelector<HTMLElement>('[role=menu]')
    if (!open || !list || !root.current) return
    list.showPopover()
    const at = placeMenu(root.current.getBoundingClientRect(), { width: list.offsetWidth, height: list.offsetHeight }, { width: document.documentElement.clientWidth, height: window.innerHeight })
    Object.assign(list.style, { left: `${at.left}px`, top: `${at.top}px`, maxHeight: `${at.maxHeight}px` })
    list.style.setProperty('--grow', `${at.start ? '0' : '100%'} ${at.up ? '100%' : '0'}`)
    list.querySelector<HTMLButtonElement>('[role=menuitem]:not(:disabled)')?.focus({ preventScroll: true })
  }, [open])
  useEffect(() => {
    if (!open) return
    const inside = (e: Event) => e.target instanceof Node && !!root.current?.contains(e.target)
    const away = (e: Event) => { if (!inside(e)) setOpen(false) }
    const esc = (e: KeyboardEvent) => { if (e.key === 'Escape') { e.stopPropagation(); back(); setOpen(false) } }
    const moved = () => setOpen(false)
    const scrolled = (e: Event) => { if (e.target instanceof Node && e.target.contains(root.current)) setOpen(false) } // not a field that scrolls back
    document.addEventListener('pointerdown', away)
    document.addEventListener('keydown', esc, true)
    document.addEventListener('scroll', scrolled, true)
    window.addEventListener('resize', moved)
    return () => {
      document.removeEventListener('pointerdown', away)
      document.removeEventListener('keydown', esc, true)
      document.removeEventListener('scroll', scrolled, true)
      window.removeEventListener('resize', moved)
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
        className={named ? 'button btn-sm' : 'button icon-only'}
        aria-haspopup="menu"
        aria-expanded={open}
        aria-controls={id}
        aria-label={named ? undefined : label ?? t('More actions')}
        onClick={() => setOpen(o => !o)}
      >
        {named ? <><span>{label}</span><Icon name="chevron-down" size="xs" /></> : <Icon name="more-horizontal" size="sm" />}
      </button>
      {open && (
        <div className="menu-list" role="menu" id={id} popover="manual" onKeyDown={move}>
          {items.map(item => (
            <button
              key={item.label}
              type="button"
              role="menuitem"
              className="menu-item"
              data-danger={item.danger ? 'true' : undefined}
              disabled={item.disabled}
              onClick={() => { back(); setOpen(false); item.onSelect() }}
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

// Fold is a section that opens and closes under its name: the whole of its head is the button, and the same
// click closes it.
export function Fold({ title, count, open: given, onToggle, children }: {
  title: ReactNode
  count?: number
  open?: boolean // whether it starts open; with onToggle, whether it is
  onToggle?: () => void
  children: ReactNode
}) {
  const [own, setOwn] = useState(given ?? false)
  const open = onToggle ? given ?? false : own
  const id = useId()
  return (
    <section className="fold" data-open={open ? 'true' : undefined}>
      <button type="button" className="fold-head" aria-expanded={open} aria-controls={id} onClick={onToggle ?? (() => setOwn(o => !o))}>
        <Icon name="chevron-right" size="xs" /><span>{title}</span>{count !== undefined && <small>{count}</small>}
      </button>
      {open && <div className="fold-body" id={id}>{children}</div>}
    </section>
  )
}
