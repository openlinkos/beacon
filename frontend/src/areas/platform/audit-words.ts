// What an entry of the operation log records, in words, by its action: for the log and its filter, and an agent's runs.
// The action itself stays in the API, for agents and scripts. Two programs read the tables here by their names:
// internal/i18n/audit_test.go, that no action is without words, and docs/.vitepress/reference/api.ts, for the reference.
import { msg } from '../../lib/i18n'
import { vaultActionWords } from '../vault/items'

// auditWords are those of every action but the vault's and a session's.
export const auditWords: Record<string, string> = {
  // people and sign-in
  console_sign_in: msg('Signed in to the console'), console_sign_out: msg('Signed out of the console'),
  setup_link: msg('Setup link made'), setup: msg('First owner made'), user_join: msg('Joined with an invitation'),
  user_invite: msg('Invitation made'), user_invite_withdraw: msg('Invitation withdrawn'),
  user_reset_link: msg('Password reset link made'), user_reset_withdraw: msg('Password reset link withdrawn'),
  user_reset: msg('Password reset'), user_password: msg('Password changed'), user_profile: msg('Display name changed'),
  user_update: msg('Account changed'), user_role: msg('Role changed'), user_enable: msg('Account enabled'),
  user_disable: msg('Account disabled'), user_delete: msg('Account removed'), name_forget: msg('Leftovers deleted'), user_sessions_end: msg('Console sign-ins ended'),
  user_email: msg('Email address changed'), user_email_confirm: msg('Email address confirmed'), preferences: msg('Preferences changed'),
  two_factor_enable: msg('Two-factor sign-in turned on'), two_factor_replace: msg('Authenticator replaced'),
  two_factor_disable: msg('Two-factor sign-in turned off'), two_factor_recovery_codes: msg('Recovery codes made'),
  two_factor_email_enable: msg('Email codes turned on'), two_factor_email_disable: msg('Email codes turned off'),
  two_factor_reset: msg('Second factors reset'), webauthn_add: msg('Passkey added'), webauthn_remove: msg('Passkey removed'),
  remembered_device_add: msg('Device remembered'), remembered_device_remove: msg('Remembered device forgotten'),
  extension_connect: msg('Browser extension connected'), extension_disconnect: msg('Browser extension disconnected'),
  mail_test: msg('Test email sent'), group_create: msg('Group made'), group_delete: msg('Group removed'), group_update: msg('Group changed'),
  group_member_add: msg('Group member added'), group_member_remove: msg('Group member removed'),
  // tokens and enrolment
  create_token: msg('Token made'), revoke_token: msg('Token revoked'), token_renew: msg('Token renewed'), token_lifetime: msg('Token expiry changed'), token_claim: msg('Token claimed'),
  token_machines: msg('Token\'s machines changed'), token_ssh_key_add: msg('SSH key added to a token'), token_ssh_key_remove: msg('SSH key removed from a token'),
  enroll: msg('Enrolled for the gateway'), enroll_rotate: msg('Enrolled again with a new token'),
  push_token: msg('Push token made'), push_token_rotate: msg('Push token replaced'),
  // settings and configuration
  'settings.update': msg('Settings changed'), config_import: msg('Configuration imported'), config_put: msg('Configuration changed'),
  config_delete: msg('Configuration item removed'), config_revert: msg('Configuration reverted'), config_migrate: msg('Configuration migrated'),
  monitor_clear_stats: msg('Monitor\'s statistics cleared'), drill: msg('Drill'), migrate: msg('Database migrated'),
  // machines and the SSH channel
  machine_add: msg('Machine added'), machine_remove: msg('Machine removed'), machine_update: msg('Machine changed'),
  machine_restore: msg('Machine restored'), machine_import: msg('Machines imported'), machine_setup: msg('Machine set up'),
  machine_host_key: msg('Host key pinned'), machine_host_key_refused: msg('Host key refused'), machine_connector: msg('Connector key set'),
  machine_ssh_check: msg('SSH checked'), machine_login_set: msg('Device login set'), machine_login_clear: msg('Device login cleared'),
  machine_group_add: msg('Machine group made'), machine_group_update: msg('Machine group changed'), machine_group_remove: msg('Machine group removed'),
  account_template_add: msg('Account template made'), account_template_update: msg('Account template changed'),
  account_template_remove: msg('Account template removed'), account_template_apply: msg('Account template applied'),
  access_rule_add: msg('Access rule made'), access_rule_update: msg('Access rule changed'), access_rule_remove: msg('Access rule removed'),
  access_rule_migrate: msg('Access rules migrated'), machine_access_migrate: msg('Machine access migrated'), machine_access_end: msg('Machine access ended'),
  command_rules_remove: msg('Command rules removed'), ssh_pause: msg('SSH access paused'), ssh_resume: msg('SSH access resumed'),
  ssh_refused: msg('SSH connection refused'), ssh_share: msg('Session shared'), ssh_share_join: msg('Joined a shared session'),
  ssh_share_leave: msg('Left a shared session'), ssh_share_remove: msg('Removed from a shared session'), ssh_share_end: msg('Session sharing ended'),
  ssh_terminate: msg('Session ended'), connection_token_create: msg('Connection token made'), connection_token_revoke: msg('Connection token revoked'),
  connection_token_use: msg('Connection token used'), ssh_key_add: msg('SSH key added'), ssh_key_remove: msg('SSH key removed'),
  kube_request: msg('Kubernetes request'),
  job_start: msg('Run started'), job_stop: msg('Run stopped'), job_send_file: msg('File sent to machines'),
  job_schedule_add: msg('Job saved'), job_schedule_update: msg('Job changed'), job_schedule_remove: msg('Job removed'),
  job_schedule_refused: msg('Job refused'),
  collector_install: msg('Collector installation started'), collector_remove: msg('Collector removal started'),
  collector_installed: msg('Collector installed'), collector_removed: msg('Collector removed'),
  collection_set: msg('Collection configuration changed'), collection_remove: msg('Collection configuration removed'),
  // databases and clusters
  database_add: msg('Database added'), database_replace: msg('Database replaced'), database_update: msg('Database changed'),
  database_remove: msg('Database removed'), database_login_set: msg('Database login set'), database_login_clear: msg('Database login cleared'),
  database_check: msg('Database checked'), cluster_add: msg('Cluster added'), cluster_replace: msg('Cluster replaced'),
  cluster_update: msg('Cluster changed'), cluster_remove: msg('Cluster removed'), cluster_check: msg('Cluster checked'),
  kube_credential_issue: msg('kubeconfig issued'),
  // alerts, maintenance and notifications
  ack: msg('Acknowledged'), takeover: msg('Alert taken over'), note: msg('Acknowledged with a note'), silence: msg('Silenced'),
  expire_silence: msg('Silence ended'), add_note: msg('Note'), raise_alert: msg('Alert raised'), end_alert: msg('Raised alert ended'), probe_now: msg('Checked again'), wake_agent: msg('Healing rule called'), healing_not_run: msg('Healing rule not run'),
  report_agent_run: msg('Agent run reported'), notify_people: msg('People notified'), pushover_cancel: msg('Pushover emergency cancelled'),
  maintenance: msg('Maintenance set'), maintenance_update: msg('Maintenance changed'), end_maintenance: msg('Maintenance ended'), timeline_export: msg('Records exported'), alert_export: msg('Alert exported'),
  create_page_link: msg('Share link made'), revoke_page_links: msg('Share links revoked'),
  channel_add: msg('Notification channel added'), channel_change: msg('Notification channel changed'),
  channel_remove: msg('Notification channel removed'), channel_test: msg('Notification channel tested'),
  feishu_app_start: msg('Feishu app creation started'), feishu_app_stop: msg('Feishu app creation ended'),
  channel_give_up: msg('Notification given up'), mail_give_up: msg('Email given up'),
  // agents and apps
  agent_create: msg('Agent made'), agent_update: msg('Agent changed'), agent_delete: msg('Agent removed'),
  agent_disable: msg('Agent disabled'), agent_enable: msg('Agent enabled'),
  agent_callback_set: msg('Activity callback set'), agent_callback_remove: msg('Activity callback removed'),
  agent_callback_test: msg('Activity callback tested'), agent_callback_failed: msg('Activity callback failing'),
  agent_token: msg('Agent token issued'), input_request: msg('Input requested'), input_fill: msg('Input filled in'), input_decline: msg('Input declined'), agent_hook_test: msg('Healing rule tested'),
  oauth_allow: msg('App allowed to sign in'), oauth_deny: msg('App sign-in refused'), oauth_revoke: msg('App sign-in revoked'),
  oauth_token_revoke: msg('App token revoked'), oauth_replay: msg('App sign-in revoked for a reused code'),
}

