// What the vault's pages share: the API's shapes (GET /api/v1/vault/items and friends), the item
// types, asking for the password when the vault wants it again, and the password generator, which runs
// in the browser with crypto.getRandomValues.
import { useEffect, useState } from 'react'
import type { FormEvent, ReactNode } from 'react'
import { Icon } from '../../icons'
import { api, ApiError, apiURL, csrf, errorText, useResource } from '../../lib/api'
import { msg, useI18n } from '../../lib/i18n'
import { Field, Modal } from '../../ui'
import { lockedBy } from './lock'

export type ItemType = 'login' | 'note' | 'card' | 'identity' | 'ssh_key' | 'api'
export type Permission = 'view_without_secrets' | 'view' | 'edit_except_secrets' | 'edit' | 'manage'

export type URIEntry = { uri: string; match?: string }
// CustomField is a custom field; a linked one (logins only) names a page field, and its value is the
// login's field it takes there: username or password.
export type CustomField = { name: string; type: 'text' | 'hidden' | 'boolean' | 'linked'; value?: string }
export type Login = { username?: string; password?: string; totp?: string; uris?: URIEntry[] }
export type Card = { cardholder_name?: string; brand?: string; number?: string; exp_month?: string; exp_year?: string; code?: string }
export type Identity = {
  title?: string; first_name?: string; middle_name?: string; last_name?: string
  address1?: string; address2?: string; address3?: string; city?: string; state?: string; postal_code?: string; country?: string
  company?: string; email?: string; phone?: string; username?: string; ssn?: string; passport_number?: string; license_number?: string
}
export type SSHKey = { private_key?: string; public_key?: string; fingerprint?: string }
export type APICredential = { endpoint?: string; method?: string; header_name?: string; secret?: string }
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
  reprompt: boolean
  permission?: Permission
  summary: {
    username?: string; uris?: URIEntry[]; card_brand?: string; card_last4?: string; identity_name?: string
    fingerprint?: string; endpoint?: string; method?: string; header_name?: string; has_password?: boolean; has_totp?: boolean
  }
  revision: number
  created_at: string
  created_by?: string
  updated_at: string
  updated_by?: string
  password_changed_at?: string
  deleted_at?: string
  deleted_by?: string
  password_history_count?: number
  totp?: TOTPCode
  attachments?: Attachment[]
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

// formatBytes is a file's size in binary units, as the limits are given.
export function formatBytes(n: number): string {
  if (n < 1024) return n + ' B'
  if (n < 1 << 20) return (n / 1024).toFixed(1) + ' KiB'
  if (n < 1 << 30) return (n / (1 << 20)).toFixed(1) + ' MiB'
  return (n / (1 << 30)).toFixed(2) + ' GiB'
}

function failure(status: number, body: string): ApiError {
  let data: { code?: string; error?: string } = {}
  try {
    data = JSON.parse(body) as typeof data
  } catch {
    // not JSON: the status says enough
  }
  return new ApiError(status, data.code ?? '', data.error ?? String(status))
}

// uploadAttachment sends file as an attachment of item, telling onProgress how much (0 to 1) has
// gone; the vault encrypts it as it arrives (POST /vault/items/{id}/attachments?name=).
export function uploadAttachment(item: string, file: File, onProgress: (fraction: number) => void): Promise<Attachment> {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest()
    xhr.open('POST', apiURL(`/vault/items/${encodeURIComponent(item)}/attachments`, { name: file.name }))
    xhr.setRequestHeader('Content-Type', 'application/octet-stream')
    xhr.setRequestHeader('Accept', 'application/json')
    if (csrf()) xhr.setRequestHeader('X-CSRF-Token', csrf())
    xhr.upload.onprogress = e => { if (e.lengthComputable) onProgress(e.loaded / e.total) }
    xhr.onload = () => {
      if (xhr.status >= 200 && xhr.status < 300) resolve(JSON.parse(xhr.responseText) as Attachment)
      else reject(failure(xhr.status, xhr.responseText))
    }
    xhr.onerror = () => reject(new ApiError(0, 'network', 'the upload could not reach Beacon'))
    xhr.send(file)
  })
}

