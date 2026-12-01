// Vault: the team's passwords, keys and service secrets (REST under /api/v1/vault). Items in
// Bitwarden's layout with their attachments, collections with their members and agents' grants, Send
// (with its public page, outside the console), emergency access, the generator, import, export and the
// health reports.
import { api } from '../../lib/api'
import { msg } from '../../lib/i18n'
import { href } from '../../lib/router'
import type { Area } from '../../lib/router'
import type { Me } from '../../lib/session'
import { CollectionsPage } from './collections'
import { EmergencyAccessPage, EmergencyCount, EmergencyVaultPage } from './emergency'
import { ItemsPage } from './items'
import { PublicSendPage, SendsPage } from './send'
import { subtitle, typeOf } from './shared'
import type { Item } from './shared'
import { ExportPage, GeneratorPage, ImportPage, ReportsPage, SettingsPage } from './tools'

const person = (me: Me) => me.features.vault && me.kind === 'person'

export const vault: Area = {
  id: 'vault',
  nav: [{
    group: 'vault',
    items: [
      { key: 'vault-items', label: msg('Items'), path: '/vault', icon: 'lock', when: person },
      { key: 'vault-collections', label: msg('Collections'), path: '/vault/collections', icon: 'layers', when: person },
      { key: 'vault-sends', label: msg('Send'), path: '/vault/sends', icon: 'send', when: person },
      { key: 'vault-emergency', label: msg('Emergency access'), path: '/vault/emergency-access', icon: 'life-buoy', when: person, badge: EmergencyCount },
      { key: 'vault-tools', label: msg('Tools'), path: '/vault/tools', icon: 'wand', when: person },
      { key: 'vault-reports', label: msg('Reports'), path: '/vault/reports', icon: 'shield-check', when: person },
    ],
  }],
  routes: [
    { path: '/send/:id', absolute: true, public: true, render: ({ params }) => <PublicSendPage id={params.id} /> },
    { path: '/vault', render: ({ query }) => <ItemsPage query={query} /> },
    { path: '/vault/items/:id', render: ({ params, query }) => <ItemsPage selected={params.id} query={query} /> },
    { path: '/vault/collections', render: () => <CollectionsPage /> },
    { path: '/vault/collections/:id', render: ({ params }) => <CollectionsPage selected={params.id} /> },
    { path: '/vault/sends', render: () => <SendsPage /> },
    { path: '/vault/emergency-access', render: () => <EmergencyAccessPage /> },
    { path: '/vault/emergency-access/:id', render: ({ params }) => <EmergencyVaultPage id={params.id} /> },
    { path: '/vault/emergency-access/:id/items/:item', render: ({ params }) => <EmergencyVaultPage id={params.id} selected={params.item} /> },
    { path: '/vault/tools/generator', render: () => <GeneratorPage /> },
    { path: '/vault/tools/import', render: () => <ImportPage /> },
    { path: '/vault/tools/export', render: () => <ExportPage /> },
    { path: '/vault/tools/settings', render: () => <SettingsPage /> },
    { path: '/vault/reports', render: () => <ReportsPage /> },
  ],
  redirects: [
    { from: '/credentials', to: '/vault' },
    { from: '/vault/tools', to: '/vault/tools/generator' },
    { from: '/vault/generator', to: '/vault/tools/generator' },
    { from: '/vault/import', to: '/vault/tools/import' },
    { from: '/vault/export', to: '/vault/tools/export' },
  ],
  palette: [{
    id: 'vault-items',
    minQuery: 2,
    search: async (q, { t, signal }) => (await api.get<{ items: Item[] }>('/vault/items', { signal, query: { search: q } })).items
      .slice(0, 12)
      .map(item => ({
        id: item.id, label: item.name, sub: subtitle(item) || t(typeOf(item.type).label), group: t('Vault items'),
        icon: typeOf(item.type).icon, href: href('/vault/items/' + encodeURIComponent(item.id)),
      })),
  }],
}
