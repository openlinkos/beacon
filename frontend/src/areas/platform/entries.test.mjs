// Tests of what an entry of the operation log says (entries.ts). That its wordings are the Go code's is held by
// internal/i18n/entries_test.go.
//
// Run with: node --experimental-strip-types --test src/areas/platform/entries.test.mjs.

import assert from 'node:assert/strict'
import { test } from 'node:test'
import { entryWords } from './entries.ts'

const words = {
  t: (text, vars = {}) => text.replace(/\{(\w+)\}/g, (_, name) => String(vars[name])),
  role: r => ({ viewer: 'Viewer', oncall: 'User', readonly: 'Read only' })[r] ?? r, scope: s => ({ 'probe:write': 'Send probe results' })[s] ?? s,
  part: k => ({ monitor: 'Monitor' })[k] ?? k, time: x => (x.length === 10 ? 'THAT DAY' : 'THEN'), duration: ms => ms / 60_000 + ' min', bytes: n => n + ' B', fault: x => x, why: r => r,
  field: f => ({ bot_token: 'Bot token' })[f] ?? f,
}
const says = (action, target, detail, target_name) => { const w = entryWords({ seq: 1, time: '', actor: 'ana', via: 'console', action, target, detail, target_name }, words); return [w.name, w.detail] }

test('an object that is only an id has the name the log gives it, or none', () => {
  assert.deepEqual(says('ack', '52a765f932ed', '', 'Shop is down'), ['Shop is down', ''])
  assert.deepEqual(says('ack', '52a765f932ed', ''), ['', ''])
  assert.deepEqual(says('vault.item.copy', 'ef2db727dd83cad658b61f00ad5791d8', 'password', 'Console'), ['Console', 'Password'])
  assert.deepEqual(says('vault.item.update', 'ef2db727dd83cad658b61f00ad5791d8', undefined), ['', ''])
  assert.deepEqual(says('vault.send.access', 'UHsMf8vn0YVGzA-NUPxSOw', 'view 1'), ['', 'view 1'])
  assert.deepEqual(says('create_page_link', 'session/20261222-104106-d74a68-1', ''), ['', ''])
})

