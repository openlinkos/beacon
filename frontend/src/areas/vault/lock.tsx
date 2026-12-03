// Locking the vault in the console, as Bitwarden's vault timeout. The vault is open after signing in
// (GET /api/v1/vault gives its lock) and locks after the time the person chose without activity in the
// console, or at once when they lock it. While it is locked, every vault page shows the lock screen in
// its place, so the page and every secret it showed are gone, and the vault refuses secrets
// (vault.locked) until POST /vault/unlock with the password, and the code with two-factor sign-in.
//
// The idle watcher runs for the whole console, started by the lock beside Items in the navigation: it
// tells the vault of activity (POST /vault/activity), which keeps it open there, and locks it (POST
// /vault/lock) when the time runs out. The tabs of one browser share the vault's cookie, so they share
// the time of the last activity, and tell each other of a lock or an unlock, through localStorage.
import { useEffect, useState, useSyncExternalStore } from 'react'
import type { FormEvent, ReactNode } from 'react'
import { Icon } from '../../icons'
import { api, ApiError, errorText, useResource } from '../../lib/api'
import { msg, useI18n } from '../../lib/i18n'
import { useMe } from '../../lib/session'
import * as webauthn from '../../lib/webauthn'
import type { RequestOptionsJSON } from '../../lib/webauthn'
import { Field, PageHeader, SkeletonRows, toast } from '../../ui'
import type { VaultPreferences } from './shared'

// Lock is the vault's lock for this console session. timeout is "15m", "1h" or "browser_restart";
// locks_at is when it locks without more activity, absent while locked or without a time.
export type Lock = { timeout: string; locked: boolean; locks_at?: string }

// ---- the shared state: undefined until GET /vault has answered, null when the vault does not lock
// (not a console session, or a Beacon without locking).

let current: Lock | null | undefined
let version = 0
const subscribers = new Set<() => void>()

function publish(next: Lock | null) {
  version++
  current = next
  subscribers.forEach(fn => fn())
}

function subscribe(fn: () => void): () => void {
  subscribers.add(fn)
  return () => { subscribers.delete(fn) }
}

// useLock is the vault's lock as the console knows it; undefined while it is not known yet.
export function useLock(): Lock | null | undefined {
  return useSyncExternalStore(subscribe, () => current)
}

// loadLock reads the lock from GET /vault. An answer that something newer overtook is dropped.
export async function loadLock(): Promise<void> {
  const at = version
  try {
    const status = await api.get<{ lock?: Lock }>('/vault')
    if (at === version) publish(status.lock ?? null)
  } catch {
    if (at === version && current === undefined) publish(null) // the pages say what is wrong
  }
}

let first: Promise<void> | null = null

// useLockLoaded reads the lock once for every component that needs it known.
function useLockLoaded(): Lock | null | undefined {
  const lock = useLock()
  useEffect(() => {
    if (lock === undefined) first ??= loadLock().finally(() => { first = null })
  }, [lock])
  return lock
}

const changedKey = 'beacon.vault.lock-changed'
const activityKey = 'beacon.vault.activity'

// tell lets the browser's other tabs know the lock changed: they read it again.
function tell() {
  try {
    localStorage.setItem(changedKey, String(Date.now()))
  } catch {
    // storage refused: the other tabs learn it from the vault's next answer
  }
}

// markLocked records that the vault answered vault.locked.
function markLocked() {
  if (current?.locked) return
  publish({ timeout: current?.timeout ?? '', locked: true })
  tell()
}

// lockedBy reports whether err says the vault is locked, and records it so that the lock screen takes
// the page's place.
export function lockedBy(err: unknown): boolean {
  if (!(err instanceof ApiError) || err.code !== 'vault.locked') return false
  markLocked()
  return true
}

// lockVault locks the vault at once: here first, so that the page and its secrets go, then in the vault
// (POST /vault/lock). When the request fails the console stays locked; the vault locks itself when its
// own time runs out.
export async function lockVault(): Promise<void> {
  if (current?.locked) return
  publish({ timeout: current?.timeout ?? '', locked: true })
  try {
    publish(await api.post<Lock>('/vault/lock'))
  } catch {
    // locked here all the same
  }
  tell()
}

// ---- the idle watcher

const tickEvery = 5_000

let lastActivity = Date.now() // in this tab
let lastShared = 0 // when this tab last wrote it for the others
let lastSent = 0 // when this tab last told the vault
let unsent = false // there was activity in this tab since
let sending = false
let watchers = 0
let stopWatching: (() => void) | null = null

// durationOf is a timeout ("15m", "1h", "1h30m") in milliseconds, or null for one without a time
// (browser_restart).
function durationOf(timeout: string): number | null {
  if (!/^(\d+[hms])+$/.test(timeout)) return null
  let ms = 0
  for (const [, n, unit] of timeout.matchAll(/(\d+)([hms])/g)) ms += Number(n) * (unit === 'h' ? 3_600_000 : unit === 'm' ? 60_000 : 1000)
  return ms > 0 ? ms : null
}

