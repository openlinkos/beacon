// Vault: the team's passwords, keys and service secrets. Its pages arrive with the vault's console.
import type { Area } from '../../lib/router'

export const vault: Area = {
  id: 'vault',
  nav: [],
  routes: [],
  redirects: [{ from: '/credentials', to: '/vault' }],
}