test('a name in the detail is the object', () => {
  assert.deepEqual(says('access_rule_add', 'rule:ar-376eb07a33', '"db \\"main\\"": user:ana,group:ops -> db-01,label:env=prod as every account; until 2026-12-29T13:40:34Z; disabled'),
    ['db "main"', 'ana, User group ops → db-01, env=prod as Every account · until THEN · Off'])
  assert.deepEqual(says('access_rule_add', 'rule:ar-376eb07a33', '"ops": everyone -> all as ops,root -> clusters shop -> databases cache as every account'),
    ['ops', 'Everyone → all as ops, root, Cluster shop, Database cache as Every account'])
  assert.deepEqual(says('access_rule_remove', 'rule:ar-376eb07a33', '"k8s": user:ana -> clusters all'), ['k8s', 'ana → Cluster all'])
  assert.deepEqual(says('job_schedule_add', 'schedule:js-376eb07a33', '"disk": cron 0 9 * * * Asia/Shanghai on db-01,web-01 as ana: df -h; uptime'), ['disk', 'Cron 0 9 * * * (Asia/Shanghai) · db-01, web-01 · df -h; uptime'])
  assert.deepEqual(says('job_schedule_remove', 'schedule:js-376eb07a33', '"disk": by hand on group:web as ana; disabled: df -h'), ['disk', 'By hand · machine group web · Off · df -h'])
  assert.deepEqual(says('vault.item.use', 'b6fe76ed1595d587cb643a445295ad9e', 'password, username for a command on db-1', 'Console'), ['Console', 'Used the password, username for a command on db-1'])
  assert.deepEqual(says('vault.item.use', 'b6fe76ed1595d587cb643a445295ad9e', 'private_key for a file on db-1', 'Console'), ['Console', 'Used the private key for a file on db-1'])
  assert.deepEqual(says('vault.item.use', 'b6fe76ed1595d587cb643a445295ad9e', 'GET https://api.example.com/v1/status', 'Console'), ['Console', 'GET https://api.example.com/v1/status'])
  assert.deepEqual(says('vault.item.use', 'b6fe76ed1595d587cb643a445295ad9e', 'POST https://app.example.com/login with password, username in the body', 'Console'), ['Console', 'POST https://app.example.com/login · In the body: Password, Username'])
  assert.deepEqual(says('vault.item.request', 'b6fe76ed1595d587cb643a445295ad9e', 'GET https://app.example.com/orders', 'Console'), ['Console', 'GET https://app.example.com/orders'])
  assert.deepEqual(says('vault.item.lend', 'b6fe76ed1595d587cb643a445295ad9e', 'password, username for node on build-1', 'Console'), ['Console', 'Used the password, username for node on build-1'])
  assert.deepEqual(says('vault.item.use_result', 'b6fe76ed1595d587cb643a445295ad9e', 'GET https://api.example.com/v1/status: 200', 'Console'), ['Console', 'GET https://api.example.com/v1/status · 200'])
  assert.deepEqual(says('vault.item.use_result', 'b6fe76ed1595d587cb643a445295ad9e', 'GET https://api.example.com/v1/status: no answer', 'Console'), ['Console', 'GET https://api.example.com/v1/status · No answer'])
  assert.deepEqual(says('vault.item.use_reflected', 'b6fe76ed1595d587cb643a445295ad9e', 'GET https://api.example.com/v1/me', 'Console'), ['Console', 'GET https://api.example.com/v1/me'])
  const linked = (action, detail) => says(action, 'b6fe76ed1595d587cb643a445295ad9e', detail, 'Console')[1]
  assert.equal(linked('vault.item.link', 'username, password to database orders / app'), 'Username, Password · Database orders / app')
  assert.equal(linked('vault.item.push', 'password to database orders / app (db.example.com:5432), revision 2 by ana'), 'Password · Database orders / app (db.example.com:5432)')
  assert.equal(linked('vault.item.push_result', 'database orders / app (db.example.com:5432): updated'), 'Database orders / app (db.example.com:5432) · Delivered')
  assert.equal(linked('vault.item.push_result', 'cluster shop: not updated, its address is not the one that was linked'), 'Cluster shop · Not updated · its address is not the one that was linked')
  assert.equal(linked('vault.item.push_result', 'channel Ops: not linked'), 'Notification channel Ops · Not linked')
  assert.equal(linked('vault.item.unlink', 'cluster shop: unlinked'), 'Cluster shop')
  assert.equal(linked('vault.item.unlink', 'cluster shop: another item was linked there'), 'Cluster shop · another item was linked there')
  assert.deepEqual(says('vault.item.trash', '743b833d27138fe8c9d18e02c3786e00', 'Console'), ['Console', ''])
  assert.deepEqual(says('vault.item.clone', 'b6fe76ed1595d587cb643a445295ad9e', 'as 743b833d27138fe8c9d18e02c3786e00, without secrets', 'Console'), ['Console', 'without secrets'])
  assert.deepEqual(says('job_start', '20261222-122331-3e7d51', '2 machines: df -h\nuptime; ls'), ['df -h\nuptime; ls', '2 machines'])
  assert.deepEqual(says('job_send_file', '20261222-102624-56117a', 'hello.txt (26 bytes, sha256 bd6de4abad1e) to /srv/ on 2 machines'), ['hello.txt', '/srv/ · 26 B · 2 machines'])
  assert.deepEqual(says('maintenance', 'm-db50237668aeb923', 'api from 2026-12-22T12:07:44Z to 2026-12-22T16:07:44Z: Upgrade'), ['Upgrade', 'api · THEN – THEN'])
  assert.deepEqual(says('maintenance_update', 'm-db50237668aeb923', 'api from 2026-12-22T12:07:44Z to 2026-12-22T16:07:44Z: Upgrade (db) (monitors api -> api,shop; description)'), ['Upgrade (db)', 'api · THEN – THEN · Monitors api → api,shop · Description'])
  assert.deepEqual(says('channel_add', 'channel-2', 'webhook: Operations'), ['Operations', 'webhook'])
  assert.deepEqual(says('channel_test', '', 'the form, unsaved: webhook: Operations: ok'), ['Operations', 'webhook · not saved · Delivered'])
  assert.deepEqual(says('channel_test', 'feishu_app', 'the form, unsaved: feishu_app: Feishu app: ok'), ['Feishu app', 'not saved · Delivered'])
  assert.deepEqual(says('channel_test', 'feishu_app', 'to each recipient: feishu_app: Feishu app: ok'), ['Feishu app', 'to each recipient · Delivered'])
  assert.deepEqual(says('channel_test', 'feishu_app', 'the form, unsaved: to each recipient: feishu_app: Feishu app: ok'), ['Feishu app', 'not saved · to each recipient · Delivered'])
  assert.deepEqual(says('raise_alert', '52a765f932ed', 'UnusualCommands, critical, until 2026-12-22T16:07:44Z: builder reads /etc: twice'), ['builder reads /etc: twice', 'UnusualCommands · Critical · Until THEN'])
  assert.deepEqual(says('end_alert', '52a765f932ed', 'UnusualCommands: builder reads /etc'), ['builder reads /etc', 'UnusualCommands'])
  assert.deepEqual(says('agent_callback_set', 'watcher', 'https://agent.example.com:8443: command, secret'), ['watcher', 'https://agent.example.com:8443 · Commands, Vault'])
  assert.deepEqual(says('input_request', 'mZbU2IPaj5WD-dR2dlmhc6Oz', 'POST /api/v1/notification-channels: token; asks ana', 'Add a notification channel'), ['Add a notification channel', 'ana is asked'])
  assert.deepEqual(says('access_request', 'hT3xU2IPaj5WD-dR2dlmhc6O', 'ana / bot: Operator role'), ['Operator role', ''])
  assert.deepEqual(says('access_request_refuse', 'hT3xU2IPaj5WD-dR2dlmhc6O', 'ana / bot: machines web-1 for 7 days; use web-2', 'machines web-1 for 7 days'), ['machines web-1 for 7 days', 'asked by ana / bot · use web-2'])
  assert.deepEqual(says('input_request', 'mZbU2IPaj5WD-dR2dlmhc6Oz', 'POST /api/v1/vault/items; asks ana'), ['POST /api/v1/vault/items', 'ana is asked'])
  assert.deepEqual(says('input_fill', 'mZbU2IPaj5WD-dR2dlmhc6Oz', 'POST /api/v1/notification-channels of ana / bot; attempt 2', 'Add a notification channel'), ['Add a notification channel', 'asked by ana / bot · 2 attempts'])
  assert.deepEqual(says('input_decline', 'mZbU2IPaj5WD-dR2dlmhc6Oz', 'POST /api/v1/notification-channels of ana / bot; use the old one', 'Add a notification channel'), ['Add a notification channel', 'asked by ana / bot · use the old one'])
  assert.deepEqual(says('agent_callback_test', 'watcher', 'ok 202'), ['watcher', 'Delivered · 202'])
  assert.deepEqual(says('agent_callback_failed', 'watcher', '503 Service Unavailable'), ['watcher', '503 Service Unavailable'])
  assert.deepEqual(says('vault.grant.create', 'f3ca8f09d82bf4b18c713b22695a8e6b', 'bot use until 2026-12-29T13:40:34Z on Console'), ['Console', 'bot · Use only · Until THEN'])
  assert.deepEqual(says('vault.grant.create', 'f3ca8f09d82bf4b18c713b22695a8e6b', 'bot manage until 2026-12-29T13:40:34Z on a personal vault'), ['a personal vault', 'bot · Manage · Until THEN'])
  assert.deepEqual(says('vault.grant.revoke', 'f3ca8f09d82bf4b18c713b22695a8e6b', 'bot on a personal vault'), ['a personal vault', 'bot'])
  assert.deepEqual(says('vault.emergency.request', 'f3ca8f09d82bf4b18c713b22695a8e6b', 'to ana\'s vault (takeover, 7 days), granted at 2026-12-29T13:40:34Z unless rejected'), ['ana\'s vault', 'Can take over · waits 7 days · granted at THEN unless refused'])
})

