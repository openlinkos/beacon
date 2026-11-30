import { useEffect, useState } from 'react'
import type { FormEvent, ReactNode } from 'react'
import type { Label } from './api'
import { Empty, Loading } from './components'
import { BeaconMark, Icon } from './icons'
import { Link, navigate, workspaceHref } from './navigation'

type TextMap = Record<string, string>

type SignInPayload = {
  L: TextMap
  Next: string
  Form: string
  Error: string
  WithToken: boolean
  NoAccounts: boolean
  TokenHref: string
  PasswordHref: string
  Username: string
  Challenge?: string
  Setup?: boolean
  Secret?: string
  URI?: string
  RecoveryCodes?: string[] | null
}

type OneTimePayload = {
  L: TextMap
  Heading: string
  Action: string
  Code: string
  Form: string
  Error: string
  Broken: boolean
  AskUsername: boolean
  Username: string
  DisplayName: string
  SignInHref: string
  Intro: string
  Note: string
  Tokens: string[] | null
  TokensNote: string
}

type PageEnvelope<T> = {
  Kind: string
  Heading: string
  Problem: string
  Lang: string
  Labels?: Record<string, string>
  HomeHref?: string
  Data: T
  Redirect?: string
  error?: string
}

function pageEndpoint(path: string): string {
  const url = new URL(path, location.origin)
  return '/console/api/v1/page' + url.pathname.slice('/console'.length) + url.search
}

export function AuthLayout({ t, home, children }: { t: Label; home: string; children: ReactNode }) {
  return (
    <div className="auth-shell">
      <div className="auth-split">
        <aside className="auth-showcase">
          <div className="auth-showcase-top">
            <a href="/" className="auth-brand">
              <BeaconMark />
              <span>Beacon</span>
            </a>
            <a href={home} className="auth-home-link">
              <Icon name="home" size="xs" />
              <span>{t('backHome')}</span>
            </a>
          </div>
          <div className="auth-showcase-body">
            <span className="auth-pill">
              <span className="signal-dot" aria-hidden="true" />
              <span>{t('signInHeadline')}</span>
            </span>
            <h2>Beacon</h2>
            <p>{t('signInTagline')}</p>
            <ul className="auth-highlights">
              <li><Icon name="globe" size="sm" /><span>{t('highlightProbe')}</span></li>
              <li><Icon name="terminal" size="sm" /><span>{t('highlightSSH')}</span></li>
              <li><Icon name="layers" size="sm" /><span>{t('highlightMCP')}</span></li>
            </ul>
          </div>
        </aside>
        <div className="auth-card-col">
          <div className="auth-card">{children}</div>
        </div>
      </div>
    </div>
  )
}

