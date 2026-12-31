// What an entry of the operation log says to a person: the name of its object and its detail in the person's
// language, without the ids the record keeps (GET /audit gives an object that is only an id its target_name, where
// the reader may know it; for others the detail begins with the name). The entry itself is unfolded under its row.

export type AuditEntry = {
  seq: number; time: string; actor: string; via: string; action: string; target?: string; target_name?: string; detail?: string; run?: string; reason?: string
}

export type Words = {
  t: (text: string, vars?: Record<string, string | number>) => string
  role: (role: string) => string // a role or an agent's preset
  scope: (scope: string) => string
  part: (kind: string) => string // a kind of the monitoring configuration's parts
  time: (iso: string) => string // a moment, or a day
  duration: (ms: number) => string
  bytes: (n: number) => string
  fault: (text: string) => string // what went wrong, as Beacon's server says it
  why: (reason: string) => string // why a healing rule did not run, by its code
  field: (name: string) => string // a notification channel's setting, by its name
}

type Said = { name: string; detail: string }
type Values = Record<string, string>
type Say = string | ((v: Values, w: Words) => string | Said)

// msg marks English text for the catalogue, as i18n.tsx's does.
const msg = (text: string) => text

const wide = (...parts: (string | false | undefined)[]) => parts.filter(Boolean).join(' · ')
const changed = (what: string, a: string, b: string) => a !== b && `${what} ${a || '–'} → ${b || '–'}`

// ofRules are the channels the notification rules send with, one of each, named after what they are.
const ofRules = ['feishu_app', 'feishu_group_bot', 'pushover', 'bark']

