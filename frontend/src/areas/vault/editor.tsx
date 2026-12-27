// The form of an item, by type, in the item's dialog (item.tsx), whose foot has its buttons, with the password
// generator under the password. On a change, a secret field left empty keeps its value (the API leaves out
// what is not sent), and a hidden custom field keeps its value unless a new one is typed.
import { useEffect, useRef, useState } from 'react'
import type { CSSProperties, FormEvent, ReactNode } from 'react'
import { Icon } from '../../icons'
import { api, errorText } from '../../lib/api'
import { msg, useI18n } from '../../lib/i18n'
import { readQR } from '../../lib/qrscan'
import { Field, FormProblem, SecretInput, toast, useDraft } from '../../ui'
import type { Labels } from '../../ui'
import { placeName } from '../platform/entries'
import { useWords } from '../platform/entry-words'
import { GeneratorHistory, Strength, UsernameGeneratorInline } from './generator'
import type { FormState } from './item'
import { ColouredPassword, defaultPasswordOptions, generatePassword, itemTypes, rememberGenerated, usePassword } from './shared'
import type { APICredential, Card, Collection, CustomField, Folder, Identity, Item, ItemType, Login, PasswordOptions, SSHKey, URIEntry } from './shared'

type Fields = {
  type: ItemType
  name: string
  notes: string
  reprompt: boolean
  folder_id: string
  collection_ids: string[]
  fields: CustomField[]
  login: Login & { uris: URIEntry[] }
  card: Card
  identity: Identity
  ssh_key: SSHKey
  api: APICredential
  generate_key: boolean
}

// matches are a website's match types, as Bitwarden's, in words.
const matches: [string, string][] = [['', msg('Default match')], ['domain', msg('Base domain')], ['host', msg('Host')], ['starts_with', msg('Starts with')], ['exact', msg('Exactly')], ['regex', msg('Regular expression')], ['never', msg('Never match')]]

// The secret fields of each kind of item.
const loginSecrets: (keyof Login)[] = ['password', 'totp']
const httpMethods = ['GET', 'HEAD', 'POST', 'PUT', 'PATCH', 'DELETE']
const cardSecrets: (keyof Card)[] = ['number', 'code']
const identitySecrets: (keyof Identity)[] = ['ssn', 'passport_number', 'license_number']

// without is o without keys.
function without<T extends object>(o: T | undefined, keys: (keyof T)[]): T {
  const out = { ...(o ?? {}) } as T
  for (const k of keys) delete out[k]
  return out
}

function fieldsOf(item: Item | undefined, type: ItemType, defaults: { folder_id?: string; collection_id?: string }): Fields {
  return {
    type: item?.type ?? type,
    name: item?.name ?? '',
    notes: item?.notes ?? '',
    reprompt: item?.reprompt ?? false,
    folder_id: item ? item.folder_id ?? '' : defaults.folder_id ?? '',
    collection_ids: item ? item.collection_ids : defaults.collection_id ? [defaults.collection_id] : [],
    fields: (item?.fields ?? []).map(f => ({ ...f, value: f.type === 'hidden' ? undefined : f.value })),
    // passkeys are made by sites through the browser extension, never in this form
    login: { ...without(item?.login, [...loginSecrets, 'passkeys']), uris: item?.login?.uris ?? [{ uri: '' }] },
    card: without(item?.card, cardSecrets),
    identity: without(item?.identity, identitySecrets),
    ssh_key: without(item?.ssh_key, ['private_key']),
    api: without(item?.api, ['secret']),
    generate_key: !item && type === 'ssh_key',
  }
}

// typedSecret is whether the changes to a form have a new secret among them.
function typedSecret(own: Partial<Fields>): boolean {
  const any = <T,>(o: T | undefined, keys: (keyof T)[]) => !!o && keys.some(k => !!o[k])
  return !!own.generate_key || any(own.login, loginSecrets) || any(own.card, cardSecrets) || any(own.identity, identitySecrets) || any(own.ssh_key, ['private_key'])
    || any(own.api, ['secret']) || !!own.fields?.some(f => f.type === 'hidden' && f.value)
}

