// Tests of the metric queries' arithmetic (metrics.ts).
//
// Run with: node --experimental-strip-types --test src/lib/metrics.test.mjs (pnpm check does).

import assert from 'node:assert/strict'
import { test } from 'node:test'
import { aligned, batch, bridged, toneOf, countText, last, niceStep, percentText, quoted, remembered, seriesName, sizeText, spanOf, suggestions, unitText, wordAt } from './metrics.ts'

test('a range is drawn at a usual step, never shorter than the collection interval, and ends on a whole step', () => {
  assert.deepEqual(spanOf('1h', 1_000_007), { start: 996_405, end: 1_000_005, step: 15, window: 60 })
  assert.equal(spanOf('6h', 1_000_000).step, 120)
  assert.equal(spanOf('24h', 1_000_000).step, 600)
  assert.equal(spanOf('7d', 1_000_000).step, 3600)
  assert.deepEqual(spanOf('1h', 1_000_000, 60), { start: 996_360, end: 999_960, step: 60, window: 240 })
  assert.equal(spanOf('24h', 1_000_000, 15, 60).step, 1800)
  assert.equal(niceStep(61), 120)
  assert.equal(niceStep(1e9), 14_400)
})

test('several expressions are asked as one, each marked with its key', () => {
  assert.equal(batch({ a: 'up' }), 'label_set(up, "q", "a")')
  assert.equal(batch({ a: 'up', 'b.c': 'rate(x[1m])' }), 'union(label_set(up, "q", "a"), label_set(rate(x[1m]), "q", "b.c"))')
  assert.equal(quoted('a"b\\c'), '"a\\"b\\\\c"')
})

test('series lie on the span\'s times, with gaps where they have no value', () => {
  const span = { start: 100, end: 160, step: 15, window: 60 }
  const { times, lines } = aligned([{ metric: { q: 'a' }, values: [[100, '1'], [115, '2'], [160, 'NaN'], [145, '4']] }], span)
  assert.deepEqual(times, [100, 115, 130, 145, 160])
  assert.deepEqual(lines[0].values, [1, 2, null, 4, null])
})

test('a series written less often than it is drawn is joined, and a real gap stays', () => {
  assert.deepEqual(bridged([1, null, null, null, 5, null, null, null, 9]), [1, 2, 3, 4, 5, 6, 7, 8, 9])
  const stopped = bridged([1, null, 3, null, 5, null, null, null, null, null, null, 7, null, 9])
  assert.deepEqual(stopped.slice(0, 5), [1, 2, 3, 4, 5])
  assert.deepEqual(stopped.slice(5, 11), [null, null, null, null, null, null])
  assert.deepEqual(bridged([1, 2, null, null, 5]), [1, 2, null, null, 5])
  assert.deepEqual(bridged([null, 2, null]), [null, 2, null])
  // the interval was shortened (every fourth step, then every step) or lengthened: one line
  assert.deepEqual(bridged([0, null, null, null, 4, null, null, null, 8, 9, 10, 11]), [0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11])
  assert.deepEqual(bridged([0, 1, 2, null, null, null, 6, null, null, null, 10]), [0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10])
  assert.deepEqual(bridged([0, null, null, 3, null, 5, 6]), [0, 1, 2, 3, 4, 5, 6])
  // a rate over sparse samples answers two steps in four: still one line
  assert.deepEqual(bridged([0, 1, null, null, 4, 5, null, null, 8, 9]), [0, 1, 2, 3, 4, 5, 6, 7, 8, 9])
  // and a series that stopped after the change stays apart
  assert.deepEqual(bridged([0, null, null, null, 4, 5, 6, null, null, null, null, null, null, null, null, null, 16]).slice(7, 16), Array(9).fill(null))
})

test('a share is coloured from where the built-in rules alert', () => {
  assert.equal(toneOf(89.9, true), undefined)
  assert.equal(toneOf(92, true), 'warning')
  assert.equal(toneOf(96, true), 'danger')
  assert.equal(toneOf(99), 'warning')
  assert.equal(toneOf(null), undefined)
})

test('the latest value is one of the last few', () => {
  assert.equal(last([1, 2, null]), 2)
  assert.equal(last([1, null, null, null]), null)
  assert.equal(last([]), null)
})

test('numbers are said with their units', () => {
  assert.equal(percentText(7.44), '7.4%')
  assert.equal(percentText(83.6), '84%')
  assert.equal(sizeText(512), '512 B')
  assert.equal(sizeText(1536), '1.5 KiB')
  assert.equal(sizeText(32 * 2 ** 30), '32 GiB')
  assert.equal(countText(0.254), '0.25')
  assert.equal(countText(812.4), '812')
  assert.equal(countText(12_300), '12.3 k')
  assert.equal(countText(3_400_000), '3.4 M')
  assert.equal(unitText('bytes/s', 2 ** 20), '1 MiB/s')
  assert.equal(unitText('/s', 20_000), '20 k/s')
  assert.equal(unitText('ms', 1.234), '1.23 ms')
})

test('a series is named as PromQL writes it', () => {
  assert.equal(seriesName({ __name__: 'up', host: 'a' }), 'up{host="a"}')
  assert.equal(seriesName({ __name__: 'up' }), 'up')
  assert.equal(seriesName({ host: 'a' }), '{host="a"}')
  assert.equal(seriesName({}), '{}')
})

test('the last expressions are kept once each, the newest first', () => {
  assert.deepEqual(remembered(['a', 'b'], ' b '), ['b', 'a'])
  assert.deepEqual(remembered(['a'], ''), ['a'])
  assert.equal(remembered(Array.from({ length: 30 }, (_, i) => 'q' + i), 'new').length, 20)
})

test('metric names are completed for the name being typed, outside strings', () => {
  assert.deepEqual(wordAt('rate(node_lo', 12), { word: 'node_lo', from: 5 })
  assert.deepEqual(wordAt('up{host="we', 11), { word: '', from: 11 })
  assert.deepEqual(wordAt('sum(', 4), { word: '', from: 4 })
  const names = ['node_load1', 'node_load5', 'up', 'x_node_load']
  assert.deepEqual(suggestions(names, 'node_lo'), ['node_load1', 'node_load5', 'x_node_load'])
  assert.deepEqual(suggestions(names, 'n'), [])
  assert.deepEqual(suggestions(names, 'node_load1'), [])
})
