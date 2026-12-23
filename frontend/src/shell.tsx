// The console's frame around every signed-in page: the bar with the functions, the search and the account;
// under it, the menu of the function in use, the page, and an object's own page over the list it was chosen from. The terminals stay here,
// whatever the page, so that their sessions go on. Keys that work everywhere: Cmd/Ctrl-K opens the search, /
// goes to the page's own.
import { Fragment, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import type { CSSProperties, ReactNode } from 'react'
import { BeaconMark, Icon } from './icons'
import { api, useResource } from './lib/api'
import { useI18n } from './lib/i18n'
import { moveBetween, setOrder } from './lib/motion'
import { depart, leave } from './lib/panels'
import { can, roleName, useMe, keepTab } from './lib/session'
import type { Me } from './lib/session'
import { href, Link, navigate, workspacePath } from './lib/router'
import type { Area, NavItem } from './lib/router'
import { keepScreen, setPlace, useTerminals } from './lib/stage'
import { refusedText } from './lib/words'
import { offset } from './lib/zone'
import { EmptyState } from './ui/bits'
import { Current } from './ui/Page'
import { Glide } from './ui/Glide'
import { Leaving } from './ui/Modal'
import { TerminalWorkspace } from './areas/access/terminal'
import { administration, functions, personal } from './views'
import type { PageGroup } from './views'
import { CommandPalette } from './ui/CommandPalette'
import type { PaletteItem } from './ui/CommandPalette'
import { setTheme, useTheme } from './theme'
import type { ThemeMode } from './theme'

type Group = { key: string; label: string; items: NavItem[]; parts: { label?: string; items: NavItem[] }[] }

// groupsFor is the groups with the pages me may see, or with every page without me, without the groups that have none.
function groupsFor(groups: PageGroup[], areas: Area[], me?: Me): Group[] {
  const items = new Map(areas.flatMap(a => a.nav ?? []).filter(it => !me || (can(me, it.scope) && (!it.when || it.when(me)))).map(it => [it.key, it]))
  return groups
    .map(g => {
      const parts = g.parts.map(part => ({ label: part.label, items: part.pages.flatMap(key => items.get(key) ?? []) })).filter(part => part.items.length > 0)
      return { key: g.key, label: g.label, parts, items: parts.flatMap(part => part.items) }
    })
    .filter(g => g.items.length > 0)
}

// currentKey is the item the path belongs to: the one with the longest path that holds it, so that
// /vault/reports is Reports, not Items at /vault.
function currentKey(groups: Group[], path: string | null): string {
  let key = ''
  let length = -1
  for (const item of groups.flatMap(g => g.items)) {
    for (const own of [item.path, ...(item.under ?? [])]) {
      if (path !== null && (path === own || path.startsWith(own + '/')) && own.length > length) {
        key = item.key
        length = own.length
      }
    }
  }
  return key
}

// useInView keeps the current choice of a row in sight where the row is wider than the window (the menu
// too is a row in a narrow one).
function useInView(current: string | undefined) {
  const row = useRef<HTMLElement>(null)
  useLayoutEffect(() => {
    const el = row.current
    const on = el?.querySelector<HTMLElement>('[aria-current]')
    if (!el || !on || el.scrollWidth <= el.clientWidth) return
    const box = el.getBoundingClientRect()
    const at = on.getBoundingClientRect()
    if (at.left < box.left + 24 || at.right > box.right - 24) el.scrollLeft += at.left - box.left - (box.width - at.width) / 2
  }, [current])
  return row
}

// FunctionLink is one name in the bar; it opens the first of its pages.
function FunctionLink({ group, current }: { group: Group; current: boolean }) {
  const { t } = useI18n()
  const Badge = group.items.find(it => it.badge && it.key === 'alerts')?.badge
  return (
    <Link href={href(group.items[0].path)} className="bar-function" aria-current={current ? 'page' : undefined}>
      <span>{t(group.label)}</span>
      {Badge && <Badge />}
    </Link>
  )
}

// Pages is the menu of the function in use. Its names come in one after another from the side the function
// lies on; within one function only the mark moves. The button at its foot folds it to its icons and back, which
// the browser remembers.
function Pages({ group, current }: { group: Group; current: string }) {
  const { t } = useI18n()
  const row = useInView(current)
  const [enter] = useState(() => (document.documentElement.dataset.move === 'page' ? 'true' : undefined))
  const [folded, setFolded] = useState(() => localStorage.getItem('beacon-menu') === 'folded')
  const fold = () => {
    localStorage.setItem('beacon-menu', folded ? 'open' : 'folded')
    setFolded(!folded)
  }
  const foldLabel = folded ? t('Unfold the menu') : t('Fold the menu')
  let i = 0
  return (
    <nav className="pages" aria-label={t(group.label)} ref={row} data-enter={enter} data-folded={folded ? 'true' : undefined}>
      <Glide className="pages-list" role="presentation">
        {group.key === 'personal' && <h2>{t(group.label)}</h2>}
        {group.parts.map((part, n) => (
          <Fragment key={part.items[0].key}>
            {part.label ? <h3>{t(part.label)}</h3> : n > 0 && <i className="menu-gap" aria-hidden="true" />}
            {part.items.map(item => {
              const Count = item.badge
              return (
                <Link key={item.key} href={href(item.path)} className="pages-item" style={{ '--i': i++ } as CSSProperties} title={folded ? t(item.label) : undefined} aria-current={item.key === current ? 'page' : undefined}>
                  <Icon name={item.icon} size="sm" /><span>{t(item.label)}</span>
                  {Count && <Count />}
                </Link>
              )
            })}
          </Fragment>
        ))}
      </Glide>
      <button type="button" className="icon-btn pages-fold" aria-pressed={folded} aria-label={foldLabel} title={foldLabel} onClick={fold}><Icon name="panel-left" size="sm" /></button>
    </nav>
  )
}

// Zone names the browser's time zone, which the console's times are in, while that of Beacon's settings is another.
function Zone() {
  const me = useMe()
  const { t } = useI18n()
  const here = offset(Date.now()), beacons = me.timezone && offset(Date.now(), me.timezone)
  if (!beacons || beacons === here) return null
  return <span className="bar-zone" title={t('Times here are in {zone}, those in messages and on status pages in {other}', { zone: here, other: beacons })}>{here}</span>
}

const themes: { value: ThemeMode; icon: string }[] = [{ value: 'light', icon: 'sun' }, { value: 'dark', icon: 'moon' }, { value: 'system', icon: 'monitor' }]

// Account is the person's menu at the end of the bar: their settings, how the console looks, and signing out.
function Account({ areas, own, current }: { areas: Area[]; own?: Group; current: boolean }) {
  const me = useMe()
  const { t, language, languages, setLanguage } = useI18n()
  const [mode, setMode] = useTheme()
  const [open, setOpen] = useState(false)
  const root = useRef<HTMLDivElement>(null)
  const path = workspacePath(location.pathname)
  useEffect(() => setOpen(false), [path, areas])
  useEffect(() => {
    if (!open) return
    const away = (e: Event) => { if (!root.current?.contains(e.target as Node)) setOpen(false) }
    const esc = (e: KeyboardEvent) => { if (e.key === 'Escape') setOpen(false) }
    document.addEventListener('pointerdown', away)
    document.addEventListener('keydown', esc)
    return () => { document.removeEventListener('pointerdown', away); document.removeEventListener('keydown', esc) }
  }, [open])
  const name = me.display_name || me.username || me.name
  const themeNames: Record<ThemeMode, string> = { light: t('Light'), dark: t('Dark'), system: t('System') }
  async function signOut() {
    await api.post('/sign-out').catch(() => undefined)
    keepTab()
    depart(() => location.assign(href('/sign-in')))
  }
  return (
    <div className="account" ref={root}>
      <button type="button" className="account-button" aria-haspopup="true" aria-expanded={open} aria-current={current ? 'true' : undefined} aria-label={name} onClick={() => setOpen(o => !o)}>
        {(name || 'B').trim().slice(0, 1).toUpperCase()}
      </button>
      {open && (
        <div className="account-menu">
          <p><strong>{name}</strong><small>{me.kind === 'person' ? roleName(t, me.role) : t('Token')}</small></p>
          {own && <div><Link href={href(own.items[0].path)}>{t(own.label)}</Link></div>}
          <div className="account-look">
            <span>{t('Theme')}</span>
            <Glide className="look-choice" label={t('Theme')}>
              {themes.map(x => (
                <button key={x.value} type="button" aria-pressed={mode === x.value} title={themeNames[x.value]} aria-label={themeNames[x.value]} onClick={() => setMode(x.value)}>
                  <Icon name={x.icon} size="xs" />
                </button>
              ))}
            </Glide>
            <span>{t('Language')}</span>
            <Glide className="look-choice" label={t('Language')}>
              {languages.map(l => <button key={l.code} type="button" aria-pressed={l.code === language} onClick={() => void setLanguage(l.code)}>{l.name}</button>)}
            </Glide>
          </div>
          <div>
            <a href={me.links.docs} target="_blank" rel="noopener">{t('Documentation')}</a>
            <button type="button" onClick={() => leave(() => void signOut())}>{t('Sign out')}</button>
          </div>
        </div>
      )}
    </div>
  )
}

export function Shell({ areas, children }: { areas: Area[]; homeHref: string; children: ReactNode }) {
  const me = useMe()
  const { t, language, languages, setLanguage } = useI18n()
  const other = languages.find(l => l.code !== language)
  const path = workspacePath(location.pathname)
  const main = useMemo(() => groupsFor(functions, areas, me), [areas, me])
  const admin = useMemo(() => groupsFor(administration, areas, me), [areas, me])
  const own = useMemo(() => groupsFor([personal], areas, me)[0], [areas, me])
  const all = useMemo(() => [...main, ...admin, ...(own ? [own] : [])], [main, admin, own])
  // A page the menu does not list for me, such as a probe location opened from a monitor, still stands in its function.
  const every = useMemo(() => groupsFor([...functions, ...administration, personal], areas), [areas])
  const current = currentKey(every, path)
  const group = all.find(g => g.key === every.find(e => e.items.some(it => it.key === current))?.key)
  const item = group?.items.find(it => it.key === current)
  const here = useMemo(() => (item ? { icon: item.icon, label: item.label } : null), [item?.icon, item?.label])
  const [searching, setSearching] = useState(false)
  const terminals = useTerminals()
  const mayConnect = me.kind === 'person' && can(me, 'machines:ssh')
  const firing = useResource<{ alerts: unknown[] }>(can(me, 'status:read') ? '/alerts' : null, { interval: 15_000, query: { state: 'firing' } })
  useEffect(() => setOrder([['/'], ...all.map(g => g.items.map(it => it.path))]), [all])
  const functionsRow = useInView(group?.key)

  useEffect(() => {
    function onKeyDown(event: KeyboardEvent) {
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === 'k') {
        event.preventDefault()
        setSearching(open => !open)
        return
      }
      const target = event.target as HTMLElement | null
      const typing = target?.closest('input, textarea, select, [contenteditable=true], .xterm')
      if (event.key === '/' && !typing && !event.metaKey && !event.ctrlKey && !event.altKey) {
        const search = document.querySelector<HTMLInputElement>('main [data-page-search]')
        if (search) {
          event.preventDefault()
          search.focus()
        }
      }
    }
    addEventListener('keydown', onKeyDown)
    return () => removeEventListener('keydown', onKeyDown)
  }, [])

  // The page's own scroll starts at the top on another page; an object opened beside a list moves nothing.
  const page = useRef<HTMLElement>(null)
  const last = useRef(path)
  useEffect(() => {
    if (moveBetween(last.current ?? '', path ?? '')?.kind === 'page') page.current?.scrollTo(0, 0)
    last.current = path
  }, [path])

  const unlisted = useMemo(() => areas.flatMap(a => a.unlisted ?? []).filter(it => can(me, it.scope) && (!it.when || it.when(me))).map(item => {
    const key = currentKey(all, item.path)
    return { item, label: all.find(g => g.items.some(it => it.key === key))?.label }
  }), [areas, all, me])
  const paletteItems: PaletteItem[] = useMemo(() => [
    { id: 'overview', label: t('Overview'), group: t('Pages'), icon: 'layout-dashboard', run: () => navigate(href('/')) },
    ...all.flatMap(g => g.items.map(item => ({ id: item.key, label: t(item.label), sub: t(g.label), group: t('Pages'), icon: item.icon, run: () => navigate(href(item.path)) }))),
    ...unlisted.map(({ item, label }) => ({ id: item.key, label: t(item.label), sub: label && t(label), group: t('Pages'), icon: item.icon, run: () => navigate(href(item.path)) })),
    { id: 'theme-light', label: t('Light theme'), group: t('Commands'), icon: 'sun', run: () => setTheme('light') },
    { id: 'theme-dark', label: t('Dark theme'), group: t('Commands'), icon: 'moon', run: () => setTheme('dark') },
    { id: 'theme-system', label: t('System theme'), group: t('Commands'), icon: 'monitor', run: () => setTheme('system') },
    ...(other ? [{ id: 'language', label: other.name, group: t('Commands'), icon: 'globe', run: () => void setLanguage(other.code) }] : []),
    { id: 'docs', label: t('Documentation'), group: t('Commands'), icon: 'book-open', run: () => window.open(me.links.docs, '_blank', 'noopener') },
    { id: 'openapi', label: t('OpenAPI description'), group: t('Commands'), icon: 'external-link', run: () => window.open(me.links.openapi, '_blank', 'noopener') },
  ], [all, unlisted, t, other, setLanguage, me.links])
  const providers = useMemo(() => areas.flatMap(a => a.palette ?? []).filter(p => can(me, p.scope)), [areas, me])

  return (
    <Current.Provider value={here}>
    <div className="desk" data-lit={firing.data?.alerts.length ? 'true' : undefined}>
      <a className="skip" href="#main">{t('Skip to content')}</a>
      <header className="bar">
        <Link href={href('/')} className="bar-mark" tabIndex={-1} aria-hidden="true"><BeaconMark /></Link>
        <nav className="bar-nav" aria-label={t('Menu')} ref={functionsRow}>
          <Glide className="bar-row" role="presentation">
            <Link href={href('/')} className="bar-function" aria-current={path === '/' ? 'page' : undefined}><span>{t('Overview')}</span></Link>
            {main.map(g => <FunctionLink key={g.key} group={g} current={g === group} />)}
            {admin.length > 0 && <i className="menu-gap" aria-hidden="true" />}
            {admin.map(g => <FunctionLink key={g.key} group={g} current={g === group} />)}
          </Glide>
        </nav>
        {me.features.ssh_paused && <Link href={href(all.some(g => g.items.some(it => it.key === 'ssh-access')) ? '/ssh-access' : '/machines')} className="bar-paused">{t('Access to machines is paused')}</Link>}
        <button className="bar-search" type="button" onClick={() => setSearching(true)}>
          <Icon name="search" size="xs" /><span>{t('Search')}</span><kbd>⌘K</kbd>
        </button>
        <Zone />
        <Account areas={areas} own={own} current={!!own && own === group} />
      </header>
      <div className="sheets">
        {group && <Pages key={group.key} group={group} current={current} />}
        <div className="abreast">
        <main id="main" tabIndex={-1} ref={page}>{children}</main>
        <div className="object-place" ref={setPlace} />
        {mayConnect && (terminals.started || path === '/terminal') && <><TerminalWorkspace /><div ref={keepScreen} hidden /></>}
        </div>
      </div>
      <Leaving />
      <CommandPalette open={searching} onClose={() => setSearching(false)} items={paletteItems} providers={providers} />
    </div>
    </Current.Provider>
  )
}

// NotFound is an address the console has no page for.
export function NotFound() {
  const { t } = useI18n()
  return (
    <div className="page-stack">
      <EmptyState icon="search" title={t('No page at this address')}
        action={<Link className="button" href={href('/')}>{t('Go to the overview')}</Link>} />
    </div>
  )
}

// NotYours is a page the person's role does not let them open. The scope is its title, for the administrator they ask.
export function NotYours({ scope }: { scope: string }) {
  const { t } = useI18n()
  return (
    <div className="page-stack" title={scope.split('|').join(' / ')}>
      <EmptyState icon="lock" title={refusedText(t, scope)}
        action={<Link className="button" href={href('/')}>{t('Go to the overview')}</Link>} />
    </div>
  )
}
