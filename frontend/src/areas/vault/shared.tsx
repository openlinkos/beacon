// What the vault's pages share: the API's shapes (GET /api/v1/vault/items and friends), the item
// types, asking for the password when the vault wants it again, and the password generator, which runs
// in the browser with crypto.getRandomValues.
import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import type { FormEvent, ReactNode } from 'react'
import { Icon } from '../../icons'
import { api, ApiError, apiURL, csrf, useResource } from '../../lib/api'
import { msg, useI18n } from '../../lib/i18n'
import type { I18n } from '../../lib/i18n'
import { Field, Mark, Modal, saveFile } from '../../ui'

export type ItemType = 'login' | 'note' | 'card' | 'identity' | 'ssh_key' | 'api'
export type Permission = 'view_without_secrets' | 'view' | 'edit' | 'manage'

export type URIEntry = { uri: string; match?: string }
// CustomField is a custom field; a linked one (logins only) names a page field, and its value is the
// login's field it takes there: username or password.
export type CustomField = { name: string; type: 'text' | 'hidden' | 'boolean' | 'linked'; value?: string }
// Passkey is a passkey kept in a login, without its private key, which never leaves Beacon.
export type Passkey = {
  credential_id: string; rp_id: string; rp_name?: string; user_handle?: string; user_name?: string; user_display_name?: string
  counter: number; created: string; discoverable: boolean
}
export type Login = { username?: string; password?: string; totp?: string; uris?: URIEntry[]; passkeys?: Passkey[] }
export type Card = { cardholder_name?: string; brand?: string; number?: string; exp_month?: string; exp_year?: string; code?: string }
export type Identity = {
  title?: string; first_name?: string; middle_name?: string; last_name?: string
  address1?: string; address2?: string; address3?: string; city?: string; state?: string; postal_code?: string; country?: string
  company?: string; email?: string; phone?: string; username?: string; ssn?: string; passport_number?: string; license_number?: string
}
export type SSHKey = { private_key?: string; public_key?: string; fingerprint?: string }
export type APICredential = { endpoint?: string; method?: string; methods?: string[]; header_name?: string; secret?: string }
export type TOTPCode = { code: string; period: number; remaining: number; digits: number }

type Content = {
  notes?: string
  fields?: CustomField[]
  login?: Login
  card?: Card
  identity?: Identity
  ssh_key?: SSHKey
  api?: APICredential
  password_history?: { password: string; last_used: string }[]
}

export type Item = Content & {
  id: string
  type: ItemType
  name: string
  owner?: string
  collection_ids: string[]
  folder_id?: string
  favourite: boolean
  archived_at?: string // when the person archived it, for themselves
  reprompt: boolean
  permission?: Permission
  summary: {
    username?: string; uris?: URIEntry[]; card_brand?: string; card_last4?: string; identity_name?: string
    fingerprint?: string; endpoint?: string; method?: string; header_name?: string; has_password?: boolean; has_totp?: boolean
    passkeys?: { credential_id: string; rp_id: string; user_name?: string }[]
    empty_secrets?: string[] // a card's or an identity's secret fields that hold nothing
  }
  revision: number
  created_at: string
  created_by?: string
  updated_at: string
  updated_by?: string
  password_changed_at?: string
  deleted_at?: string
  deleted_by?: string
  use_suspended_at?: string // since an answer to a request held its secret
  password_history_count?: number
  totp?: TOTPCode
  attachments?: Attachment[]
  links?: VaultLink[] // the places that use its value
}

// VaultLink is a place that takes its credential from an item (GET /vault/links); a place's own answer has it as link.
// Whoever does not see the item is told of the place alone.
export type VaultLink = {
  id: string
  item_id?: string; item_name?: string
  kind: string; place: string; name: string; destination?: string
  fields: { to: string; from: string; optional?: boolean; sealed?: boolean }[]
  state: 'current' | 'behind'; reason?: string; message?: string
  revision?: number; pushed_at?: string; created_at?: string; created_by?: string
}

export type Attachment = { id: string; name: string; size: number; uploaded_at: string; uploaded_by?: string }