// How Beacon writes a detail (internal/PACKAGE: the actions), and what it says here. A text is one literal of the Go
// code, or several added to each other, those after ? only now and then: {name} stands for a value, and what kind of
// value by its name (kinds, below). TestEntryWordingsAreTheServers holds each text against the Go code, so every one
// stands on a line of its own. The names that begin with a dot are parts of other details. The first that fits is taken.
const wordings: [string, string[], Say][] = [
  // sessions
  ['sshgate: ssh_share', ['{id} ({who}): share {id} with {whom}, to {do}, until {time}'], (v, w) => w.t('{who}\'s session, shared with {whom} to {do} until {time}', { ...v, whom: part('.with', v.whom, w), do: part('.mode', v.do, w) })],
  ['sshgate: ssh_share_join', ['{id} ({who}): through share {id}, to {do}', '? (the share allows typing; their access does not: {why})'], (v, w) => wide(w.t('{who}\'s session, to {do}', { who: v.who, do: part('.mode', v.do, w) }), v.why && w.t('their access allows no typing'))],
  ['sshgate: ssh_share_leave', ['{id} ({who}): {how}'], (v, w) => wide(w.t('{who}\'s session', v), v.how !== 'left' && part('.left', v.how, w))],
  ['sshgate: ssh_share_end', ['{id} ({who}): share {id} with {whom} expired'], (v, w) => wide(w.t('{who}\'s session, shared with {whom}', { who: v.who, whom: part('.with', v.whom, w) }), w.t('Expired'))],
  ['sshgate: ssh_share_end', ['{id} ({who}): share {id} with {whom}'], (v, w) => w.t('{who}\'s session, shared with {whom}', { who: v.who, whom: part('.with', v.whom, w) })],
  ['sshgate: ssh_share_remove', ['{id} ({who}): removed {whom}'], msg('{whom}, from {who}\'s session')],
  ['sshgate: ssh_terminate', ['{id} ({who}): {text}'], (v, w) => wide(w.t('{who}\'s session', v), v.text)],
  ['sshgate: .with', ['a link'], msg('a link')],
  ['sshgate: .mode', ['watch and type'], msg('watch and type')],
  ['sshgate: .mode', ['watch'], msg('watch')],
  ['sshgate: .left', ['left: the share ended'], msg('the share ended')],
  ['sshgate: .left', ['left: the share expired'], msg('the share expired')],
  ['sshgate: .left', ['left: their access to the machine ended'], msg('their access to the machine ended')],
  ['sshgate: ssh_refused', ['{why}; {count} more not recorded'], (v, w) => wide(part('ssh_refused', v.why, w), w.t('{count} more not recorded', v))],
  ['sshgate: ssh_refused', ['{why} (not a machine name)'], (_, w) => w.t('Not a machine name')],
  ['sshgate: ssh_refused', ['paused'], msg('SSH access is paused')],
  ['sshgate: ssh_refused', ['standby'], msg('A standby instance')],
  ['sshgate: ssh_refused', ['no such machine'], msg('No such machine')],
  ['sshgate: ssh_refused', ['machine changed'], msg('The machine changed')],
  ['sshgate: ssh_refused', ['evidence unavailable'], msg('No recording can be made')],
  ['sshgate: ssh_refused', ['a Telnet device'], msg('A Telnet device')],
  ['sshgate: ssh_refused', ['not permitted'], msg('Not permitted')],
  ['sshgate: ssh_refused', ['refused'], msg('Refused')],
  ['sshgate: connection_token_create', ['{target}: connection token {id}, until {time}, at most {count} sign-ins'], (v, w) => wide(v.target, w.t('Until {when}', { when: v.time }), w.t('at most {count} sign-ins', v))],
  ['sshgate: connection_token_revoke', ['{target}: connection token {id}, after {used} of {count} sign-ins'], (v, w) => wide(v.target, w.t('{used} of {count} sign-ins used', v))],
  ['sshgate: connection_token_use', ['{target}: connection token {id}, sign-in {used} of {count}, from {address}'], (v, w) => wide(v.target, w.t('{used} of {count} sign-ins used', v), v.address)],

  // machines
  ['sshgate: machine_ssh_check', ['{id} started as {account}'], (v, w) => wide(w.t('Account {name}', { name: v.account }), w.t('check started'))],
  ['sshgate: machine_ssh_check', ['{id} {status} as {account}'], (v, w) => wide(w.t('Account {name}', { name: v.account }), part('.status', v.status, w))],
  ['sshgate: database_check', ['{id} account {account}: started'], (v, w) => wide(w.t('Account {name}', { name: v.account }), w.t('check started'))],
  ['sshgate: database_check', ['{id} account {account}: {status}'], (v, w) => wide(w.t('Account {name}', { name: v.account }), part('.status', v.status, w))],
  ['sshgate: .status', ['ready'], msg('Ready')],
  ['sshgate: .status', ['connector_disconnected'], msg('Connector offline')],
  ['sshgate: .status', ['connector_busy'], msg('Connector busy')],
  ['sshgate: .status', ['connector_forward_failed'], msg('Forward failed')],
  ['sshgate: .status', ['gateway_unreachable'], msg('Gateway unreachable')],
  ['sshgate: .status', ['gateway_host_key_mismatch'], msg('Gateway key changed')],
  ['sshgate: .status', ['gateway_refused'], msg('Gateway refused')],
  ['sshgate: .status', ['gateway_forward_failed'], msg('Gateway forward failed')],
  ['sshgate: .status', ['unreachable'], msg('Unreachable')],
  ['sshgate: .status', ['host_key_unavailable'], msg('No host key')],
  ['sshgate: .status', ['host_key_mismatch'], msg('Host key changed')],
  ['sshgate: .status', ['handshake_failed'], msg('Handshake failed')],
  ['sshgate: .status', ['authentication_incomplete'], msg('Login failed')],
  ['sshgate: .status', ['authentication_skipped'], msg('No certificate used')],
  ['sshgate: .status', ['timed_out'], msg('Timed out')],
  ['sshgate: .status', ['telnet_silent'], msg('No answer')],
  ['sshgate: .status', ['telnet_closed'], msg('Closed at once')],
  ['sshgate: .status', ['no_login'], msg('No login')],
  ['sshgate: .status', ['tls_failed'], msg('TLS failed')],
  ['sshgate: .status', ['login_refused'], msg('Login failed')],
  ['sshgate: .status', ['protocol_error'], msg('Protocol error')],
  ['sshgate: .status', ['interrupted'], msg('Interrupted')],
  ['sshgate: machine_add', ['connector {fp} {fp}'], msg('Connector')],
  ['sshgate: machine_add', ['{address}', '? over Telnet', '? through the gateway {gateway}'], (v, w) => wide(v.address, v.$1 && 'Telnet', v.gateway && w.t('via {name}', { name: v.gateway }))],
  ['sshgate: machine_setup', ['ran Beacon\'s setup script as {account}', '? with sudo', '?, failed'], (v, w) => wide(w.t('Account {name}', { name: v.account }), v.$1 && 'sudo', v.$2 && w.t('Failed'))],
  ['sshgate: machine_import', ['{count} rows: {added} added, {failed} failed, {left} with problems left out'], msg('{count} rows, {added} added, {failed} failed, {left} left out')],
  ['sshgate: machine_login_set database_login_set', ['account {account}: {what}'], (v, w) => wide(w.t('Account {name}', { name: v.account }), parts('.login', v.what, w))],
  ['sshgate: machine_login_clear database_login_clear', ['account {account}'], (v, w) => w.t('Account {name}', { name: v.account })],
  ['store: machine_login_clear database_login_clear', ['kept logins forgotten ({name} was registered again with another host key)'], msg('{name} was registered again with another host key')],
  ['store: machine_login_clear database_login_clear', ['kept logins forgotten ({name} was removed and registered again)'], msg('{name} was removed and registered again')],
  ['sshgate: .login', ['kept a login'], msg('login kept')],
  ['sshgate: .login', ['user name changed'], msg('user name changed')],
  ['sshgate: .login', ['password changed'], msg('password changed')],
  ['sshgate: .login', ['kept as it was'], msg('unchanged')],
  ['sshgate: .login', ['linked to a vault item'], msg('linked to a vault item')],
  ['sshgate: .login', ['updated from its vault item'], msg('updated from its vault item')],
  ['store: machine_restore machine_update', ['restored version {a} as {b}'], (v, w) => changed(w.t('Version'), v.a, v.b) || ''],
  ['store: machine_restore machine_update', ['version {n}; note {quoted1} -> {quoted2}; critical {c1} -> {c2}; user {u1} -> {u2}', '?; accounts {a1} -> {a2}', '?; groups {g1} -> {g2}', '?; labels {l1} -> {l2}', '?; platform {p1} -> {p2}', '?; databases {d1} -> {d2}', '?; gateway {w1} -> {w2}', '?; kept logins forgotten (the route changed)'], (v, w) => wide(
    changed(w.t('Note'), v.quoted1, v.quoted2), changed(w.t('Core'), yes(v.c1, w), yes(v.c2, w)), changed(w.t('Default account'), v.u1, v.u2),
    changed(w.t('Accounts'), v.a1, v.a2), changed(w.t('Machine group'), v.g1, v.g2), changed(w.t('Labels'), v.l1, v.l2), changed(w.t('Platform'), v.p1, v.p2),
    changed(w.t('Databases'), v.d1, v.d2), changed(w.t('Gateway'), none(v.w1), none(v.w2)), v.$7 && w.t('kept logins deleted'))],
  ['store: machine_group_remove', ['{count} machines left it'], msg('{count} machines left it')],
  ['store: machine_access_end', ['access ended to {machines}', '?; now {access}'], (v, w) => wide(v.machines, v.access && w.t('now {what}', { what: access(v.access, w) }))],
  ['store: .access', ['every machine'], msg('All machines, clusters and databases')],
  ['store: .access', ['everything'], msg('All machines, clusters and databases')],
  ['store: .access', ['all'], msg('All machines')],
  ['store: .access', ['none'], msg('No machines')],
  ['store: .access', ['named {machines}'], (v, w) => v.machines.split(', ').map(m => part('.until', m, w)).join(', ')],
  ['store: .until', ['{machine} (until {time})'], (v, w) => w.t('{name}, until {when}', { name: v.machine, when: v.time })],

  // access rules and jobs
  ['store: access_rule_add access_rule_update access_rule_remove', ['{quoted}: {who} -> {machines} as {accounts}', '? -> clusters {clusters}', '? -> databases {databases} as {logins}', '?; from {from}', '?; until {until}', '?; disabled'], (v, w) => rule(v, w)],
  ['store: access_rule_add access_rule_update access_rule_remove', ['{quoted}: {who}', '? -> clusters {clusters}', '? -> databases {databases} as {logins}', '?; from {from}', '?; until {until}', '?; disabled'], (v, w) => rule(v, w)],
  ['store: .selected', ['all'], msg('all')],
  ['store: .selected', ['every account'], msg('Every account')],
  ['store: .selected', ['group:{name}'], msg('machine group {name}')],
  ['store: .selected', ['label:{name}={value}'], v => v.name + '=' + v.value],
  ['store: job_schedule_add job_schedule_update job_schedule_remove', ['{quoted}: {when} on {machines} as {maker}', '?; disabled', ': {text}'], (v, w) => ({ name: v.quoted, detail: wide(part('.when', v.when, w), selected(v.machines, w), v.$1 && w.t('Off'), v.text) })],
  ['store: .when', ['by hand'], msg('By hand')],
  ['store: .when', ['every {count} minutes'], msg('Every {count} minutes')],
  ['store: .when', ['cron {expression} {zone}'], msg('Cron {expression} ({zone})')],
  ['sshgate: job_start', ['{count} machines: {text}'], (v, w) => ({ name: v.text, detail: w.t('{count} machines', v) })],
  ['sshgate: job_send_file', ['{file} ({bytes} bytes, sha256 {id}) to {path} on {count} machines'], (v, w) => ({ name: v.file, detail: wide(v.path, w.bytes(Number(v.bytes)), w.t('{count} machines', v)) })],

  // databases and clusters
  ['store: database_add database_replace database_remove', ['{engine} at {address}'], v => v.engine + ' ' + v.address],
  ['store: database_add database_replace database_remove', ['through {name}'], msg('via {name}')],
  ['store: database_add database_replace database_remove database_update', ['TLS {mode}'], (v, w) => part('.tls', v.mode, w)],
  ['store: .tls', ['off'], msg('No TLS')],
  ['store: .tls', ['require'], msg('TLS, certificate not checked')],
  ['store: .tls', ['verify'], msg('TLS, certificate checked')],
  ['store: database_add database_replace database_remove cluster_add cluster_replace cluster_remove', ['own CA'], msg('its own CA')],
  ['store: database_add database_replace database_remove cluster_add cluster_replace cluster_remove', ['TLS name {name}'], (v, w) => w.t('TLS server name') + ' ' + v.name],
  ['store: database_add database_replace database_remove database_update', ['database {name}'], (v, w) => w.t('Database') + ' ' + none(v.name)],
  ['store: database_add database_replace database_remove database_update', ['auth source {name}'], (v, w) => w.t('Auth source') + ' ' + none(v.name)],
  ['store: database_add database_replace database_remove database_update', ['accounts {names}'], (v, w) => w.t('Accounts') + ' ' + none(v.names)],
  ['store: database_add database_replace database_remove database_update cluster_add cluster_replace cluster_remove cluster_update', ['groups {names}'], (v, w) => w.t('Machine group') + ' ' + (none(v.names))],
  ['store: database_add database_replace database_remove database_update cluster_add cluster_replace cluster_remove cluster_update', ['labels {names}'], (v, w) => w.t('Labels') + ' ' + (none(v.names))],
  ['store: database_add database_replace database_remove cluster_add cluster_replace cluster_remove', ['critical'], msg('Core')],
  ['store: database_update cluster_update', ['critical {on}'], (v, w) => w.t('Core') + ' ' + yes(v.on, w)],
  ['store: database_update cluster_update', ['note'], msg('Note')],
  ['store: database_update', ['address {a} -> {b}'], (v, w) => changed(w.t('Address'), v.a, v.b) || ''],
  ['store: database_update', ['through {a} -> {b}'], (v, w) => changed(w.t('Gateway'), none(v.a), none(v.b)) || ''],
  ['store: database_update', ['kept logins forgotten (the route changed)'], msg('kept logins deleted')],
  ['store: cluster_add cluster_replace cluster_remove', ['TLS unchecked'], msg('TLS, certificate not checked')],
  ['store: cluster_add cluster_replace cluster_remove', ['credential: {kind}'], (v, w) => w.t('Credential') + ' ' + part('.credential', v.kind, w)],
  ['store: cluster_add cluster_replace cluster_remove', ['impersonates'], msg('Impersonation')],
  ['store: cluster_update', ['server {a} -> {b}'], (v, w) => changed(w.t('Address'), v.a, v.b) || ''],
  ['store: cluster_update', ['TLS settings'], () => 'TLS'],
  ['store: cluster_update', ['credential replaced ({kind})'], (v, w) => w.t('Credential') + ' ' + part('.credential', v.kind, w)],
  ['store: cluster_add cluster_replace cluster_remove cluster_update', ['linked to a vault item'], msg('linked to a vault item')],
  ['store: cluster_update', ['vault item unlinked'], msg('vault item unlinked')],
  ['store: cluster_update', ['impersonate {on}'], (v, w) => w.t('Impersonation') + ' ' + yes(v.on, w)],
  ['store: .credential', ['token'], msg('Token')],
  ['store: .credential', ['client_certificate'], msg('Client certificate')],
  ['kube: cluster_check', ['reachable {reachable}, authenticated {signed}', '?, {version}', '?: {text}'], (v, w) => wide(v.signed === 'true' ? w.t('Ready') : v.reachable === 'true' ? w.t('Credential refused') : w.t('Unreachable'), v.version, v.text && w.fault(v.text))],
  ['kube: kube_credential_issue', ['a credential for kubectl {id}, until {time}'], (v, w) => w.t('Until {when}', { when: v.time })],

  // people and what they sign in with
  ['api: console_sign_out', ['other sessions: {count}'], msg('{count} other sign-ins ended')],
  ['api: two_factor_enable', ['at sign-in, as the owner requires'], msg('At sign-in, as the owner requires')],
  ['api: remembered_device_add', ['{id}, until {time}'], (v, w) => w.t('Until {when}', { when: v.time })],
  ['api: remembered_device_remove', ['all: {count}'], msg('all {count}')],
  ['api: extension_connect', ['{device} ({id}), until {time}'], (v, w) => wide(v.device, w.t('Until {when}', { when: v.time }))],
  ['api: extension_disconnect', ['{device} ({id}): its connection code was used again'], (v, w) => wide(v.device, w.t('its connection code was used again'))],
  ['api: mail_test', ['sent to {address}'], v => v.address],
  ['api: mail_test', ['not sent: {why}'], (v, w) => w.t('Not sent') + ': ' + w.fault(v.why)],
  ['api: mail_test', ['not sent'], msg('Not sent')],
  ['bridge: setup_link', ['expires {time}'], (v, w) => w.t('Until {when}', { when: v.time })],
  ['bridge: user_invite', ['{role} {text}', '?, sent by email to {address}'], (v, w) => ({ name: v.text, detail: wide(w.role(v.role), v.address && w.t('emailed to {address}', v)) })],
  ['bridge: user_invite_withdraw user_reset_withdraw', ['not sent: {why}'], (v, w) => w.t('Not sent') + ': ' + w.fault(v.why)],
  ['bridge: user_reset_link', ['sent by email to {address}'], msg('emailed to {address}')],
  ['bridge: user_role', ['{a} -> {b}'], (v, w) => w.role(v.a) + ' → ' + w.role(v.b)],
  ['bridge: user_delete', ['{role}, with agents {names}'], (v, w) => wide(w.role(v.role), 'Agent ' + v.names)],
  ['bridge: user_email', ['removed'], msg('Removed')],
  ['bridge: user_email', ['{address}, unconfirmed'], (v, w) => wide(v.address, w.t('Unconfirmed'))],
  ['bridge: two_factor_reset', ['with {count} passkeys and security keys'], (v, w) => v.count === '1' ? w.t('with a passkey or security key') : w.t('with {count} passkeys and security keys', v)],
  ['bridge: revoke_token ssh_key_remove', ['with a password reset'], msg('with a password reset')],
  ['bridge: webauthn_remove', ['{key} with a password reset'], (v, w) => wide(v.key, w.t('with a password reset'))],
  ['bridge: group_create group_delete', ['members: {names}'], (v, w) => w.t('Members') + ' ' + none(v.names)],
  ['bridge: group_update', ['description changed'], msg('Description')],
  ['bridge: group_update', ['{a} -> {b}'], (v, w) => changed(w.t('Members'), none(v.a.replace('members: ', '')), none(v.b.replace('members: ', ''))) || ''],
  ['bridge: preferences', ['language {code}'], (v, w) => w.t('Language') + ' ' + (v.code === 'zh' ? w.t('Chinese') : v.code === 'en' ? w.t('English') : v.code)],
  ['bridge: preferences', ['terminal {text}'], msg('Terminal')],
  ['bridge: preferences', ['getting started hidden {on}'], (v, w) => w.t('Getting started') + ' ' + (v.on === 'true' ? w.t('hidden') : w.t('shown'))],

  // tokens and agents
  ['ctl: create_token', ['{scopes}; machines {access}'], (v, w) => wide(v.scopes.split(',').map(w.scope).join(', '), access(v.access, w))],
  ['ctl: token_machines', ['{a} -> {b}'], (v, w) => access(v.a, w) + ' → ' + access(v.b, w)],
  ['bridge: token_renew', ['{held}; the old secret works until {until}'], (v, w) => wide(part('.expiry', v.held, w), w.t('the old one until {when}', { when: v.until }))],
  ['bridge: token_lifetime', ['{a} -> {b}'], (v, w) => part('.expiry', v.a, w) + ' → ' + part('.expiry', v.b, w)],
  ['bridge: agent_token', ['{agent} {held}'], (v, w) => part('.expiry', v.held, w)],
  ['bridge: .expiry', ['expires {time}'], (v, w) => w.t('Until {when}', { when: v.time })],
  ['bridge: .expiry', ['without an end'], msg('No end')],
  // of a request for a value: what it does by its call, which GET /audit names in the reader's language
  ['api: input_request', ['{text}: {what}', '?; asks {name}'], (v, w) => ({ name: v.text, detail: v.name ? w.t('{name} is asked', v) : '' })],
  ['api: input_request', ['{text}; asks {name}'], (v, w) => ({ name: v.text, detail: w.t('{name} is asked', v) })], // for a personal vault
  ['api: input_fill', ['{text} of {who}', '?; attempt {count}'], (v, w) => ({ name: v.text, detail: wide(w.t('asked by {who}', v), v.count && w.t('{count} attempts', v)) })],
  ['api: input_decline', ['{text} of {who}', '?; {what}'], (v, w) => ({ name: v.text, detail: wide(w.t('asked by {who}', v), v.what) })],
  // of a request for access: what it asks for, which GET /audit names in the reader's language while the request is kept
  ['api: access_request', ['{who}: {what}'], v => ({ name: v.what, detail: '' })],
  ['api: access_request_grant access_request_refuse access_request_withdraw', ['{who}: {what}', '?; {note}'], (v, w) => ({ name: v.what, detail: wide(w.t('asked by {who}', v), v.note) })],
  ['bridge: push_token push_token_rotate', ['monitor {name}'], (v, w) => w.t('Monitor') + ' ' + v.name],
  ['bridge: agent_create', ['{held}', '; display name {quoted}'], (v, w) => wide(part('agent_create', v.held, w), w.t('Display name') + ' ' + v.quoted)],
  ['bridge: agent_create', ['{owner} {preset} {access} until {time}'], (v, w) => wide(w.t('Owner') + ' ' + v.owner, w.role(v.preset), access(v.access, w), w.t('Until {when}', { when: v.time }))],
  ['bridge: agent_create', ['{owner} {preset} {access}'], (v, w) => wide(w.t('Owner') + ' ' + v.owner, w.role(v.preset), access(v.access, w))],
  ['bridge: agent_update', ['{a} -> {b}', '; display name {quoted}'], (v, w) => wide(v.a !== v.b && part('agent_update', v.a + ' -> ' + v.b, w), w.t('Display name') + ' ' + v.quoted)],
  ['bridge: agent_update', ['{a} -> {b}', '; no display name'], (v, w) => wide(v.a !== v.b && part('agent_update', v.a + ' -> ' + v.b, w), w.t('Display name') + ' ' + w.t('None'))],
  ['bridge: agent_update', ['{a} -> {b}'], (v, w) => part('.agent', v.a, w) + ' → ' + part('.agent', v.b, w)],
  ['bridge: .agent', ['{held}, with the directory'], (v, w) => wide(part('.agent', v.held, w), w.t('Names of everything its owner sees'))],
  ['bridge: .agent', ['{held} until {time}'], (v, w) => wide(part('.agent', v.held, w), w.t('Until {when}', { when: v.time }))],
  ['bridge: .agent', ['{preset} {scopes} {access}'], (v, w) => wide(w.role(v.preset), v.scopes.split(',').map(w.scope).join(', '), access(v.access, w))],
  ['bridge: .agent', ['{preset} {access}'], (v, w) => wide(w.role(v.preset), access(v.access, w))],
  ['bridge: oauth_allow', ['{app} {preset} {access} until {time}'], (v, w) => wide(v.app, w.role(v.preset), access(v.access, w), w.t('Until {when}', { when: v.time }))],
  ['bridge: oauth_allow', ['{app} {preset} {access} without an end'], (v, w) => wide(v.app, w.role(v.preset), access(v.access, w), w.t('No end'))],
  ['store: machine_access_migrate', ['the sign-in of {app} follows its agent; it was allowed {preset} {access}'], (v, w) => wide(v.app, w.t('No longer kept to {what}', { what: wide(w.role(v.preset), access(v.access, w)) }))],
  ['bridge: oauth_replay', ['{app} {code}'], v => v.app],
  ['bridge: token_claim', ['{owner} / {agent} {preset}'], (v, w) => wide(v.owner + ' / ' + v.agent, w.role(v.preset))],
  ['bridge: wake_agent', ['{hook} ({kind}, {event}): {how}, {count} attempts (delivery {id})'], (v, w) => wide(v.hook, part('.outcome', v.how, w), w.t('{count} attempts', v))],
  ['bridge: wake_agent', ['{hook} ({kind}, {event}): {how}, {count} attempts'], (v, w) => wide(v.hook, part('.outcome', v.how, w), w.t('{count} attempts', v))],
  ['bridge: healing_not_run', ['{quoted}: {how} ({reason})', '? {machines}'], (v, w) => wide(v.quoted, w.why(v.reason), v.machines)],
  ['config: settings.update', ['healing rule {quoted} added', '?: {text}'], (v, w) => w.t('Healing rule {name} added', { name: v.quoted })],
  ['config: settings.update', ['healing rule {quoted} changed', '?: {text}'], (v, w) => w.t('Healing rule {name} changed', { name: v.quoted })],
  ['config: settings.update', ['healing rule {quoted} switched on', '?: {text}'], (v, w) => w.t('Healing rule {name} switched on', { name: v.quoted })],
  ['config: settings.update', ['healing rule {quoted} switched off', '?: {text}'], (v, w) => w.t('Healing rule {name} switched off', { name: v.quoted })],
  ['config: settings.update', ['healing rule {quoted} removed', '?: {text}'], (v, w) => w.t('Healing rule {name} removed', { name: v.quoted })],
  ['config: settings.update', ['healing rule {quoted1} renamed {quoted2}', '?: {text}'], (v, w) => w.t('Healing rule {from} renamed {to}', { from: v.quoted1, to: v.quoted2 })],
  ['api: settings.update', ['{text}: ', 'connected the Feishu app {app} with {quoted} as a recipient'], (v, w) => w.t('Feishu app {app} connected, with the recipient {name}', { app: v.app, name: v.quoted })],
  ['api: feishu_app_start', ['recipient {who}'], (v, w) => ({ name: w.t('Feishu app'), detail: w.t('Recipient') + ' ' + v.who })],
  ['api: feishu_app_stop', ['started by {who}'], (v, w) => ({ name: w.t('Feishu app'), detail: w.t('Started by {who}', v) })],
  ['bridge: agent_hook_test agent_callback_test', ['ok {count}'], (v, w) => wide(w.t('Delivered'), v.count)],
  ['bridge: agent_hook_test agent_callback_test', ['failed: {why}'], (v, w) => w.t('Failed') + ': ' + w.fault(v.why)],
  ['bridge: agent_callback_failed', ['{why}'], (v, w) => w.fault(v.why)],
  ['bridge: agent_callback_set', ['{address}: {kinds}'], (v, w) => wide(v.address, v.kinds.split(', ').map(k => part('.activity', k, w)).join(', '))],
  ['bridge: .activity', ['command'], msg('Commands')],
  ['bridge: .activity', ['session'], msg('Sessions')],
  ['bridge: .activity', ['file'], msg('File transfers')],
  ['bridge: .activity', ['secret'], msg('Vault')],
  ['bridge: .activity', ['access'], msg('Permissions')],
  ['bridge: .activity', ['agent'], msg('Agents')],
  ['bridge: .activity', ['sign_in'], msg('Sign-in')],
  ['bridge: .outcome', ['ok'], msg('Delivered')],
  ['bridge: .outcome', ['failed: {why}'], (v, w) => w.t('Failed') + ': ' + w.fault(v.why)],
  ['bridge: .outcome', ['failed'], msg('Failed')],
  ['bridge: report_agent_run', ['{hook} ({event}, {id}) {status}', '? (exit {count})'], (v, w) => wide(v.hook, part('.run', v.status, w), v.count && w.t('exit {code}', { code: v.count }))],
  ['bridge: .run', ['running'], msg('Running')],
  ['bridge: .run', ['succeeded'], msg('Succeeded')],
  ['bridge: .run', ['failed'], msg('Failed')],
  ['bridge: .run', ['timed_out'], msg('Timed out')],
  ['bridge: .run', ['not_started'], msg('Not started')],

  // alerts, maintenance and notifications
  ['bridge: ack takeover note', ['from {who}: {text}'], (v, w) => wide(w.t('from {who}', v), v.text)],
  ['bridge: raise_alert', ['{alert}, {severity}, until {time}: {text}'], (v, w) => ({ name: v.text, detail: wide(v.alert, part('.severity', v.severity, w), w.t('Until {when}', { when: v.time })) })],
  ['bridge: .severity', ['critical'], msg('Critical')],
  ['bridge: .severity', ['warning'], msg('Warning')],
  ['bridge: .severity', ['info'], msg('Info')],
  ['bridge: end_alert', ['{alert}: {text}'], v => ({ name: v.text, detail: v.alert })],
  ['bridge: silence', ['until resolved: {text}'], (v, w) => wide(w.t('until resolved'), v.text)],
  ['bridge: silence', ['{duration}: {text}'], (v, w) => wide(lasts(v.duration, w), v.text)],
  ['bridge: expire_silence', ['replaced by {id}'], msg('replaced by a new silence')],
  ['bridge: maintenance_update', ['{monitors} from {from} to {to}: {text} ({changes})'], (v, w) => ({ name: v.text, detail: wide(v.monitors, v.from + ' – ' + v.to, parts('.window', v.changes, w)) })],
  ['bridge: maintenance', ['{monitors} from {from} to {to}: {text}'], (v, w) => ({ name: v.text, detail: wide(v.monitors, v.from + ' – ' + v.to) })],
  ['bridge: .window', ['nothing changed'], msg('unchanged')],
  ['bridge: .window', ['a person\'s now, quieting its monitors'], msg('now a person\'s')],
  ['bridge: .window', ['announced only'], msg('Announced only')],
  ['bridge: .window', ['{what} {a} -> {b}'], (v, w) => changed(part('.field', v.what, w), v.a, v.b) || ''],
  ['bridge: .window', ['description'], msg('Description')],
  ['bridge: .field', ['title'], msg('Title')],
  ['bridge: .field', ['monitors'], msg('Monitors')],
  ['bridge: .field', ['starts'], msg('Starts')],
  ['bridge: .field', ['ends'], msg('Ends')],
  ['bridge: .field', ['repeats'], msg('Repeats')],
  ['bridge: probe_now', ['{id}: {text}'], (v, w) => part('probe_now', v.text, w)],
  ['bridge: probe_now', ['{ok} OK', '?, ', '?{failed} failing ({reasons})', '?, ', '?{missing} did not answer'], (v, w) => probed(v, w)],
  ['bridge: probe_now', ['{failed} failing ({reasons})', '?, ', '?{missing} did not answer'], (v, w) => probed(v, w)],
  ['bridge: probe_now', ['{missing} did not answer'], (v, w) => probed(v, w)],
  ['bridge: notify_people pushover_cancel', ['{status}', '? episode {id}'], (v, w) => part('.outcome', v.status, w)],
  ['bridge: monitor_clear_stats', ['uptime, response times, latest checks and changes of state kept by Beacon'], msg('Uptime, response times, latest checks, changes of state')],
  ['channels: channel_test', ['?the form, unsaved: ', '?to each recipient: ', '{type}: {channel}: ', '{result}'], (v, w) => ({ name: ofRules.includes(v.type) ? w.t(v.channel) : v.channel, detail: wide(!ofRules.includes(v.type) && v.type, v.$0 && w.t('not saved'), v.$1 && w.t('to each recipient'), part('.result', v.result, w)) })],
  ['channels: channel_test', ['{result}'], (v, w) => part('.result', v.result, w)],
  ['channels: .result', ['ok'], msg('Delivered')],
  ['channels: .result', ['failed: {why}'], (v, w) => w.t('Failed') + ': ' + w.fault(v.why)],
  ['channels: channel_add channel_change channel_remove', ['{type}: {channel}'], v => ({ name: v.channel, detail: v.type })],
  ['configdb: config_put config_delete config_import config_revert config_migrate', ['version {n}', '?: {text}'], (v, w) => wide(w.t('version {n}', v), v.text)],
  ['api: alert_export', ['{a} sessions; {b} commands; {c} file transfers; {d} audit entries'], (v, w) => wide(w.t('Sessions') + ' ' + v.a, w.t('Commands') + ' ' + v.b, w.t('File transfers') + ' ' + v.c)],

  // the vault
  ['vault: vault.item.create', ['{item} (a clone of {id})'], v => ({ name: v.item, detail: '' })],
  ['vault: vault.item.clone', ['as {id}', '?, without secrets'], (v, w) => v.$1 ? w.t('without secrets') : ''],
  ['vault: vault.item.takeover', ['from {who}\'s vault to ', '{place}'], (v, w) => w.t('{who}\'s vault', v) + ' → ' + part('.place', v.place, w)],
  ['vault: vault.item.reveal vault.item.copy vault.item.fill', ['{field}', '? (emergency access to {who}\'s vault)'], (v, w) => wide(field(v.field, w), v.who && w.t('emergency access to {who}\'s vault', v))],
  ['vault: vault.item.use', ['{method} {address} with {fields} in the body'], (v, w) => wide(v.method + ' ' + v.address, w.t('In the body: {fields}', { fields: fields(v.fields, w) }))],
  ['vault: vault.item.lend', ['{field} for {program} on {computer}', '? (emergency access to {who}\'s vault)'], (v, w) => wide(w.t('Used the {field} for {program} on {machine}', { field: lower(v.field, w), program: v.program, machine: v.computer }), v.who && w.t('emergency access to {who}\'s vault', v))],
  ['vault: vault.item.use', ['{field} for {what} on {machine}', '? (emergency access to {who}\'s vault)'], (v, w) => wide(usedOn(v, w), v.who && w.t('emergency access to {who}\'s vault', v))],
  ['vault: vault.item.use_result', ['{method} {address}: {outcome}'], (v, w) => wide(v.method + ' ' + v.address, part('.answer', v.outcome, w))],
  ['vault: vault.item.link', ['{fields} to {at}'], (v, w) => wide(fields(v.fields, w), linkedTo(v.at, w))],
  ['vault: vault.item.push', ['{fields} to {at}, revision {n} by {who}'], (v, w) => wide(fields(v.fields, w), linkedTo(v.at, w))],
  ['vault: vault.item.push_result', ['{at}: updated'], (v, w) => wide(linkedTo(v.at, w), w.t('Delivered'))],
  ['vault: vault.item.push_result', ['{at}: not updated, {why}'], (v, w) => wide(linkedTo(v.at, w), w.t('Not updated'), w.t(v.why))],
  ['vault: vault.item.push_result', ['{at}: not linked'], (v, w) => wide(linkedTo(v.at, w), w.t('Not linked'))],
  ['vault: vault.item.unlink', ['{at}: {why}'], (v, w) => wide(linkedTo(v.at, w), v.why !== 'unlinked' && part('.unlinked', v.why, w))],
  ['vault: .unlinked', ['another item was linked there'], msg('another item was linked there')],
  ['vault: .unlinked', ['its value or its address was changed there'], msg('its value or its address was changed there')],
  ['vault: .unlinked', ['it is no longer there'], msg('it is no longer there')],
  ['vault: .unlinked', ['the item is gone'], msg('the item is gone')],
  ['vault: .answer', ['no answer'], msg('No answer')],
  ['vault: .answer', ['not sent'], msg('Not sent')],
  ['vault: vault.item.totp vault.attachment.download', [' (emergency access to {who}\'s vault)'], msg('emergency access to {who}\'s vault')],
  ['vault: vault.grant.create', ['{agent} {mode} until {time} on ', '{item}'], (v, w) => ({ name: part('.item', v.item, w), detail: wide(v.agent, part('.may', v.mode, w), w.t('Until {when}', { when: v.time })) })],
  ['vault: vault.grant.revoke', ['{agent} on {item}'], (v, w) => ({ name: part('.item', v.item, w), detail: v.agent })],
  ['vault: .item', ['a personal item'], msg('a personal item')],
  ['vault: .item', ['a personal vault'], msg('a personal vault')],
  ['vault: .may', ['use'], msg('Use only')],
  ['vault: .may', ['read'], msg('View')],
  ['vault: .may', ['edit'], msg('Edit')],
  ['vault: .may', ['manage'], msg('Manage')],
  ['vault: .place', ['their own vault'], msg('their own vault')],
  ['vault: .place', ['a collection'], msg('a collection')],
  ['vault: .place', ['collection {name}'], v => v.name],
  ['vault: .level', ['{level}, {count} days'], (v, w) => wide(part('.reach', v.level, w), w.t('waits {count} days', v))],
  ['vault: .reach', ['view'], msg('Can view')],
  ['vault: .reach', ['takeover'], msg('Can take over')],
  ['vault: vault.emergency.invite vault.emergency.update vault.emergency.approve', ['{who} ({terms})'], (v, w) => ({ name: v.who, detail: part('.level', v.terms, w) })],
  ['vault: vault.emergency.remove', ['{whom} for {who}\'s vault'], (v, w) => ({ name: v.whom, detail: w.t('{who}\'s vault', v) })],
  ['vault: vault.emergency.accept', ['for {who}\'s vault ({terms})'], (v, w) => ({ name: w.t('{who}\'s vault', v), detail: part('.level', v.terms, w) })],
  ['vault: vault.emergency.request', ['to {who}\'s vault ({terms}), granted at {time} unless rejected'], (v, w) => ({ name: w.t('{who}\'s vault', v), detail: wide(part('.level', v.terms, w), w.t('granted at {time} unless refused', v)) })],
  ['vault: vault.emergency.auto_approve', ['{whom} to {who}\'s vault ({terms})'], (v, w) => ({ name: v.whom, detail: wide(w.t('{who}\'s vault', v), part('.level', v.terms, w)) })],
  ['vault: vault.emergency.view', ['{who}\'s vault: {count} items'], (v, w) => ({ name: w.t('{who}\'s vault', v), detail: w.t('{count} items', v) })],
  ['vault: vault.emergency.takeover', ['{count} items of {who}\'s vault to {place}', '?; {ended} agents\' grants on them ended'], (v, w) => ({ name: w.t('{who}\'s vault', v), detail: wide(w.t('{count} items', v) + ' → ' + part('.place', v.place, w), v.ended && w.t('{count} grants to agents ended', { count: v.ended })) })],
  ['vault: vault.export', ['{format}: {count} items of {who}'], (v, w) => wide(v.format, w.t('{count} items', v), v.who)],
  ['vault: vault.import', ['{format}: {count} items', '?, {more} attachments'], (v, w) => wide(v.format, w.t('{count} items', v), v.more && w.t('{count} attachments', { count: v.more }))],
  ['vault: vault.send.create', ['a file of {bytes} bytes, encrypted'], (v, w) => w.t('a file of {size}', { size: w.bytes(Number(v.bytes)) })],
  ['vault: vault.send.upload', ['{bytes} bytes, encrypted'], (v, w) => w.bytes(Number(v.bytes))],
  ['vault: vault.send.access', ['view {count}'], msg('view {count}')],
  ['vault: vault.send.access', ['file download, view {count}'], (v, w) => wide(w.t('file downloaded'), w.t('view {count}', v))],
  ['vault: vault.attachment.upload', ['{file} (', '{bytes} bytes', ')'], (v, w) => wide(v.file, w.bytes(Number(v.bytes)))],
  ['vault: vault.preferences', ['groups of equivalent domains of their own: {count}'], (v, w) => w.t('Own groups of domains') + ' ' + v.count],
  ['vault: vault.preferences', ['global equivalent domains excluded: {names}'], (v, w) => w.t('Global groups left out') + ' ' + none(v.names)],
  ['vault: vault.preferences', ['{service}: API token removed'], (v, w) => v.service + ' ' + w.t('API token removed')],
  ['vault: vault.preferences', ['{service}: API token replaced'], (v, w) => v.service + ' ' + w.t('API token replaced')],
  ['vault: vault.preferences', ['{service}: API token set'], (v, w) => v.service + ' ' + w.t('API token set')],
  ['vault: vault.preferences', ['{service}: domain {name}'], (v, w) => v.service + ' ' + w.t('Domain') + ' ' + none(v.name)],
  ['vault: name_forget vault.names_found', ['{count} vault items'], msg('{count} items')],
  ['vault: name_forget', ['{count} Sends'], (v, w) => v.count + ' ' + w.t('Send')],
  ['vault: name_forget vault.names_found', ['{count} collections'], msg('{count} collections')],
  ['vault: name_forget', ['{count} emergency contacts'], msg('{count} emergency contacts')],
  ['vault: name_forget', ['{count} vault grants'], msg('{count} grants')],
  ['store: name_forget', ['{count} saved jobs'], msg('{count} jobs switched off')],
  ['store: name_forget', ['{count} access rules'], msg('{count} access rules')],
  ['store: name_forget', ['{count} favourite machines'], msg('{count} favourite machines')],
  ['vault: vault.purge', ['{items} items, {grants} grants, {sends} sends'], (v, w) => wide(w.t('{count} items', { count: v.items }), w.t('{count} grants', { count: v.grants }), v.sends + ' Send')],
  ['vault: vault.report.exposed', ['{count} passwords checked, {exposed} exposed'], msg('{count} passwords checked, {exposed} exposed')],
  ['vault: vault.report.breaches', ['{count} breaches found for an account'], msg('{count} breaches found')],
]