// uploadSendFile sends a file Send's encrypted file (PUT /vault/sends/{id}/file), telling onProgress
// how much (0 to 1) has gone.
export function uploadSendFile(id: string, body: Blob, onProgress: (fraction: number) => void): Promise<unknown> {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest()
    xhr.open('PUT', apiURL(`/vault/sends/${encodeURIComponent(id)}/file`))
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

// downloadAttachment fetches an attachment (recorded before it is sent) and saves it under its name.
// password is the person's own, for a reprompt item.
export async function downloadAttachment(item: string, a: Attachment, password?: string): Promise<void> {
  const headers: Record<string, string> = { 'Content-Type': 'application/json' }
  if (csrf()) headers['X-CSRF-Token'] = csrf()
  const res = await fetch(apiURL(`/vault/items/${encodeURIComponent(item)}/attachments/${encodeURIComponent(a.id)}/download`), {
    method: 'POST', headers, credentials: 'same-origin', body: JSON.stringify(password ? { password } : {}),
  })
  if (!res.ok) throw failure(res.status, await res.text())
  const url = URL.createObjectURL(await res.blob())
  const link = document.createElement('a')
  link.href = url
  link.download = a.name
  document.body.appendChild(link)
  link.click()
  link.remove()
  window.setTimeout(() => URL.revokeObjectURL(url), 10_000)
}

export type Folder = { id: string; name: string; items: number }

// FolderNode is a folder in the tree its name makes, as Bitwarden nests them: "Work/Clients" is inside
// Work when there is a folder Work; without one, it is "Work/Clients" where Work would be. label is the
// part of the name below its parent.
export type FolderNode = { folder: Folder; label: string; children: FolderNode[] }

export function folderTree(folders: Folder[]): FolderNode[] {
  const roots: FolderNode[] = []
  const depth = (f: Folder) => f.name.split('/').length
  const byName = (a: string, b: string) => a.toLowerCase() < b.toLowerCase() ? -1 : a.toLowerCase() > b.toLowerCase() ? 1 : 0
  for (const f of [...folders].sort((a, b) => depth(a) - depth(b) || byName(a.name, b.name))) {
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
    level.push({ folder: f, label: parts.slice(i).join('/'), children: [] })
  }
  const sort = (nodes: FolderNode[]) => {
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
// VaultPreferences are the person's own (GET and PATCH /vault/preferences): how long the vault stays open
// in the console without activity, and which domains count as one site for matching logins.
export type VaultPreferences = {
  lock_timeout: string
  lock_timeouts: string[]
  equivalent_domains: string[][]
  excluded_global_equivalent_domains: string[]
  global_equivalent_domains: { id: string; domains: string[]; excluded?: boolean }[]
  forwarders?: Forwarder[]
}

// Forwarder is an email forwarding service as the person's preferences list it: whether they saved an
// API token for it, never the token.
export type Forwarder = { service: string; name: string; token_set: boolean; domain?: string; needs_domain?: boolean }

export type Grant = {
  id: string; agent: string; owner: string; item_id?: string; item_name?: string; collection_id?: string; collection_name?: string
  mode: 'use' | 'read'; until: string; expired: boolean; created_at: string; created_by?: string
}

export const itemTypes: { type: ItemType; label: string; icon: string }[] = [
  { type: 'login', label: msg('Login'), icon: 'globe' },
  { type: 'card', label: msg('Card'), icon: 'credit-card' },
  { type: 'identity', label: msg('Identity'), icon: 'id-card' },
  { type: 'note', label: msg('Secure note'), icon: 'file-text' },
  { type: 'ssh_key', label: msg('SSH key'), icon: 'key-square' },
  { type: 'api', label: msg('API credential'), icon: 'plug' },
]

export function typeOf(type: ItemType) {
  return itemTypes.find(x => x.type === type) ?? itemTypes[0]
}

// permissions are a collection's permissions, weakest first, as the pickers offer them.
export const permissions: Permission[] = ['view_without_secrets', 'view', 'edit_except_secrets', 'edit', 'manage']

export const permissionLabels: Record<Permission, string> = {
  view_without_secrets: msg('View, without secrets'),
  view: msg('View'),
  edit_except_secrets: msg('Edit, except secrets'),
  edit: msg('Edit'),
  manage: msg('Manage'),
}

// capabilities are what each permission lets a person do. They are not a ranking: edit except secrets
// changes items but never sees their secrets, which view does.
const capabilities: Record<Permission, { secrets: boolean; edit: boolean; manage: boolean }> = {
  view_without_secrets: { secrets: false, edit: false, manage: false },
  view: { secrets: true, edit: false, manage: false },
  edit_except_secrets: { secrets: false, edit: true, manage: false },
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

// ItemIcon is an item's type icon, or the first letter of a login's site.
export function ItemIcon({ item, size = 'md' }: { item: Pick<Item, 'type' | 'name'>; size?: 'sm' | 'md' }) {
  const meta = typeOf(item.type)
  return (
    <span className={`vault-item-icon vault-type-${item.type} vault-icon-${size}`} aria-hidden="true">
      {item.type === 'login' ? <span>{(item.name.trim()[0] || '?').toUpperCase()}</span> : <Icon name={meta.icon} size="sm" />}
    </span>
  )
}

// ---- asking for the password again

type Ask = { reason: 'reauth' | 'reprompt' | 'export'; resolve: (password: string | null) => void }

// usePassword asks the person for their password when the vault needs it: again after 15 minutes
// (vault.reauth_required, then POST /vault/verify), or every time for a reprompt item. unlock runs call
// with the password a reprompt item needs, asking first, and verifies and runs it again when the vault
// wants a recent sign-in. It resolves to null when the person cancels, and when the vault turns out to
// be locked (vault.locked): then the lock screen takes the page's place.
export function usePassword(): [<T>(call: (password?: string) => Promise<T>, reprompt?: boolean) => Promise<T | null>, ReactNode] {
  const [ask, setAsk] = useState<Ask | null>(null)
  const prompt = (reason: Ask['reason']) => new Promise<string | null>(resolve => setAsk({ reason, resolve }))

  async function unlock<T>(call: (password?: string) => Promise<T>, reprompt = false): Promise<T | null> {
    let password: string | undefined
    if (reprompt) {
      const p = await prompt('reprompt')
      if (p === null) return null
      password = p
    }
    for (let attempt = 0; attempt < 3; attempt++) {
      try {
        return await call(password)
      } catch (err) {
        if (!(err instanceof ApiError)) throw err
        if (lockedBy(err)) return null
        if (err.code === 'vault.reauth_required') {
          const p = await prompt('reauth')
          if (p === null) return null
          await api.post('/vault/verify', { password: p })
          continue
        }
        if (err.code === 'vault.password_wrong' && password !== undefined) {
          const p = await prompt('reprompt')
          if (p === null) return null
          password = p
          continue
        }
        throw err
      }
    }
    return null
  }

  const dialog = ask && <PasswordDialog reason={ask.reason} onDone={p => { ask.resolve(p); setAsk(null) }} />
  return [unlock, dialog]
}

function PasswordDialog({ reason, onDone }: { reason: Ask['reason']; onDone: (password: string | null) => void }) {
  const { t } = useI18n()
  const [password, setPassword] = useState('')
  const [problem, setProblem] = useState('')
  const [busy, setBusy] = useState(false)

  async function submit(e: FormEvent) {
    e.preventDefault()
    if (reason !== 'reauth') {
      onDone(password)
      return
    }
    setBusy(true)
    setProblem('')
    try {
      await api.post('/vault/verify', { password })
      onDone(password)
    } catch (err) {
      setProblem(err instanceof ApiError && err.code === 'vault.password_wrong' ? t('The password is not right.') : errorText(err))
    } finally {
      setBusy(false)
    }
  }

  const text = reason === 'reprompt'
    ? t('This item asks for your password every time its secrets are shown or copied.')
    : t('Secrets need a recent sign-in. Enter your password to keep going for 15 minutes.')
  return (
    <Modal open title={t('Enter your password')} onClose={() => onDone(null)}
      footer={(
        <>
          <button type="button" className="button" onClick={() => onDone(null)} disabled={busy}>{t('Cancel')}</button>
          <button type="submit" form="vault-password-form" className="button primary" disabled={busy || password === ''}>{t('Continue')}</button>
        </>
      )}>
      <form id="vault-password-form" className="ws-form" onSubmit={submit}>
        <p className="muted-text">{text}</p>
        <Field label={t('Password')} htmlFor="vault-password" error={problem || undefined}>
          <input id="vault-password" type="password" autoComplete="current-password" autoFocus value={password} onChange={e => setPassword(e.target.value)} />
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

// VaultPolicies are the owners' policies (internal/vault/policies.go), as GET /vault gives them. The
// server holds to them whatever the console sends; the console follows them so nobody meets a refusal.
export type GeneratorPolicy = { min_length?: number; uppercase?: boolean; lowercase?: boolean; digits?: boolean; symbols?: boolean; min_digits?: number; min_symbols?: number }
export type VaultPolicies = {
  generator?: GeneratorPolicy; no_personal_vault?: boolean; no_send?: boolean; max_lock_timeout?: string
  removed_types?: string[]; default_match?: string
}

export function useVaultPolicies(): VaultPolicies {
  return useResource<{ policies?: VaultPolicies }>('/vault').data?.policies ?? {}
}

// useManagesVault reports whether the person manages the whole vault: an owner, or one of the vault's
// admins (credentials.admins), as Bitwarden's Admin role.
export function useManagesVault(): boolean {
  return !!useResource<{ manages?: boolean }>('/vault').data?.manages
}

// applyPolicy raises password options to the generator policy, as the server does.
export function applyPolicy(o: PasswordOptions, g?: GeneratorPolicy): PasswordOptions {
  if (!g) return o
  return {
    ...o,
    length: Math.max(o.length, g.min_length ?? 0),
    uppercase: o.uppercase || !!g.uppercase,
    lowercase: o.lowercase || !!g.lowercase,
    digits: o.digits || !!g.digits || (g.min_digits ?? 0) > 0,
    symbols: o.symbols || !!g.symbols || (g.min_symbols ?? 0) > 0,
    min_digits: Math.max(o.min_digits, g.min_digits ?? 0),
    min_symbols: Math.max(o.min_symbols, g.min_symbols ?? 0),
  }
}

// policyWords says in a line what the generator policy asks for, or '' when there is none.
export function policyWords(t: (s: string, v?: Record<string, string | number>) => string, g?: GeneratorPolicy): string {
  if (!g) return ''
  const parts: string[] = []
  if (g.min_length) parts.push(t('at least {count} characters', { count: g.min_length }))
  if (g.uppercase) parts.push(t('capitals'))
  if (g.lowercase) parts.push(t('small letters'))
  if (g.digits || g.min_digits) parts.push(g.min_digits ? t('at least {count} digits', { count: g.min_digits }) : t('digits'))
  if (g.symbols || g.min_symbols) parts.push(g.min_symbols ? t('at least {count} symbols', { count: g.min_symbols }) : t('symbols'))
  return parts.length ? t('An owner\'s policy asks for {what}.', { what: parts.join(', ') }) : ''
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

export const usernameKinds: { kind: UsernameKind; label: string; help: string }[] = [
  { kind: 'word', label: msg('Random word'), help: msg('A word from the EFF list, with a number if you like.') },
  { kind: 'plus_email', label: msg('Plus-addressed email'), help: msg('Your address with +random before the @: mail still reaches you, and each site gets its own.') },
  { kind: 'catch_all', label: msg('Catch-all email'), help: msg('A random address at a domain whose every address reaches you.') },
  { kind: 'forwarded', label: msg('Forwarded email alias'), help: msg('A new address at your email forwarding service, which Beacon asks for with your API token: mail to it reaches you, and you can switch it off there.') },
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

// rememberGenerated puts a value the person copied or used at the top of the history. It stays in
// sessionStorage, which this tab alone reads and closing it clears; it is never sent to Beacon.
export function rememberGenerated(value: string, kind: GeneratedKind) {
  if (!value) return
  writeHistory([{ value, kind, at: new Date().toISOString() }, ...readHistory().filter(x => x.value !== value)].slice(0, historyLength))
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

// strengthOf is a rough word for bits of entropy.
export function strengthOf(bits: number): { label: string; tone: 'danger' | 'warning' | 'success' } {
  if (bits < 45) return { label: msg('Weak'), tone: 'danger' }
  if (bits < 64) return { label: msg('Fair'), tone: 'warning' }
  return { label: msg('Strong'), tone: 'success' }
}

// downloadText saves text as a file in the browser.
export function downloadText(filename: string, text: string, type = 'application/json') {
  const url = URL.createObjectURL(new Blob([text], { type }))
  const a = document.createElement('a')
  a.href = url
  a.download = filename
  document.body.appendChild(a)
  a.click()
  a.remove()
  window.setTimeout(() => URL.revokeObjectURL(url), 1000)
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
