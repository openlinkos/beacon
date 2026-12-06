// The page's side of passkeys, registered only while the person has switched on "Use Beacon for passkeys"
// in the settings. It runs in the page's own world (MAIN), in the top frame of a secure page, before the
// page's scripts, and stands in for navigator.credentials.create() and get() when they ask for a passkey
// (publicKey): it hands the request to the extension's script in this tab (passkeys-bridge.ts), which
// the page cannot reach, and answers what comes back. The extension may leave the request to the
// browser's own authenticator (when Beacon has nothing to offer, or when the person chooses so), and
// this script then calls the browser's own create() or get() as the page would have. Everything else
// (other credentials, autofill's conditional requests) goes to the browser untouched.
//
// It holds nothing: the page shares this world and can do whatever this script does. What protects the
// person is that the extension takes the page's origin from the browser, never from here, and that Beacon
// signs only for that origin's site.

import type { PasskeyAnswer, PasskeyCreateOptions, PasskeyGetOptions } from './types'

type Kind = 'create' | 'get'
type JSONCredential = {
  id: string
  rawId: string
  type: string
  authenticatorAttachment?: string
  response: Record<string, unknown>
  clientExtensionResults?: Record<string, unknown>
}

;(() => {
  const container = navigator.credentials
  if (!container || window.top !== window || !window.isSecureContext || typeof PublicKeyCredential === 'undefined') return
  const flag = '__beaconPasskeys'
  const w = window as unknown as Record<string, boolean>
  if (w[flag]) return
  w[flag] = true

  const nativeCreate = container.create.bind(container)
  const nativeGet = container.get.bind(container)
  const tag = 'beacon-passkeys'
  let next = 0

  function b64(source: BufferSource): string {
    // isView rather than instanceof, which a buffer from another frame's realm would fail
    const view = ArrayBuffer.isView(source) ? new Uint8Array(source.buffer, source.byteOffset, source.byteLength) : new Uint8Array(source)
    let s = ''
    for (const b of view) s += String.fromCharCode(b)
    return btoa(s).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
  }

  function buffer(s: string): ArrayBuffer {
    const bin = atob(s.replace(/-/g, '+').replace(/_/g, '/') + '==='.slice((s.length + 3) % 4))
    const out = new Uint8Array(bin.length)
    for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i)
    return out.buffer
  }

  // ask hands a request to the extension and waits for its answer; an abort signal from the page ends
  // the wait at once, and tells the extension.
  function ask(kind: Kind, options: PasskeyCreateOptions | PasskeyGetOptions, signal?: AbortSignal | null): Promise<PasskeyAnswer> {
    return new Promise((resolve, reject) => {
      const id = `${Date.now().toString(36)}-${(next++).toString(36)}`
      const done = () => {
        window.removeEventListener('message', onMessage)
        signal?.removeEventListener('abort', onAbort)
      }
      const onMessage = (e: MessageEvent) => {
        const d = e.data as { tag?: string; dir?: string; id?: string; answer?: PasskeyAnswer } | null
        if (e.source !== window || !d || d.tag !== tag || d.dir !== 'answer' || d.id !== id || !d.answer) return
        done()
        resolve(d.answer)
      }
      const onAbort = () => {
        done()
        window.postMessage({ tag, dir: 'abort', id }, location.origin)
        reject(signal?.reason ?? new DOMException('The operation was aborted.', 'AbortError'))
      }
      if (signal?.aborted) {
        reject(signal.reason ?? new DOMException('The operation was aborted.', 'AbortError'))
        return
      }
      window.addEventListener('message', onMessage)
      signal?.addEventListener('abort', onAbort)
      window.postMessage({ tag, dir: 'ask', id, kind, options }, location.origin)
    })
  }

  // credentialOf makes the page's PublicKeyCredential from WebAuthn's JSON form, with the prototypes of the
  // browser's own, so that the page's checks (instanceof, toJSON) find what they expect.
  function credentialOf(c: JSONCredential, kind: Kind): PublicKeyCredential {
    const r = c.response
    let response: object
    if (kind === 'create') {
      response = {
        clientDataJSON: buffer(String(r.clientDataJSON)),
        attestationObject: buffer(String(r.attestationObject)),
        getAuthenticatorData: () => buffer(String(r.authenticatorData)),
        getPublicKey: () => buffer(String(r.publicKey)),
        getPublicKeyAlgorithm: () => Number(r.publicKeyAlgorithm),
        getTransports: () => (Array.isArray(r.transports) ? r.transports.map(String) : []),
      }
      if (typeof AuthenticatorAttestationResponse !== 'undefined') Object.setPrototypeOf(response, AuthenticatorAttestationResponse.prototype)
    } else {
      response = {
        clientDataJSON: buffer(String(r.clientDataJSON)),
        authenticatorData: buffer(String(r.authenticatorData)),
        signature: buffer(String(r.signature)),
        userHandle: typeof r.userHandle === 'string' && r.userHandle ? buffer(r.userHandle) : null,
      }
      if (typeof AuthenticatorAssertionResponse !== 'undefined') Object.setPrototypeOf(response, AuthenticatorAssertionResponse.prototype)
    }
    const json = JSON.parse(JSON.stringify(c)) as JSONCredential
    const credential = {
      id: c.id,
      rawId: buffer(c.rawId),
      type: 'public-key',
      authenticatorAttachment: c.authenticatorAttachment ?? null,
      response,
      getClientExtensionResults: () => JSON.parse(JSON.stringify(c.clientExtensionResults ?? {})),
      toJSON: () => JSON.parse(JSON.stringify(json)),
    }
    Object.setPrototypeOf(credential, PublicKeyCredential.prototype)
    return credential as unknown as PublicKeyCredential
  }

  async function answer(kind: Kind, a: PasskeyAnswer, fallback: () => Promise<Credential | null>): Promise<Credential | null> {
    switch (a.kind) {
      case 'fallback':
        return fallback()
      case 'error':
        throw new DOMException(a.message, a.name)
      case 'credential':
        return credentialOf(a.credential as JSONCredential, kind)
    }
  }

  const create = function (options?: CredentialCreationOptions): Promise<Credential | null> {
    const pk = options?.publicKey
    if (!pk) return nativeCreate(options)
    let request: PasskeyCreateOptions
    try {
      request = {
        rp: { id: pk.rp.id, name: pk.rp.name },
        user: { id: b64(pk.user.id), name: pk.user.name, displayName: pk.user.displayName },
        challenge: b64(pk.challenge),
        algorithms: (pk.pubKeyCredParams ?? []).filter(p => p.type === 'public-key').map(p => p.alg),
        exclude: (pk.excludeCredentials ?? []).map(c => b64(c.id)),
        attachment: pk.authenticatorSelection?.authenticatorAttachment,
        credProps: !!(pk.extensions as { credProps?: boolean } | undefined)?.credProps,
        timeout: pk.timeout,
      }
    } catch {
      return nativeCreate(options) // what the browser makes of options it cannot read
    }
    return ask('create', request, options?.signal).then(a => answer('create', a, () => nativeCreate(options)))
  }

  const get = function (options?: CredentialRequestOptions): Promise<Credential | null> {
    const pk = options?.publicKey
    // Autofill's conditional requests stay the browser's: they wait for the person to pick a passkey in a
    // sign-in field, without any window of ours.
    if (!pk || options?.mediation === 'conditional') return nativeGet(options)
    let request: PasskeyGetOptions
    try {
      request = { rpId: pk.rpId, challenge: b64(pk.challenge), allow: (pk.allowCredentials ?? []).map(c => b64(c.id)), timeout: pk.timeout }
    } catch {
      return nativeGet(options)
    }
    return ask('get', request, options?.signal).then(a => answer('get', a, () => nativeGet(options)))
  }

  Object.defineProperty(container, 'create', { value: create, configurable: true, writable: true })
  Object.defineProperty(container, 'get', { value: get, configurable: true, writable: true })
})()