export type EmergencyLevel = 'view' | 'takeover'
export type EmergencyAccess = {
  id: string; grantor: string; grantee: string; level: EmergencyLevel; wait_days: number
  status: 'invited' | 'accepted' | 'requested' | 'approved'; valid: boolean; revision: number
  created_at: string; updated_at: string; accepted_at?: string; requested_at?: string; grants_at?: string
  approved_at?: string; approved_by?: string; automatic?: boolean; taken_over_at?: string; taken_over_items?: number
}
export type EmergencyLists = { trusted: EmergencyAccess[]; designated: EmergencyAccess[]; all?: EmergencyAccess[] }

function failure(status: number, body: string): ApiError {
  let data: { code?: string; error?: string } = {}
  try {
    data = JSON.parse(body) as typeof data
  } catch {
    // not JSON: the status says enough
  }
  return new ApiError(status, data.code ?? '', data.error ?? String(status))
}

// upload sends body to url, telling onProgress how much (0 to 1) has gone, and resolves with Beacon's
// answer.
function upload(method: 'POST' | 'PUT', url: string, body: Blob, onProgress: (fraction: number) => void): Promise<unknown> {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest()
    xhr.open(method, url)
    xhr.setRequestHeader('Content-Type', 'application/octet-stream')
    xhr.setRequestHeader('Accept', 'application/json')
    if (csrf()) xhr.setRequestHeader('X-CSRF-Token', csrf())
    xhr.upload.onprogress = e => { if (e.lengthComputable) onProgress(e.loaded / e.total) }
    xhr.onload = () => {
      if (xhr.status >= 200 && xhr.status < 300) resolve(JSON.parse(xhr.responseText))
      else reject(failure(xhr.status, xhr.responseText))
    }
    xhr.onerror = () => reject(new ApiError(0, 'network', 'the upload could not reach Beacon'))
    xhr.send(body)
  })
}

// uploadAttachment sends file as an attachment of item, telling onProgress how much (0 to 1) has
// gone; the vault encrypts it as it arrives (POST /vault/items/{id}/attachments?name=).
export function uploadAttachment(item: string, file: File, onProgress: (fraction: number) => void): Promise<Attachment> {
  return upload('POST', apiURL(`/vault/items/${encodeURIComponent(item)}/attachments`, { name: file.name }), file, onProgress) as Promise<Attachment>
}

// uploadSendFile sends a file Send's encrypted file (PUT /vault/sends/{id}/file), telling onProgress
// how much (0 to 1) has gone.
export function uploadSendFile(id: string, body: Blob, onProgress: (fraction: number) => void): Promise<unknown> {
  return upload('PUT', apiURL(`/vault/sends/${encodeURIComponent(id)}/file`), body, onProgress)
}

// downloadAttachment fetches an attachment (recorded before it is sent) and saves it under its name.
// password is the person's own, for a reprompt item.
export async function downloadAttachment(item: string, a: Attachment, password?: string): Promise<void> {
  const headers: Record<string, string> = { 'Content-Type': 'application/json' }
  if (csrf()) headers['X-CSRF-Token'] = csrf()
  const res = await fetch(apiURL(`/vault/items/${encodeURIComponent(item)}/attachments/${encodeURIComponent(a.id)}/download`), {
    method: 'POST', headers, credentials: 'same-origin', body: JSON.stringify(password ? { password } : {}),
  })
  if (!res.ok) throw failure(res.status, await res.text())
  saveFile(await res.blob(), a.name)
}

export type Folder = { id: string; name: string; items: number }

// TreeNode is a folder or a collection in the tree its name makes, as Bitwarden nests them:
// "Work/Clients" is inside Work when there is one named Work; without one, it is "Work/Clients" where
// Work would be. label is the part of the name below its parent.
export type TreeNode<T> = { node: T; label: string; children: TreeNode<T>[] }