export function ItemForm({ item, type = 'login', folders, collections, defaults, onState, onSaved }: {
  item?: Item
  type?: ItemType
  folders: Folder[]
  collections: Collection[] // those the person may edit
  defaults: { folder_id?: string; collection_id?: string }
  onState: (s: FormState) => void
  onSaved: (item: Item) => void | Promise<void>
}) {
  const { t, format } = useI18n()
  const words = useWords()
  const draft = useDraft<Fields>(fieldsOf(item, type, defaults), item?.revision, own => !!item && typedSecret(own))
  const { value: d, own, set: setD } = draft
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState('')
  const [unlock, passwordDialog] = usePassword()
  const [generator, setGenerator] = useState(false)
  const [made, setMade] = useState<Generated | null>(null) // the generator's latest password, which is in the field
  const [usernames, setUsernames] = useState(false)
  const set = <K extends keyof Fields>(k: K, v: Fields[K]) => setD(x => ({ ...x, [k]: v }))
  const setIn = <S extends 'login' | 'card' | 'identity' | 'ssh_key' | 'api'>(section: S, k: keyof Fields[S], v: string) =>
    setD(x => ({ ...x, [section]: { ...x[section], [k]: v } }))
  const setMethods = (methods: string[]) => setD(x => ({ ...x, api: { ...x.api, methods } }))
  // The generator fills the field as it makes a password, so that no item is saved without the one on show. Opened
  // again, it shows the one it made before.
  function toggleGenerator() {
    if (!generator && (!made || made.value !== d.login.password)) generate(defaultPasswordOptions)
    setGenerator(!generator)
  }
  function generate(o: PasswordOptions) {
    const out = generatePassword(o)
    if (out) {
      rememberGenerated(out.value, 'password', made?.at !== undefined && Date.now() - made.at < 1000 ? made.value : undefined)
      setIn('login', 'password', out.value)
    }
    setMade(out && { ...out, at: Date.now() })
  }
  const editing = !!item
  const secretHint = editing ? t('Leave empty to keep the current value') : undefined
  // Whether it lives in the person's own vault or in collections; what is shared stays shared.
  const [sharing, setShared] = useState(d.collection_ids.length > 0)
  const shared = sharing || d.collection_ids.length > 0
  const share = (on: boolean) => {
    setShared(on)
    set('collection_ids', !on ? [] : collections.length === 1 ? [collections[0].id] : d.collection_ids)
  }
  const ready = d.name.trim() !== '' && (!shared || d.collection_ids.length > 0)
  useEffect(() => onState({ ready, busy }), [ready, busy]) // eslint-disable-line react-hooks/exhaustive-deps

  // The form is sent once: a second press while it is on its way, or before the item takes its place, does nothing.
  const sent = useRef(false)
  const again = () => { sent.current = false; setBusy(false) }

  // body is a new item, or of an item the fields that changed: a section with its secrets goes whole.
  function body() {
    const all: Record<string, unknown> = {
      name: d.name.trim(), notes: d.notes, reprompt: d.reprompt, folder_id: d.folder_id,
      fields: d.fields.filter(f => f.name.trim() !== '').map(f => (f.type === 'hidden' && !f.value ? { name: f.name, type: f.type } : f)),
    }
    const out = editing ? Object.fromEntries(Object.entries(all).filter(([k]) => k in own)) : all
    if (!editing) out.type = d.type
    if (!editing || (own.collection_ids?.length ?? 0) > 0) out.collection_ids = d.collection_ids
    if (editing && !own[d.type === 'note' ? 'type' : d.type] && !own.generate_key) return out
    const clean = <T extends object>(o: T, secrets: (keyof T)[]): T => {
      const c = { ...o }
      for (const k of secrets) if (!c[k]) delete c[k]
      return c
    }
    switch (d.type) {
      case 'login': out.login = clean({ ...d.login, uris: d.login.uris.filter(u => u.uri.trim() !== '') }, loginSecrets); break
      case 'card': out.card = clean(d.card, cardSecrets); break
      case 'identity': out.identity = clean(d.identity, identitySecrets); break
      case 'ssh_key':
        if (d.generate_key) out.generate_key = true
        else out.ssh_key = clean(d.ssh_key, ['private_key'])
        break
      case 'api': out.api = clean(d.api, ['secret']); break
    }
    return out
  }

  async function save(e: FormEvent) {
    e.preventDefault()
    if (sent.current) return
    sent.current = true
    setBusy(true)
    setProblem('')
    try {
      const saved = editing
        ? await unlock(password => draft.save((_, revision) => api.patch<Item>(`/vault/items/${item!.id}`, { ...body(), revision, password })), item!.reprompt && !d.reprompt)
        : await api.post<Item>('/vault/items', body())
      if (!saved) return again() // the password was not given
      const late = saved.links?.filter(l => l.state !== 'current') ?? []
      if (late.length > 0) toast(t('{name} saved, but not updated at {places}', { name: saved.name, places: late.map(l => placeName(l.kind, l.name, words)).join(t(', ')) }), 'danger')
      else toast(editing ? t('{name} saved', { name: saved.name }) : t('{name} added', { name: saved.name }))
      await onSaved(saved)
    } catch (err) {
      again()
      setProblem(errorText(err))
    }
  }

  const input = (id: string, label: string, value: string | undefined, onChange: (v: string) => void, extra: { secret?: boolean; mono?: boolean; help?: string; placeholder?: string } = {}) => (
    <Field label={label} htmlFor={id} help={extra.help}>
      {extra.secret
        ? <SecretInput id={id} mono={extra.mono} value={value ?? ''} placeholder={extra.placeholder} onChange={onChange} />
        : (
          <input id={id} className={extra.mono ? 'mono' : undefined} value={value ?? ''} placeholder={extra.placeholder}
            autoComplete="off" spellCheck={false} onChange={e => onChange(e.target.value)} />
        )}
    </Field>
  )

  const names = (list: { id: string; name: string }[], ids: string[]) => ids.map(id => list.find(x => x.id === id)?.name).filter(Boolean).join(t(', '))
  const labels: Labels<Fields> = {
    type: t('Type'), generate_key: t('Private key'), name: t('Name'), notes: t('Notes'), reprompt: t('Ask for my password each time'),
    folder_id: [t('Folder'), id => names(folders, [id]) || t('No folder')], collection_ids: [t('Collections'), ids => names(collections, ids)],
    fields: [t('Custom fields'), list => list.map(f => (f.type === 'text' ? f.name + ' ' + (f.value ?? '') : f.name)).join(t(', '))],
    login: { username: t('Username'), uris: [t('Websites'), list => (list ?? []).map(u => u.uri).join(t(', '))] },
    card: { cardholder_name: t('Cardholder'), brand: t('Brand'), exp_month: t('Expiry month'), exp_year: t('Expiry year') },
    identity: {
      title: t('Form of address'), first_name: t('First name'), middle_name: t('Middle name'), last_name: t('Last name'), email: t('Email'), phone: t('Phone'), company: t('Company'),
      username: t('Username'), address1: t('Address'), address2: t('Address, line 2'), city: t('City'), state: t('Province'), postal_code: t('Postcode'), country: t('Country'),
    },
    ssh_key: { public_key: t('Public key') },
    api: { endpoint: t('Endpoint'), method: t('Method'), methods: [t('Other methods'), list => (list ?? []).join(', ')], header_name: t('Header') },
  }

  return (
    <>
      <form id="vault-item-form" className="ws-form" onSubmit={save}>
        {!editing && (
          <div className="vault-types" role="radiogroup" aria-label={t('Type')}>
            {itemTypes.map(x => (
              <button key={x.type} type="button" role="radio" aria-checked={d.type === x.type} className="vault-type" style={{ '--hue': x.hue } as CSSProperties}
                onClick={() => setD({ type: x.type, generate_key: x.type === 'ssh_key' })}>
                <Icon name={x.icon} size="sm" />
                <span>{t(x.label)}</span>
              </button>
            ))}
          </div>
        )}
        <Field label={t('Name')} htmlFor="vi-name">
          <input id="vi-name" value={d.name} autoFocus autoComplete="off" spellCheck={false} onChange={e => set('name', e.target.value)} />
        </Field>
        {(collections.length > 0 || folders.length > 0) && (
          <div className="form-row">
            {collections.length > 0 && !(item && item.collection_ids.length > 0) && (
              <Field label={t('Owner')}>
                <div className="segmented-choice" role="radiogroup" aria-label={t('Owner')}>
                  <label><input type="radio" name="vi-owner" checked={!shared} onChange={() => share(false)} /><span>{t('My vault')}</span></label>
                  <label><input type="radio" name="vi-owner" checked={shared} onChange={() => share(true)} /><span>{t('Collection')}</span></label>
                </div>
              </Field>
            )}
            {folders.length > 0 && (
              <Field label={t('Folder')} htmlFor="vi-folder">
                <select id="vi-folder" value={d.folder_id} onChange={e => set('folder_id', e.target.value)}>
                  <option value="">{t('No folder')}</option>
                  {folders.map(f => <option key={f.id} value={f.id}>{f.name}</option>)}
                </select>
              </Field>
            )}
          </div>
        )}
        {shared && collections.length > 0 && (
          <Field label={t('Collections')}>
            <div className="vault-collections-choice">
              {collections.map(c => (
                <label key={c.id} className="checkbox-row">
                  <input type="checkbox" checked={d.collection_ids.includes(c.id)}
                    onChange={e => set('collection_ids', e.target.checked ? [...d.collection_ids, c.id] : d.collection_ids.filter(x => x !== c.id))} />
                  <span>{c.name}</span>
                </label>
              ))}
            </div>
          </Field>
        )}

        {d.type === 'login' && (
          <Section>
            <Field label={t('Username')} htmlFor="vi-username">
              <div className="vault-input-with">
                <input id="vi-username" value={d.login.username ?? ''} autoComplete="off" spellCheck={false} onChange={e => setIn('login', 'username', e.target.value)} />
                <button type="button" className="button" onClick={() => setUsernames(g => !g)} aria-expanded={usernames}>
                  <Icon name="wand" size="xs" />
                  <span>{t('Generate')}</span>
                </button>
              </div>
            </Field>
            {usernames && <UsernameGeneratorInline website={d.login.uris.find(u => u.uri.trim() !== '')?.uri.trim()}
              onUse={v => { setIn('login', 'username', v); setUsernames(false) }} />}
            <Field label={t('Password')} htmlFor="vi-password" help={secretHint}>
              <div className="vault-input-with">
                <SecretInput id="vi-password" mono value={d.login.password ?? ''} onChange={v => setIn('login', 'password', v)} />
                <button type="button" className="button" onClick={toggleGenerator} aria-expanded={generator}>
                  <Icon name="wand" size="xs" />
                  <span>{t('Generate')}</span>
                </button>
              </div>
            </Field>
            {generator && <GeneratorInline made={made} generate={generate} used={made?.value === d.login.password} onUse={v => setIn('login', 'password', v)} />}
            <TOTPField value={d.login.totp} onChange={v => setIn('login', 'totp', v)} editing={editing} />
            {!!item?.login?.passkeys?.length && (
              <Field label={t('Passkeys')}>
                <ul className="vault-passkey-list">
                  {item.login.passkeys.map(k => (
                    <li key={k.credential_id} className="vault-passkey">
                      <span>{[k.rp_name || k.rp_id, k.user_name || k.user_display_name].filter(Boolean).join(' · ')}</span>
                      <small>{t('Created {date}', { date: format.date(k.created) })}</small>
                    </li>
                  ))}
                </ul>
              </Field>
            )}
            <Field label={t('Websites')}>
              <div className="vault-uris">
                {d.login.uris.map((u, i) => (
                  <div key={i} className="vault-uri">
                    <input value={u.uri} placeholder="https://example.com" aria-label={t('Website')} spellCheck={false}
                      onChange={e => setD(x => ({ ...x, login: { ...x.login, uris: x.login.uris.map((y, j) => (j === i ? { ...y, uri: e.target.value } : y)) } }))} />
                    <select value={u.match ?? ''} aria-label={t('Match')}
                      onChange={e => setD(x => ({ ...x, login: { ...x.login, uris: x.login.uris.map((y, j) => (j === i ? { ...y, match: e.target.value } : y)) } }))}>
                      {matches.map(([m, words]) => <option key={m} value={m}>{t(words)}</option>)}
                    </select>
                    <button type="button" className="icon-button" aria-label={t('Remove')}
                      onClick={() => setD(x => ({ ...x, login: { ...x.login, uris: x.login.uris.filter((_, j) => j !== i) } }))}>
                      <Icon name="x" size="xs" />
                    </button>
                  </div>
                ))}
                <button type="button" className="button btn-sm" onClick={() => setD(x => ({ ...x, login: { ...x.login, uris: [...x.login.uris, { uri: '' }] } }))}>
                  <Icon name="plus" size="xs" /><span>{t('Add website')}</span>
                </button>
              </div>
            </Field>
          </Section>
        )}
        {d.type === 'card' && (
          <Section>
            {input('vi-holder', t('Cardholder'), d.card.cardholder_name, v => setIn('card', 'cardholder_name', v))}
            {input('vi-brand', t('Brand'), d.card.brand, v => setIn('card', 'brand', v), { placeholder: 'Visa' })}
            {input('vi-number', t('Number'), d.card.number, v => setIn('card', 'number', v), { secret: true, mono: true, help: secretHint })}
            <div className="form-row">
              {input('vi-month', t('Expiry month'), d.card.exp_month, v => setIn('card', 'exp_month', v), { placeholder: '12' })}
              {input('vi-year', t('Expiry year'), d.card.exp_year, v => setIn('card', 'exp_year', v), { placeholder: '2030' })}
              {input('vi-code', t('Security code'), d.card.code, v => setIn('card', 'code', v), { secret: true, help: secretHint })}
            </div>
          </Section>
        )}
        {d.type === 'identity' && (
          <Section>
            <div className="form-row">
              {input('vi-title', t('Form of address'), d.identity.title, v => setIn('identity', 'title', v))}
              {input('vi-first', t('First name'), d.identity.first_name, v => setIn('identity', 'first_name', v))}
              {input('vi-middle', t('Middle name'), d.identity.middle_name, v => setIn('identity', 'middle_name', v))}
              {input('vi-last', t('Last name'), d.identity.last_name, v => setIn('identity', 'last_name', v))}
            </div>
            <div className="form-row">
              {input('vi-email', t('Email'), d.identity.email, v => setIn('identity', 'email', v))}
              {input('vi-phone', t('Phone'), d.identity.phone, v => setIn('identity', 'phone', v))}
              {input('vi-company', t('Company'), d.identity.company, v => setIn('identity', 'company', v))}
              {input('vi-iuser', t('Username'), d.identity.username, v => setIn('identity', 'username', v))}
            </div>
            {input('vi-a1', t('Address'), d.identity.address1, v => setIn('identity', 'address1', v))}
            {input('vi-a2', t('Address, line 2'), d.identity.address2, v => setIn('identity', 'address2', v))}
            <div className="form-row">
              {input('vi-city', t('City'), d.identity.city, v => setIn('identity', 'city', v))}
              {input('vi-state', t('Province'), d.identity.state, v => setIn('identity', 'state', v))}
              {input('vi-post', t('Postcode'), d.identity.postal_code, v => setIn('identity', 'postal_code', v))}
              {input('vi-country', t('Country'), d.identity.country, v => setIn('identity', 'country', v))}
            </div>
            <div className="form-row">
              {input('vi-ssn', t('Social security number'), d.identity.ssn, v => setIn('identity', 'ssn', v), { help: secretHint })}
              {input('vi-passport', t('Passport number'), d.identity.passport_number, v => setIn('identity', 'passport_number', v), { help: secretHint })}
              {input('vi-licence', t('Licence number'), d.identity.license_number, v => setIn('identity', 'license_number', v), { help: secretHint })}
            </div>
          </Section>
        )}
        {d.type === 'ssh_key' && (
          <Section>
            <label className="checkbox-row">
              <input type="checkbox" checked={d.generate_key} onChange={e => set('generate_key', e.target.checked)} />
              <span>{editing ? t('Replace it with a new Ed25519 key pair') : t('Generate a new Ed25519 key pair')}</span>
            </label>
            {!d.generate_key && (
              <>
                <Field label={t('Private key')} htmlFor="vi-private" help={secretHint}>
                  <textarea id="vi-private" className="mono" rows={5} value={d.ssh_key.private_key ?? ''} spellCheck={false}
                    placeholder="-----BEGIN OPENSSH PRIVATE KEY-----" onChange={e => setIn('ssh_key', 'private_key', e.target.value)} />
                </Field>
                {input('vi-public', t('Public key'), d.ssh_key.public_key, v => setIn('ssh_key', 'public_key', v),
                  { mono: true, help: t('Worked out from the private key when left empty') })}
              </>
            )}
          </Section>
        )}
        {d.type === 'api' && (
          <Section>
            {input('vi-endpoint', t('Endpoint'), d.api.endpoint, v => setIn('api', 'endpoint', v), { mono: true, placeholder: 'https://api.example.com/v1' })}
            <div className="form-row">
              <Field label={t('Method')} htmlFor="vi-method">
                <select id="vi-method" value={d.api.method ?? 'GET'} onChange={e => setIn('api', 'method', e.target.value)}>
                  {httpMethods.map(m => <option key={m}>{m}</option>)}
                </select>
              </Field>
              {input('vi-header', t('Header'), d.api.header_name, v => setIn('api', 'header_name', v), { mono: true, placeholder: 'Authorization', help: t('Empty: Authorization: Bearer') })}
            </div>
            <Field label={t('Other methods')}>
              <div className="vault-methods" role="group" aria-label={t('Other methods')}>
                {httpMethods.filter(m => m !== (d.api.method || 'GET')).map(m => (
                  <label key={m} className="choice">
                    <input type="checkbox" checked={!!d.api.methods?.includes(m)}
                      onChange={e => setMethods(httpMethods.filter(x => (x === m ? e.target.checked : d.api.methods?.includes(x))))} />
                    <span>{m}</span>
                  </label>
                ))}
              </div>
            </Field>
            {input('vi-secret', t('Secret'), d.api.secret, v => setIn('api', 'secret', v), { secret: true, mono: true, help: secretHint })}
          </Section>
        )}

        <Section title={t('Custom fields')}>
          {d.fields.map((f, i) => {
            return (
              <div key={i} className="vault-custom-field">
                <input value={f.name} placeholder={t('Name')} aria-label={t('Field name')}
                  onChange={e => set('fields', d.fields.map((x, j) => (j === i ? { ...x, name: e.target.value } : x)))} />
                <select value={f.type} aria-label={t('Field type')}
                  onChange={e => {
                    const type = e.target.value as CustomField['type']
                    set('fields', d.fields.map((x, j) => (j === i ? { ...x, type, value: type === 'linked' ? 'username' : '' } : x)))
                  }}>
                  <option value="text">{t('Text')}</option>
                  <option value="hidden">{t('Hidden')}</option>
                  <option value="boolean">{t('Checkbox')}</option>
                  {(d.type === 'login' || f.type === 'linked') && <option value="linked">{t('Linked')}</option>}
                </select>
                {f.type === 'boolean' && (
                  <select value={f.value ?? 'false'} aria-label={t('Value')} onChange={e => set('fields', d.fields.map((x, j) => (j === i ? { ...x, value: e.target.value } : x)))}>
                    <option value="true">{t('Yes')}</option>
                    <option value="false">{t('No')}</option>
                  </select>
                )}
                {f.type === 'linked' && (
                  <select value={f.value === 'password' ? 'password' : 'username'} aria-label={t('Linked to')}
                    onChange={e => set('fields', d.fields.map((x, j) => (j === i ? { ...x, value: e.target.value } : x)))}>
                    <option value="username">{t('Username')}</option>
                    <option value="password">{t('Password')}</option>
                  </select>
                )}
                {f.type === 'text' && (
                  <input value={f.value ?? ''} aria-label={t('Value')} autoComplete="off"
                    onChange={e => set('fields', d.fields.map((x, j) => (j === i ? { ...x, value: e.target.value } : x)))} />
                )}
                {f.type === 'hidden' && (
                  <SecretInput value={f.value ?? ''} label={t('Value')} placeholder={editing ? t('Unchanged') : ''}
                    onChange={v => set('fields', d.fields.map((x, j) => (j === i ? { ...x, value: v } : x)))} />
                )}
                <button type="button" className="icon-button" aria-label={t('Remove')} onClick={() => set('fields', d.fields.filter((_, j) => j !== i))}>
                  <Icon name="x" size="xs" />
                </button>
              </div>
            )
          })}
          {d.fields.some(f => f.type === 'linked') && (
            <small className="muted-text">{t('Name a linked field after the page field\'s id, name, label or placeholder')}</small>
          )}
          <button type="button" className="button btn-sm" onClick={() => set('fields', [...d.fields, { name: '', type: 'text', value: '' }])}>
            <Icon name="plus" size="xs" /><span>{t('Add field')}</span>
          </button>
        </Section>

        <Field label={t('Notes')} htmlFor="vi-notes">
          <textarea id="vi-notes" rows={4} value={d.notes} onChange={e => set('notes', e.target.value)} />
        </Field>

        <label className="checkbox-row">
          <input type="checkbox" checked={d.reprompt} onChange={e => set('reprompt', e.target.checked)} />
          <span>{t('Ask for my password each time')}</span>
        </label>
        <FormProblem draft={draft} labels={labels} error={problem} />
      </form>
      {passwordDialog}
    </>
  )
}