// What a value is by its name; others are the shortest text that fits. An id is not shown, nor a key's fingerprint.
const kinds: [RegExp, string][] = [
  [/^quoted/, '"(?:[^"\\\\]|\\\\.)*"'],
  [/^(?:count|used|added|failed|left|ok|missing|bytes|n|items|grants|sends|exposed|ended|more)$/, '\\d+'],
  [/^(?:time|from|until|to)$/, '\\d{4}-\\d\\d-\\d\\d(?:[T ]\\d\\d:\\d\\d(?::\\d\\d(?:\\.\\d+)?)?(?:Z|[+-]\\d\\d:\\d\\d| [A-Z]+)?)?'],
  [/^duration$/, '(?:\\d+h)?(?:\\d+m)?(?:[\\d.]+s)?'],
  [/^(?:zone|role|preset|scopes|status|reachable|signed|on|code|mode|owner|agent|version|level|address)$/, '\\S+?'],
  [/^(?:access)$/, '(?:every machine|everything|all|none|named .+)'],
  [/^text$/, '[\\s\\S]*?'],
  [/^changes$/, '(?:title|description|monitors|starts|ends|repeats|nothing|a person)\\b[\\s\\S]*'],
  [/^(?:name|names|a|b|[a-z][12])$/, '[^;]*?'], // of a part, and it may be empty: a semicolon begins the next
]
const times = /^(?:time|from|until|to)$/

