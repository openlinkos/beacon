import assert from 'node:assert/strict'
import test from 'node:test'
import { excepted, exceptionOf, happened, securityPatch, withException } from './security-event.ts'

// t as the console's without a catalogue: the English with its values filled in
const t = (text, vars = {}) => text.replace(/\{(\w+)\}/g, (_, k) => String(vars[k]))
const event = e => ({ seq: 1, time: '2027-01-02T10:00:00Z', machine: 'web-1', ...e })
const none = { trusted_sources: [], ignore_processes: [], allowed_ports: {} }

test('an event is said in one line from its fields', () => {
  assert.equal(happened(t, event({ kind: 'login', result: 'accepted', user: 'root', source: '203.0.113.50', method: 'publickey', service: 'sshd' })), 'root signed in from 203.0.113.50')
  assert.equal(happened(t, event({ kind: 'login', result: 'failed', user: 'admin', source: '198.51.100.77', service: 'sshd' })), 'admin failed to sign in from 198.51.100.77')
  assert.equal(happened(t, event({ kind: 'login', result: 'accepted', user: 'deploy', service: 'sudo' })), 'deploy signed in through sudo')
  assert.equal(happened(t, event({ kind: 'process', user: 'www-data', exe: '/tmp/.x/kworker', comm: 'kworker' })), 'www-data started /tmp/.x/kworker')
  assert.equal(happened(t, event({ kind: 'process', user: 'root', comm: 'kthreadd' })), 'root started kthreadd')
  assert.equal(happened(t, event({ kind: 'port', change: 'opened', protocol: 'tcp', address: '0.0.0.0', port: 4444, process: 'nc' })), 'nc began to listen on tcp 0.0.0.0:4444')
  assert.equal(happened(t, event({ kind: 'port', change: 'closed', protocol: 'tcp', address: '::', port: 80, process: 'nginx' })), 'nginx stopped listening on tcp [::]:80')
  assert.equal(happened(t, event({ kind: 'port', change: 'opened', initial: true, protocol: 'udp', address: '10.0.0.12', port: 53 })), '- was listening on udp 10.0.0.12:53')
  assert.equal(happened(t, event({ kind: 'file', change: 'created', path: '/etc/cron.d/x' })), '/etc/cron.d/x created')
  assert.equal(happened(t, event({ kind: 'file', change: 'modified', path: '/etc/passwd' })), '/etc/passwd modified')
  assert.equal(happened(t, event({ kind: 'file', change: 'deleted', path: '/etc/crontab' })), '/etc/crontab deleted')
})

test('what a machine said stays text', () => {
  const said = happened(t, event({ kind: 'login', result: 'failed', user: '<script>alert(1)</script>', source: '198.51.100.77' }))
  assert.equal(said, '<script>alert(1)</script> failed to sign in from 198.51.100.77')
})

test('an event that joined an alert names its exception', () => {
  const alert = { name: 'x' }
  assert.deepEqual(exceptionOf(event({ kind: 'login', result: 'accepted', source: '203.0.113.50', alert })), { list: 'trusted_sources', value: '203.0.113.50' })
  assert.deepEqual(exceptionOf(event({ kind: 'process', exe: '/tmp/.x/kworker', comm: 'kworker', alert })), { list: 'ignore_processes', value: '/tmp/.x/kworker' })
  assert.deepEqual(exceptionOf(event({ kind: 'process', exe: '/tmp/a[1]*/b?', comm: 'b', alert })), { list: 'ignore_processes', value: '/tmp/a\\[1]\\*/b\\?' })
  assert.deepEqual(exceptionOf(event({ kind: 'process', comm: 'sh', alert })), { list: 'ignore_processes', value: 'sh' })
  assert.deepEqual(exceptionOf(event({ kind: 'port', change: 'opened', protocol: 'tcp', port: 4444, alert })), { list: 'allowed_ports', value: 'tcp/4444', machine: 'web-1' })
  for (const without of [
    { kind: 'login', result: 'accepted', source: '203.0.113.50' }, // it joined no alert
    { kind: 'login', result: 'accepted', service: 'sudo', alert },
    { kind: 'port', change: 'closed', protocol: 'tcp', port: 80, alert },
    { kind: 'port', change: 'opened', protocol: 'sctp', port: 80, alert },
    { kind: 'file', change: 'modified', path: '/etc/passwd', alert },
  ]) assert.equal(exceptionOf(event(without)), undefined)
})

test('an exception is added once, a port to its machine', () => {
  const port = { list: 'allowed_ports', value: 'udp/53', machine: 'db-1' }
  const added = withException({ ...none, allowed_ports: { 'db-1': ['tcp/5432'] } }, port)
  assert.deepEqual(added.allowed_ports, { 'db-1': ['tcp/5432', 'udp/53'] })
  assert.equal(excepted(added, port), true)
  assert.equal(excepted(none, port), false)
  assert.equal(excepted({ ...none, allowed_ports: { '*': ['udp/53'] } }, port), true)
  const source = { list: 'trusted_sources', value: '203.0.113.50' }
  assert.deepEqual(withException(none, source).trusted_sources, ['203.0.113.50'])
  assert.equal(excepted(withException(none, source), source), true)
})

test('a machine without allowed ports any more is null in the patch', () => {
  const had = { ...none, allowed_ports: { 'db-1': ['udp/53'], '*': ['tcp/9100'] } }
  assert.deepEqual(securityPatch(had, { ...none, allowed_ports: { '*': ['tcp/9100', 'tcp/9256'] } }).allowed_ports, { 'db-1': null, '*': ['tcp/9100', 'tcp/9256'] })
  assert.deepEqual(securityPatch(none, none), none)
})
