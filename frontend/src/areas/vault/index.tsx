// Vault: the team's passwords, keys and service secrets (REST under /api/v1/vault). Items in
// Bitwarden's layout with their attachments, collections with their members and agents' grants, Send
// (with its public page, outside the console), emergency access, the generator, import, export, domain
// rules and the health reports. Every page but the public Send page shows the lock screen in its place
// while the vault is locked (lock.tsx).
import type { ReactNode } from 'react'
import { api } from '../../lib/api'
import { msg } from '../../lib/i18n'
import { href } from '../../lib/router'
import type { Area } from '../../lib/router'
import type { Me } from '../../lib/session'
import { CollectionsPage } from './collections'
import { EmergencyAccessPage, EmergencyCount, EmergencyVaultPage } from './emergency'
import { ItemsPage } from './items'
import { VaultGate, VaultLockBadge } from './lock'
import { PublicSendPage, SendsPage } from './send'
import { subtitle, typeOf } from './shared'
import type { Item } from './shared'
import { DomainRulesPage, ExportPage, GeneratorPage, ImportPage, ReportsPage, SettingsPage } from './tools'

const person = (me: Me) => me.features.vault && me.kind === 'person'

// gated is a vault page behind the lock screen.
const gated = (page: ReactNode) => <VaultGate>{page}</VaultGate>

export const vault: Area = {
  id: 'vault',
  nav: [{
    group: 'vault',
    items: [
      { key: 'vault-items', label: msg('Items'), path: '/vault', icon: 'lock', when: person, badge: VaultLockBadge },
      { key: 'vault-collections', label: msg('Collections'), path: '/vault/collections', icon: 'layers', when: person },
      { key: 'vault-sends', label: msg('Send'), path: '/vault/sends', icon: 'send', when: person },
      { key: 'vault-emergency', label: msg('Emergency access'), path: '/vault/emergency-access', icon: 'life-buoy', when: person, badge: EmergencyCount },
      { key: 'vault-tools', label: msg('Tools'), path: '/vault/tools', icon: 'wand', when: person },
      { key: 'vault-reports', label: msg('Reports'), path: '/vault/reports', icon: 'shield-check', when: person },
    ],
  }],
  routes: [
    { path: '/send/:id', absolute: true, public: true, render: ({ params }) => <PublicSendPage id={params.id} /> },
    { path: '/vault', render: ({ query }) => gated(<ItemsPage query={query} />) },
    { path: '/vault/items/:id', render: ({ params, query }) => gated(<ItemsPage selected={params.id} query={query} />) },
    { path: '/vault/collections', render: () => gated(<CollectionsPage />) },
    { path: '/vault/collections/:id', render: ({ params }) => gated(<CollectionsPage selected={params.id} />) },
    { path: '/vault/sends', render: () => gated(<SendsPage />) },
    { path: '/vault/emergency-access', render: () => gated(<EmergencyAccessPage />) },
    { path: '/vault/emergency-access/:id', render: ({ params }) => gated(<EmergencyVaultPage id={params.id} />) },
    { path: '/vault/emergency-access/:id/items/:item', render: ({ params }) => gated(<EmergencyVaultPage id={params.id} selected={params.item} />) },
    { path: '/vault/tools/generator', render: () => gated(<GeneratorPage />) },
    { path: '/vault/tools/import', render: () => gated(<ImportPage />) },
    { path: '/vault/tools/export', render: () => gated(<ExportPage />) },
    { path: '/vault/tools/domains', render: () => gated(<DomainRulesPage />) },
    { path: '/vault/tools/settings', render: () => gated(<SettingsPage />) },
    { path: '/vault/reports', render: () => gated(<ReportsPage />) },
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
