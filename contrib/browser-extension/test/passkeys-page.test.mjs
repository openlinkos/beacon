// The page's side of passkeys (src/passkeys-page.ts), as built (dist/chrome/passkeys-page.js), run against
// the few browser globals it touches: what it hands the extension for a site's create() and get(), the
// PublicKeyCredential it makes from Beacon's answer, and what it leaves to the browser's own. Run by
// scripts/build-extension.sh after the build.

import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'
import vm from 'node:vm'
import assert from 'node:assert/strict'
import test from 'node:test'

const built = join(dirname(fileURLToPath(import.meta.url)), '..', 'dist', 'chrome', 'passkeys-page.js')
const origin = 'https://login.example.com'
const enc = s => Buffer.from(s).toString('base64url')
const plain = v => JSON.parse(JSON.stringify(v))

// page runs the script in a fresh window of its own, answering what it asks with answers, one by one.
function page() {
  const listeners = new Set()
  const posted = []
  const native = []
  class PublicKeyCredential {}
  class AuthenticatorAttestationResponse {}
  class AuthenticatorAssertionResponse {}
  const win = {
    isSecureContext: true,
    addEventListener: (type, f) => { if (type === 'message') listeners.add(f) },
    removeEventListener: (type, f) => { if (type === 'message') listeners.delete(f) },
    postMessage: (data, target) => {
      assert.equal(target, origin)
      posted.push(data)
      setTimeout(() => { for (const f of [...listeners]) f({ source: win, data: structuredClone(data) }) })
    },
  }
  win.top = win
  const credentials = {
    create: async o => { native.push(['create', o]); return 'native' },
    get: async o => { native.push(['get', o]); return 'native' },
  }
  const ctx = vm.createContext({
    window: win, location: { origin }, navigator: { credentials }, PublicKeyCredential, AuthenticatorAttestationResponse,
    AuthenticatorAssertionResponse, DOMException, atob, btoa, setTimeout,
  })
  vm.runInContext(readFileSync(built, 'utf8'), ctx)
  // answer waits for the next request and gives it the answer, as the extension's bridge does.
  const answer = a => new Promise(resolve => {
    const timer = setInterval(() => {
      const ask = posted.find(p => p.dir === 'ask' && !p.answered)
      if (!ask) return
      ask.answered = true
      clearInterval(timer)
      win.postMessage({ tag: 'beacon-passkeys', dir: 'answer', id: ask.id, answer: a }, origin)
      resolve(ask)
    }, 1)
  })
  return { credentials, answer, posted, native, PublicKeyCredential, AuthenticatorAttestationResponse, AuthenticatorAssertionResponse }
}

test('a new passkey from Beacon', async () => {
  const p = page()
  const made = p.credentials.create({ publicKey: { rp: { id: 'example.com', name: 'Example' }, user: { id: new Uint8Array([1, 2, 3]), name: 'alice', displayName: 'Alice' },
    challenge: new Uint8Array([251, 255, 0]).buffer, pubKeyCredParams: [{ type: 'public-key', alg: -7 }, { type: 'public-key', alg: -257 }],
    excludeCredentials: [{ type: 'public-key', id: new Uint8Array([9, 9]) }], extensions: { credProps: true } } })
  const json = { id: enc('cred'), rawId: enc('cred'), type: 'public-key', authenticatorAttachment: 'platform',
    response: { clientDataJSON: enc('{"x":1}'), attestationObject: enc('att'), authenticatorData: enc('auth'), publicKey: enc('spki'), publicKeyAlgorithm: -7, transports: ['internal'] },
    clientExtensionResults: { credProps: { rk: true } } }
  const ask = await p.answer({ kind: 'credential', credential: json })
  assert.equal(ask.kind, 'create')
  assert.deepEqual(plain(ask.options), { rp: { id: 'example.com', name: 'Example' }, user: { id: 'AQID', name: 'alice', displayName: 'Alice' }, challenge: '-_8A',
    algorithms: [-7, -257], exclude: ['CQk'], credProps: true })
  const c = await made
  assert.ok(c instanceof p.PublicKeyCredential)
  assert.ok(c.response instanceof p.AuthenticatorAttestationResponse)
  assert.equal(c.id, enc('cred'))
  assert.equal(Buffer.from(c.rawId).toString(), 'cred')
  assert.equal(Buffer.from(c.response.clientDataJSON).toString(), '{"x":1}')
  assert.equal(Buffer.from(c.response.attestationObject).toString(), 'att')
  assert.equal(Buffer.from(c.response.getAuthenticatorData()).toString(), 'auth')
  assert.equal(Buffer.from(c.response.getPublicKey()).toString(), 'spki')
  assert.equal(c.response.getPublicKeyAlgorithm(), -7)
  assert.deepEqual(c.response.getTransports(), ['internal'])
  assert.deepEqual(plain(c.getClientExtensionResults()), { credProps: { rk: true } })
  assert.deepEqual(plain(c.toJSON()), json)
  assert.equal(c.authenticatorAttachment, 'platform')
})

