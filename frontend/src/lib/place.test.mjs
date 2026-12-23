import assert from 'node:assert/strict'
import test from 'node:test'
import { placeMenu } from './place.ts'

const screen = { width: 1440, height: 900 }, menu = { width: 180, height: 120 }
const button = (left, top) => ({ left, right: left + 28, top, bottom: top + 28 })

test('a menu opens under its button, in line with its right edge', () => {
  assert.deepEqual(placeMenu(button(1380, 100), menu, screen), { left: 1228, top: 132, maxHeight: 760, up: false, start: false })
})

test('on the last row it opens over the button', () => {
  const p = placeMenu(button(1380, 850), menu, screen)
  assert.equal(p.up, true)
  assert.equal(p.top + menu.height, 846)
})

test('near the left edge it opens rightwards and stays on the screen', () => {
  const p = placeMenu(button(12, 100), menu, { width: 390, height: 844 })
  assert.equal(p.start, true)
  assert.equal(p.left, 12)
  assert.ok(placeMenu(button(100, 100), { width: 300, height: 120 }, { width: 390, height: 844 }).left + 300 <= 382)
})

test('a long menu on a low screen scrolls instead of leaving it', () => {
  const p = placeMenu(button(300, 150), { width: 180, height: 600 }, { width: 390, height: 420 })
  assert.equal(p.up, false)
  assert.equal(p.top + p.maxHeight, 412)
})