// latestActivity is the last activity in any of the browser's tabs.
function latestActivity(): number {
  let shared = 0
  try {
    shared = Number(localStorage.getItem(activityKey)) || 0
  } catch {
    // storage refused: this tab's own time
  }
  return Math.max(lastActivity, shared)
}

// expired reports whether the open vault has gone its whole time without activity.
function expired(now: number): boolean {
  if (!current || current.locked) return false
  const limit = durationOf(current.timeout)
  return limit !== null && now - latestActivity() >= limit
}

// onActivity notes the person's activity, at most once a second. Activity after the time ran out, such
// as coming back to the computer, locks the vault rather than keeping it open.
function onActivity() {
  const now = Date.now()
  if (now - lastActivity < 1000) return
  if (expired(now)) {
    void lockVault()
    return
  }
  lastActivity = now
  unsent = true
  if (now - lastShared >= tickEvery) {
    lastShared = now
    try {
      localStorage.setItem(activityKey, String(now))
    } catch {
      // storage refused: the other tabs keep their own time
    }
  }
}

// tick locks the vault when its time ran out, and otherwise tells it of this tab's activity, at most
// once every third of the time and at least once a minute while there is activity.
async function tick() {
  if (!current || current.locked || sending) return
  const now = Date.now()
  if (expired(now)) {
    await lockVault()
    return
  }
  const limit = durationOf(current.timeout)
  const every = Math.min(60_000, limit === null ? 60_000 : limit / 3)
  if (!unsent || now - lastSent < every) return
  unsent = false
  lastSent = now
  sending = true
  try {
    const was = current
    const next = await api.post<Lock>('/vault/activity')
    if (current === was) {
      publish(next)
      if (next.locked) tell()
    }
  } catch (err) {
    lockedBy(err)
  } finally {
    sending = false
  }
}

const activityEvents = ['pointerdown', 'keydown', 'wheel', 'touchstart', 'mousemove', 'scroll']
const listenerOptions: AddEventListenerOptions = { capture: true, passive: true }

function startWatching(): () => void {
  const onVisible = () => { if (document.visibilityState === 'visible') void tick() }
  const onStorage = (e: StorageEvent) => { if (e.key === changedKey) void loadLock() }
  activityEvents.forEach(name => window.addEventListener(name, onActivity, listenerOptions))
  document.addEventListener('visibilitychange', onVisible)
  window.addEventListener('storage', onStorage)
  const timer = window.setInterval(() => void tick(), tickEvery)
  return () => {
    activityEvents.forEach(name => window.removeEventListener(name, onActivity, listenerOptions))
    document.removeEventListener('visibilitychange', onVisible)
    window.removeEventListener('storage', onStorage)
    window.clearInterval(timer)
  }
}

// watchIdle starts the idle watcher, once however many components ask; the function it returns stops
// it when the last of them is gone.
function watchIdle(): () => void {
  if (watchers++ === 0) stopWatching = startWatching()
  return () => {
    if (--watchers === 0) {
      stopWatching?.()
      stopWatching = null
    }
  }
}

// VaultLockBadge sits beside Items in the navigation, mounted for as long as the person has the vault:
// it runs the idle watcher, and shows a lock while the vault is locked.
export function VaultLockBadge() {
  const { t } = useI18n()
  const lock = useLockLoaded()
  useEffect(() => watchIdle(), [])
  if (!lock?.locked) return null
  return (
    <span className="nav-lock" role="img" title={t('Vault locked')} aria-label={t('Vault locked')}>
      <Icon name="lock" size="xs" />
    </span>
  )
}

// ---- the lock screen

// VaultGate shows a vault page while the vault is open, and the lock screen in its place while it is
// locked: the page unmounts, and with it every secret it held.
export function VaultGate({ children }: { children: ReactNode }) {
  const lock = useLockLoaded()
  if (lock === undefined) return <SkeletonRows rows={6} />
  if (lock?.locked) return <LockScreen />
  return <>{children}</>
}

function unlockProblem(err: unknown, t: (s: string) => string): string {
  if (err instanceof ApiError) {
    if (err.code === 'auth.bad_password') return t('The password is wrong.')
    if (err.code === 'auth.bad_code') return t('The code is wrong, or it was just used. Wait for the next code in your authenticator app, or use a recovery code.')
    if (err.code === 'auth.too_many_failures') return t('Too many failed sign-ins; try again in a few minutes.')
  }
  return errorText(err)
}