test('a detail says it in the person\'s words, without ids', () => {
  assert.deepEqual(says('console_sign_out', 'lin', '411e188795a29a27'), ['lin', ''])
  assert.deepEqual(says('console_sign_out', 'lin', 'other sessions: 3'), ['lin', '3 other sign-ins ended'])
  assert.deepEqual(says('machine_ssh_check', 'web-01', '20261222-103617-d2b5ea started as ops'), ['web-01', 'Account ops · check started'])
  assert.deepEqual(says('machine_ssh_check', 'web-01', '20261222-103617-d2b5ea host_key_mismatch as ops'), ['web-01', 'Account ops · Host key changed'])
  assert.deepEqual(says('database_check', 'database:shop', '20261222-103617-d2b5ea account app: unreachable'), ['shop', 'Account app · Unreachable'])
  assert.deepEqual(says('ssh_share', 'web-02', '20261222-120838-618650-1 (ana): share e3759d2b185a with chen, to watch and type, until 2026-12-22 13:08 UTC'), ['web-02', 'ana\'s session, shared with chen to watch and type until THEN'])
  assert.deepEqual(says('ssh_share', 'web-02', '20261222-120838-618650-1 (ana / bot): share e3759d2b185a with a link, to watch, until 2026-12-22 13:08 CST'), ['web-02', 'ana / bot\'s session, shared with a link to watch until 2026-12-22 13:08 CST'])
  assert.deepEqual(says('ssh_share_leave', 'web-02', '20261222-120838-618650-1 (ana): left'), ['web-02', 'ana\'s session'])
  assert.deepEqual(says('ssh_terminate', 'web-02', '20261222-120838-618650-1 (ana): too long; ask me'), ['web-02', 'ana\'s session · too long; ask me'])
  assert.deepEqual(says('ssh_refused', 'web-09', 'no such machine; 4 more not recorded'), ['web-09', 'No such machine · 4 more not recorded'])
  assert.deepEqual(says('kube_credential_issue', 'cluster:shop', 'a credential for kubectl c168aebf1ec77575, until 2026-12-22T22:38:21Z'), ['shop', 'Until THEN'])
  assert.deepEqual(says('cluster_update', 'cluster:shop', 'credential replaced (token); linked to a vault item'), ['shop', 'Credential Token · linked to a vault item'])
  assert.deepEqual(says('cluster_update', 'cluster:shop', 'credential replaced (client_certificate)'), ['shop', 'Credential Client certificate'])
  assert.deepEqual(says('cluster_check', 'cluster:shop', 'reachable true, authenticated true, v1.34.2'), ['shop', 'Ready · v1.34.2'])
  assert.deepEqual(says('cluster_check', 'cluster:shop', 'reachable false, authenticated false: dial tcp: i/o timeout'), ['shop', 'Unreachable · dial tcp: i/o timeout'])
  assert.deepEqual(says('user_invite', 'ac5f1c300b0b25de', 'viewer '), ['', 'Viewer'])
  assert.deepEqual(says('user_invite', 'ac5f1c300b0b25de', 'viewer Ana, night shift, sent by email to ana@example.com'), ['Ana, night shift', 'Viewer · emailed to ana@example.com'])
  assert.deepEqual(says('agent_create', 'bot', 'ana oncall named web-01 (until 2026-12-31 10:00Z), web-02'), ['bot', 'Owner ana · User · web-01, until THEN, web-02'])
  assert.deepEqual(says('agent_update', 'bot', 'oncall none -> readonly all'), ['bot', 'User · No machines → Read only · All machines'])
  assert.deepEqual(says('agent_create', 'bot', 'ana oncall named web-01; display name "Night watch; owner all"'), ['bot', 'Owner ana · User · web-01 · Display name Night watch; owner all'])
  assert.deepEqual(says('agent_create', 'bot', 'ana oncall all until 2027-01-31T10:00:00Z; display name "Night \\"watch\\""'), ['bot', 'Owner ana · User · All machines · Until THEN · Display name Night "watch"'])
  assert.deepEqual(says('agent_update', 'bot', 'oncall all -> oncall all; display name "x -> owner all"'), ['bot', 'Display name x -> owner all'])
  assert.deepEqual(says('agent_update', 'bot', 'oncall none -> readonly all; no display name'), ['bot', 'User · No machines → Read only · All machines · Display name None'])
  assert.deepEqual(says('agent_update', 'bot', 'oncall all -> oncall everything'), ['bot', 'User · All machines → User · All machines, clusters and databases'])
  assert.deepEqual(says('agent_create', 'bot', 'ana oncall named web-01 (until 2026-12-31 10:00Z), web-02 until 2027-01-31T10:00:00Z'), ['bot', 'Owner ana · User · web-01, until THEN, web-02 · Until THEN'])
  assert.deepEqual(says('agent_update', 'bot', 'oncall all until 2027-01-31T10:00:00Z -> oncall all'), ['bot', 'User · All machines · Until THEN → User · All machines'])
  assert.deepEqual(says('agent_update', 'bot', 'oncall none -> custom alerts:write,status:read named web-01 until 2027-01-31T10:00:00Z'), ['bot', 'User · No machines → custom · alerts:write, status:read · web-01 · Until THEN'])
  assert.deepEqual(says('agent_update', 'bot', 'oncall all until 2027-01-31T10:00:00Z -> oncall all until 2027-01-31T10:00:00Z, with the directory'), ['bot', 'User · All machines · Until THEN → User · All machines · Until THEN · Names of everything its owner sees'])
  assert.deepEqual(says('machine_access_migrate', 'agent:bot', 'the sign-in of Claude Code follows its agent; it was allowed oncall all'), ['agent:bot', 'Claude Code · No longer kept to User · All machines'])
  assert.deepEqual(says('agent_token', 'bot', 'bot expires 2027-03-22'), ['bot', 'Until THAT DAY'])
  assert.deepEqual(says('agent_token', 'bot-2', 'bot without an end'), ['bot-2', 'No end'])
  assert.deepEqual(says('token_renew', 'bot', 'expires 2027-03-22; the old secret works until 2026-12-29T13:40:34Z'), ['bot', 'Until THAT DAY · the old one until THEN'])
  assert.deepEqual(says('token_renew', 'bot', 'without an end; the old secret works until 2026-12-29T13:40:34Z'), ['bot', 'No end · the old one until THEN'])
  assert.deepEqual(says('token_lifetime', 'bot', 'expires 2027-03-22 -> without an end'), ['bot', 'Until THAT DAY → No end'])
  assert.deepEqual(says('token_lifetime', 'bot', 'without an end -> expires 2027-03-22'), ['bot', 'No end → Until THAT DAY'])
  assert.deepEqual(says('oauth_allow', 'bot', 'Claude Code oncall all until 2027-03-22'), ['bot', 'Claude Code · User · All machines · Until THAT DAY'])
  assert.deepEqual(says('oauth_allow', 'bot', 'Claude Code oncall named web-01, web-02 without an end'), ['bot', 'Claude Code · User · web-01, web-02 · No end'])
  assert.deepEqual(says('machine_add', 'web-01', '192.0.2.7:22 SHA256:9ukEmFuGlPSLi03hJRg26PeP82jh7bTmE93aAy2NR9s'), ['web-01', '192.0.2.7:22'])
  assert.deepEqual(says('machine_add', 'web-01', 'connector SHA256:rWNh3sGa0+sQcRQ/x43H2/HefoMNsxeVxC1907lnb90'), ['web-01', 'Connector'])
  assert.deepEqual(says('machine_update', 'web-01', 'version 20; note "a; b" -> ""; critical false -> true; user ops -> ops; accounts ops,root -> ops'), ['web-01', 'Note a; b → – · Core No → Yes · Accounts ops,root → ops'])
  assert.deepEqual(says('machine_update', 'web-01', 'version 21; note "" -> ""; critical false -> false; user ops -> ops; groups  -> web; gateway edge -> '), ['web-01', 'Machine group – → web · Gateway edge → –'])
  assert.deepEqual(says('machine_update', 'switch-1', 'version 22; note "" -> ""; critical false -> false; user ops -> ops; gateway edge -> core; kept logins forgotten (the route changed)'), ['switch-1', 'Gateway edge → core · kept logins deleted'])
  assert.deepEqual(says('machine_login_clear', 'switch-1', 'kept logins forgotten (edge was registered again with another host key)'), ['switch-1', 'edge was registered again with another host key'])
  assert.deepEqual(says('database_login_set', 'database:orders', 'account app: linked to a vault item'), ['orders', 'Account app · linked to a vault item'])
  assert.deepEqual(says('machine_login_set', 'switch-1', 'account admin: updated from its vault item'), ['switch-1', 'Account admin · updated from its vault item'])
  assert.deepEqual(says('database_add', 'database:shop', 'postgres at db.example.com:5432; TLS require; TLS name db; accounts app,ro'), ['shop', 'postgres db.example.com:5432 · TLS, certificate not checked · TLS server name db · Accounts app,ro'])
  assert.deepEqual(says('database_update', 'database:shop', 'accounts app; groups '), ['shop', 'Accounts app · Machine group –'])
  assert.deepEqual(says('silence', '52a765f932ed', '1h30m0s: working; back soon', 'Shop is down'), ['Shop is down', '90 min · working; back soon'])
  assert.deepEqual(says('probe_now', '52a765f932ed', '9f1c2d3e: 1 OK, 2 failing (http_status, timeout), 1 did not answer', 'Shop is down'), ['Shop is down', '1 OK · 2 failing (http_status, timeout) · 1 did not answer'])
  assert.deepEqual(says('enroll', 'probe-tokyo', 'probe:write'), ['probe-tokyo', 'Send probe results'])
  assert.deepEqual(says('vault.send.create', '0aed713903320aed', 'a file of 6428 bytes, encrypted'), ['', 'a file of 6428 B'])
  assert.deepEqual(says('vault.send.create', '0aed713903320aed', 'notes (a file of 6428 bytes, encrypted)'), ['notes', 'a file of 6428 B'])
  assert.deepEqual(says('config_put', 'monitor shop', 'version 32: clone of api'), ['Monitor shop', 'version 32 · clone of api'])
})