type Wording = { actions: string[]; re: RegExp; say: Say }
let compiled: Wording[] | undefined

function compile([where, texts, say]: (typeof wordings)[number]): Wording {
  const pattern = texts.map((text, i) => {
    const optional = text.startsWith('?')
    const re = text.slice(optional ? 1 : 0).replace(/\s*\{fp\}/g, '').split(/(\{\w+\})/).map(x => {
      const name = /^\{(\w+)\}$/.exec(x)?.[1]
      if (!name) return x.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
      if (name === 'id') return '[\\w-]+'
      return `(?<${name}>${kinds.find(([k]) => k.test(name))?.[1] ?? '[\\s\\S]+?'})`
    }).join('')
    return optional ? `(?<opt${i}>${re})?` : re
  }).join('').trimStart().replace(/ (\(\?<names>[^)]*\))/, '(?: $1)?') // none may be left
  return { actions: where.split(': ')[1].split(' '), re: new RegExp('^' + pattern + '$'), say }
}

// said is what a detail of an action, or a part of one, says here, or undefined where Beacon has no wording for it.
function said(action: string, text: string, w: Words): string | Said | undefined {
  compiled ??= wordings.map(compile)
  for (const { actions, re, say } of compiled) {
    const m = actions.includes(action) && re.exec(text)
    if (!m) continue
    const v: Values = {}
    for (const [name, value] of Object.entries(m.groups ?? {})) {
      if (value === undefined) continue
      if (name.startsWith('opt')) v['$' + name.slice(3)] = value
      else v[name] = name.startsWith('quoted') ? unquoted(value) : times.test(name) && /^\d{4}-/.test(value) ? moment(value, w) : value
    }
    return typeof say === 'string' ? w.t(say, v) : say(v, w)
  }
  return undefined
}