test('a sign-in signed by Beacon', async () => {
  const p = page()
  const got = p.credentials.get({ publicKey: { rpId: 'example.com', challenge: new Uint8Array([1]), allowCredentials: [{ type: 'public-key', id: new Uint8Array([7]) }] } })
  const json = { id: enc('cred'), rawId: enc('cred'), type: 'public-key', authenticatorAttachment: 'platform',
    response: { clientDataJSON: enc('cd'), authenticatorData: enc('ad'), signature: enc('sig'), userHandle: enc('u') }, clientExtensionResults: {} }
  const ask = await p.answer({ kind: 'credential', credential: json })
  assert.equal(ask.kind, 'get')
  assert.deepEqual(plain(ask.options), { rpId: 'example.com', challenge: 'AQ', allow: ['Bw'] })
  const c = await got
  assert.ok(c instanceof p.PublicKeyCredential)
  assert.ok(c.response instanceof p.AuthenticatorAssertionResponse)
  assert.equal(Buffer.from(c.response.authenticatorData).toString(), 'ad')
  assert.equal(Buffer.from(c.response.signature).toString(), 'sig')
  assert.equal(Buffer.from(c.response.userHandle).toString(), 'u')
  assert.deepEqual(plain(c.toJSON()), json)
})

test('what the browser answers', async () => {
  const p = page()
  // left to the browser by the extension or the person
  const left = p.credentials.get({ publicKey: { challenge: new Uint8Array([1]) } })
  await p.answer({ kind: 'fallback' })
  assert.equal(await left, 'native')
  // refused, as a browser refuses
  const refused = p.credentials.create({ publicKey: { rp: {}, user: { id: new Uint8Array([1]) }, challenge: new Uint8Array([1]), pubKeyCredParams: [] } })
  await p.answer({ kind: 'error', name: 'InvalidStateError', message: 'already there' })
  await assert.rejects(refused, err => err.name === 'InvalidStateError')
  // never asked: autofill's conditional requests, and other credentials
  const asked = p.posted.length
  assert.equal(await p.credentials.get({ mediation: 'conditional', publicKey: { challenge: new Uint8Array([1]) } }), 'native')
  assert.equal(await p.credentials.get({ password: true }), 'native')
  assert.equal(await p.credentials.create({ password: {} }), 'native')
  assert.equal(p.posted.length, asked)
  assert.equal(p.native.length, 4)
})

test('the page aborts', async () => {
  const p = page()
  const ac = new AbortController()
  const asked = p.credentials.get({ publicKey: { challenge: new Uint8Array([1]) }, signal: ac.signal })
  await new Promise(r => setTimeout(r, 5))
  ac.abort()
  await assert.rejects(asked, err => err.name === 'AbortError')
  const ask = p.posted.find(m => m.dir === 'ask')
  assert.ok(p.posted.some(m => m.dir === 'abort' && m.id === ask.id))
})
