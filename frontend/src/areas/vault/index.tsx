// Vault: credentials kept for the team. The page here is the older one until the vault area replaces
// it.
import { CredentialsView } from '../../identity-view'
import { legacy } from '../../legacy'
import { msg } from '../../lib/i18n'
import type { Area } from '../../lib/router'

export const vault: Area = {
  id: 'vault',
  nav: [{
    group: 'vault',
    items: [
      {
        key: 'credentials', label: msg('Credentials'), path: '/credentials', icon: 'shield',
        when: me => me.features.team_credentials && me.admin && me.kind === 'person',
      },
    ],
  }],
  routes: [
    { path: '/credentials', render: legacy(l => <CredentialsView key={l.session.language} csrf={l.csrf} t={l.t} />) },
  ],
}