// part is what a part of a detail says, or the part as it is.
function part(kind: string, text: string, w: Words): string {
  const out = said(kind, text, w)
  return typeof out === 'string' ? out : text
}

// parts says each of the parts a detail joins with semicolons; one without a wording stays as it is.
function parts(kind: string, text: string, w: Words): string {
  return wide(...split(text).map(x => part(kind, x, w)))
}

const split = (text: string) => text.match(/(?:"(?:[^"\\]|\\.)*"|[^;"]|"|;(?! ))+/g)?.map(x => x.trimStart()) ?? []
const none = (text?: string) => (text === 'none' || !text ? '–' : text)
const yes = (text: string, w: Words) => (text === 'true' ? w.t('Yes') : w.t('No'))
const unquoted = (text: string) => { try { return JSON.parse(text) as string } catch { return text.slice(1, -1) } }
const access = (text: string, w: Words) => part('.access', text, w)

// moment is a time of the record as the reader's; one in a zone that is not UTC stays as it is written.
function moment(text: string, w: Words): string {
  const iso = text.replace(/^(\S+) (\d\d:\d\d)(?: UTC|Z)$/, '$1T$2Z')
  return / [A-Z]+$/.test(iso) ? text : w.time(iso)
}

// lasts is a duration as Go writes it (1h30m0s).
function lasts(text: string, w: Words): string {
  const m = /^(?:(\d+)h)?(?:(\d+)m)?(?:([\d.]+)s)?$/.exec(text)
  return m ? w.duration(((Number(m[1] ?? 0) * 60 + Number(m[2] ?? 0)) * 60 + Number(m[3] ?? 0)) * 1000) : text
}