// vaultWords say what was done in the vault: to an item (vaultActionWords), and to the rest of it.
export const vaultWords: Record<string, string> = {
  ...vaultActionWords,
  'vault.item.purge': msg('Deleted for good'), 'vault.collection.create': msg('Collection made'),
  'vault.collection.update': msg('Collection changed'), 'vault.collection.delete': msg('Collection removed'),
  'vault.folder.create': msg('Folder made'), 'vault.folder.rename': msg('Folder renamed'), 'vault.folder.delete': msg('Folder removed'),
  'vault.grant.create': msg('Agent access given'), 'vault.grant.revoke': msg('Agent access ended'), 'vault.send.create': msg('Send made'),
  'vault.send.update': msg('Send changed'), 'vault.send.delete': msg('Send removed'), 'vault.send.access': msg('Send opened'),
  'vault.send.upload': msg('Send file uploaded'), 'vault.emergency.invite': msg('Emergency contact added'),
  'vault.emergency.remove': msg('Emergency contact removed'), 'vault.emergency.accept': msg('Emergency access accepted'),
  'vault.emergency.request': msg('Emergency access requested'), 'vault.emergency.approve': msg('Emergency access approved'),
  'vault.emergency.auto_approve': msg('Emergency access approved after the wait'), 'vault.emergency.reject': msg('Emergency access refused'),
  'vault.emergency.revoke': msg('Emergency access withdrawn'), 'vault.emergency.update': msg('Emergency access changed'),
  'vault.emergency.view': msg('Read through emergency access'), 'vault.emergency.takeover': msg('Vault taken over'),
  'vault.export': msg('Items exported'), 'vault.import': msg('Items imported'), 'vault.generate.alias': msg('Email alias made'),
  'vault.names_found': msg('Items older than the account'), 'vault.preferences': msg('Vault preferences changed'), 'vault.migrate': msg('Vault migrated'), 'vault.purge': msg('Old trash deleted'),
  'vault.report.breaches': msg('Breaches checked'), 'vault.report.exposed': msg('Exposed passwords checked'),
}

// sessionWords are those of what the bastion's lists hold: the log has these actions only when asked for by name.
const sessionWords: [RegExp, string][] = [
  [/^(ssh|telnet|kube)_exec$/, msg('Command')], [/^ssh_(file|sftp)$/, msg('File')], [/^kube_/, msg('Kubernetes')], [/^(ssh_(shell|subsystem|forward)|telnet_shell|database_session)$/, msg('Session')],
]

// auditText says what an entry records, by its action; '' for an action that has no words.
export function auditText(t: (s: string) => string, action: string): string {
  if (auditWords[action]) return t(auditWords[action])
  if (vaultWords[action]) return t('Vault') + ' · ' + t(vaultWords[action])
  const word = sessionWords.find(([re]) => re.test(action))?.[1]
  return word ? t(word) : ''
}

// auditActions are the actions with words of their own, for the log's filter.
export const auditActions = [...Object.keys(auditWords), ...Object.keys(vaultWords)]
