// Tests of where signing in leads (next.ts).
//
// Run with: node --experimental-strip-types --test src/lib/next.test.mjs (pnpm check does).

import assert from 'node:assert/strict'
import { test } from 'node:test'
import { nextPage } from './next.ts'

test('a page of the console is gone to as it is named', () => {
  for (const next of ['/workspace/', '/workspace/alerts/0cdfbada62dd?tab=timeline', '/workspace/sessions/20261102-1?tab=replay#t=12.5', '/console/alerts/0cdfbada62dd/episodes/0123456789abcdef',
    '/console', '/oauth/authorize?client_id=a&redirect_uri=http%3A%2F%2F127.0.0.1%3A9%2Fcb']) assert.equal(nextPage(next), next)
})

test('anything else is the console’s start', () => {
  for (const next of [null, '', 'workspace/', 'https://example.com/', '//example.com/workspace/', '/\\example.com', '/\t/example.com', '/workspace/ x', '/workspace/\u0000', 'javascript:alert(1)',
    '/api/v1/me', '/workspaces', '/workspace/../api/v1/me', '/oauth/token', '/']) assert.equal(nextPage(next), '/workspace/', String(next))
})

test('the sign-in page never leads to itself', () => {
  for (const next of ['/workspace/sign-in', '/workspace/sign-in?next=%2Fworkspace%2Fsign-in', '/console/sign-in', '/workspace/x/../sign-in']) assert.equal(nextPage(next), '/workspace/', next)
  assert.equal(nextPage('/workspace/sign-ins'), '/workspace/sign-ins')
})