function field(name: string, w: Words): string {
  switch (name) {
    case 'password': return w.t('Password')
    case 'password_history': return w.t('Password history')
    case 'totp': return w.t('TOTP code')
    case 'username': return w.t('Username')
    case 'secret': return w.t('Secret')
    case 'private_key': return w.t('Private key')
  }
  return name
}

// placeKinds are the kinds of places whose credential may come from a vault item, as the API names them.
export const placeKinds: Record<string, string> = {
  telnet: msg('Telnet device'), database: msg('Database'), cluster: msg('Cluster'), channel: msg('Notification channel'), setting: msg('System settings'),
}

const fields = (names: string, w: Words) => names.split(', ').map(f => field(f, w)).join(', ')

// lower is fields inside a sentence.
const lower = (names: string, w: Words) => names.split(', ').map(f => field(f, w).replace(/^[A-Z](?=[a-z])/, c => c.toLowerCase())).join(', ')

// linkedTo says a place that uses an item's value, "KIND NAME (DESTINATION)" in the record.
function linkedTo(text: string, w: Words): string {
  const [, kind, name, address] = /^(\S+) ([\s\S]*?)(?: \(([^()]*)\))?$/.exec(text) ?? ['', '', text, '']
  return placeKinds[kind] ? w.t(placeKinds[kind]) + ' ' + placeName(kind, name, w) + (address ? ' (' + placeAddress(address, w) + ')' : '') : text
}

