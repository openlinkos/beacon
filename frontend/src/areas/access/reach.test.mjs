// Tests of which access rules let somebody use something (reach.ts), after the server's own rules.
//
// Run with: node --experimental-strip-types --test src/areas/access/reach.test.mjs.

import assert from 'node:assert/strict'
import { test } from 'node:test'
import { barredBy, holds, grants, selects, subjectKeys, wider, within, withParents } from './reach.ts'

const rule = (r) => ({ id: 'r', name: 'r', subjects: [{ kind: 'group', name: 'ops' }], machines: {}, enabled: true, state: 'active', direct: false, version: 1, created: '', ...r })
const groups = [{ id: 'web', path: 'web' }, { id: 'eu', parent: 'web', path: 'web / eu' }]
const machine = (m) => ({ kind: 'machine', name: 'web-01', groups: [], labels: {}, accounts: ['root', 'ops'], ...m })
const userGroups = [{ name: 'ops', members: ['chen'] }, { name: 'dba', members: ['lin'] }]

test('a person is let in by name, by group and with everyone; an agent only by name', () => {
  assert.deepEqual(subjectKeys('user:chen', userGroups), ['user:chen', 'everyone', 'group:ops'])
  assert.deepEqual(subjectKeys('agent:fixer', userGroups), ['agent:fixer'])
  assert.deepEqual(subjectKeys('group:ops', userGroups), ['group:ops', 'everyone'])
})

test('a rule for a group reaches the groups under it, not those above it', () => {
  const in_ = (id) => machine({ groups: withParents([id], groups) })
  assert.equal(selects(rule({ machines: { groups: ['web'] } }), in_('eu')), true)
  assert.equal(selects(rule({ machines: { groups: ['eu'] } }), in_('web')), false)
})

test('a label selects by its value, or by its key alone', () => {
  const m = machine({ labels: { env: 'prod' } })
  assert.equal(selects(rule({ machines: { labels: [{ key: 'env', value: 'prod' }] } }), m), true)
  assert.equal(selects(rule({ machines: { labels: [{ key: 'env' }] } }), m), true)
  assert.equal(selects(rule({ machines: { labels: [{ key: 'env', value: 'test' }] } }), m), false)
})

test('a machine named until a time is out after it, though its group is selected', () => {
  const r = rule({ machines: { names: ['web-01'], groups: ['web'] }, machine_until: { 'web-01': '2026-01-01T00:00:00Z' } })
  const m = machine({ groups: ['web'] })
  assert.equal(selects(r, m, Date.parse('2025-12-31T00:00:00Z')), true)
  assert.equal(selects(r, m, Date.parse('2026-01-02T00:00:00Z')), false)
})

test('a rule out of force, for others, or for accounts the machine lacks gives nothing', () => {
  const keys = subjectKeys('user:chen', userGroups)
  const all = { machines: { all: true } }
  assert.deepEqual(grants([rule({ ...all, accounts: ['ops'] })], keys, machine()).map(g => g.accounts), [['ops']])
  assert.deepEqual(grants([rule(all)], keys, machine()).map(g => g.accounts), [['root', 'ops']])
  assert.equal(grants([rule({ ...all, state: 'disabled' })], keys, machine()).length, 0)
  assert.equal(grants([rule({ ...all, subjects: [{ kind: 'group', name: 'dba' }] })], keys, machine()).length, 0)
  assert.equal(grants([rule({ ...all, accounts: ['deploy'] })], keys, machine()).length, 0)
})

test('a rule for machines gives no cluster and no database', () => {
  const keys = ['group:ops']
  const r = rule({ machines: { all: true }, clusters: { names: ['shop'] }, databases: { names: ['cache'] }, database_accounts: ['app'] })
  const cluster = (name) => ({ kind: 'cluster', name, groups: [], labels: {}, accounts: [] })
  const database = (name) => ({ kind: 'database', name, groups: [], labels: {}, accounts: ['app', 'admin'] })
  assert.equal(grants([r], keys, cluster('shop')).length, 1)
  assert.equal(grants([r], keys, cluster('lab')).length, 0)
  assert.deepEqual(grants([r], keys, database('cache')).map(g => g.accounts), [['app']])
  assert.equal(grants([r], keys, database('orders')).length, 0)
})

test('an agent has only what its owner has too', () => {
  const x = machine()
  const own = grants([rule({ subjects: [{ kind: 'agent', name: 'fixer' }], machines: { all: true } })], ['agent:fixer'], x)
  const owner = grants([rule({ machines: { all: true }, accounts: ['ops'] })], ['group:ops'], x)
  assert.deepEqual(within(own, owner, x).map(g => g.accounts), [['ops']])
  assert.equal(within(own, [], x).length, 0)
})