export function nameTree<T extends { name: string }>(all: T[]): TreeNode<T>[] {
  const roots: TreeNode<T>[] = []
  const depth = (f: T) => f.name.split('/').length
  const byName = (a: string, b: string) => a.toLowerCase() < b.toLowerCase() ? -1 : a.toLowerCase() > b.toLowerCase() ? 1 : 0
  for (const f of [...all].sort((a, b) => depth(a) - depth(b) || byName(a.name, b.name))) {
    const parts = f.name.split('/')
    let level = roots
    let i = 0
    descend: while (i < parts.length - 1) {
      for (let j = parts.length - 1; j > i; j--) {
        const parent = level.find(n => n.label === parts.slice(i, j).join('/'))
        if (parent) {
          level = parent.children
          i = j
          continue descend
        }
      }
      break
    }
    level.push({ node: f, label: parts.slice(i).join('/'), children: [] })
  }
  const sort = (nodes: TreeNode<T>[]) => {
    nodes.sort((a, b) => byName(a.label, b.label))
    nodes.forEach(n => sort(n.children))
  }
  sort(roots)
  return roots
}
export type Member = { kind: 'person' | 'group'; name: string; permission: Permission }
export type Collection = {
  id: string; name: string; description?: string; members: Member[]; permission: Permission; items: number; revision: number
  created_at: string; created_by?: string; updated_at: string
}
// VaultPreferences are the person's own (GET and PATCH /vault/preferences): which domains count as one site for
// matching logins, and their email forwarding services.
export type VaultPreferences = {
  equivalent_domains: string[][]
  excluded_global_equivalent_domains: string[]
  global_equivalent_domains: { id: string; domains: string[]; excluded?: boolean }[]
  forwarders?: Forwarder[]
}

// Forwarder is an email forwarding service as the person's preferences list it: whether they saved an
// API token for it, never the token.
export type Forwarder = { service: string; name: string; token_set: boolean; domain?: string; needs_domain?: boolean }

// GrantMode is what an agent may do with what it was given: each mode is one of the collections' permissions.
export type GrantMode = 'use' | 'read' | 'edit' | 'manage'

export type Grant = {
  id: string; agent: string; owner: string; item_id?: string; item_name?: string; collection_id?: string; collection_name?: string
  personal?: boolean // the owner's personal vault
  mode: GrantMode; until: string; expired: boolean; created_at: string; created_by?: string; last_used?: string
}

export const itemTypes: { type: ItemType; label: string; icon: string; hue: number }[] = [
  { type: 'login', label: msg('Login'), icon: 'globe', hue: 252 },
  { type: 'card', label: msg('Card'), icon: 'credit-card', hue: 75 },
  { type: 'identity', label: msg('Identity'), icon: 'id-card', hue: 165 },
  { type: 'note', label: msg('Secure note'), icon: 'file-text', hue: 35 },
  { type: 'ssh_key', label: msg('SSH key'), icon: 'key-square', hue: 320 },
  { type: 'api', label: msg('API credential'), icon: 'plug', hue: 205 },
]

export function typeOf(type: ItemType) {
  return itemTypes.find(x => x.type === type) ?? itemTypes[0]
}

// permissions are a collection's permissions, weakest first, as the pickers offer them.
export const permissions: Permission[] = ['view_without_secrets', 'view', 'edit', 'manage']

export const permissionLabels: Record<Permission, string> = {
  view_without_secrets: msg('View without secrets'),
  view: msg('View'),
  edit: msg('Edit'),
  manage: msg('Manage'),
}

// permissionHelp says what the permission about to be given lets a member do.
export const permissionHelp: Record<Permission, string> = {
  view_without_secrets: msg('Sees the items without their secrets, and may use them in requests, commands and files.'),
  view: msg('Also reveals and copies secrets and sees TOTP codes.'),
  edit: msg('Also adds, changes, trashes and restores items.'),
  manage: msg('Also changes the members, deletes items for good and gives agents access.'),
}

const grantModes: Record<GrantMode, Permission> = { use: 'view_without_secrets', read: 'view', edit: 'edit', manage: 'manage' }
export const modes = Object.keys(grantModes) as GrantMode[]