// placeName says the name of such a place: a setting goes by words of Beacon's own, and a channel's name may end with
// which of its secrets it is.
export function placeName(kind: string, name: string, w: Pick<Words, 't' | 'field'>): string {
  if (kind === 'setting') {
    const rule = /^Healing rule ([\s\S]+)$/.exec(name)
    return rule ? w.t('Healing rule {name}', { name: rule[1] }) : w.t(name)
  }
  const [, channel, secret] = /^([\s\S]*) \/ ([a-z0-9 ]+)$/.exec(kind === 'channel' ? name : '') ?? []
  const key = secret?.replaceAll(' ', '_')
  return key && w.field(key) !== key ? channel + ' / ' + w.field(key) : name
}

// placeAddress says where such a place sends the value, and through which machine.
export function placeAddress(address: string, w: Pick<Words, 't'>): string {
  const [, to, machine] = /^(\S+) through (\S+)$/.exec(address) ?? []
  return machine ? w.t('{address} through {machine}', { address: to, machine }) : address
}

// usedOn says what of an item was used on a machine, for a command or for a file: and of which item, where what shows
// it does not say so already.
function usedOn(v: Values, w: Words, item?: string): string {
  const vars = { machine: v.machine, item: item ?? '', field: lower(v.field, w) }
  if (v.what === 'a file') return item ? w.t('Used the {field} of {item} for a file on {machine}', vars) : w.t('Used the {field} for a file on {machine}', vars)
  return item ? w.t('Used the {field} of {item} for a command on {machine}', vars) : w.t('Used the {field} for a command on {machine}', vars)
}