test('a place that uses an item is named in the words of whoever reads', () => {
  const at = text => says('vault.item.push_result', 'ef2db727dd83cad658b61f00ad5791d8', text + ': updated', 'Item')[1].split(' · ')[0]
  assert.equal(at('setting Mail server password (smtp.example.com:587)'), 'System settings Mail server password (smtp.example.com:587)')
  assert.equal(at('setting Healing rule restart shop (hooks.example.com)'), 'System settings Healing rule restart shop (hooks.example.com)')
  assert.equal(at('channel Ops chat / bot token (api.telegram.org)'), 'Notification channel Ops chat / Bot token (api.telegram.org)')
  assert.equal(at('channel on call / night (push.example.com)'), 'Notification channel on call / night (push.example.com)')
  assert.equal(at('telnet switch-1 / admin (192.0.2.20:23 through edge-1)'), 'Telnet device switch-1 / admin (192.0.2.20:23 through edge-1)')
  assert.equal(at('database orders / app'), 'Database orders / app')
})

test('what has no wording keeps its text', () => {
  assert.deepEqual(says('add_note', '52a765f932ed', 'restarted it; left alone for now', 'Shop is down'), ['Shop is down', 'restarted it; left alone for now'])
  assert.deepEqual(says('user_profile', 'ana', 'all: 3'), ['ana', 'all: 3'])
  assert.deepEqual(says('something_new', 'web-01', 'to watch and type, until 2026-12-22T22:38:21Z'), ['web-01', 'to watch and type, until THEN'])
  assert.deepEqual(says('machine_ssh_check', 'web-01', '20261222-103617-d2b5ea in some new words'), ['web-01', 'in some new words'])
  assert.deepEqual(says('machine_remove', 'app-20261222', ''), ['app-20261222', ''])
  assert.deepEqual(says('config_delete', 'status_page main', 'edited by hand'), ['status_page main', 'edited by hand'])
})