// grantLabel names an agent's permission as a member's, but for the lowest: an agent is given that to use what it is
// not shown. grantHelp says what it lets the agent do: use has Beacon put the secret in place, read is for the content
// itself; place says whether it is on a collection.
export const grantLabel = (mode: GrantMode) => (mode === 'use' ? msg('Use only') : permissionLabels[grantModes[mode]])
export const grantHelp = (mode: GrantMode, place?: 'collection') => (mode === 'use' ? msg('For signing in and running commands, with the value kept out of the conversation and records.')
  : mode === 'read' ? msg('Also reads the content itself, such as recovery codes.')
  : mode === 'manage' && place !== 'collection' ? msg('Also deletes items for good and gives agents access.') : permissionHelp[grantModes[mode]])

// capabilities are what each permission lets a person do; each gives what the one before it gives, and
// more.
const capabilities: Record<Permission, { secrets: boolean; edit: boolean; manage: boolean }> = {
  view_without_secrets: { secrets: false, edit: false, manage: false },
  view: { secrets: true, edit: false, manage: false },
  edit: { secrets: true, edit: true, manage: false },
  manage: { secrets: true, edit: true, manage: true },
}

// canSeeSecrets reports whether p reveals and copies secrets, shows TOTP codes and downloads attachments.
export function canSeeSecrets(p: Permission | undefined): boolean {
  return !!p && !!capabilities[p]?.secrets
}

// canEdit reports whether p adds, changes, trashes and restores items and uploads attachments.
export function canEdit(p: Permission | undefined): boolean {
  return !!p && !!capabilities[p]?.edit
}

// canManage reports whether p changes the collection and its members, deletes items for good and gives
// agents access.
export function canManage(p: Permission | undefined): boolean {
  return !!p && !!capabilities[p]?.manage
}

// placeOf names where an item lives, as Bitwarden's lists and reports show it: My vault, or the
// collections it is in that the person knows, so that items of one name are told apart.
export function placeOf(t: I18n['t'], item: { owner?: string; collection_ids?: string[] }, collections: Collection[]): string {
  return item.owner ? t('My vault') : (item.collection_ids ?? []).map(id => collections.find(c => c.id === id)?.name).filter(Boolean).join(', ')
}

// subtitle is what a list shows under an item's name.
export function subtitle(item: Item): string {
  const s = item.summary
  switch (item.type) {
    case 'login': return s.username || hostOf(s.uris?.[0]?.uri) || ''
    case 'card': return [s.card_brand, s.card_last4 ? '•••• ' + s.card_last4 : ''].filter(Boolean).join(', ')
    case 'identity': return s.identity_name || ''
    case 'ssh_key': return s.fingerprint || ''
    case 'api': return [s.method || 'GET', hostOf(s.endpoint)].filter(Boolean).join(' ')
  }
  return ''
}

export function hostOf(uri?: string): string {
  if (!uri) return ''
  try {
    return new URL(uri.includes('://') ? uri : 'https://' + uri).host
  } catch {
    return uri
  }
}

// TypeMark is a type's icon in its colour, in a row or beside a name.
export function TypeMark({ type, size = 'sm' }: { type: ItemType; size?: 'sm' | 'lg' }) {
  const { icon, hue } = typeOf(type)
  return <Mark icon={icon} hue={hue} size={size} quiet />
}

// ItemName is an item in a list: its type, its name, what tells it apart, and whether it is a favourite or
// holds files.
export function ItemName({ item }: { item: Item }) {
  const { t } = useI18n()
  const sub = subtitle(item)
  return (
    <span className="vault-name">
      <TypeMark type={item.type} />
      <span className="vault-name-text">
        <span className="vault-name-line">
          <strong>{item.name}</strong>
          {item.favourite && <i className="vault-star" role="img" aria-label={t('Favourite')} title={t('Favourite')}><Icon name="star" size="xs" /></i>}
          {(item.attachments?.length ?? 0) > 0 && <i role="img" aria-label={t('Attachments')} title={t('Attachments')}><Icon name="paperclip" size="xs" /></i>}
        </span>
        {sub && <small>{sub}</small>}
      </span>
    </span>
  )
}

// ---- asking for the password again

// Ask is a question for the password: attempt does what it is wanted for, and throws what is wrong with it.
type Ask = { attempt: (password: string) => Promise<void>; cancel: () => void }

