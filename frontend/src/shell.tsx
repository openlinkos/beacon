// The console's frame around every signed-in page: the sidebar with the areas' navigation in
// collapsible groups, the top bar (where the page sits, the command palette, MCP), the footer, and the
// keys that work everywhere: Cmd/Ctrl-K opens the palette, / goes to the page's search.
import { useEffect, useMemo, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import { Signal, useDetailCrumb } from './components'
import { BeaconMark, Icon } from './icons'
import { useI18n, msg } from './lib/i18n'
import { can, useMe } from './lib/session'
import { href, Link, workspacePath } from './lib/router'
import type { Area, NavGroupKey, NavItem } from './lib/router'
import { CommandPalette } from './ui/CommandPalette'
import type { PaletteItem } from './ui/CommandPalette'
import { setTheme, useTheme } from './theme'
import type { ThemeMode } from './theme'

const groupOrder: NavGroupKey[] = ['top', 'monitoring', 'machines', 'vault', 'audit', 'administration']
const groupLabels: Record<NavGroupKey, string> = {
  top: '',
  monitoring: msg('Monitoring'),
  machines: msg('Machines'),
  vault: msg('Vault'),
  audit: msg('Audit'),
  administration: msg('Administration'),
}

type Group = { key: NavGroupKey; label: string; items: NavItem[] }

// useNavigation is the areas' navigation in the fixed group order, as far as me may see it.
export function useNavigation(areas: Area[]): Group[] {
  const me = useMe()
  return useMemo(() => {
    const groups = new Map<NavGroupKey, NavItem[]>()
    for (const area of areas) {
      for (const part of area.nav ?? []) {
        const items = part.items.filter(it => can(me, it.scope) && (!it.when || it.when(me)))
        groups.set(part.group, [...(groups.get(part.group) ?? []), ...items])
      }
    }
    return groupOrder
      .map(key => ({ key, label: groupLabels[key], items: [...(groups.get(key) ?? [])].sort((a, b) => (a.order ?? 0) - (b.order ?? 0)) }))
      .filter(g => g.items.length > 0)
  }, [areas, me])
}

function isCurrent(item: NavItem, path: string | null): boolean {
  if (path === null) return false
  return item.path === '/' ? path === '/' : path === item.path || path.startsWith(item.path + '/')
}

// currentKey is the item the path belongs to: the one with the longest path that holds it, so that
// /vault/collections is Collections, not Items at /vault.
function currentKey(nav: Group[], path: string | null): string {
  let key = ''
  let length = -1
  for (const group of nav) {
    for (const item of group.items) {
      if (isCurrent(item, path) && item.path.length > length) {
        key = item.key
        length = item.path.length
      }
    }
  }
  return key
}

const collapsedKey = 'beacon-nav-collapsed'

function readCollapsed(): Set<string> {
  try {
    return new Set(JSON.parse(localStorage.getItem(collapsedKey) ?? '[]') as string[])
  } catch {
    return new Set()
  }
}

function ThemeToggle() {
  const { t } = useI18n()
  const [mode, setMode] = useTheme()
  const options: { value: ThemeMode; icon: string; label: string }[] = [
    { value: 'light', icon: 'sun', label: t('Light') },
    { value: 'dark', icon: 'moon', label: t('Dark') },
    { value: 'system', icon: 'monitor', label: t('System') },
  ]
  return (
    <div className="theme-switch" role="group" aria-label={t('Theme')}>
      {options.map(opt => (
        <button
          key={opt.value}
          type="button"
          className={`theme-btn${mode === opt.value ? ' is-active' : ''}`}
          aria-pressed={mode === opt.value}
          title={opt.label}
          aria-label={opt.label}
          onClick={() => setMode(opt.value)}
        >
          <Icon name={opt.icon} size="xs" />
        </button>
      ))}
    </div>
  )
}

export function Shell({ areas, homeHref, children }: { areas: Area[]; homeHref: string; children: ReactNode }) {
  const me = useMe()
  const { t, language, languages, setLanguage } = useI18n()
  const other = languages.find(l => l.code !== language) ?? { code: language === 'zh' ? 'en' : 'zh', name: language === 'zh' ? 'English' : 'zh' }
  const nav = useNavigation(areas)
  const path = workspacePath(location.pathname)
  const menu = useRef<HTMLElement>(null)
  const [paletteOpen, setPaletteOpen] = useState(false)
  const [collapsed, setCollapsed] = useState(readCollapsed)

  function closeMenu() {
    if (menu.current?.matches(':popover-open')) menu.current.hidePopover()
  }

  function toggleGroup(key: string) {
    setCollapsed(prev => {
      const next = new Set(prev)
      if (next.has(key)) next.delete(key)
      else next.add(key)
      try {
        localStorage.setItem(collapsedKey, JSON.stringify([...next]))
      } catch {
        // The choice lasts for this page only.
      }
      return next
    })
  }

  useEffect(() => {
    function onKeyDown(event: KeyboardEvent) {
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === 'k') {
        event.preventDefault()
        setPaletteOpen(open => !open)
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

  let activeLabel = ''
  let activePath = '/'
  let activeGroup = ''
  const current = currentKey(nav, path)
  for (const group of nav) {
    for (const item of group.items) {
      if (item.key === current) {
        activeLabel = t(item.label)
        activePath = item.path
        activeGroup = group.label ? t(group.label) : ''
      }
    }
  }
  if (path === '/account') {
    activeLabel = t('My account')
    activePath = '/account'
  }
  // The page's heading names it; the top bar says where it sits: the sidebar group on a page of the
  // sidebar ("Monitoring"), the way back on a detail page ("Machines / edge-la").
  const detail = useDetailCrumb()
  const name = me.display_name || me.username || me.name
  const initial = (name || 'B').trim().slice(0, 1).toUpperCase()
  const who = me.kind === 'person' ? [me.username !== name ? me.username : '', me.role ? roleName(me.role, t) : ''].filter(Boolean).join(' · ') : t('Token')

  const paletteItems: PaletteItem[] = useMemo(() => {
    const items: PaletteItem[] = []
    for (const group of nav) {
      for (const item of group.items) {
        items.push({ id: item.key, label: t(item.label), group: group.label ? t(group.label) : 'Beacon', icon: item.icon, href: href(item.path) })
      }
    }
    items.push(
      { id: 'account', label: t('My account'), group: 'Beacon', icon: 'user', href: href('/account') },
      { id: 'theme-light', label: t('Light theme'), group: t('Commands'), icon: 'sun', run: () => setTheme('light') },
      { id: 'theme-dark', label: t('Dark theme'), group: t('Commands'), icon: 'moon', run: () => setTheme('dark') },
      { id: 'theme-system', label: t('Theme as the system'), group: t('Commands'), icon: 'monitor', run: () => setTheme('system') },
      { id: 'language', label: other.name, group: t('Commands'), icon: 'globe', run: () => void setLanguage(other.code) },
      { id: 'docs', label: t('Documentation'), group: t('Commands'), icon: 'book-open', run: () => window.open(me.links.docs, '_blank', 'noopener') },
      { id: 'openapi', label: t('OpenAPI description'), group: t('Commands'), icon: 'external-link', run: () => window.open(me.links.openapi, '_blank', 'noopener') },
    )
    return items
  }, [nav, t, other.code, other.name, setLanguage, me.links])

  const providers = useMemo(
    () => areas.flatMap(a => a.palette ?? []).filter(p => can(me, p.scope)),
    [areas, me],
  )

  return (
    <div className="app-frame">
      <a className="skip" href="#main">{t('Skip to content')}</a>
      <aside ref={menu} id="navigation" className="sidebar" popover="auto" aria-label={t('Menu')}>
        <div className="sidebar-heading">
          <Link href={href('/')} className="brand" onClick={closeMenu}>
            <BeaconMark />
            <span className="brand-name">Beacon</span>
          </Link>
          <button className="mobile-close" type="button" popoverTarget="navigation" popoverTargetAction="hide" aria-label={t('Close')}>
            <Icon name="x" size="sm" />
          </button>
        </div>

        <nav className="sidebar-nav" aria-label={t('Menu')}>
          {nav.map(group => {
            const holdsCurrent = group.items.some(it => it.key === current)
            const open = !group.label || !collapsed.has(group.key) || holdsCurrent
            return (
              <div className="nav-group" key={group.key}>
                {group.label && (
                  <button
                    type="button"
                    className="nav-group-toggle"
                    aria-expanded={open}
                    aria-controls={'nav-' + group.key}
                    onClick={() => toggleGroup(group.key)}
                  >
                    <span>{t(group.label)}</span>
                    <Icon name={open ? 'chevron-down' : 'chevron-right'} size="xs" />
                  </button>
                )}
                <div id={'nav-' + group.key} className="nav-group-items" hidden={!open}>
                  {group.items.map(item => {
                    const Badge = item.badge
                    return (
                      <Link
                        key={item.key}
                        href={href(item.path)}
                        className="nav-item"
                        aria-current={item.key === current ? 'page' : undefined}
                        onClick={closeMenu}
                      >
                        <Icon name={item.icon || 'chevron-right'} size="sm" />
                        <span className="nav-item-label">{t(item.label)}</span>
                        {Badge && <Badge />}
                      </Link>
                    )
                  })}
                </div>
              </div>
            )
          })}
        </nav>

        <div className="sidebar-footer">
          <div className="account-card">
            <Link className="account-identity" href={href('/account')} aria-label={t('My account')} onClick={closeMenu}>
              <span className="account-avatar" aria-hidden="true">{initial}</span>
              <span className="account-copy" title={who ? `${name} · ${who}` : name}>
                <strong>{name}</strong>
                {who && <small>{who}</small>}
              </span>
            </Link>
            <form method="post" action="/console/sign-out">
              <input type="hidden" name="csrf" value={me.csrf ?? ''} />
              <button className="icon-btn" type="submit" title={t('Sign out')} aria-label={t('Sign out')}>
                <Icon name="log-out" size="xs" />
              </button>
            </form>
          </div>
          <div className="sidebar-meta">
            <ThemeToggle />
            <button
              type="button"
              className="lang-btn"
              title={t('Language')}
              aria-label={t('Language')}
              onClick={() => void setLanguage(other.code)}
            >
              {other.name}
            </button>
            <div className="sidebar-links">
              <a href={homeHref} title={t('Public home')} aria-label={t('Public home')}><Icon name="home" size="xs" /></a>
              <a href={me.links.docs} target="_blank" rel="noopener" title={t('Documentation')} aria-label={t('Documentation')}><Icon name="book-open" size="xs" /></a>
            </div>
          </div>
        </div>
      </aside>

      <div className="stage">
        <header className="topbar">
          <div className="topbar-left">
            <button className="icon-btn nav-toggle" type="button" popoverTarget="navigation" aria-label={t('Menu')}>
              <Icon name="menu" size="sm" />
            </button>
            <Link className="mobile-brand" href={href('/')}><BeaconMark /><span>Beacon</span></Link>
            {detail ? (
              <nav className="topbar-crumb" aria-label={t('Breadcrumb')}>
                <Link href={href(activePath)}>{activeLabel}</Link>
                {detail.parentHref !== href(activePath) && detail.parent && (
                  <>
                    <span className="crumb-sep" aria-hidden="true">/</span>
                    <Link href={detail.parentHref}>{detail.parent}</Link>
                  </>
                )}
                <span className="crumb-sep" aria-hidden="true">/</span>
                <span className="crumb-current" aria-current="page">{detail.title}</span>
              </nav>
            ) : activeGroup ? (
              <span className="topbar-crumb topbar-group">{activeGroup}</span>
            ) : null}
            {me.features.ssh_paused && (
              <Link href={href('/machines')}>
                <Signal tone="danger">{t('Access to machines is paused')}</Signal>
              </Link>
            )}
          </div>
          <div className="topbar-right">
            <button className="jump-trigger" type="button" onClick={() => setPaletteOpen(true)}>
              <Icon name="search" size="xs" />
              <span>{t('Go to…')}</span>
              <kbd>⌘K</kbd>
            </button>
            <Link className="topbar-chip" href={href('/mcp')}>
              <Icon name="plug" size="xs" />
              <span>MCP</span>
            </Link>
          </div>
        </header>
        <main id="main" tabIndex={-1}>{children}</main>
        <footer className="workspace-footer">
          <span>{me.version ? 'Beacon ' + (/^\d/.test(me.version) ? 'v' + me.version : me.version) : 'Beacon'}</span>
          <div className="workspace-footer-links">
            <a href={homeHref}>{t('Public home')}</a>
            <a href={me.links.docs} target="_blank" rel="noopener">{t('Documentation')}</a>
            <a href={me.links.repo} target="_blank" rel="noopener">GitHub</a>
          </div>
        </footer>
      </div>

      <CommandPalette open={paletteOpen} onClose={() => setPaletteOpen(false)} items={paletteItems} providers={providers} />
    </div>
  )
}

function roleName(role: string, t: (text: string) => string): string {
  switch (role) {
    case 'viewer': return t('Viewer')
    case 'oncall': return t('On call')
    case 'operator': return t('Operator')
    case 'owner': return t('Owner')
  }
  return role
}

// NotFound is an address the console has no page for.
export function NotFound() {
  const { t } = useI18n()
  return (
    <div className="page-stack">
      <header className="page-heading"><div className="page-heading-title"><h1>{t('Page not found')}</h1></div></header>
      <div className="empty-state">
        <span className="empty-state-icon"><Icon name="search" size="md" /></span>
        <strong>{t('There is no page at this address.')}</strong>
        <div className="empty-state-action"><Link className="button" href={href('/')}>{t('Go to the overview')}</Link></div>
      </div>
    </div>
  )
}

// NotYours is a page whose scope the person lacks.
export function NotYours({ scope }: { scope: string }) {
  const { t } = useI18n()
  return (
    <div className="page-stack">
      <header className="page-heading"><div className="page-heading-title"><h1>{t('Not available to you')}</h1></div></header>
      <div className="empty-state">
        <span className="empty-state-icon"><Icon name="lock" size="md" /></span>
        <strong>{t('This page needs {scope}, which your role does not give.', { scope: scope.split('|').join(' / ') })}</strong>
        <div className="empty-state-action"><Link className="button" href={href('/')}>{t('Go to the overview')}</Link></div>
      </div>
    </div>
  )
}
