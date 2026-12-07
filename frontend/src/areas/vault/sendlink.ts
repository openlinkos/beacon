// Copying a Send's link again. Bitwarden keeps a Send's key encrypted under the person's own key, which
// its server never sees; Beacon's vault has no such key (its server seals items itself), and a key made
// from the password would not do, since the password reaches Beacon at sign-in. So this browser keeps a
// key of its own for each person, an AES-256-GCM key made non-extractable and kept in IndexedDB, which
// never leaves it: a new Send's key is wrapped under it, and Beacon keeps the wrapped key with the Send
// (link_key) as text it cannot open. Only this browser rebuilds the link, and Beacon gives link_key only
// to the Send's owner with the vault unlocked. link_key is "v1.{browser key id}.{iv and ciphertext}",
// base64url, the IV 12 bytes, with "beacon/send-link/v1", a zero byte and the Send's id as additional data,
// so that a wrapped key opens only for its own Send.

import { fromBase64URL, toBase64URL } from './shared'

type BrowserKey = { id: string; key: CryptoKey }

const database = 'beacon-vault'
const store = 'send-link-keys'
const context = (send: string) => new TextEncoder().encode('beacon/send-link/v1\0' + send)

function request<T>(r: IDBRequest<T>): Promise<T> {
  return new Promise((resolve, reject) => {
    r.onsuccess = () => resolve(r.result)
    r.onerror = () => reject(r.error)
  })
}

async function open(): Promise<IDBDatabase> {
  const r = indexedDB.open(database, 1)
  r.onupgradeneeded = () => { r.result.createObjectStore(store) }
  return request(r)
}

// browserKey is this browser's key for user; made, and kept, when make is true and there is none.
async function browserKey(user: string, make: boolean): Promise<BrowserKey | null> {
  const db = await open()
  try {
    const kept = await request(db.transaction(store).objectStore(store).get(user)) as BrowserKey | undefined
    if (kept || !make) return kept ?? null
    const made: BrowserKey = {
      id: toBase64URL(crypto.getRandomValues(new Uint8Array(9))),
      key: await crypto.subtle.generateKey({ name: 'AES-GCM', length: 256 }, false, ['encrypt', 'decrypt']),
    }
    await request(db.transaction(store, 'readwrite').objectStore(store).add(made, user))
    return made
  } finally {
    db.close()
  }
}

// wrapLinkKey is a Send's key wrapped for this browser, as link_key; none when the browser keeps no keys.
export async function wrapLinkKey(user: string, send: string, sendKey: Uint8Array<ArrayBuffer>): Promise<string | undefined> {
  try {
    const k = await browserKey(user, true)
    if (!k) return undefined
    const iv = crypto.getRandomValues(new Uint8Array(12))
    const ct = new Uint8Array(await crypto.subtle.encrypt({ name: 'AES-GCM', iv, additionalData: context(send) }, k.key, sendKey))
    const out = new Uint8Array(iv.length + ct.length)
    out.set(iv)
    out.set(ct, iv.length)
    return `v1.${k.id}.${toBase64URL(out)}`
  } catch {
    return undefined // a private window may keep nothing: the link is shown once, as before
  }
}

// heldHere reports whether link_key was wrapped by this browser, for user.
export async function heldHere(user: string, linkKey: string | undefined): Promise<boolean> {
  const [v, id] = (linkKey ?? '').split('.')
  if (v !== 'v1' || !id) return false
  try {
    return (await browserKey(user, false))?.id === id
  } catch {
    return false
  }
}

// unwrapLinkKey is the Send's key, base64url as its link carries it; null when this browser did not wrap it.
export async function unwrapLinkKey(user: string, send: string, linkKey: string): Promise<string | null> {
  const [v, id, sealed] = linkKey.split('.')
  const k = await browserKey(user, false).catch(() => null)
  if (v !== 'v1' || !sealed || !k || k.id !== id) return null
  const bytes = fromBase64URL(sealed)
  try {
    const key = await crypto.subtle.decrypt({ name: 'AES-GCM', iv: bytes.subarray(0, 12), additionalData: context(send) }, k.key, bytes.subarray(12))
    return toBase64URL(new Uint8Array(key))
  } catch {
    return null
  }
}
