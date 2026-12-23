import assert from 'node:assert/strict'
import test from 'node:test'
import { servicesExpr, servicesOf } from './services.ts'

test('chosen services are one expression that matches them alone', () => {
  for (const list of [['shop'], ['shop', 'pay.example.com'], ['a|b', 'x (y)', '[z]', 'c:\\d', 'n+1', '$5^2', 'q?*{1}', 'caf\u00e9 bar', '-/_']]) {
    const re = new RegExp('^(?:' + servicesExpr(list) + ')$')
    for (const s of list) assert.ok(re.test(s), s)
    for (const s of ['payXexample.com', 'shops', 'a', 'b', '', 'n1', 'z']) if (!list.includes(s)) assert.ok(!re.test(s), s + ' of ' + list)
    assert.deepEqual(servicesOf(servicesExpr(list)), list)
  }
  assert.equal(servicesExpr([]), '')
  assert.deepEqual(servicesOf(undefined), [])
})

test('an expression that only lists services reads as the list', () => {
  assert.deepEqual(servicesOf('^drill$'), ['drill'])
  assert.deepEqual(servicesOf('^(shop|pay)$'), ['shop', 'pay'])
  assert.deepEqual(servicesOf('(?:shop|pay\\.eu)'), ['shop', 'pay.eu'])
  assert.deepEqual(servicesOf('shop|shop'), ['shop'])
})

test('an expression that says more is left as it is', () => {
  for (const x of ['disk.*', 'pay.example', '^shop|pay$', 'shop|', 'a(b|c)', '\\d+', '\\Qx\\E', '[ab]', 'shop\\', '(?i)shop', '^', '^$', '^(a|b)$|c', '(a)|(b)']) assert.equal(servicesOf(x), undefined, x)
})
