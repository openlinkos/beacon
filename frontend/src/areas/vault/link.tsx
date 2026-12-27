// Links from a place that keeps a credential (a database's login, a cluster's token, a channel's secret) to the
// vault item it comes from (POST /api/v1/vault/links, and vault_item in the place's own route). A form that takes a
// typed secret puts its fields inside VaultSource, which offers an item in their place:
//
//	const from = useVaultSource(account.link, undefined, database.destination) // where the page says the value goes
//	<VaultSource from={from} id="db-login" types={['login']}>…the typed fields…</VaultSource>
//	<VaultSource from={from} id="hibp" label={t('API key')} types={['api']}><input id="hibp" …/></VaultSource> // a single one
//	disabled={!from.ready}
//	const body = from.typed ? { user, password } : from.body // {} when the link it has stays
//
// and its page shows where a value comes from with LinkedItem.
import { useEffect, useMemo, useState } from 'react'
import type { ReactNode } from 'react'
import { Icon } from '../../icons'
import { ApiError, api, errorText, useResource } from '../../lib/api'
import { msg, useI18n } from '../../lib/i18n'
import { Link, href } from '../../lib/router'
import { useMe } from '../../lib/session'
import { Field, SkeletonRows, toast, useConfirm } from '../../ui'
import { placeAddress, placeKinds, placeName } from '../platform/entries'
import { useWords } from '../platform/entry-words'
import { TypeMark, canSeeSecrets, hostOf, subtitle } from './shared'
import type { Collection, Item, ItemType, VaultLink } from './shared'

// linkReasons say why a place does not have its item's value (LinkView.reason).
const linkReasons: Record<string, string> = {
  maker: msg('whoever linked it has no working account or credential any more'),
  maker_item: msg('whoever linked it may not read the item any more'),
  maker_place: msg('whoever linked it may not change this place any more'),
  moved: msg('its address is not the one that was linked'),
  address: msg('the address in the item is another one now'),
  item_reprompt: msg('the item asks for a password each time'),
  item_field: msg('the item has no such field any more'),
  item_hidden: msg('the item keeps this field hidden now'),
  item_gone: msg('the item is not available'),
  refused: msg('the value was not accepted there'),
  unavailable: msg('it could not be reached'),
  relink: msg('it has to be linked again'),
}

// LinkState says that a place does not have its item's value, and why; nothing while it has.
export function LinkState({ link }: { link: VaultLink }) {
  const { t } = useI18n()
  if (link.state === 'current') return null
  const why = link.reason && linkReasons[link.reason]
  return (
    <span className="vault-link-state">
      <span className="state-pill" data-tone={why ? 'warning' : 'info'}>{why ? t('Not updated') : t('Updating')}</span>
      {why && <small>{t(why)}</small>}
    </span>
  )
}

// LinkedItem is the item a place's value comes from, by its name for who sees it.
export function LinkedItem({ link }: { link: VaultLink }) {
  const { t } = useI18n()
  return (
    <span className="vault-linked">
      <Icon name="key-round" size="xs" />
      {link.item_id ? <Link href={href('/vault/items/' + encodeURIComponent(link.item_id))}>{link.item_name}</Link> : <span>{t('Vault item')}</span>}
      <LinkState link={link} />
    </span>
  )
}

// placePage is the console's page of a place that keeps a credential: its object's, by the name the place's id begins
// with, or the settings' page that has the secret.
export function placePage(kind: string, place: string): string {
  const name = encodeURIComponent(place.split('/')[0])
  switch (kind) {
    case 'telnet': return href('/machines/' + name)
    case 'database': return href('/databases/' + name)
    case 'cluster': return href('/clusters/' + name)
    case 'channel': return href('/notifications/' + name)
  }
  if (place.startsWith('agent_secrets/')) return href('/self-healing')
  if (/^email_/.test(place)) return href('/settings/email')
  if (/^s3_/.test(place)) return href('/ssh-access')
  if (/^victoriametrics_/.test(place)) return href('/settings/storage')
  if (/^hibp_/.test(place)) return href('/vault/settings')
  // what the notification rules send with is among the channels (rule-channels.ts)
  if (/^feishu_webhook_/.test(place)) return href('/notifications/feishu_bot')
  if (/^feishu_/.test(place)) return href('/notifications/feishu_app')
  if (/^pushover_/.test(place)) return href('/notifications/pushover_rule')
  if (/^bark_/.test(place)) return href('/notifications/bark_rule')
  return href('/settings/general')
}