const isCode = (err: unknown, ...codes: string[]) => err instanceof ApiError && codes.includes(err.code)

// usePassword asks the person for their password when the vault needs it: again after 15 minutes
// (vault.reauth_required, then POST /vault/verify), or every time for a reprompt item. unlock runs call
// with the password a reprompt item needs, asking first, and verifies and runs it again when the vault
// wants a recent sign-in. A wrong password, or too many of them, is said in the dialog, which stays until
// one is right or the person cancels; unlock then resolves to null. What else goes wrong is thrown.
// Nothing here keeps the password.
export function usePassword(): [<T>(call: (password?: string) => Promise<T>, reprompt?: boolean) => Promise<T | null>, ReactNode] {
  const [ask, setAsk] = useState<Ask | null>(null)

  const prompt = <T,>(run: (password: string) => Promise<T>) => new Promise<T | null>((resolve, reject) => setAsk({
    cancel: () => { setAsk(null); resolve(null) },
    attempt: async password => {
      let out: T
      try {
        out = await run(password)
      } catch (err) {
        if (isCode(err, 'vault.password_wrong', 'vault.rate_limited')) throw err
        setAsk(null)
        reject(err as Error)
        return
      }
      setAsk(null)
      resolve(out)
    },
  }))

  async function unlock<T>(call: (password?: string) => Promise<T>, reprompt = false): Promise<T | null> {
    let verify = false
    if (!reprompt) {
      try {
        return await call()
      } catch (err) {
        // password_wrong without one given: the item has come to ask for it since it was read
        verify = isCode(err, 'vault.reauth_required')
        if (!verify && !isCode(err, 'vault.password_wrong')) throw err
      }
    }
    return prompt(async password => {
      if (verify) await api.post('/vault/verify', { password })
      try {
        return await call(password)
      } catch (err) {
        if (verify || !isCode(err, 'vault.reauth_required')) throw err
        await api.post('/vault/verify', { password })
        return call(password)
      }
    })
  }

  const dialog = ask && <PasswordDialog attempt={ask.attempt} onCancel={ask.cancel} />
  return [unlock, dialog]
}

function PasswordDialog({ attempt, onCancel }: { attempt: (password: string) => Promise<void>; onCancel: () => void }) {
  const { t } = useI18n()
  const [password, setPassword] = useState('')
  const [problem, setProblem] = useState('')
  const [busy, setBusy] = useState(false)
  const input = useRef<HTMLInputElement>(null)
  const cancel = () => { if (!busy) onCancel() }

  async function submit(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setProblem('')
    try {
      await attempt(password)
    } catch (err) {
      setProblem(isCode(err, 'vault.password_wrong') ? t('The password is not right.') : t('Too many attempts. Wait a few minutes and try again.'))
      input.current?.select()
    } finally {
      setBusy(false)
    }
  }

  return (
    <Modal open title={t('Enter your password')} onClose={cancel}
      footer={(
        <>
          <button type="button" className="button" onClick={cancel} disabled={busy}>{t('Cancel')}</button>
          <button type="submit" form="vault-password-form" className="button primary" disabled={busy || password === ''}>{t('Continue')}</button>
        </>
      )}>
      <form id="vault-password-form" className="ws-form" onSubmit={submit}>
        <Field label={t('Password')} htmlFor="vault-password" error={problem || undefined}>
          <input ref={input} id="vault-password" type="password" autoComplete="current-password" autoFocus value={password} onChange={e => setPassword(e.target.value)} />
        </Field>
      </form>
    </Modal>
  )
}

// ---- the generator

export type PasswordOptions = {
  length: number; uppercase: boolean; lowercase: boolean; digits: boolean; symbols: boolean
  avoid_ambiguous: boolean; min_digits: number; min_symbols: number
}

export const defaultPasswordOptions: PasswordOptions = {
  length: 20, uppercase: true, lowercase: true, digits: true, symbols: true, avoid_ambiguous: false, min_digits: 1, min_symbols: 1,
}

const symbolSet = '!@#$%^&*-_=+?'

// useManagesVault reports whether the person manages the whole vault: an owner, or one of the vault's
// admins (credentials.admins), as Bitwarden's Admin role.
export function useManagesVault(): boolean {
  return !!useResource<{ manages?: boolean }>('/vault').data?.manages
}

