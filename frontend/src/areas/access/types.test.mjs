// Tests of how the console names access rules (types.ts).
//
// Run with: node --experimental-strip-types --test src/areas/access/types.test.mjs (pnpm check does).

import assert from 'node:assert/strict'
import { test } from 'node:test'
import { ruleName } from './types.ts'

const t = (key, vars = {}) => key.replace(/\{(\w+)\}/g, (_, k) => String(vars[k] ?? ''))
const rule = (r) => ({ subjects: [], machines: {}, enabled: true, state: 'active', direct: false, version: 1, created: '', ...r })

test('a rule is named as the rules page names it', () => {
  assert.equal(ruleName(t, 'r1', rule({ id: 'r1', name: 'On call: web' })), 'On call: web')
  assert.equal(ruleName(t, 'everyone-machines', rule({ id: 'everyone-machines', name: 'Everyone: all machines' })), 'Everyone: all machines')
  assert.equal(ruleName(t, 'direct:agent:fixer', rule({ id: 'direct:agent:fixer', name: 'agent fixer: own machine access', direct: true,
    subjects: [{ kind: 'agent', name: 'fixer' }] })), 'fixer: own machine access')
})

test('a rule not at hand is named from its id', () => {
  assert.equal(ruleName(t, 'direct:agent:fixer'), 'fixer: own machine access')
  assert.equal(ruleName(t, 'direct:user:olivia'), 'olivia: own machine access')
  assert.equal(ruleName(t, 'r1'), 'r1')
})