function Section({ title, children }: { title?: string; children: ReactNode }) {
  return (
    <fieldset className="vault-section">
      {title && <legend>{title}</legend>}
      {children}
    </fieldset>
  )
}

// TOTPField is a login's TOTP secret, typed or pasted, or read from a picture of the site's QR code:
// pasted from the clipboard, dropped on the field, or chosen as a file. The picture is read in the
// browser (lib/qrscan), never sent anywhere; only the otpauth:// address it holds goes in the field.
function TOTPField({ value, onChange, editing }: { value?: string; onChange: (v: string) => void; editing: boolean }) {
  const { t } = useI18n()
  const [problem, setProblem] = useState('')
  const [reading, setReading] = useState(false)
  const [over, setOver] = useState(false)
  const file = useRef<HTMLInputElement>(null)

  async function read(picture: Blob) {
    setReading(true)
    setProblem('')
    try {
      const text = (await readQR(picture))?.trim()
      if (!text) setProblem(t('No QR code was found in the picture.'))
      else if (!/^otpauth:\/\/totp\//i.test(text)) setProblem(t('The QR code holds no otpauth://totp/ address.'))
      else {
        onChange(text)
        toast(t('The TOTP secret was read from the QR code'))
      }
    } catch {
      setProblem(t('The picture could not be read.'))
    } finally {
      setReading(false)
    }
  }
  const pictureOf = (items: DataTransferItemList | undefined, files: FileList | undefined): File | null =>
    Array.from(files ?? []).find(f => f.type.startsWith('image/')) ??
    Array.from(items ?? []).find(i => i.kind === 'file' && i.type.startsWith('image/'))?.getAsFile() ?? null

  return (
    <Field label={t('TOTP secret')} htmlFor="vi-totp" error={problem || undefined}
      help={editing ? t('Leave empty to keep the current value') : t('The secret, an otpauth:// address or a QR code picture')}>
      <div className="vault-input-with" data-dropping={over ? 'true' : undefined}
        onDragOver={e => { if (Array.from(e.dataTransfer.items).some(i => i.kind === 'file')) { e.preventDefault(); setOver(true) } }}
        onDragLeave={() => setOver(false)}
        onDrop={e => {
          const picture = pictureOf(e.dataTransfer.items, e.dataTransfer.files)
          setOver(false)
          if (picture) { e.preventDefault(); void read(picture) }
        }}>
        <input id="vi-totp" className="mono" value={value ?? ''} autoComplete="off" spellCheck={false}
          onChange={e => onChange(e.target.value)}
          onPaste={e => {
            const picture = pictureOf(e.clipboardData.items, e.clipboardData.files)
            if (picture) { e.preventDefault(); void read(picture) }
          }} />
        <button type="button" className="button" onClick={() => file.current?.click()} disabled={reading}>
          <Icon name="qr-code" size="xs" />
          <span>{reading ? t('Reading…') : t('Read a QR code')}</span>
        </button>
        <input ref={file} type="file" accept="image/*" hidden onChange={e => {
          const picture = e.target.files?.[0]
          e.target.value = ''
          if (picture) void read(picture)
        }} />
      </div>
    </Field>
  )
}

type Generated = { value: string; bits: number; at: number }

// GeneratorInline makes a password in the browser, beside the password field, which has it at once (used); the
// button that puts it there comes once something else was typed.
function GeneratorInline({ made: out, generate, used, onUse }: { made: Generated | null; generate: (o: PasswordOptions) => void; used: boolean; onUse: (value: string) => void }) {
  const { t } = useI18n()
  const [o, setO] = useState<PasswordOptions>(defaultPasswordOptions)
  const update = (next: PasswordOptions) => {
    setO(next)
    generate(next)
  }
  return (
    <div className="vault-generator-inline">
      <output className="vault-result" data-empty={out ? undefined : 'true'}>{out ? <ColouredPassword value={out.value} /> : t('These options cannot be met.')}</output>
      <Strength bits={out?.bits}>
        <button type="button" className="button btn-sm icon-only" aria-label={t('Generate again')} title={t('Generate again')} onClick={() => generate(o)}>
          <Icon name="refresh-cw" size="xs" />
        </button>
        {out && !used && <button type="button" className="button btn-sm" onClick={() => onUse(out.value)}>{t('Use this password')}</button>}
      </Strength>
      <PasswordOptionsForm o={o} onChange={update} />
      <GeneratorHistory />
    </div>
  )
}

// RangeField is a slider with a number box beside it, in step, as Bitwarden's generator has: the box
// takes a number as it is typed, and on leaving it shows the nearest one allowed.
export function RangeField({ id, label, min, max, value, onChange }: { id: string; label: string; min: number; max: number; value: number; onChange: (n: number) => void }) {
  const [typed, setTyped] = useState(String(value))
  useEffect(() => setTyped(String(value)), [value])
  return (
    <div className="vault-length">
      <label htmlFor={id}>{label}</label>
      <div className="vault-length-inputs">
        <input type="range" min={min} max={max} value={value} aria-label={label} onChange={e => onChange(Number(e.target.value))} />
        <input id={id} type="number" min={min} max={max} value={typed} inputMode="numeric"
          onChange={e => {
            setTyped(e.target.value)
            const n = Number(e.target.value)
            if (e.target.value !== '' && Number.isInteger(n) && n >= min && n <= max) onChange(n)
          }}
          onBlur={() => {
            const n = Math.round(Number(typed))
            const near = typed.trim() === '' || !Number.isFinite(n) ? value : Math.min(max, Math.max(min, n))
            setTyped(String(near))
            if (near !== value) onChange(near)
          }} />
      </div>
    </div>
  )
}

export function PasswordOptionsForm({ o, onChange }: { o: PasswordOptions; onChange: (o: PasswordOptions) => void }) {
  const { t } = useI18n()
  const toggle = (k: 'uppercase' | 'lowercase' | 'digits' | 'symbols' | 'avoid_ambiguous', label: string) => (
    <label className="checkbox-row">
      <input type="checkbox" checked={o[k]} onChange={e => onChange({ ...o, [k]: e.target.checked })} />
      <span>{label}</span>
    </label>
  )
  return (
    <div className="vault-generator-options">
      <RangeField id="gen-length" label={t('Length')} min={5} max={128} value={o.length} onChange={length => onChange({ ...o, length })} />
      <div className="vault-generator-checks">
        {toggle('uppercase', 'A–Z')}
        {toggle('lowercase', 'a–z')}
        {toggle('digits', '0–9')}
        {toggle('symbols', '!@#$%^&*')}
        {toggle('avoid_ambiguous', t('Avoid look-alike characters'))}
      </div>
      <div className="form-row">
        <Field label={t('Minimum digits')} htmlFor="gen-min-digits">
          <input id="gen-min-digits" type="number" min={0} max={20} value={o.min_digits} onChange={e => onChange({ ...o, min_digits: Number(e.target.value) })} />
        </Field>
        <Field label={t('Minimum symbols')} htmlFor="gen-min-symbols">
          <input id="gen-min-symbols" type="number" min={0} max={20} value={o.min_symbols} onChange={e => onChange({ ...o, min_symbols: Number(e.target.value) })} />
        </Field>
      </div>
    </div>
  )
}
