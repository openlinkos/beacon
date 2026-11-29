import { createRoot } from 'react-dom/client'
import { useEffect, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import type { Label, WorkspaceSession } from './api'
import { mutate } from './api'
import { AuditView, ChangesView, SettingsView } from './admin-view'
import { Alerts, IncidentDetailView, IncidentsView, SilencesView } from './alerts'
import { ApiPage, McpPage } from './capabilities-page'
import { CommandPalette, PageHeading, Signal, useDetailCrumb } from './components'
import { BeaconMark, Icon } from './icons'
import { AccountView, AgentDetailView, AgentsView, CredentialsView, PeopleView, PersonView, TokensView } from './identity-view'
import { Incident } from './incident'
import { MachineDetailView, MachinesView, SessionDetailView, SessionsView } from './machines-view'
import { LocationsView, MonitorDetailView, MonitorsView } from './monitoring-view'
import { base, Link, navigate, useLocation, workspaceHref } from './navigation'
import { Overview } from './overview'
import { PublicAuthPage } from './public-auth'
import { useResource } from './resources'
import { MaintenanceView, StatusPageDetailView, StatusPagesView } from './status-view'
import { TerminalPage } from './terminal-page'
import { useTheme } from './theme'
import type { ThemeMode } from './theme'
import './styles.css'

const publicFallbackLabels: Record<string, string> = {
  failed: 'Request failed',
  loadError: 'Failed to load data',
  loading: 'Loading...',
  backHome: 'Beacon home',
  signInHeadline: 'Operations infrastructure for people and AI agents',
  signInTagline: 'Monitoring from many locations, an SSH channel, credential custody and a full audit log.',
  highlightProbe: 'Multi-location probing',
  highlightSSH: '5-min SSH certificates',
  highlightMCP: 'Native MCP + OAuth 2.1',
}

function ThemeToggle({ t }: { t: Label }) {
  const [mode, setMode] = useTheme()
  const options: { value: ThemeMode; icon: string; label: string }[] = [
    { value: 'light', icon: 'sun', label: t('themeLight') },
    { value: 'dark', icon: 'moon', label: t('themeDark') },
    { value: 'system', icon: 'monitor', label: t('themeSystem') },
  ]
  return (
    <div className="theme-switch" role="group" aria-label={t('theme')}>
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

function Frame({
  session,
  href,
  onToggleLanguage,
  t,
  children,
}: {
  session: WorkspaceSession
  href: string
  onToggleLanguage: () => void
  t: Label
  children: ReactNode
}) {
  const menu = useRef<HTMLElement>(null)
  const [paletteOpen, setPaletteOpen] = useState(false)

  function closeMenu() {
    if (menu.current?.matches(':popover-open')) menu.current.hidePopover()
  }

  useEffect(() => {
    function onKeyDown(event: KeyboardEvent) {
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === 'k') {
        event.preventDefault()
        setPaletteOpen(open => !open)
      }
    }
    addEventListener('keydown', onKeyDown)
    return () => removeEventListener('keydown', onKeyDown)
  }, [])

  let activeLabel = href === base + 'account' ? t('myAccount') : t('overview')
  let activePath = href === base + 'account' ? href : base
  let activeGroup = ''
  for (const group of session.navigation) {
    for (const item of group.Items) {
      const path = workspaceHref(item.Href)
      const isMatch = path === base ? href === base : href === path || href.startsWith(path + '/')
      if (isMatch) {
        activeLabel = item.Label
        activePath = path
        activeGroup = group.Label
      }
    }
  }
  // The page's heading names it; the top bar says where it sits: the sidebar group on a page of the
  // sidebar ("Monitoring"), the way back on a detail page ("Machines / edge-la").
  const detail = useDetailCrumb()
  const initial = (session.name || 'B').trim().slice(0, 1).toUpperCase()

  return (
    <div className="app-frame">
      <a className="skip" href="#main">{t('skip')}</a>
      <aside ref={menu} id="navigation" className="sidebar" popover="auto" aria-label={t('menu')}>
        <div className="sidebar-heading">
          <Link href={base} className="brand" onClick={closeMenu}>
            <BeaconMark />
            <span className="brand-name">Beacon</span>
          </Link>
          <button className="mobile-close" type="button" popoverTarget="navigation" popoverTargetAction="hide" aria-label={t('close')}>
            <Icon name="x" size="sm" />
          </button>
        </div>

        <nav className="sidebar-nav" aria-label={t('menu')}>
          {session.navigation.map(group => (
            <div className="nav-group" key={group.Label || 'start'}>
              {group.Label && <span className="nav-group-label">{group.Label}</span>}
              {group.Items.map(item => {
                const path = workspaceHref(item.Href)
                const active = path === base ? href === base : href === path || href.startsWith(path + '/')
                return (
                  <Link
                    key={item.Key}
                    href={path}
                    className="nav-item"
                    aria-current={active ? 'page' : undefined}
                    onClick={closeMenu}
                  >
                    <Icon name={item.Icon || 'chevron-right'} size="sm" />
                    <span className="nav-item-label">{item.Label}</span>
                    {item.Count && (
                      <span className="nav-count" data-tone={item.Key === 'alerts' ? 'danger' : ''}>
                        {item.Count}
                      </span>
                    )}
                  </Link>
                )
              })}
            </div>
          ))}
        </nav>

        <div className="sidebar-footer">
          <div className="account-card">
            <Link
              className="account-identity"
              href="/workspace/account"
              aria-label={t('myAccount')}
              onClick={closeMenu}
            >
              <span className="account-avatar" aria-hidden="true">{initial}</span>
              <span className="account-copy" title={session.whoScopes ? `${session.name} · ${session.whoScopes}` : session.name}>
                <strong>{session.name}</strong>
                {session.whoScopes && <small>{session.whoScopes}</small>}
              </span>
            </Link>
            <form method="post" action="/console/sign-out">
              <input type="hidden" name="csrf" value={session.csrf} />
              <button className="icon-btn" type="submit" title={t('signOut')} aria-label={t('signOut')}>
                <Icon name="log-out" size="xs" />
              </button>
            </form>
          </div>
          <div className="sidebar-meta">
            <ThemeToggle t={t} />
            <button
              type="button"
              className="lang-btn"
              title={t('myLanguage')}
              aria-label={t('myLanguage')}
              onClick={onToggleLanguage}
            >
              {t('langSwitch')}
            </button>
            <div className="sidebar-links">
              <a href={session.homeHref} title={t('publicHome')} aria-label={t('publicHome')}><Icon name="home" size="xs" /></a>
              <a href={session.docs} target="_blank" rel="noopener" title={t('docs')} aria-label={t('docs')}><Icon name="book-open" size="xs" /></a>
            </div>
          </div>
        </div>
      </aside>

      <div className="stage">
        <header className="topbar">
          <div className="topbar-left">
            <button className="icon-btn nav-toggle" type="button" popoverTarget="navigation" aria-label={t('menu')}>
              <Icon name="menu" size="sm" />
            </button>
            <Link className="mobile-brand" href={base}><BeaconMark /><span>Beacon</span></Link>
            {detail ? (
              <nav className="topbar-crumb" aria-label={t('breadcrumb')}>
                <Link href={activePath}>{activeLabel}</Link>
                {detail.parentHref !== activePath && detail.parent && (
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
            {session.sshPaused && (
              <Link href="/workspace/machines">
                <Signal tone="danger">{t('sshPausedBanner')}</Signal>
              </Link>
            )}
          </div>
          <div className="topbar-right">
            <button className="jump-trigger" type="button" onClick={() => setPaletteOpen(true)}>
              <Icon name="search" size="xs" />
              <span>{t('quickJump')}</span>
              <kbd>⌘K</kbd>
            </button>
            <Link className="topbar-chip" href="/workspace/mcp">
              <Icon name="plug" size="xs" />
              <span>{t('mcpHub')}</span>
            </Link>
          </div>
        </header>
        <main id="main" tabIndex={-1}>{children}</main>
        <footer className="workspace-footer">
          <span>{session.version || 'Beacon'}</span>
          <div className="workspace-footer-links">
            <a href={session.homeHref}>{t('publicHome')}</a>
            <a href={session.docs} target="_blank" rel="noopener">{t('docs')}</a>
            {session.repo && <a href={session.repo} target="_blank" rel="noopener">GitHub</a>}
          </div>
        </footer>
      </div>

      <CommandPalette
        open={paletteOpen}
        onClose={() => setPaletteOpen(false)}
        navigation={session.navigation}
        homeHref={session.homeHref}
        docsHref={session.docs}
        openApiHref={session.openApiHref}
        t={t}
      />
    </div>
  )
}

function renderWorkspaceRoute(
  route: string,
  search: string,
  hash: string,
  session: WorkspaceSession,
  onSessionChange: () => void,
  t: Label,
): ReactNode {
  const withTab = (tab: string) => '?' + new URLSearchParams({ ...Object.fromEntries(new URLSearchParams(search)), tab }).toString()
  if (route === 'incidents') return <IncidentsView key={session.language + search} query={search} t={t} />
  if (route.startsWith('incidents/')) {
    const id = decodeURIComponent(route.slice('incidents/'.length))
    return <IncidentDetailView key={session.language + id} id={id} t={t} />
  }
  if (route === 'silences') return <SilencesView key={session.language} csrf={session.csrf} t={t} />
  if (route === 'locations') return <LocationsView key={session.language} csrf={session.csrf} t={t} />
  if (route === 'maintenance') return <MaintenanceView key={session.language} csrf={session.csrf} t={t} />
  if (route === '') return <Overview key={session.language} t={t} />
  if (route === 'alerts') return <Alerts key={session.language + search} query={search} csrf={session.csrf} t={t} />
  if (/^alerts\/[^/]+(?:\/episodes\/[^/]+)?$/.test(route)) {
    return <Incident key={session.language + route} path={'/' + route + search} hash={hash} t={t} csrf={session.csrf} />
  }
  if (route === 'monitors') return <MonitorsView key={session.language + search} query={search} csrf={session.csrf} t={t} />
  if (route.startsWith('monitors/')) {
    const svc = decodeURIComponent(route.slice('monitors/'.length))
    return <MonitorDetailView key={session.language + svc} service={svc} csrf={session.csrf} t={t} />
  }
  if (route === 'status-pages') return <StatusPagesView key={session.language} csrf={session.csrf} t={t} />
  if (route.startsWith('status-pages/')) {
    const pg = decodeURIComponent(route.slice('status-pages/'.length))
    return <StatusPageDetailView key={session.language + pg} name={pg} csrf={session.csrf} t={t} />
  }
  if (route === 'machines') return <MachinesView key={session.language + search} query={search} csrf={session.csrf} t={t} />
  const termMatch = /^machines\/([^/]+)\/terminal$/.exec(route)
  if (termMatch) {
    const mach = decodeURIComponent(termMatch[1])
    return <TerminalPage key={mach} machine={mach} csrf={session.csrf} t={t} />
  }
  if (route.startsWith('machines/')) {
    const mach = decodeURIComponent(route.slice('machines/'.length).replace(/\/history$/, ''))
    return <MachineDetailView key={session.language + mach} name={mach} csrf={session.csrf} t={t} />
  }
  if (route === 'sessions') return <SessionsView key={session.language + search} query={search} t={t} />
  if (route.startsWith('sessions/')) {
    const sid = decodeURIComponent(route.slice('sessions/'.length))
    return <SessionDetailView key={session.language + sid} id={sid} csrf={session.csrf} t={t} />
  }
  if (route === 'members') return <PeopleView key={session.language} csrf={session.csrf} t={t} />
  if (route === 'agents') return <AgentsView key={session.language + search} query={search} csrf={session.csrf} t={t} />
  if (route.startsWith('agents/') || route.startsWith('members/agents/')) {
    const agent = decodeURIComponent(route.slice(route.lastIndexOf('/') + 1))
    return <AgentDetailView key={session.language + agent} name={agent} csrf={session.csrf} t={t} />
  }
  if (route.startsWith('members/')) {
    const person = decodeURIComponent(route.slice('members/'.length))
    return <PersonView key={session.language + person} username={person} csrf={session.csrf} t={t} />
  }
  if (route === 'tokens') return <TokensView key={session.language} csrf={session.csrf} t={t} />
  if (route === 'account') return <AccountView key={session.language} csrf={session.csrf} onSessionChange={onSessionChange} t={t} />
  if (route === 'credentials') return <CredentialsView key={session.language} csrf={session.csrf} t={t} />
  if (route === 'audit') return <AuditView key={session.language + search} query={search} t={t} />
  if (route === 'changes') return <ChangesView key={session.language + search} query={search} csrf={session.csrf} t={t} />
  if (route === 'settings') {
    return (
      <SettingsView
        key={session.language}
        query={search}
        csrf={session.csrf}
        onSessionChange={onSessionChange}
        t={t}
      />
    )
  }
  if (route === 'mcp') return <McpPage key={session.language} session={session} t={t} />
  if (route === 'api') return <ApiPage key={session.language} session={session} t={t} />
  return <NotFound t={t} />
}

// NotFound is an address the console has no page for: it says so inside the shell, with the way on.
function NotFound({ t }: { t: Label }) {
  return (
    <div className="page-stack">
      <PageHeading title={t('notFoundTitle')} />
      <div className="empty empty-action not-found">
        <Icon name="search" size="md" className="empty-icon" />
        <span>{t('notFoundText')}</span>
        <Link className="button" href={base}>{t('goToOverview')}</Link>
      </div>
    </div>
  )
}

function legacyTarget(route: string, url: URL): string {
  const tab = url.searchParams.get('tab') || ''
  // Access: an agent addressed by ?agent= has its own page
  const agent = url.searchParams.get('agent')
  if ((route === 'members' || route === 'agents') && agent) return '/workspace/agents/' + encodeURIComponent(agent)
  // Monitoring: an incident kept in history, the old tabs and anchors of the alerts, monitors and configuration pages
  const outcome = route === 'alerts' && tab === 'history' ? url.searchParams.get('outcome') : ''
  if (outcome) return '/workspace/incidents/' + encodeURIComponent(outcome)
  if (route.startsWith('incident-outcomes/')) return '/workspace/incidents/' + route.slice('incident-outcomes/'.length)
  if (route === 'changes' && url.searchParams.get('view') === 'versions') return '/workspace/changes#versions'
  if (route === 'settings' && url.hash === '#drill') return '/workspace/alerts'
  if (route === 'silences' && url.hash === '#maintenance') return '/workspace/maintenance'
  if (route === 'monitors' && url.hash === '#resources') return '/workspace/monitors?type=expiring'
  if (route === 'config' && url.hash === '#locations') return '/workspace/locations'
  if (route === 'config' && (url.hash === '#modules' || url.hash === '#targets')) return '/workspace/settings#probing'
  const paths: Record<string, string> = {
    people: '/workspace/members',
    capabilities: '/workspace/mcp',
    'incident-outcomes': '/workspace/incidents',
    'incident-episodes': '/workspace/incidents',
    config: '/workspace/changes#versions',
    'ssh-keys': '/workspace/account#ssh-keys',
    hooks: '/workspace/settings#notify',
  }
  const tabs: Record<string, Record<string, string>> = {
    members: { tokens: '/workspace/tokens', mcp: '/workspace/mcp', account: '/workspace/account', members: '/workspace/members', agents: '/workspace/agents' },
    credentials: { vault: '/workspace/credentials', history: '/workspace/credentials' },
    alerts: { history: '/workspace/incidents', silences: '/workspace/silences' },
    'status-pages': { maintenance: '/workspace/maintenance' },
    audit: { changes: '/workspace/changes', versions: '/workspace/changes#versions' },
    monitors: {
      locations: '/workspace/locations',
      modules: '/workspace/settings#probing',
      targets: '/workspace/settings#probing',
      http: '/workspace/monitors',
      heartbeats: '/workspace/monitors?type=heartbeats',
      resources: '/workspace/monitors?type=expiring',
    },
    settings: { general: '/workspace/settings#general', routing: '/workspace/settings#notify', notify: '/workspace/settings#notify', storage: '/workspace/settings#storage', drill: '/workspace/alerts' },
  }
  const found = paths[route] || (tab && tabs[route]?.[tab]) || ''
  return found && !found.includes('#') ? found + url.hash : found
}

function App() {
  const url = new URL(useLocation())
  const [sessionRev, setSessionRev] = useState(0)
  const resource = useResource<WorkspaceSession>('/session', sessionRev)
  const session = resource.data
  const route = url.pathname.slice(base.length).replace(/\/$/, '')
  const publicEntry = ['sign-in', 'setup', 'join', 'reset'].includes(route)
  const signIn = '/workspace/sign-in?next=' + encodeURIComponent(url.pathname + url.search + url.hash)

  // Older addresses (a path, or a page with ?tab=) go to the page that now manages that thing
  useEffect(() => {
    const target = legacyTarget(route, url)
    if (target) navigate(target, true)
  }, [route, url.search, url.hash])

  useEffect(() => {
    if (session) document.documentElement.lang = session.language
  }, [session])

  useEffect(() => {
    if (!publicEntry && resource.error?.status === 401) location.replace(signIn)
  }, [publicEntry, resource.error, signIn])

  if (publicEntry) {
    return (
      <PublicAuthPage
        key={url.pathname + url.search}
        route={route}
        search={url.search}
        t={key => session?.labels[key] ?? publicFallbackLabels[key] ?? key}
      />
    )
  }
  if (resource.error?.status === 401) return null
  if (resource.error) {
    return (
      <main className="auth-shell">
        <div className="auth-card" role="alert">
          <div className="auth-brand-inline"><BeaconMark /><span>Beacon</span></div>
          <h1>Connection interrupted</h1>
          <a className="button primary" href={signIn}>Sign in</a>
        </div>
      </main>
    )
  }
  if (!session) {
    return (
      <main className="boot-screen" role="status" aria-label="Loading Beacon">
        <BeaconMark className="boot-mark" />
        <span>Beacon</span>
      </main>
    )
  }

  const t: Label = key => session.labels[key] ?? key

  async function toggleLanguage() {
    if (!session) return
    const nextLang = session.language === 'zh' ? 'en' : 'zh'
    await mutate('POST', '/preferences/language', session.csrf, { language: nextLang })
    setSessionRev(n => n + 1)
  }

  return (
    <Frame
      session={session}
      href={url.pathname}
      onToggleLanguage={() => void toggleLanguage()}
      t={t}
    >
      {renderWorkspaceRoute(route, url.search, url.hash, session, () => setSessionRev(n => n + 1), t)}
    </Frame>
  )
}

createRoot(document.getElementById('root')!).render(<App />)
