// Settings by name, for the console's search: each with its page, its group and its field there, which the form
// brings into sight (settings-form.tsx). The pages of the system's own are read from their table (settings.tsx);
// those of the functions are listed here, and settings-search.test.mjs holds them to their pages.

type T = (text: string) => string

export type Setting = {
  path: string // the page
  page: string; group: string; label: string // English, shown with t()
  field?: string // the setting's path in its form
  also?: string // another word people look for it by
}

// msg marks English text for the catalogue, as i18n.tsx's does, which the tests of this file cannot read.
const msg = (text: string) => text

const ssh = { path: '/ssh-access', page: msg('SSH access') }
const rules = { path: '/notification-rules', page: msg('Notification rules') }
const vault = { path: '/vault/settings', page: msg('Vault') }

export const functionSettings: Setting[] = [
  { ...rules, group: msg('Recipients'), label: msg('Recipients') },
  { ...rules, group: msg('Escalation'), label: msg('Critical alerts go to'), field: 'escalation.critical.channel' },
  { ...rules, group: msg('Escalation'), label: msg('Buzz recipients in Feishu after'), field: 'escalation.critical.buzz' },
  { ...rules, group: msg('Escalation'), label: msg('Send to Pushover after'), field: 'escalation.critical.pushover' },
  { ...rules, group: msg('Escalation'), label: msg('Send to Bark after'), field: 'escalation.critical.bark' },
  { ...rules, group: msg('Escalation'), label: msg('An acknowledgement holds for'), field: 'ack_ttl' },
  { ...ssh, group: msg('Address'), label: msg('Public address'), field: 'ssh.public_address' },
  { ...ssh, group: msg('Address'), label: msg('Addresses machines see'), field: 'ssh.source_addresses' },
  { ...ssh, group: msg('Connectivity check'), label: msg('Interval'), field: 'ssh.connectivity_check' },
  { ...ssh, group: msg('Connectivity check'), label: msg('Accounts to check'), field: 'ssh.connectivity_accounts' },
  { ...ssh, group: msg('Recordings'), label: msg('Keep sessions for'), field: 'ssh.keep', also: msg('Retention') },
  { ...ssh, group: msg('Recordings'), label: msg('Recordings go to'), field: 'ssh.recordings' },
  { ...vault, group: msg('Reports'), label: msg('Have I Been Pwned API key') },
  { ...vault, group: msg('Size limits'), label: msg('Largest attachment (MiB)') },
  { ...vault, group: msg('Size limits'), label: msg('Largest file Send (MiB)') },
  { ...vault, group: msg('Size limits'), label: msg('Attachments per vault (MiB)') },
  { ...vault, group: msg('Allowed API hosts'), label: msg('Allowed API hosts') },
  { ...vault, group: msg('Vault admins'), label: msg('Vault admins') },
]

// settingsFor are the settings whose name, or whose group's, has query in it, in the reader's language or in English.
export function settingsFor(query: string, settings: Setting[], t: T): Setting[] {
  const q = query.trim().toLowerCase()
  if (!q) return []
  const has = (text?: string) => !!text && (text.toLowerCase().includes(q) || t(text).toLowerCase().includes(q))
  return settings.filter(s => has(s.label) || has(s.group) || has(s.also))
}
