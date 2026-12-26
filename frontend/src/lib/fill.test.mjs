import assert from 'node:assert/strict'
import test from 'node:test'
import { fill } from './fill.ts'

test('one of something is not several', () => {
  for (const [text, vars, want] of [
    ['{tokens} tokens, {grants} sign-ins', { tokens: 1, grants: 0 }, '1 token, 0 sign-ins'],
    ['{tokens} tokens, {grants} sign-ins', { tokens: 2, grants: 1 }, '2 tokens, 1 sign-in'],
    ['{count} entries', { count: 1 }, '1 entry'],
    ['{count} addresses', { count: 1 }, '1 address'],
    ['{count} other sign-ins ended', { count: 1 }, '1 other sign-in ended'],
    ['{count} recovery codes left', { count: 1 }, '1 recovery code left'],
    ['{count} attachments are not in the file', { count: 1 }, '1 attachment is not in the file'],
    ['{count} sessions as root', { count: 1 }, '1 session as root'],
    ['Exported {rows} rows.', { rows: '1' }, 'Exported 1 row.'],
    // what is not a noun, or not one of them, stays
    ['{failed} of its {count} accounts', { failed: 1, count: 3 }, '1 of its 3 accounts'],
    ['{count} of the machines chosen', { count: 1 }, '1 of the machines chosen'],
    ['{count} down', { count: 1 }, '1 down'],
    ['{name} is down', { name: 1 }, '1 is down'],
    ['{count} machines', { count: 21 }, '21 machines'],
    ['{count} agents\' grants', { count: 1 }, '1 agents\' grants'],
    ['{name} and {other}', { name: 'a' }, 'a and {other}'],
  ]) assert.equal(fill(text, vars), want)
})