// UsedBy lists the places that take their credential from an item, with a button to unlink one for whoever may edit
// the item.
export function UsedBy({ links, edit, onChanged }: { links: VaultLink[]; edit: boolean; onChanged: () => void }) {
  const { t } = useI18n()
  const words = useWords()
  const [confirm, confirmDialog] = useConfirm()
  const nameOf = (l: VaultLink) => placeName(l.kind, l.name, words)
  const unlink = (l: VaultLink) => confirm({
    title: t('Unlink {name}?', { name: nameOf(l) }),
    consequence: t('It keeps the value it has now, and later changes of the item do not reach it.'),
    confirmLabel: t('Unlink'),
    run: async () => {
      await api.del('/vault/links/' + encodeURIComponent(l.id))
      toast(t('{name} unlinked', { name: nameOf(l) }))
      onChanged()
    },
  })
  return (
    <section className="vault-part">
      <header><h3>{t('Used by')}</h3></header>
      <ul className="vault-fields vault-used-by">
        {links.map(l => (
          <li key={l.id}>
            <span>
              <Link href={placePage(l.kind, l.place)}>{nameOf(l)}</Link>
              <small>{[t(placeKinds[l.kind] ?? l.kind), l.destination && placeAddress(l.destination, words)].filter(Boolean).join(' · ')}</small>
            </span>
            <LinkState link={l} />
            {edit && <button type="button" className="icon-button" onClick={() => unlink(l)} title={t('Unlink')} aria-label={t('Unlink {name}', { name: nameOf(l) })}><Icon name="x" size="xs" /></button>}
          </li>
        ))}
      </ul>
      {confirmDialog}
    </section>
  )
}

// WantedField is a field of the place that the item's own password or secret is not the usual one for.
export type WantedField = { to: string; label: string }

export type VaultChoice = {
  typed: boolean // the value is typed in the form's own fields
  linked: boolean // the link the place has stays as it is
  ready: boolean // nothing is left to choose
  body: { vault_item?: string; vault_fields?: Record<string, string>; destination?: string } // what the place's route takes for the item chosen; {} otherwise
  set: (v: Partial<Choice>) => void
  choice: Choice
  link?: VaultLink
}
type Choice = { mode: 'typed' | 'linked' | 'item'; item?: Item; fields: Record<string, string> }

// linkError is what a refused login says: when an item was chosen, the place that changed since the form opened may
// be another one now, and a second try sends the same.
export function linkError(err: unknown, from: VaultChoice): string {
  const changed = !!from.body.vault_item && err instanceof ApiError && ['database.changed', 'machine.changed'].includes(err.code)
  return errorText(changed ? new ApiError(err.status, 'vault.place_moved', '') : err)
}

// useVaultSource keeps where a form's value comes from: typed, the link the place has, or an item chosen now. wants
// are the fields asked for one by one, as a certificate and its key in two fields of an item. goes is where the form
// says the value is sent, as the place answered it, and none for a place that is new: Beacon refuses to send it
// anywhere else.
export function useVaultSource(link?: VaultLink, wants?: WantedField[], goes?: string): VaultChoice {
  const [choice, setChoice] = useState<Choice>({ mode: link ? 'linked' : 'typed', fields: {} })
  useEffect(() => { setChoice({ mode: link ? 'linked' : 'typed', fields: {} }) }, [link?.id]) // eslint-disable-line react-hooks/exhaustive-deps
  const { mode, item } = choice
  const fields = Object.fromEntries((wants ?? []).map(w => [w.to, choice.fields[w.to] ?? '']))
  return {
    typed: mode === 'typed', linked: mode === 'linked', choice, link,
    ready: mode !== 'item' || !!item && Object.values(fields).every(Boolean),
    body: mode === 'item' && item ? { vault_item: item.id, ...(wants?.length && { vault_fields: fields }), destination: goes } : {},
    set: v => setChoice(c => ({ ...c, ...v })),
  }
}

// VaultSource is a form's credential: the typed fields it is given, or the item it comes from. An item is offered to
// people alone, while the vault is open. types are the kinds of items that fit; id is the form's own, for the labels.
// With label all of it is one field of that name, help and error included, whose input is given bare and has the id.
export function VaultSource({ from, id, label, help, error, types, wants, disabled, children }: {
  from: VaultChoice
  id: string
  label?: string
  help?: ReactNode
  error?: string
  types: ItemType[]
  wants?: WantedField[] // as given to useVaultSource
  disabled?: boolean
  children: ReactNode
}) {
  const { t } = useI18n()
  const me = useMe()
  const open = me.features.vault && me.kind === 'person'
  const { mode, item } = from.choice
  const type = () => from.set({ mode: 'typed', item: undefined })
  const choose = () => from.set({ mode: 'item', item: undefined, fields: {} })
  const typing = mode === 'typed'
  const pick = id + '-item'
  const choosing = mode === 'item' && !item
  const source = mode === 'linked' ? from.link && <LinkedItem link={from.link} />
    : item ? <span className="vault-linked"><TypeMark type={item.type} /><span>{item.name}</span><small>{told(item)}</small></span>
      : <ItemPicker id={pick} types={types} named={!!wants?.length} onPick={picked => from.set({ item: picked })} />
  const change = disabled ? null : typing
    ? open && <button type="button" className="link-button vault-source-switch" onClick={choose}><Icon name="key-round" size="xs" />{t('Use vault item')}</button>
    : (
      <span className="vault-source-switch">
        {open && !choosing && <button type="button" className="link-button" onClick={choose}>{t('Change item')}</button>}
        <button type="button" className="link-button" onClick={type}>{t('Enter it here')}</button>
      </span>
    )
  const fields = item && wants && wants.length > 0 && <WantedFields id={id} item={item} wants={wants} value={from.choice.fields} onChange={fields => from.set({ fields })} />
  if (label) {
    return (
      <>
        <Field label={label} htmlFor={typing ? id : choosing ? pick : undefined} help={help} error={error}>{typing ? children : source}{change}</Field>
        {fields}
      </>
    )
  }
  if (typing) return <>{children}{change}</>
  return (
    <div className="vault-source">
      <Field label={t('Vault item')} htmlFor={choosing ? pick : undefined}>{source}</Field>
      {fields}
      {change}
    </div>
  )
}

