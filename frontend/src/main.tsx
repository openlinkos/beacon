import { createRoot } from 'react-dom/client'
import { useCallback, useEffect } from 'react'
import { areas } from './areas'
import { BeaconMark } from './icons'
import { api, setCsrf, setUnauthorizedHandler, useResource } from './lib/api'
import { I18nProvider } from './lib/i18n'
import type { Language } from './lib/i18n'
import { movedTarget } from './lib/moved'
import { navigate, redirectFor, resolve, useLocation, workspacePath } from './lib/router'
import type { Match } from './lib/router'
import { can, MeContext } from './lib/session'
import type { Me } from './lib/session'
import { NotFound, NotYours, Shell } from './shell'
import { Toasts } from './ui/Toasts'
import './styles.css'
import './monitoring.css'
import './access.css'
import './vault.css'
import './platform.css'

function BootScreen() {
  return (
    <main className="boot-screen" role="status" aria-label="Loading Beacon">
      <BeaconMark className="boot-mark" />
      <span>Beacon</span>
    </main>
  )
}

function signInHref(url: URL): string {
  return '/workspace/sign-in?next=' + encodeURIComponent(url.pathname + url.search + url.hash)
}

// SignedIn is the console for whoever is signed in: who they are (/api/v1/me), their language, and the
// frame around the page.
function SignedIn({ url, match }: { url: URL; match: Match | null }) {
  const me = useResource<Me>('/me')
  const signIn = signInHref(url)

  useEffect(() => {
    setUnauthorizedHandler(() => location.replace(signIn))
    return () => setUnauthorizedHandler(null)
  }, [signIn])

  const unauthorized = me.error?.status === 401
  useEffect(() => {
    if (unauthorized) location.replace(signIn)
  }, [unauthorized, signIn])

  const reloadMe = me.reload
  const changeLanguage = useCallback(async (language: Language) => {
    await api.put('/me/preferences', { language })
    await reloadMe()
  }, [reloadMe])

  if (unauthorized) return null
  if (me.error) {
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
  if (!me.data) return <BootScreen />
  setCsrf(me.data.csrf ?? '')

  const route = match?.route
  let page = <NotFound />
  if (route && !can(me.data, route.scope)) page = <NotYours scope={route.scope!} />
  else if (match) page = <>{match.route.render(match.ctx)}</>

  return (
    <MeContext.Provider value={me.data}>
      <I18nProvider language={me.data.language} onChange={changeLanguage} fallback={<BootScreen />}>
        {route?.shell === false ? page : <Shell areas={areas} homeHref={me.data.links.home || '/'}>{page}</Shell>}
        <Toasts />
      </I18nProvider>
    </MeContext.Provider>
  )
}

function App() {
  const url = new URL(useLocation())
  const inside = workspacePath(url.pathname)
  // Older addresses (a path, or a page with ?tab=) go to the page that now manages that thing.
  const moved = (inside !== null && movedTarget(inside.slice(1), url)) || redirectFor(areas, url)
  useEffect(() => {
    if (moved) navigate(moved, true)
  }, [moved])
  if (moved) return null

  const match = resolve(areas, url)
  if (match?.route.public) {
    return (
      <I18nProvider fallback={<BootScreen />}>
        {match.route.render(match.ctx)}
        <Toasts />
      </I18nProvider>
    )
  }
  return <SignedIn url={url} match={match} />
}

createRoot(document.getElementById('root')!).render(<App />)