export function PublicAuthPage({ route, search, t }: { route: string; search: string; t: Label }) {
  const [envelope, setEnvelope] = useState<PageEnvelope<unknown> | null>(null)
  const [loadFailed, setLoadFailed] = useState(false)
  const [submitting, setSubmitting] = useState(false)
  const [submitErr, setSubmitErr] = useState('')

  useEffect(() => {
    const controller = new AbortController()
    setLoadFailed(false)
    setSubmitErr('')
    fetch(pageEndpoint('/console/' + route + search), {
      headers: { Accept: 'application/json' },
      signal: controller.signal,
    })
      .then(async res => {
        const body: PageEnvelope<unknown> = await res.json()
        if (controller.signal.aborted) return
        if (body.Redirect) {
          const dest = workspaceHref(body.Redirect)
          if (dest.startsWith('/workspace/')) navigate(dest, true)
          else location.assign(dest)
          return
        }
        if (body.Lang) document.documentElement.lang = body.Lang
        if (body.Heading) document.title = `${body.Heading} · Beacon`
        setEnvelope(body)
      })
      .catch(() => {
        if (!controller.signal.aborted) setLoadFailed(true)
      })
    return () => controller.abort()
  }, [route, search])

  async function handleSubmit(actionPath: string, event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const form = new FormData(event.currentTarget)
    const fields = new URLSearchParams()
    for (const [k, v] of form) {
      if (typeof v === 'string') fields.append(k, v)
    }
    setSubmitting(true)
    setSubmitErr('')
    try {
      const res = await fetch(pageEndpoint(actionPath), {
        method: 'POST',
        headers: { Accept: 'application/json' },
        body: fields,
      })
      const next: PageEnvelope<unknown> = await res.json()
      if (next.Redirect) {
        const targetURL = new URL(next.Redirect, location.origin)
        if (targetURL.pathname === '/console/sign-in') {
          location.assign('/workspace/sign-in' + targetURL.search)
        } else {
          location.assign(workspaceHref(next.Redirect))
        }
        return
      }
      if (res.ok || next.Data) {
        setEnvelope(next)
      } else {
        setSubmitErr(next.error || t('failed'))
      }
    } catch {
      setSubmitErr(t('failed'))
    } finally {
      setSubmitting(false)
    }
  }

  if (loadFailed || envelope?.error) {
    return (
      <main className="auth-shell">
        <div className="auth-card"><Empty icon="triangle-alert">{t('loadError')}</Empty></div>
      </main>
    )
  }
  if (!envelope) return <Loading t={t} />
  const lt: Label = key => envelope.Labels?.[key] ?? t(key)
  // the public site: the first published status page, or Beacon's home page until there is one
  const home = envelope.HomeHref || '/'

  if (route === 'sign-in') {
    const p = envelope.Data as SignInPayload
    const l = p.L
    return (
      <AuthLayout t={lt} home={home}>
        <div className="auth-card-head">
          <div className="auth-brand-inline"><BeaconMark /><span>Beacon</span></div>
          <h1>{l.Submit}</h1>
        </div>
        {(p.Error || submitErr) && <p className="operation-error" role="alert">{p.Error || submitErr}</p>}
        {p.NoAccounts && <p className="notice" role="status">{l.NoAccounts}</p>}
        {p.RecoveryCodes?.length ? (
          <>
            <p>{l.Help}</p>
            <pre className="code-card-body">{p.RecoveryCodes.join('\n')}</pre>
            <div className="form-actions">
              <a className="button primary" href={workspaceHref(p.Next)}>{l.Continue}</a>
            </div>
          </>
        ) : p.Challenge ? (
          <>
            <p>{l.Help}</p>
            {p.Setup && (
              <div className="field">
                <span>{l.SetupKey}</span>
                <pre className="code-card-body">{p.Secret}</pre>
                <small className="mono-text">{p.URI}</small>
              </div>
            )}
            <form className="admin-form" onSubmit={e => void handleSubmit('/console/sign-in', e)} aria-busy={submitting}>
              <input type="hidden" name="next" value={p.Next} readOnly />
              <input type="hidden" name="form" value={p.Form} readOnly />
              <input type="hidden" name="challenge" value={p.Challenge} readOnly />
              {p.Setup && <input type="hidden" name="secret" value={p.Secret} readOnly />}
              {p.Setup && <input type="hidden" name="uri" value={p.URI} readOnly />}
              <label className="field">
                <span>{l.Code}</span>
                <input name="code" autoComplete="one-time-code" autoCapitalize="none" spellCheck={false} required maxLength={32} autoFocus />
              </label>
              <div className="form-actions">
                <button type="submit" className="button primary" disabled={submitting}>{l.Verify}</button>
              </div>
            </form>
          </>
        ) : (
        <form className="admin-form" onSubmit={e => void handleSubmit('/console/sign-in', e)} aria-busy={submitting}>
          <input type="hidden" name="next" value={p.Next} readOnly />
          <input type="hidden" name="form" value={p.Form} readOnly />
          {p.WithToken ? (
            <label className="field">
              <span>{l.Token}</span>
              <input name="token" type="password" required autoComplete="current-password" />
            </label>
          ) : (
            <>
              <label className="field">
                <span>{l.Username}</span>
                <input name="username" defaultValue={p.Username} autoComplete="username" required maxLength={32} />
              </label>
              <label className="field">
                <span>{l.Password}</span>
                <input name="password" type="password" autoComplete="current-password" required maxLength={1024} />
              </label>
            </>
          )}
          <div className="form-actions">
            <button type="submit" className="button primary" disabled={submitting}>{l.Submit}</button>
          </div>
        </form>
        )}
        {!p.NoAccounts && !p.Challenge && !p.RecoveryCodes?.length && (
          <div className="auth-alt">
            <Link href={p.WithToken ? p.PasswordHref : p.TokenHref}>
              {p.WithToken ? l.WithPassword : l.WithToken}
            </Link>
          </div>
        )}
      </AuthLayout>
    )
  }

  const p = envelope.Data as OneTimePayload
  const l = p.L
  return (
    <AuthLayout t={lt} home={home}>
      <div className="auth-card-head">
        <div className="auth-brand-inline"><BeaconMark /><span>Beacon</span></div>
        <h1>{p.Heading}</h1>
      </div>
      {p.Intro && <p>{p.Intro}</p>}
      {(p.Error || submitErr) && <p className="operation-error" role="alert">{p.Error || submitErr}</p>}
      {p.Broken ? (
        <Link className="button primary" href={p.SignInHref}>{l.SignIn}</Link>
      ) : (
        <form className="admin-form" onSubmit={e => void handleSubmit(p.Action, e)} aria-busy={submitting}>
          <input type="hidden" name="code" value={p.Code} readOnly />
          <input type="hidden" name="form" value={p.Form} readOnly />
          {p.AskUsername && (
            <>
              <label className="field">
                <span>{l.Username}</span>
                <input name="username" defaultValue={p.Username} autoComplete="username" required minLength={2} maxLength={32} />
              </label>
              <label className="field">
                <span>{l.DisplayName}</span>
                <input name="display_name" defaultValue={p.DisplayName} autoComplete="name" maxLength={64} />
              </label>
            </>
          )}
          <label className="field">
            <span>{l.Password}</span>
            <input name="password" type="password" autoComplete="new-password" required minLength={10} maxLength={1024} />
          </label>
          <label className="field">
            <span>{l.Again}</span>
            <input name="again" type="password" autoComplete="new-password" required minLength={10} maxLength={1024} />
          </label>
          {p.Tokens?.length ? (
            <label className="choice">
              <input type="checkbox" name="revoke_tokens" value="1" />
              <span>{l.RevokeTokens}</span>
            </label>
          ) : null}
          <div className="form-actions">
            <button type="submit" className="button primary" disabled={submitting}>{l.Submit}</button>
          </div>
        </form>
      )}
    </AuthLayout>
  )
}