function LockScreen() {
  const { t } = useI18n()
  const me = useMe()
  const twoFactor = useResource<{ enabled: boolean }>(me.kind === 'person' ? '/me/two-factor' : null)
  const keys = useResource<{ available: boolean; passkeys: unknown[] }>(me.kind === 'person' ? '/me/passkeys' : null)
  const withKey = webauthn.supported() && !!keys.data?.available && (keys.data?.passkeys.length ?? 0) > 0
  const [password, setPassword] = useState('')
  const [code, setCode] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const withCode = !!twoFactor.data?.enabled

  async function unlock(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      const out = await api.post<Lock>('/vault/unlock', withCode ? { password, code: code.trim() } : { password })
      lastActivity = Date.now()
      publish(out)
      tell()
    } catch (err) {
      setError(unlockProblem(err, t))
      setBusy(false)
    }
  }

  // unlockWithKey unlocks with one of the person's passkeys or security keys, the person verified by a
  // fingerprint, a face or the device's PIN, as Bitwarden unlocks with biometrics.
  async function unlockWithKey() {
    setBusy(true)
    setError('')
    try {
      const o = await api.post<{ publicKey: RequestOptionsJSON }>('/vault/unlock/options', {})
      const credential = await webauthn.get(o.publicKey)
      const out = await api.post<Lock>('/vault/unlock', { credential })
      lastActivity = Date.now()
      publish(out)
      tell()
    } catch (err) {
      if (!webauthn.cancelled(err)) setError(err instanceof ApiError && err.code === 'auth.bad_key' ? t('That passkey was not accepted.') : unlockProblem(err, t))
      setBusy(false)
    }
  }

  return (
    <div className="page-stack vault-narrow">
      <PageHeader title={t('Vault locked')}
        subtitle={t('The vault locks after a while without activity in the console, or when you lock it. Enter your password to unlock it; the rest of the console keeps working.')} />
      <form className="panel panel-pad ws-form vault-unlock" onSubmit={e => void unlock(e)} aria-busy={busy}>
        {error && <p className="operation-error" role="alert">{error}</p>}
        <Field label={t('Password')} htmlFor="vault-unlock-password">
          <input id="vault-unlock-password" type="password" value={password} onChange={e => setPassword(e.target.value)}
            autoComplete="current-password" autoFocus required maxLength={1024} />
        </Field>
        {withCode && (
          <Field label={t('Code')} htmlFor="vault-unlock-code">
            <input id="vault-unlock-code" value={code} onChange={e => setCode(e.target.value)}
              autoComplete="one-time-code" autoCapitalize="none" spellCheck={false} required maxLength={32} />
          </Field>
        )}
        <div className="form-actions">
          <button type="submit" className="button primary" disabled={busy || !password || twoFactor.loading}>
            <Icon name="lock" size="xs" />
            <span>{t('Unlock')}</span>
          </button>
          {withKey && (
            <button type="button" className="button" disabled={busy} onClick={() => void unlockWithKey()}>
              <Icon name="key-round" size="xs" />
              <span>{t('Unlock with a passkey')}</span>
            </button>
          )}
        </div>
      </form>
    </div>
  )
}

// ---- My account's part: how long the vault stays open, and locking it now

const timeoutLabels: Record<string, string> = {
  '1m': msg('1 minute'),
  '5m': msg('5 minutes'),
  '15m': msg('15 minutes'),
  '30m': msg('30 minutes'),
  '1h': msg('1 hour'),
  '4h': msg('4 hours'),
  browser_restart: msg('On browser restart'),
}

// VaultLockSection is the vault's section of My account (PATCH /vault/preferences {lock_timeout}).
export function VaultLockSection() {
  const { t } = useI18n()
  const preferences = useResource<VaultPreferences>('/vault/preferences')
  const lock = useLockLoaded()
  const [busy, setBusy] = useState(false)
  const p = preferences.data

  async function choose(timeout: string) {
    setBusy(true)
    try {
      preferences.setData(await api.patch<VaultPreferences>('/vault/preferences', { lock_timeout: timeout }))
      toast(t('Saved'))
      await loadLock() // the lock's own time follows the choice
    } catch (err) {
      toast(errorText(err), 'danger')
    } finally {
      setBusy(false)
    }
  }

  return (
    <section className="page-section" id="vault">
      <div className="section-heading">
        <h2>{t('Vault')}</h2>
        {lock && !lock.locked && (
          <button type="button" className="button btn-sm" onClick={() => void lockVault()}>
            <Icon name="lock" size="xs" /><span>{t('Lock now')}</span>
          </button>
        )}
      </div>
      {preferences.error && <p className="operation-error">{errorText(preferences.error)}</p>}
      <div className="admin-form">
        <Field label={t('Lock the vault after')} htmlFor="vault-lock-timeout"
          help={t('The vault locks after this long without activity in the console. Unlocking it asks for your password, and your code with two-factor sign-in.')}>
          <select id="vault-lock-timeout" value={p?.lock_timeout ?? ''} disabled={!p || busy} onChange={e => void choose(e.target.value)}>
            {(p?.lock_timeouts ?? []).map(x => <option key={x} value={x}>{timeoutLabels[x] ? t(timeoutLabels[x]) : x}</option>)}
          </select>
        </Field>
        {lock?.locked && <p className="field-help">{t('The vault is locked. Open any vault page to unlock it.')}</p>}
      </div>
    </section>
  )
}
