// The secrets of a form that has several, a notification channel's or those of the settings, each typed or from a vault
// item of its own (link.tsx). LinkedSecret is the field of one and tells the form where its value comes from; the form
// sends the typed ones as ever, and the others by the same names in vault_secrets:
//
//	const from = useSecretSources()
//	<LinkedSecret name="bot_token" link={channel.links?.bot_token} goes={channel.destinations?.bot_token} onChange={from.take} …><input id=… /></LinkedSecret>
//	disabled={!from.ready}
//	const body = { secrets: from.typed(secrets), vault_secrets: from.body() }
import { useCallback, useEffect, useState } from 'react'
import type { ReactNode } from 'react'
import { useI18n } from '../../lib/i18n'
import { Field } from '../../ui'
import { VaultSource, useVaultSource } from './link'
import type { VaultChoice } from './link'
import type { Item, ItemType, VaultLink } from './shared'

// The kinds of items that fit: a password comes with its user name from a login, and anything else that opens a
// service (a token, a key, an address that is one) from an API credential.
export const passwordItems: ItemType[] = ['login']
export const tokenItems: ItemType[] = ['api']

type SecretSource = Pick<VaultChoice, 'typed' | 'ready' | 'body'> & { item?: Item }

export type SecretSources = {
  ready: boolean // nothing is left to choose
  chosen: boolean // an item is chosen now, or being chosen
  isTyped: (name: string) => boolean
  item: (name: string) => Item | undefined // the one chosen now
  typed: (secrets: Record<string, string>) => Record<string, string> // those of secrets that are typed
  body: (as?: (name: string) => string) => Record<string, VaultChoice['body']> | undefined // what the route takes for the items chosen
  take: (name: string, source: SecretSource | null) => void
}

// useSecretSources keeps where each secret of a form comes from, as its LinkedSecret says.
export function useSecretSources(): SecretSources {
  const [all, setAll] = useState<Record<string, SecretSource>>({})
  const take = useCallback((name: string, source: SecretSource | null) => setAll(({ [name]: _, ...rest }) => (source ? { ...rest, [name]: source } : rest)), [])
  const isTyped = (name: string) => all[name]?.typed ?? true
  const picked = Object.entries(all).filter(([, s]) => s.body.vault_item)
  return {
    ready: Object.values(all).every(s => s.ready),
    chosen: Object.values(all).some(s => s.item || !s.typed && !s.ready),
    isTyped, take,
    item: name => all[name]?.item,
    typed: secrets => Object.fromEntries(Object.entries(secrets).filter(([name]) => isTyped(name))),
    body: (as = name => name) => (picked.length ? Object.fromEntries(picked.map(([name, s]) => [as(name), s.body])) : undefined),
  }
}

// brings reports whether a link gives a place's field too, as a login its user name.
export const brings = (link: VaultLink | undefined, field: string): boolean => !!link?.fields.some(f => f.to === field)

// LinkedSecret is a secret's field: the input it is given for typing one, or the item its value comes from and when that
// last came. goes: where it is sent, as the place answered it (its destinations), none for a place that is new.
// stale: the form sends it elsewhere than it was linked to go, so that it is typed or chosen again.
export function LinkedSecret({ id, name, label, typedLabel, help, types, link, goes, stale = false, error, disabled, onChange, children }: {
  id: string
  name: string
  label: string
  typedLabel?: string // while it is typed: whether it is needed, for one
  help?: ReactNode // of the typed one
  types: ItemType[]
  link?: VaultLink
  goes?: string
  stale?: boolean
  error?: string
  disabled?: boolean
  onChange: SecretSources['take']
  children: ReactNode
}) {
  const { t, format } = useI18n()
  const from = useVaultSource(link, undefined, goes)
  const { typed, linked } = from
  const { item } = from.choice
  const ready = from.ready && !(linked && stale)
  useEffect(() => onChange(name, { typed, ready, item, body: from.body }), [name, typed, ready, item, goes, onChange]) // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => () => onChange(name, null), [name, onChange])
  const moved = linked && stale ? t('The destination changed. Give its secrets again.') : undefined
  const updated = linked && link?.pushed_at ? t('Updated {when}', { when: format.dateTime(link.pushed_at) }) : undefined
  return (
    <VaultSource from={from} id={id} label={typed && typedLabel || label} help={typed ? help : updated} error={error ?? moved} types={types} disabled={disabled}>
      {children}
    </VaultSource>
  )
}

// GivenField is a field that comes with the item of a secret, such as the user name of its password: it is shown, a
// secret one by dots, and changed in the item.
export function GivenField({ label, value, error }: { label: string; value: string; error?: string }) {
  return <Field label={label} error={error}><span className="vault-linked">{value || '••••••••'}</span></Field>
}
