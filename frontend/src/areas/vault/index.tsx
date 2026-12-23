// Vault: the team's passwords, keys and service secrets (REST under /api/v1/vault). Items in
// Bitwarden's layout with their attachments, collections with their members and agents' grants, Send
// (with its public page, outside the console), emergency access, the generator, import, export, domain
// rules and the health reports.
import { api } from '../../lib/api'
import { msg } from '../../lib/i18n'
import { href } from '../../lib/router'
import type { Area } from '../../lib/router'
import type { Me } from '../../lib/session'
import { CollectionsPage } from './collections'
import { EmergencyAccessPage, EmergencyCount } from './emergency'
import { ItemsPage } from './items'
import { ReportsPage } from './reports'
import { PublicSendPage, SendsPage } from './send'
import { subtitle, typeOf } from './shared'
import type { Item } from './shared'
import { DomainRulesPage, ExportPage, GeneratorPage, ImportPage, SettingsPage } from './tools'

const person = (me: Me) => me.features.vault && me.kind === 'person'

export const vault: Area = {
  id: 'vault',
  nav: [
    { key: 'vault-items', label: msg('Items'), path: '/vault', icon: 'key-round', when: person },
    { key: 'vault-collections', label: msg('Collections'), path: '/vault/collections', icon: 'layers', when: person },
    { key: 'vault-sends', label: msg('Send'), path: '/vault/sends', icon: 'send', when: person },
    { key: 'vault-emergency', label: msg('Emergency access'), path: '/vault/emergency-access', icon: 'life-buoy', when: person, badge: EmergencyCount },
    { key: 'vault-generator', label: msg('Generator'), path: '/vault/tools/generator', icon: 'wand', when: person },
    { key: 'vault-domains', label: msg('Domain rules'), path: '/vault/tools/domains', icon: 'globe', when: person },
    { key: 'vault-export', label: msg('Export'), path: '/vault/tools/export', icon: 'download', when: person },
    { key: 'vault-settings', label: msg('Settings'), path: '/vault/settings', icon: 'settings', when: me => person(me) && me.role === 'owner' && me.features.settings },
    { key: 'vault-reports', label: msg('Reports'), path: '/vault/reports', icon: 'shield-check', when: person },
  ],
  unlisted: [
    { key: 'vault-import', label: msg('Import'), path: '/vault/tools/import', icon: 'upload', when: person },
  ],
  routes: [
    { path: '/send/:id', absolute: true, public: true, render: ({ params }) => <PublicSendPage id={params.id} /> },
    { path: '/vault', render: ({ query }) => <ItemsPage query={query} /> },
    { path: '/vault/items/:id', render: ({ params, query }) => <ItemsPage selected={params.id} query={query} /> },
    { path: '/vault/collections', render: () => <CollectionsPage /> },
    { path: '/vault/collections/:id', render: ({ params }) => <CollectionsPage selected={params.id} /> },
    { path: '/vault/sends', render: () => <SendsPage /> },
    { path: '/vault/sends/:id', render: ({ params }) => <SendsPage selected={params.id} /> },
    { path: '/vault/emergency-access', render: () => <EmergencyAccessPage /> },
    { path: '/vault/emergency-access/contacts/:id', render: ({ params }) => <EmergencyAccessPage contact={params.id} /> },
    { path: '/vault/emergency-access/:id', render: ({ params }) => <EmergencyAccessPage vault={params.id} /> },
    { path: '/vault/emergency-access/:id/items/:item', render: ({ params }) => <EmergencyAccessPage vault={params.id} item={params.item} /> },
    { path: '/vault/tools/generator', render: () => <GeneratorPage /> },
    { path: '/vault/tools/import', render: () => <ImportPage /> },
    { path: '/vault/tools/export', render: () => <ExportPage /> },
    { path: '/vault/tools/domains', render: () => <DomainRulesPage /> },
    { path: '/vault/settings', scope: 'accounts:write', render: () => <SettingsPage /> },
    { path: '/vault/reports', render: () => <ReportsPage /> },
    { path: '/vault/reports/:item', render: ({ params }) => <ReportsPage selected={params.item} /> },
  ],
  redirects: [
    { from: '/credentials', to: '/vault' },
    { from: '/vault/tools', to: '/vault/tools/generator' },
    { from: '/vault/tools/settings', to: '/vault/settings' },
    { from: '/settings/vault', to: '/vault/settings' },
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