function randomBelow(n: number): number {
  const limit = Math.floor(0x100000000 / n) * n
  const buf = new Uint32Array(1)
  for (;;) {
    crypto.getRandomValues(buf)
    if (buf[0] < limit) return buf[0] % n
  }
}

// generatePassword makes a password in the browser as the server's generator does, or null when the
// options cannot be met.
export function generatePassword(o: PasswordOptions): { value: string; bits: number } | null {
  const upper = o.avoid_ambiguous ? 'ABCDEFGHJKLMNPQRSTUVWXYZ' : 'ABCDEFGHIJKLMNOPQRSTUVWXYZ'
  const lower = o.avoid_ambiguous ? 'abcdefghijkmnopqrstuvwxyz' : 'abcdefghijklmnopqrstuvwxyz'
  const digits = o.avoid_ambiguous ? '23456789' : '0123456789'
  const sets: string[] = []
  const required: string[] = []
  if (o.uppercase) { sets.push(upper); required.push(upper) }
  if (o.lowercase) { sets.push(lower); required.push(lower) }
  if (o.digits) { sets.push(digits); for (let i = 0; i < Math.max(o.min_digits, 1); i++) required.push(digits) }
  if (o.symbols) { sets.push(symbolSet); for (let i = 0; i < Math.max(o.min_symbols, 1); i++) required.push(symbolSet) }
  if (!sets.length || o.length < 5 || o.length > 128 || required.length > o.length) return null
  const all = sets.join('')
  const out = required.map(set => set[randomBelow(set.length)])
  while (out.length < o.length) out.push(all[randomBelow(all.length)])
  for (let i = out.length - 1; i > 0; i--) {
    const j = randomBelow(i + 1);
    [out[i], out[j]] = [out[j], out[i]]
  }
  return { value: out.join(''), bits: Math.round(o.length * Math.log2(all.length)) }
}

// ---- usernames, made by the server (POST /vault/generate), which holds the word list

export type UsernameKind = 'word' | 'plus_email' | 'catch_all' | 'forwarded'
export type UsernameOptions = { kind: UsernameKind; capitalise: boolean; number: boolean; email: string; domain: string; forwarder: string }

export const defaultUsernameOptions: UsernameOptions = { kind: 'word', capitalise: false, number: false, email: '', domain: '', forwarder: '' }

export const usernameKinds: { kind: UsernameKind; label: string }[] = [
  { kind: 'word', label: msg('Random word') },
  { kind: 'plus_email', label: msg('Plus-addressed email') },
  { kind: 'catch_all', label: msg('Catch-all email') },
  { kind: 'forwarded', label: msg('Forwarded email alias') },
]

// generateUsername asks the vault for a username, or null when the options are not complete yet (no
// address, domain or service); it throws what the API says is wrong. A forwarded alias is made at the
// person's service, for website when one is given.
export async function generateUsername(o: UsernameOptions, website = ''): Promise<{ value: string; bits: number } | null> {
  if (o.kind === 'plus_email' && !o.email.includes('@')) return null
  if (o.kind === 'catch_all' && !o.domain.trim()) return null
  if (o.kind === 'forwarded' && !o.forwarder) return null
  const g = await api.post<{ value: string; entropy_bits: number }>('/vault/generate', {
    type: 'username', username_type: o.kind, capitalise: o.capitalise, include_number: o.number,
    email: o.kind === 'plus_email' ? o.email.trim() : undefined, domain: o.kind === 'catch_all' ? o.domain.trim() : undefined,
    forwarder: o.kind === 'forwarded' ? o.forwarder : undefined, website: o.kind === 'forwarded' && website.trim() ? website.trim() : undefined,
  })
  return { value: g.value, bits: Math.round(g.entropy_bits) }
}

// ---- the generator's history: the last values copied or used, in this browser tab only

export type GeneratedKind = 'password' | 'passphrase' | 'username'
export type GeneratedEntry = { value: string; kind: GeneratedKind; at: string }

