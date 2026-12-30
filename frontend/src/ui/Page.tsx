// The parts a page is made of: its head, with the mark and the colour of its function; an object's own page, with
// its list's name above it and its parts on tabs; cards, and the numbers that also narrow a list.
import { createContext, useContext, useLayoutEffect, useRef, useSyncExternalStore } from 'react'
import type { CSSProperties, ReactNode } from 'react'
import { createPortal } from 'react-dom'
import { Icon } from '../icons'
import { useT } from '../lib/i18n'
import { shut } from '../lib/panels'
import { Own, ownQuery, setQuery, useLocation } from '../lib/router'
import { useCalled } from '../lib/session'
import { usePlace } from '../lib/stage'
import { Menu } from './bits'
import type { MenuItem, Tone } from './bits'
import { Glide } from './Glide'
import { Roll } from './Roll'
import { useUnsaved } from './Modal'

// useNarrow is whether the window has room for one thing at a time: what narrows a list, or the list.
const narrow = matchMedia('(max-width: 900px)')
export const useNarrow = () => useSyncExternalStore(l => { narrow.addEventListener('change', l); return () => narrow.removeEventListener('change', l) }, () => narrow.matches)

// Current is the page of the menu the person is on, which gives the page its mark and an object's page the name
// to go back to (the shell sets it).
export const Current = createContext<{ icon: string; label: string } | null>(null)

// Mark is an icon on its colour: a page's, or a kind of object's. Without a hue it has the function's own.
export function Mark({ icon, hue, size = 'md', quiet }: { icon: string; hue?: number; size?: 'sm' | 'md' | 'lg'; quiet?: boolean }) {
  return (
    <span className="mark" data-size={size} data-quiet={quiet ? 'true' : undefined} style={hue === undefined ? undefined : { '--hue': hue } as CSSProperties} aria-hidden="true">
      <Icon name={icon} size={size === 'lg' ? 'md' : size === 'sm' ? 'xs' : 'sm'} />
    </span>
  )
}

// hueOf is a colour that stays with a name.
export function hueOf(name: string): number {
  let n = 0
  for (const c of name) n = (n * 31 + c.codePointAt(0)!) >>> 0
  return [262, 200, 165, 300, 335, 45, 75, 230][n % 8]
}

// Who is a person, an agent (whose name in a record is its owner's and its own, OWNER / AGENT) or a token, by
// their mark and their name. An agent goes by its display name, with the name it signs in with where someone decides
// on who it is (both).
export function Who({ name, kind = name.includes(' / ') ? 'agent' : 'person', both, children }: { name: string; kind?: string; both?: boolean; children?: ReactNode }) {
  const called = useCalled()(name, both)
  const mark = kind === 'agent' ? 'bot' : kind === 'token' ? 'key-round' : null
  return (
    <span className="who">
      <span className="avatar" data-kind={kind} style={{ '--hue': mark ? undefined : hueOf(name) } as CSSProperties} aria-hidden="true">
        {mark ? <Icon name={mark} size="xs" /> : name.trim().slice(0, 1).toUpperCase()}
      </span>
      <span className="who-name" title={called === name ? undefined : name}>{called}{children}</span>
    </span>
  )
}

// PageHeader names the page after the kind of thing it holds (plural), with what it does beside the name, the
// primary action first and the rest in a "…" menu, and what narrows its list at the other end. It has no
// subtitle: what a page is for is not explained on it. A short fact about the thing shown sits on the title's
// line as meta.
export function PageHeader({ title, meta, badge, actions, menu }: {
  title: string
  meta?: ReactNode
  badge?: ReactNode
  actions?: ReactNode
  menu?: MenuItem[]
}) {
  return (
    <header className="page-heading">
      <div className="page-heading-copy">
        <div className="page-heading-title">
          <h1>{title}</h1>
          {badge}
          {meta && <span className="page-heading-meta">{meta}</span>}
        </div>
      </div>
      {(actions || !!menu?.length) && (
        <div className="page-actions">
          {actions}
          {menu && menu.length > 0 && <Menu items={menu} />}
        </div>
      )}
      <div className="page-tools" />
    </header>
  )
}

export type Tab = { key: string; label: string; count?: number; hidden?: boolean; render: () => ReactNode }

// others are what narrowed the list on the tab left and means something else on the next; the time and the person stay.
const others = { page: null, q: null, kind: null, account: null, result: null }