// ItemPicker lists the items that can be linked: of a kind that fits, in a collection, whose secrets the person sees,
// and that do not ask for their password each time. named: its fields are asked for one by one, so that the item's own
// password or secret may be empty. It goes in a field, whose label is for id.
export function ItemPicker({ id, types, named = false, onPick }: { id: string; types: ItemType[]; named?: boolean; onPick: (item: Item) => void }) {
  const { t } = useI18n()
  const items = useResource<{ items: Item[] }>('/vault/items')
  const collections = useResource<{ collections: Collection[] }>('/vault/collections')
  const [query, setQuery] = useState('')
  const nameOf = useMemo(() => new Map((collections.data?.collections ?? []).map(c => [c.id, c.name])), [collections.data])
  const fit = (items.data?.items ?? []).filter(x => types.includes(x.type) && !x.owner && !x.reprompt && canSeeSecrets(x.permission) &&
    (named || x.type !== 'login' && x.type !== 'api' || !!x.summary.has_password))
  const q = query.trim().toLowerCase()
  const within = (x: Item) => x.collection_ids.map(c => nameOf.get(c)).filter(Boolean).join(', ')
  const shown = fit.filter(x => !q || [x.name, told(x), within(x)].some(s => s.toLowerCase().includes(q)))
  return (
    <div className="vault-picker">
      <label className="search-input-wrap">
        <Icon name="search" size="xs" />
        <input id={id} type="search" autoFocus value={query} placeholder={t('Search items')} aria-label={t('Search items')} onChange={e => setQuery(e.target.value)}
          onKeyDown={e => { if (e.key === 'Enter') { e.preventDefault(); if (shown.length === 1) onPick(shown[0]) } }} />
      </label>
      {items.error ? <p className="operation-error">{errorText(items.error)}</p> : !items.data ? <SkeletonRows rows={3} /> : (
        <ul aria-label={t('Items')}>
          {shown.map(x => (
            <li key={x.id}>
              <button type="button" onClick={() => onPick(x)}>
                <TypeMark type={x.type} /><span>{x.name}</span><small>{[told(x), within(x)].filter(Boolean).join(' · ')}</small>
              </button>
            </li>
          ))}
          {shown.length === 0 && <li className="muted-text">{fit.length ? t('No matches') : t(missing(types))}</li>}
        </ul>
      )}
    </div>
  )
}

// missing says what a collection has none of, as only an item of a collection can be linked.
const missing = (types: ItemType[]) => (types.length > 1 ? msg('No usable items in a collection')
  : types[0] === 'login' ? msg('No usable logins in a collection') : msg('No usable API credentials in a collection'))

// told is what tells an item from others of its name: for an API credential the server alone, if it names one.
const told = (x: Item) => (x.type === 'api' ? hostOf(x.summary.endpoint) : subtitle(x))

// WantedFields asks which of the item's fields goes to each of the place's.
function WantedFields({ id, item, wants, value, onChange }: {
  id: string; item: Item; wants: WantedField[]; value: Record<string, string>; onChange: (v: Record<string, string>) => void
}) {
  const { t } = useI18n()
  const detail = useResource<Item>('/vault/items/' + encodeURIComponent(item.id))
  const own = !item.summary.has_password ? [] : item.type === 'login' ? ['password'] : item.type === 'api' ? ['secret'] : []
  const names = [...own, ...(detail.data?.fields ?? []).filter(f => (f.type === 'hidden' || f.type === 'text') && f.name && !own.includes(f.name)).map(f => f.name)]
  const words: Record<string, string> = own.includes('password') ? { password: t('Password') } : { secret: t('Secret') }
  return (
    <>
      {wants.map(w => (
        <Field key={w.to} label={w.label} htmlFor={id + '-' + w.to}>
          <select id={id + '-' + w.to} required value={value[w.to] ?? ''} onChange={e => onChange({ ...value, [w.to]: e.target.value })}>
            <option value="">{t('Choose…')}</option>
            {names.map(n => <option key={n} value={n}>{words[n] ?? n}</option>)}
          </select>
        </Field>
      ))}
    </>
  )
}