test('a change of the settings names its healing rules', () => {
  assert.deepEqual(says('settings.update', 'system', 'settings; healing rule "Café; bar" added; healing rule "clean" switched off: tidy'), ['', 'Healing rule Café; bar added · Healing rule clean switched off'])
  assert.deepEqual(says('settings.update', 'system', 'settings; healing rule "clean" renamed "Nettoyé"'), ['', 'Healing rule clean renamed Nettoyé'])
  assert.deepEqual(says('settings.update', 'system', 'settings; secrets(vm_token)'), ['', ''])
})

test('a Feishu app created by scanning is named by its ID and its recipient', () => {
  assert.deepEqual(says('feishu_app_start', 'feishu', 'recipient Alice'), ['Feishu app', 'Recipient Alice'])
  assert.deepEqual(says('feishu_app_stop', 'lark', 'started by alice / codex'), ['Feishu app', 'Started by alice / codex'])
  assert.deepEqual(says('settings.update', 'system', 'settings; secrets(feishu_app_id,feishu_app_secret): connected the Feishu app cli_a1 with "Alice; ops" as a recipient'), ['', 'Feishu app cli_a1 connected, with the recipient Alice; ops'])
})

test('a healing rule that did not run says why and where', () => {
  assert.deepEqual(says('healing_not_run', 'g1', '"restart": skipped (job.running) web-1, web-2', 'web-1 down'), ['web-1 down', 'restart · job.running · web-1, web-2'])
  assert.deepEqual(says('healing_not_run', 'g1', '"restart": refused (alert.no_machine)', 'web-1 down'), ['web-1 down', 'restart · alert.no_machine'])
})