const historyKey = 'beacon.vault.generator-history'
const historyEvent = 'beacon-generator-history'
export const historyLength = 20

function readHistory(): GeneratedEntry[] {
  try {
    const list = JSON.parse(sessionStorage.getItem(historyKey) ?? '[]') as GeneratedEntry[]
    return Array.isArray(list) ? list.filter(x => typeof x?.value === 'string').slice(0, historyLength) : []
  } catch {
    return []
  }
}

function writeHistory(list: GeneratedEntry[]) {
  try {
    if (list.length) sessionStorage.setItem(historyKey, JSON.stringify(list))
    else sessionStorage.removeItem(historyKey)
  } catch {
    // storage refused (a private window's quota): the history just stays empty
  }
  window.dispatchEvent(new Event(historyEvent))
}

// rememberGenerated puts a value the person copied or used at the top of the history, in place of instead: one that
// was there only while an option moved. It stays in sessionStorage, which this tab alone reads and closing it
// clears; it is never sent to Beacon.
export function rememberGenerated(value: string, kind: GeneratedKind, instead?: string) {
  if (!value) return
  writeHistory([{ value, kind, at: new Date().toISOString() }, ...readHistory().filter(x => x.value !== value && x.value !== instead)].slice(0, historyLength))
}

export function useGeneratorHistory(): [GeneratedEntry[], () => void] {
  const [list, setList] = useState(readHistory)
  useEffect(() => {
    const update = () => setList(readHistory())
    window.addEventListener(historyEvent, update)
    return () => window.removeEventListener(historyEvent, update)
  }, [])
  return [list, () => writeHistory([])]
}

// ColouredPassword is a password with its digits and its symbols in colours of their own, as Bitwarden
// shows one, so that 0 and O, or 1 and l, are told apart at a glance.
export function ColouredPassword({ value }: { value: string }) {
  return <>{Array.from(value).map((c, i) => <span key={i} className={/[0-9]/.test(c) ? 'pw-digit' : /[\p{L}\s]/u.test(c) ? undefined : 'pw-symbol'}>{c}</span>)}</>
}

// strengthOf is a rough word for bits of entropy.
export function strengthOf(bits: number): { label: string; tone: 'danger' | 'warning' | 'success' } {
  if (bits < 45) return { label: msg('Weak'), tone: 'danger' }
  if (bits < 64) return { label: msg('Fair'), tone: 'warning' }
  return { label: msg('Strong'), tone: 'success' }
}

// base64url without padding, as the Send API takes it.
export function toBase64URL(bytes: Uint8Array): string {
  let s = ''
  bytes.forEach(b => { s += String.fromCharCode(b) })
  return btoa(s).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
}

export function fromBase64URL(text: string): Uint8Array<ArrayBuffer> {
  const s = atob(text.replace(/-/g, '+').replace(/_/g, '/') + '==='.slice((text.length + 3) % 4))
  const out = new Uint8Array(new ArrayBuffer(s.length))
  for (let i = 0; i < s.length; i++) out[i] = s.charCodeAt(i)
  return out
}

// useFirstClick keeps the second click of a double click from what has just come under the pointer: the dialog on
// show, or the form it turned into (what names it).
export function useFirstClick(what = '') {
  const root = useRef<HTMLDivElement>(null)
  const since = useRef(0)
  useLayoutEffect(() => { since.current = performance.now() }, [what])
  useEffect(() => {
    const dialog = root.current?.closest('dialog')
    const click = (e: MouseEvent) => {
      if (e.detail > 1 && performance.now() - since.current < 600) { e.preventDefault(); e.stopPropagation() }
    }
    dialog?.addEventListener('click', click, true)
    return () => dialog?.removeEventListener('click', click, true)
  }, [])
  return root
}

// StatePill is a row's state that a phone shows too, though its tone is calm: there a list leaves out the
// success and neutral pills that stand alone in their cell.
export function StatePill({ tone, children }: { tone: string; children: ReactNode }) {
  return <span><span className={'pill-status ' + tone}>{children}</span></span>
}

// FirstClick is that guard inside a dialog without other modes.
export function FirstClick() {
  return <div ref={useFirstClick()} hidden />
}
