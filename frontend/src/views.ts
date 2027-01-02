// The console's menu, in one place: what the bar holds (the three functions, then what an administrator
// looks after) and the pages of each, listed beside the page, those that belong together one after another.
// Pages are named by their navigation item's key.
import { msg } from './lib/i18n'

// A part of a function's pages stands under a name of its own (label) where the product it is modelled on gives
// it one: JumpServer's job centre and session audit, Bitwarden's tools.
type Part = { label?: string; pages: string[] }
export type PageGroup = { key: string; label: string; parts: Part[] }

export const functions: PageGroup[] = [
  {
    key: 'monitoring', label: msg('Monitoring'), parts: [
      { pages: ['monitors', 'dashboards', 'metrics-query', 'status-pages'] },
      { pages: ['alerts', 'alert-rules', 'silences', 'inhibit-rules', 'maintenance', 'security-events'] },
      { pages: ['self-healing', 'notification-rules', 'notifications'] },
      { pages: ['locations', 'docker-hosts'] },
    ],
  },
  {
    key: 'bastion', label: msg('Bastion'), parts: [
      { pages: ['machines', 'clusters', 'databases'] },
      { label: msg('Job centre'), pages: ['quick-command', 'send-file', 'saved-jobs', 'job-runs'] },
      { label: msg('Session audit'), pages: ['sessions', 'commands', 'file-transfers'] },
      { pages: ['access-rules', 'ssh-access'] },
    ],
  },
  { key: 'vault', label: msg('Vault'), parts: [{ pages: ['vault-items', 'vault-sends'] }, { label: msg('Tools'), pages: ['vault-generator', 'vault-reports'] }, { pages: ['vault-credentials', 'vault-settings'] }] },
]

export const administration: PageGroup[] = [
  { key: 'users', label: msg('User management'), parts: [{ pages: ['people', 'groups'] }, { pages: ['agents', 'tokens'] }, { pages: ['access-requests'] }] },
  { key: 'logs', label: msg('Audits'), parts: [{ pages: ['audit', 'sign-ins', 'changes'] }] },
  { key: 'system', label: msg('System settings'), parts: [{ pages: ['settings-general', 'settings-security', 'settings-email', 'settings-storage'] }] },
]

// personal is a person's own, behind their initial at the end of the bar.
export const personal: PageGroup = { key: 'personal', label: msg('Personal settings'), parts: [{ pages: ['account'] }, { pages: ['vault-domains', 'vault-emergency', 'vault-export'] }, { pages: ['mcp', 'api'] }] }
