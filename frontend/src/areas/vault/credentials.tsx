// System credentials: every login, token and secret Beacon keeps for its own use (GET /api/v1/vault/credentials), in
// the places the person may change: whether it was typed or comes from a vault item, who gave it and when, never what
// it is. A row opens the place's page, where it is changed or linked.
import { useState } from 'react'
import { errorText, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { navigate } from '../../lib/router'
import { Counts, DataTable, EmptyState, Moment, PageHeader, Who } from '../../ui'
import type { Column, Count } from '../../ui'
import { placeAddress, placeKinds, placeName } from '../platform/entries'
import { useWords } from '../platform/entry-words'
import { LinkedItem, placePage } from './link'
import type { VaultLink } from './shared'

type Credential = { kind: string; place: string; name: string; destination?: string; set_by?: string; set_at?: string; link?: VaultLink }

const at = (c: Credential) => c.link?.pushed_at ?? c.set_at ?? ''

export function CredentialsPage() {
  const { t } = useI18n()
  const words = useWords()
  const list = useResource<{ credentials: Credential[] }>('/vault/credentials')
  const [only, setOnly] = useState('')
  const all = list.data?.credentials
  const shown = (key: string) => all?.filter(c => !key || (key === 'typed' ? !c.link : key === 'behind' ? c.link?.state === 'behind' : !!c.link))
  const counts: Count[] = [
    { key: 'linked', label: t('Vault item'), count: shown('linked')?.length, icon: 'key-round' },
    { key: 'typed', label: t('Entered by hand'), count: shown('typed')?.length, icon: 'edit' },
    { key: 'behind', label: t('Not updated'), count: shown('behind')?.length, tone: 'warning', icon: 'triangle-alert' },
  ]
  const nameOf = (c: Credential) => placeName(c.kind, c.name, words)
  const goes = (c: Credential) => c.destination && placeAddress(c.destination, words)
  const kindOf = (c: Credential) => t(placeKinds[c.kind] ?? c.kind)
  const columns: Column<Credential>[] = [
    {
      key: 'name', header: t('Name'), primary: true, value: c => nameOf(c) + ' ' + (goes(c) ?? ''),
      render: c => <span className="vault-name-text"><span className="vault-name-line"><strong>{nameOf(c)}</strong></span>{c.destination && <small>{goes(c)}</small>}</span>,
    },
    { key: 'kind', header: t('Kind'), value: kindOf },
    { key: 'source', header: t('Source'), keep: true, value: c => (c.link ? c.link.item_name || t('Vault item') : t('Entered by hand')), render: c => (c.link ? <LinkedItem link={c.link} /> : t('Entered by hand')) },
    { key: 'set_by', header: t('Changed by'), phone: false, render: c => (c.set_by ? <Who name={c.set_by} /> : '–') },
    { key: 'set_at', header: t('Updated'), value: at, render: c => (at(c) ? <Moment at={at(c)} /> : '–') },
  ]
  return (
    <div className="page-stack">
      <PageHeader title={t('System credentials')} />
      <Counts label={t('Source')} items={counts} value={only} onChange={setOnly} />
      <DataTable label={t('System credentials')} rows={shown(only)} loading={list.loading && !all} error={list.error && errorText(list.error)} columns={columns} rowKey={c => c.kind + ' ' + c.place}
        onRowClick={c => navigate(placePage(c.kind, c.place))} empty={only ? <EmptyState icon="search" title={t('No matches')} /> : <EmptyState icon="key-round" title={t('No system credentials')} />} />
    </div>
  )
}
