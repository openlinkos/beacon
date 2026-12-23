import assert from 'node:assert/strict'
import test from 'node:test'
import { refusedAt, webAddress } from './refused.ts'

const all = () => true

test('a refusal is under the field it is about', () => {
  assert.deepEqual(refusedAt('monitor shop: target: a domain such as example.com', all), { at: { 'mon-target': 'monitor shop: target: a domain such as example.com' }, rest: '' })
  const several = refusedAt('interval: between 20 and 86400 seconds\nretries: between 0 and 10\nat most 20 tags', all)
  assert.deepEqual(Object.keys(several.at), ['mon-interval', 'mon-retries'])
  assert.equal(several.rest, 'at most 20 tags')
  assert.equal(refusedAt('http.accepted_status: "2xy" is not a status code or a range such as 200-299', all).at['mon-codes'] !== undefined, true)
  assert.equal(refusedAt('retry_interval: between 20 and 86400 seconds', all).at['mon-retry'] !== undefined, true)
})

test('one about a field that is not shown stays with the form', () => {
  assert.deepEqual(refusedAt('target: a domain such as example.com', () => false), { at: {}, rest: 'target: a domain such as example.com' })
})

test('a web address without a scheme gets https://', () => {
  assert.equal(webAddress('http', 'example.com/healthz'), 'https://example.com/healthz')
  assert.equal(webAddress('browser', '//example.com'), 'https://example.com')
  assert.equal(webAddress('rabbitmq', 'rabbit.example.com:15672'), 'https://rabbit.example.com:15672')
  for (const kept of ['http://example.com', 'HTTPS://example.com', 'ftp://example.com', '']) assert.equal(webAddress('http', kept), kept)
  assert.equal(webAddress('tcp', 'example.com:443'), 'example.com:443')
  assert.equal(webAddress('ping', 'example.com'), 'example.com')
})
