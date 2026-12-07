// The console's client for Beacon's REST API (/api/v1), the one API there is. It sends the signed-in
// session's cookie, and on every write the session's CSRF secret in X-CSRF-Token (GET /api/v1/me gives
// it). Answers are JSON; an error is an ApiError with the HTTP status and the API's stable code, which
// forms match on to say what is wrong (internal/api/openapi.yaml lists the codes).
import { useCallback, useEffect, useRef, useState } from 'react'

const apiRoot = '/api/v1'

export class ApiError extends Error {
  readonly status: number
  readonly code: string
  constructor(status: number, code: string, message: string) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
  }
}

let csrfSecret = ''

// setCsrf keeps the session's CSRF secret for the writes that follow (the shell does it from /me).
export function setCsrf(secret: string) {
  csrfSecret = secret
}

export function csrf(): string {
  return csrfSecret
}

type Query = Record<string, string | number | boolean | undefined | null>

type RequestOptions = { signal?: AbortSignal; query?: Query; headers?: Record<string, string> }

// url is path under /api/v1 with query; path may also be absolute (/api/v1/...).
export function apiURL(path: string, query?: Query): string {
  let url = path.startsWith(apiRoot + '/') || path === apiRoot ? path : apiRoot + path
  if (query) {
    const qs = new URLSearchParams()
    for (const [k, v] of Object.entries(query)) {
      if (v !== undefined && v !== null && v !== '') qs.set(k, String(v))
    }
    const s = qs.toString()
    if (s) url += (url.includes('?') ? '&' : '?') + s
  }
  return url
}

// onUnauthorized runs when the session has ended: the shell sends the person to sign in.
let onUnauthorized: (() => void) | null = null

export function setUnauthorizedHandler(fn: (() => void) | null) {
  onUnauthorized = fn
}

async function request<T>(method: string, path: string, body?: unknown, options: RequestOptions = {}): Promise<T> {
  const headers: Record<string, string> = { Accept: 'application/json', ...options.headers }
  let payload: string | undefined
  if (body !== undefined) {
    headers['Content-Type'] = 'application/json'
    payload = JSON.stringify(body)
  }
  if (method !== 'GET' && method !== 'HEAD' && csrfSecret) headers['X-CSRF-Token'] = csrfSecret
  let response: Response
  try {
    response = await fetch(apiURL(path, options.query), {
      method, headers, body: payload, signal: options.signal, credentials: 'same-origin',
    })
  } catch (err) {
    if (err instanceof DOMException && err.name === 'AbortError') throw err
    throw new ApiError(0, 'network', err instanceof Error ? err.message : String(err))
  }
  if (!response.ok) {
    const data: { code?: string; error?: string } = await response.json().catch(() => ({}))
    // A wrong or expired two-factor code (auth.bad_code, auth.code_expired) is the request's fault; any
    // other 401 ends the session.
    if (response.status === 401 && data.code !== 'auth.bad_code' && data.code !== 'auth.code_expired') onUnauthorized?.()
    throw new ApiError(response.status, data.code ?? '', data.error ?? response.statusText)
  }
  if (response.status === 204) return undefined as T
  const text = await response.text()
  return (text ? JSON.parse(text) : undefined) as T
}

// ensureOK throws the ApiError of an answer that is not a success, for the requests made without api:
// the downloads.
export async function ensureOK(response: Response): Promise<void> {
  if (response.ok) return
  const data: { code?: string; error?: string } = await response.json().catch(() => ({}))
  throw new ApiError(response.status, data.code ?? '', data.error ?? response.statusText)
}

export const api = {
  get: <T>(path: string, options?: RequestOptions) => request<T>('GET', path, undefined, options),
  post: <T>(path: string, body?: unknown, options?: RequestOptions) => request<T>('POST', path, body, options),
  put: <T>(path: string, body?: unknown, options?: RequestOptions) => request<T>('PUT', path, body, options),
  patch: <T>(path: string, body?: unknown, options?: RequestOptions) => request<T>('PATCH', path, body, options),
  del: <T>(path: string, options?: RequestOptions, body?: unknown) => request<T>('DELETE', path, body, options),
}

type Resource<T> = {
  data: T | undefined
  error: ApiError | undefined
  loading: boolean // the first answer has not come yet
  reload: () => Promise<void>
  setData: (next: T | ((prev: T | undefined) => T)) => void // apply a write's answer without a reload
}

// useResource reads path (null: nothing yet) and keeps the answer. With interval (ms) it reads again
// quietly while the page is visible: the data on screen stays until the new answer replaces it, so
// scroll, selection and open forms are kept.
export function useResource<T>(path: string | null, options: { interval?: number; query?: Query } = {}): Resource<T> {
  const key = path === null ? null : apiURL(path, options.query)
  const [state, setState] = useState<{ key: string | null; data?: T; error?: ApiError }>({ key })
  const controller = useRef<AbortController | null>(null)

  const load = useCallback(async () => {
    if (key === null) return
    controller.current?.abort()
    const c = new AbortController()
    controller.current = c
    try {
      const data = await request<T>('GET', key, undefined, { signal: c.signal })
      if (!c.signal.aborted) setState({ key, data })
    } catch (err) {
      if (c.signal.aborted) return
      const error = err instanceof ApiError ? err : new ApiError(0, 'network', String(err))
      setState(prev => ({ key, data: prev.key === key ? prev.data : undefined, error }))
    }
  }, [key])

  useEffect(() => {
    void load()
    return () => controller.current?.abort()
  }, [load])

  useEffect(() => {
    if (!options.interval || key === null) return
    const timer = window.setInterval(() => {
      if (document.visibilityState === 'visible') void load()
    }, options.interval)
    return () => window.clearInterval(timer)
  }, [load, options.interval, key])

  const current = state.key === key ? state : { key, data: undefined, error: undefined }
  return {
    data: current.data,
    error: current.error,
    loading: key !== null && current.data === undefined && current.error === undefined,
    reload: load,
    setData: next => setState(prev => ({
      key, error: undefined,
      data: typeof next === 'function' ? (next as (p: T | undefined) => T)(prev.key === key ? prev.data : undefined) : next,
    })),
  }
}

// errorText is what a person reads for err: the API's own words, which are English and say how to put
// the problem right.
export function errorText(err: unknown): string {
  if (err instanceof Error) return err.message
  return String(err)
}