test('no rule helps whoever lacks the permission: a viewer, a disabled account, an agent without the scope', () => {
  for (const kind of ['machine', 'cluster', 'database']) {
    assert.equal(holds({ role: 'viewer' }, kind), false)
    assert.equal(holds({ role: 'operator', disabled: true }, kind), false)
    assert.equal(holds({ role: 'oncall' }, kind), true)
    assert.equal(holds(undefined, kind), true)
  }
  assert.equal(holds({ scopes: ['machines:ssh'] }, 'database'), true)
  assert.equal(holds({ scopes: ['machines:ssh'] }, 'cluster'), false)
  assert.equal(holds({ scopes: ['kubernetes:access'] }, 'cluster'), true)
  assert.equal(holds({ scopes: ['kubernetes:access'] }, 'machine'), false)
})

test('a rule that another one exceeds confines nobody it names', () => {
  const targets = ['web-01', 'web-02', 'db-01'].map(name => machine({ name }))
  const everyone = rule({ id: 'everyone-machines', subjects: [{ kind: 'everyone' }], machines: { all: true } })
  const lei = { kind: 'person', name: 'lei' }
  const web = rule({ id: 'web', subjects: [lei], machines: { names: ['web-01', 'web-02'] } })
  const found = (r, rules, groups = userGroups, on = targets) => wider(r, rules, groups, on).map(w => [w.rule.id, w.subjects.map(s => s.name ?? s.kind)])
  assert.deepEqual(found(web, [web, everyone]), [['everyone-machines', ['lei']]])
  assert.deepEqual(found({ ...web, id: undefined }, [everyone]), [['everyone-machines', ['lei']]], 'a rule not saved yet')
  assert.deepEqual(found(everyone, [web, everyone]), [], 'the wider rule itself')
  // two names under one sentence, and a user group by everyone's rule too
  assert.deepEqual(found({ ...web, subjects: [lei, { kind: 'group', name: 'ops' }] }, [everyone]), [['everyone-machines', ['lei', 'ops']]])
  // through a user group the person is in
  assert.deepEqual(found({ ...web, subjects: [{ kind: 'person', name: 'chen' }] }, [rule({ id: 'ops', machines: { all: true } })]), [['ops', ['chen']]])
  // an agent has its own rules alone
  assert.deepEqual(found({ ...web, subjects: [{ kind: 'agent', name: 'fixer' }] }, [everyone]), [])
  // out of force, or for others
  assert.deepEqual(found(web, [{ ...everyone, state: 'disabled' }, rule({ id: 'dba', subjects: [{ kind: 'group', name: 'dba' }], machines: { all: true } })]), [])
})

test('a person who connects nowhere is told whether it is the role or the rules', () => {
  const chen = { kind: 'person', role: 'oncall', scopes: ['status:read', 'machines:ssh'], machine_scope: 'named' }
  assert.equal(barredBy(chen), undefined)
  // the server takes machines:ssh from somebody no rule gives a machine: the role is not why
  assert.equal(barredBy({ ...chen, scopes: ['status:read'], machine_scope: 'none' }), 'rule')
  assert.equal(barredBy({ ...chen, machine_scope: 'none' }), 'rule', 'rules that give databases alone keep the scope')
  assert.equal(barredBy({ ...chen, role: 'viewer', scopes: ['status:read'], machine_scope: 'all' }), 'role')
  assert.equal(barredBy({ kind: 'token', scopes: [], machine_scope: 'none' }), undefined)
})

test('a rule that adds something is not exceeded', () => {
  const targets = ['web-01', 'db-01'].map(name => machine({ name })).concat({ kind: 'database', name: 'orders', groups: [], labels: {}, accounts: ['app', 'admin'] })
  const lei = { subjects: [{ kind: 'person', name: 'lei' }] }
  const web = rule({ id: 'web', ...lei, machines: { names: ['web-01'] } })
  const of = (r, ...others) => wider(r, others, [], targets).map(w => w.rule.id)
  assert.deepEqual(of(web, rule({ id: 'db', ...lei, machines: { names: ['db-01'] } })), [], 'other machines are another thing')
  assert.deepEqual(of(web, rule({ id: 'same', ...lei, machines: { names: ['web-01'] } })), [], 'the same is not more')
  assert.deepEqual(of(web, rule({ id: 'root', ...lei, machines: { all: true }, accounts: ['root'] })), [], 'this one gives ops as well')
  assert.deepEqual(of({ ...web, accounts: ['ops'] }, rule({ id: 'root', ...lei, machines: { names: ['web-01'] } })), ['root'], 'every account is more than one')
  assert.deepEqual(of(rule({ id: 'all', ...lei, machines: { names: ['web-01', 'db-01'] } }), rule({ id: 'any', ...lei, machines: { all: true } })), ['any'], 'machines added later are more')
  // each kind on its own: every machine is no answer to a database
  assert.deepEqual(of(rule({ id: 'orders', ...lei, databases: { names: ['orders'] }, database_accounts: ['app'] }), rule({ id: 'any', ...lei, machines: { all: true } })), [])
  assert.deepEqual(of(rule({ id: 'none', ...lei }), rule({ id: 'any', ...lei, machines: { all: true } })), [], 'nothing chosen yet')
})