// usedText is what an entry about the use of an item's secret on a machine says in one line, with the item's name;
// undefined for any other entry.
export function usedText(e: AuditEntry, w: Words, item: string): string | undefined {
  const m = e.action === 'vault.item.use' ? /^(.+?) for (a command|a file) on (\S+)/.exec(e.detail ?? '') : null
  return m ? usedOn({ field: m[1], what: m[2], machine: m[3] }, w, item) : undefined
}

const selected = (text: string, w: Words) => text.split(',').map(x => part('.selected', x, w)).join(', ')

// rule says an access rule: who, what they may use as which account, and when.
function rule(v: Values, w: Words): Said {
  const who = v.who.split(',').map(s => s === 'everyone' ? w.t('Everyone') : s.startsWith('group:') ? w.t('User group') + ' ' + s.slice(6) : s.replace(/^\w+:/, '')).join(', ')
  const to = [
    v.machines && w.t('{what} as {accounts}', { what: selected(v.machines, w), accounts: selected(v.accounts, w) }),
    v.clusters && w.t('Cluster') + ' ' + selected(v.clusters, w),
    v.databases && w.t('{what} as {accounts}', { what: w.t('Database') + ' ' + selected(v.databases, w), accounts: selected(v.logins, w) }),
  ].filter(Boolean).join(', ')
  return { name: v.quoted, detail: wide(to ? who + ' → ' + to : who, v.from && w.t('from {when}', { when: v.from }), v.until && w.t('until {when}', { when: v.until }), Object.keys(v).some(k => k.startsWith('$') && v[k] === '; disabled') && w.t('Off')) }
}

// probed says how a check on demand went, by how many locations.
function probed(v: Values, w: Words): string {
  return wide(v.ok && w.t('{count} OK', { count: v.ok }), v.failed && w.t('{count} failing ({reasons})', { count: v.failed, reasons: v.reasons }), v.missing && w.t('{count} did not answer', { count: v.missing }))
}

const session = '\\d{8}-\\d{6}-[0-9a-f]{6}(?:-\\d+)?'
// a target that is an id and no name: of an alert, a run, an item of the vault, an invitation, a rule, a session, a Send
const onlyID = new RegExp(`^(?:[0-9a-f]{12,64}|${session}|(?:ar|js|m)-[0-9a-f]{8,}|(?:session|alert)/.+)$`)
const prefix = /^(?:cluster|database|group|account_template|schedule|rule):/
// the actions whose detail is their object's name
const named = /^(?:vault\.(?:item\.(?:create|update|trash|restore|purge|archive|unarchive|clone)|collection\.\w+|folder\.\w+|send\.(?:create|update|delete)|emergency\.(?:reject|revoke))|end_maintenance|machine_group_(?:add|update))$/

// plain is a text without the ids in it, its times as the reader's: what is said of an entry Beacon has no wording for.
function plain(text: string, w: Words): string {
  return text
    .replace(/(?:through )?\bshare [0-9a-f]{12},? ?/g, '')
    .replace(new RegExp(`\\s*(?:\\((?:${session}|[0-9a-f]{16}|[0-9a-f]{32})\\)|\\b(?:${session}|[0-9a-f]{16}|[0-9a-f]{32})\\b)`, 'g'), '')
    .replace(/\b\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d+)?Z/g, w.time)
    .replace(/^[\s,:;]+/, '').replace(/^\(([^)]+)\): /, '$1: ').trim()
}

export function entryWords(e: AuditEntry, w: Words): Said {
  const target = (e.target ?? '').replace(prefix, '')
  const raw = (e.detail ?? '').replace(/,?\s*\bSHA256:[\w+/=]+/g, '').trimStart() // a key's fingerprint
  const own = e.target_name || (onlyID.test(target) || e.action.startsWith('vault.send.') ? '' : target)
  const config = /^config_(?:put|delete)$/.test(e.action) && /^(\w+) (.+)$/.exec(target)
  const name = config ? w.part(config[1]) + ' ' + config[2] : own
  if (e.action === 'settings.update') return { name: own === 'system' ? '' : own, detail: wide(...split(raw).map(x => said(e.action, x, w)).filter(x => typeof x === 'string')) } // the healing rules alone have names
  if (e.action === 'revoke_page_links') return { name: own, detail: '' } // its detail says nothing more
  if (/^(?:setup|user_join|user_invite|user_invite_withdraw|user_delete)$/.test(e.action) && /^\w+$/.test(raw)) return { name, detail: w.role(raw) }
  if (/^enroll/.test(e.action)) return { name, detail: raw && w.scope(raw) }
  const send = e.action === 'vault.send.create' && /^(.*?) ?\((a file of \d+ bytes, encrypted)\)$/.exec(raw) // as earlier versions wrote it
  if (send) return { name: send[1] || name, detail: part(e.action, send[2], w) }
  let out = said(e.action, raw, w)
  if (out === undefined && raw.includes('; ')) {
    const each = split(raw).map(x => said(e.action, x, w) ?? plain(x, w))
    if (each.every(x => typeof x === 'string') && split(raw).some(x => said(e.action, x, w) !== undefined)) out = wide(...each)
  }
  if (typeof out === 'string') return { name, detail: out }
  if (out) return { name: (e.action.startsWith('input_') && e.target_name) || out.name || name, detail: out.detail }
  if (named.test(e.action)) return { name: plain(raw, w) || name, detail: '' }
  return { name, detail: plain(raw, w) }
}