// ObjectPage is the page of one object, in place of the list it was chosen from, which waits under it as it was.
// Its parts are on tabs, the one shown in the address (?tab=).
export function ObjectPage({ title, at, back, mark, status, meta, actions, menu, tabs, onClose, children }: {
  title: string
  at?: string // its path under /workspace, when another object's page may lie over it
  back?: string // the list's name; default: the page's in the menu
  mark?: ReactNode // default: the page's icon
  status?: ReactNode
  meta?: ReactNode // short facts under the name
  actions?: ReactNode // the primary one last
  menu?: MenuItem[]
  tabs?: Tab[]
  onClose: () => void // back to the list
  children?: ReactNode // above the tabs, or all there is without them
}) {
  const t = useT()
  const place = usePlace()
  const current = useContext(Current)
  const root = useRef<HTMLElement>(null)
  const { watch } = useUnsaved(root)
  const shown = tabs?.filter(x => !x.hidden)
  const asked = ownQuery(new URL(useLocation()), at ?? true).get('tab')
  const tab = shown?.find(x => x.key === asked) ?? shown?.[0]
  const name = back ?? (current ? t(current.label) : t('Back'))
  useLayoutEffect(() => { root.current?.scrollTo(0, 0) }, [title])
  const page = (
    <Own.Provider value={at ?? true}>
    <section className="object-page" ref={root} aria-label={title} {...watch}>
      <div className="page-stack">
        <nav className="crumbs" aria-label={t('Back')}>
          <button type="button" onClick={() => shut(onClose)}><Icon name="arrow-left" size="xs" /><span>{name}</span></button>
        </nav>
        <header className="object-head">
          {mark ?? (current && <Mark icon={current.icon} size="lg" />)}
          <div className="object-name">
            <div><h1>{title}</h1>{status}</div>
            {meta && <p>{meta}</p>}
          </div>
          {(actions || !!menu?.length) && <div className="object-actions">{menu && menu.length > 0 && <Menu items={menu} />}{actions}</div>}
        </header>
        {children}
        {shown && shown.length > 1 && (
          <Tabs label={title} items={shown} value={tab!.key} onChange={key => setQuery({ tab: key === shown[0].key ? null : key, ...others })} />
        )}
        {tab && <div className="tab-body" role={shown!.length > 1 ? 'tabpanel' : undefined} key={tab.key}>{tab.render()}</div>}
      </div>
    </section>
    </Own.Provider>
  )
  return place ? createPortal(page, place) : page
}

// Tabs are the parts of an object, or the kinds of one list, one shown at a time.
export function Tabs({ label, items, value, onChange }: { label: string; items: { key: string; label: string; count?: number }[]; value: string; onChange: (key: string) => void }) {
  return (
    <Glide className="tabs" role="tablist" label={label}>
      {items.map(x => (
        <button key={x.key} type="button" role="tab" aria-selected={x.key === value} onClick={() => onChange(x.key)}>
          {x.label}{x.count !== undefined && <small>{x.count}</small>}
        </button>
      ))}
    </Glide>
  )
}

// Card is a part of a page on a surface of its own.
export function Card({ title, actions, children }: { title?: ReactNode; actions?: ReactNode; children: ReactNode }) {
  return (
    <section className="card">
      {(title || actions) && <header><h2>{title}</h2>{actions && <div className="card-actions">{actions}</div>}</header>}
      {children}
    </section>
  )
}

export type Count = { key: string; label: string; count: number | undefined; tone?: Tone; icon: string }

// Counts are the numbers over a list, each of which narrows the list to what it counts; the one chosen, chosen
// again, shows everything again.
export function Counts({ label, items, value, none = '', onChange }: {
  label: string
  items: Count[]
  value: string
  none?: string // the key that means everything
  onChange: (key: string) => void
}) {
  return (
    <div className="counts" role="group" aria-label={label}>
      {items.map(x => (
        <button key={x.key} type="button" className="count" data-tone={x.tone ?? 'neutral'} data-zero={x.count === 0 ? 'true' : undefined}
          aria-pressed={value === x.key} onClick={() => onChange(value === x.key ? none : x.key)}>
          <span className="count-icon"><Icon name={x.icon} size="sm" /></span>
          <span className="count-text"><strong>{x.count === undefined ? '–' : <Roll text={String(x.count)} />}</strong><span>{x.label}</span></span>
        </button>
      ))}
    </div>
  )
}
